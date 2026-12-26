package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptrace"
	"slices"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
)

type socketLimits struct {
	held       int
	life       time.Duration
	idle       time.Duration
	evictAfter time.Duration
	pingAfter  time.Duration
	ping       time.Duration
	dial       time.Duration
	refused    time.Duration
	slowDial   time.Duration
	slowPause  time.Duration
}

var heldSockets = newSockets(socketLimits{
	held:       64,
	life:       50 * time.Minute,
	idle:       5 * time.Minute,
	evictAfter: time.Minute,
	pingAfter:  10 * time.Second,
	ping:       3 * time.Second,
	dial:       10 * time.Second,
	refused:    10 * time.Minute,
	slowDial:   2 * time.Second,
	slowPause:  30 * time.Second,
})

type sockets struct {
	limits socketLimits

	mu      sync.Mutex
	held    map[digest]*conversation
	avoided map[string]time.Time
	maxSize map[string]int
}

func newSockets(l socketLimits) *sockets {
	return &sockets{limits: l, held: map[digest]*conversation{}, avoided: map[string]time.Time{}, maxSize: map[string]int{}}
}

type conversation struct {
	session *wsSession
	socket  *wsConn
	headers digest
	dialed  time.Time
	last    *answered

	busy   bool
	used   time.Time
	expiry *time.Timer
}

func (p *sockets) claim(t *turn) *conversation {
	p.mu.Lock()
	defer p.mu.Unlock()
	if time.Now().Before(p.avoided[t.address]) {
		return nil
	}
	c := p.held[t.conversation]
	if c == nil {
		if len(p.held) >= p.limits.held && !p.evict() {
			return nil
		}
		c = &conversation{}
		p.held[t.conversation] = c
	}
	if c.busy {
		return nil
	}
	c.busy = true
	if c.expiry != nil {
		c.expiry.Stop()
	}
	return c
}

func (p *sockets) evict() bool {
	var oldest *conversation
	var key digest
	for k, c := range p.held {
		if !c.busy && (oldest == nil || c.used.Before(oldest.used)) {
			oldest, key = c, k
		}
	}
	if oldest == nil || time.Since(oldest.used) < p.limits.evictAfter {
		return false
	}
	oldest.expiry.Stop()
	delete(p.held, key)
	go oldest.close()
	return true
}

func wallClock() time.Time { return time.Now().Round(0) }

func (p *sockets) release(t *turn, c *conversation, last *answered) {
	p.mu.Lock()
	defer p.mu.Unlock()
	key, used := t.conversation, wallClock()
	c.busy, c.used, c.last = false, used, last
	c.expiry = time.AfterFunc(min(p.limits.idle, p.limits.life-used.Sub(c.dialed)), func() { p.expire(key, c, used) })
}

func (p *sockets) expire(key digest, c *conversation, used time.Time) {
	p.mu.Lock()
	expired := p.held[key] == c && !c.busy && c.used.Equal(used)
	if expired {
		delete(p.held, key)
	}
	p.mu.Unlock()
	if expired {
		c.close()
	}
}

func (p *sockets) discard(t *turn, c *conversation) {
	p.mu.Lock()
	if p.held[t.conversation] == c {
		delete(p.held, t.conversation)
	}
	p.mu.Unlock()
	c.close()
}

func (p *sockets) avoid(t *turn, pause time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	maps.DeleteFunc(p.avoided, func(_ string, until time.Time) bool { return until.Before(now) })
	p.avoided[t.address] = now.Add(pause)
}

func (p *sockets) refuseSize(t *turn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if size, ok := p.maxSize[t.address]; !ok || t.size < size {
		p.maxSize[t.address] = t.size
	}
}

func (p *sockets) tooBig(t *turn) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	size, ok := p.maxSize[t.address]
	return ok && t.size >= size
}

func (c *conversation) close() {
	if c.session != nil {
		c.session.Close()
	}
	c.session, c.socket, c.last = nil, nil, nil
}

func (c *conversation) ready(ctx context.Context, t *turn, l socketLimits) bool {
	if c.socket == nil {
		return false
	}
	usable := c.socket.alive() && c.headers == t.headers && time.Since(c.dialed) < l.life
	if usable && time.Since(c.used) > l.pingAfter {
		pctx, cancel := context.WithTimeout(ctx, l.ping)
		usable = c.socket.c.Ping(pctx) == nil
		cancel()
	}
	if !usable {
		c.close()
	}
	return usable
}

func (c *conversation) dial(ctx context.Context, req llm.Request, t *turn, ur *upstreamRequest, s settings, a account, out *sdk.Stream, l socketLimits) error {
	sctx, cancel := context.WithCancel(context.Background())
	c.session = &wsSession{ctx: sctx, cancel: cancel}
	dctx, done := context.WithTimeout(ctx, l.dial)
	defer done()
	socket, err := c.session.dial(dctx, req, ur, s, a, out)
	if err != nil {
		return err
	}
	c.socket, c.headers, c.dialed = socket, t.headers, wallClock()
	return nil
}

var socketTurns = sdk.NewClient(sdk.TuneTransport(func(t *http.Transport) {
	t.RegisterProtocol("ws", socketTransport{})
	t.RegisterProtocol("wss", socketTransport{})
}))

type exchangeKey struct{}

type exchange struct {
	pool    *sockets
	turn    *turn
	c       *conversation
	socket  *wsConn
	quota   *repairs
	running chan struct{}
	once    sync.Once

	ctx     context.Context
	pending [][]byte
	output  map[int]json.RawMessage
	unread  bytes.Buffer
	ended   bool
	refusal string
}

func (p *sockets) exchange(ctx context.Context, t *turn, c *conversation, last *answered, a account, out *sdk.Stream) (*http.Response, string, error) {
	x := &exchange{pool: p, turn: t, c: c, socket: c.socket, quota: newRepairs(), running: make(chan struct{}), output: map[int]json.RawMessage{}}
	x.quota.followQuota(out, a)
	message, err := t.message(last)
	if err != nil {
		x.end(false, nil)
		return nil, "", err
	}
	req, err := http.NewRequestWithContext(context.WithValue(ctx, exchangeKey{}, x), http.MethodGet, t.url, bytes.NewReader(message))
	if err != nil {
		x.end(false, nil)
		return nil, "", err
	}
	req.GetBody = nil
	req.Header.Set("Accept", "text/event-stream")
	resp, err := socketTurns.Do(req)
	if err != nil {
		x.end(false, nil)
	}
	return resp, x.refusal, err
}

type socketTransport struct{}

func (socketTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	x := req.Context().Value(exchangeKey{}).(*exchange)
	x.ctx = req.Context()
	message, err := io.ReadAll(req.Body)
	req.Body.Close()
	if err != nil {
		return nil, err
	}
	x.socket.mu.Lock()
	x.socket.turn = x.running
	x.socket.mu.Unlock()
	if err := x.write(message); err != nil {
		return nil, err
	}
	go x.socket.watch(x.running, len(message))
	return x.reply()
}

var errTooBig = errors.New("the upstream takes no WebSocket message this big")

const closeFrameWait = time.Second

func withoutValues(ctx context.Context) (context.Context, func()) {
	out, cancel := context.WithCancel(context.Background())
	stop := context.AfterFunc(ctx, cancel)
	return out, func() {
		stop()
		cancel()
	}
}

func (x *exchange) write(message []byte) error {
	ctx, done := withoutValues(x.ctx)
	defer done()
	err := x.socket.c.Write(ctx, websocket.MessageText, message)
	if trace := httptrace.ContextClientTrace(x.ctx); trace != nil && trace.WroteRequest != nil {
		trace.WroteRequest(httptrace.WroteRequestInfo{Err: err})
	}
	if err == nil {
		return nil
	}
	defer x.stopReading()
	patience := time.After(closeFrameWait)
	for {
		select {
		case <-x.socket.msgs:
			x.answered()
			continue
		case <-x.socket.ended:
			if websocket.CloseStatus(x.socket.err) == websocket.StatusMessageTooBig {
				return errTooBig
			}
		case <-x.ctx.Done():
			return x.ctx.Err()
		case <-patience:
		}
		return fmt.Errorf("the upstream WebSocket was lost: %w", x.socket.timeoutOr(err))
	}
}

func (x *exchange) answered() {
	if trace := httptrace.ContextClientTrace(x.ctx); trace != nil && trace.GotFirstResponseByte != nil {
		trace.GotFirstResponseByte()
	}
}

func (x *exchange) next() ([]byte, error) {
	select {
	case <-x.ctx.Done():
		return nil, x.ctx.Err()
	case frame := <-x.socket.msgs:
		return frame, nil
	case <-x.socket.ended:
		return nil, fmt.Errorf("the upstream WebSocket was lost: %w", x.socket.err)
	}
}

func (x *exchange) reply() (*http.Response, error) {
	for {
		frame, err := x.next()
		if err != nil {
			if len(x.pending) == 0 && websocket.CloseStatus(err) == websocket.StatusMessageTooBig {
				return nil, errTooBig
			}
			return nil, err
		}
		if len(x.pending) == 0 {
			x.answered()
		}
		x.pending = append(x.pending, frame)
		var head struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal(frame, &head)
		switch head.Type {
		case "codex.rate_limits", "response.metadata":
			continue
		case "error", "response.failed":
			if resp := x.refused(frame); resp != nil {
				return resp, nil
			}
		}
		return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Header: http.Header{"Content-Type": {"text/event-stream"}},
			ContentLength: -1, Body: x}, nil
	}
}

func (x *exchange) refused(frame []byte) *http.Response {
	e := errorObject(frame)
	status, header, body := frameReply(frame)
	if status == 0 && (e.code() == openairesponses.CodePreviousResponseNotFound || e.code() == connectionLimitReached) {
		status, header, body = http.StatusBadRequest, http.Header{}, frame
	}
	if status == 0 {
		return nil
	}
	x.refusal = e.code()
	for _, seen := range x.pending {
		x.quota.frameQuota(seen)
	}
	x.end(false, nil)
	return &http.Response{StatusCode: status, Status: fmt.Sprintf("%d %s", status, http.StatusText(status)), Header: header,
		ContentLength: int64(len(body)), Body: io.NopCloser(bytes.NewReader(body))}
}

func (x *exchange) Read(p []byte) (int, error) {
	for x.unread.Len() == 0 {
		if x.ended {
			return 0, io.EOF
		}
		var frame []byte
		if len(x.pending) > 0 {
			frame, x.pending = x.pending[0], x.pending[1:]
		} else {
			var err error
			if frame, err = x.next(); err != nil {
				return 0, err
			}
		}
		x.follow(frame)
		x.unread.WriteString("data: ")
		x.unread.Write(oneLine(frame))
		x.unread.WriteString("\n\n")
	}
	return x.unread.Read(p)
}

func oneLine(frame []byte) []byte {
	for i, b := range frame {
		if b == '\n' || b == '\r' {
			frame[i] = ' '
		}
	}
	return frame
}

func (x *exchange) Close() error {
	x.end(false, nil)
	return nil
}

var followedFrames = [][]byte{[]byte(`"response.output_item.done"`), []byte(`"response.completed"`), []byte(`"response.done"`),
	[]byte(`"response.incomplete"`), []byte(`"response.failed"`), []byte(`"error"`)}

func (x *exchange) follow(frame []byte) {
	if !slices.ContainsFunc(followedFrames, func(name []byte) bool { return bytes.Contains(frame, name) }) {
		return
	}
	var f struct {
		Type        string          `json:"type"`
		OutputIndex *int            `json:"output_index"`
		Item        json.RawMessage `json:"item"`
		Response    struct {
			ID     string            `json:"id"`
			Status string            `json:"status"`
			Output []json.RawMessage `json:"output"`
		} `json:"response"`
	}
	_ = json.Unmarshal(frame, &f)
	switch f.Type {
	case "response.output_item.done":
		if f.OutputIndex != nil {
			x.output[*f.OutputIndex] = f.Item
		}
	case "response.completed", "response.done":
		x.ended = true
		whole := f.Response.ID != "" && (f.Response.Status == "completed" || f.Response.Status == "" && f.Type == "response.completed")
		var last *answered
		if output, ok := x.wholeOutput(f.Response.Output); ok && whole {
			last = x.turn.answeredBy(f.Response.ID, output)
		}
		x.end(whole, last)
	case "response.incomplete", "response.failed", "error":
		x.ended = true
		x.end(false, nil)
	}
}

func (x *exchange) wholeOutput(final []json.RawMessage) ([]json.RawMessage, bool) {
	if len(x.output) == 0 {
		return final, true
	}
	if len(final) != 0 && len(final) != len(x.output) {
		return nil, false
	}
	output := make([]json.RawMessage, 0, len(x.output))
	for i := range len(x.output) {
		item, ok := x.output[i]
		if !ok {
			return nil, false
		}
		output = append(output, item)
	}
	return output, true
}

func (x *exchange) stopReading() {
	x.socket.mu.Lock()
	stop := x.socket.turn == x.running
	if stop {
		x.socket.turn = nil
	}
	x.socket.mu.Unlock()
	if stop {
		close(x.running)
	}
}

func (x *exchange) end(keep bool, last *answered) {
	x.once.Do(func() {
		x.stopReading()
		if keep {
			x.pool.release(x.turn, x.c, last)
		} else {
			x.pool.discard(x.turn, x.c)
		}
	})
}
