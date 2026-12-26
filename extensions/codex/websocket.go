package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/stdotwork/pluxy/internal/jsonscan"
	"github.com/stdotwork/pluxy/internal/streamprogress"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
	"github.com/stdotwork/pluxy/sdk/wirecase"
)

const openAIBeta = "responses_websockets=2026-02-06"

var (
	wsIdleTimeout       = 5 * time.Minute
	wsFirstFrameTimeout = sdk.DefaultHeaderTimeout
	wsDialTimeout       = 30 * time.Second
	wsQuietBeforePing   = 10 * time.Second
	wsPongTimeout       = 20 * time.Second
)

const wsSlowestUpload = 32 << 10

var answersPings sync.Map

var wsClient = newWSClient(nil)

func newWSClient(tune func(*http.Transport)) *http.Client {
	return sdk.NewClient(sdk.TuneTransport(func(t *http.Transport) {
		t.ForceAttemptHTTP2 = false
		t.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
		t.DisableCompression = true
		if tune != nil {
			tune(t)
		}
		dial := t.DialContext
		t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := dial(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			return &timeoutKeeper{Conn: c}, nil
		}
	}))
}

type timeoutKeeper struct {
	net.Conn
	timeout atomic.Pointer[error]
	heard   atomic.Uint64
}

func (k *timeoutKeeper) Read(p []byte) (int, error) {
	n, err := k.Conn.Read(p)
	if n > 0 {
		k.heard.Add(1)
	}
	return n, k.keep(err)
}

func (k *timeoutKeeper) Write(p []byte) (int, error) {
	n, err := k.Conn.Write(p)
	return n, k.keep(err)
}

func (k *timeoutKeeper) keep(err error) error {
	if errors.Is(err, syscall.ETIMEDOUT) {
		k.timeout.Store(&err)
	}
	return err
}

func keeperOf(c net.Conn) *timeoutKeeper {
	for {
		t, ok := c.(*tls.Conn)
		if !ok {
			k, _ := c.(*timeoutKeeper)
			return k
		}
		c = t.NetConn()
	}
}

func openSession(ctx context.Context, call sdk.SessionCall) (sdk.Session, error) {
	if call.Format != protocol.SessionOpenAIResponses {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeRequest, Message: "the Codex extension holds only openai.responses sessions"}
	}
	_, s, a, err := accountFor(ctx, call.Account)
	if err != nil {
		return nil, err
	}
	if !websocketsOn(s, a) {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Message: "the account's upstream WebSocket is off (settings.websockets; off by default for a base_url not on OpenAI's own hosts)"}
	}
	sctx, cancel := context.WithCancel(context.Background())
	return &wsSession{ctx: sctx, cancel: cancel}, nil
}

type wsSession struct {
	ctx    context.Context
	cancel context.CancelFunc

	mu   sync.Mutex
	conn *wsConn
}

type wsConn struct {
	c         *websocket.Conn
	host      string
	keeper    *timeoutKeeper
	msgs      chan []byte
	ended     chan struct{}
	err       error
	turnState string
	handing   atomic.Uint64
	silent    atomic.Bool
	quiet     time.Duration
	pong      time.Duration

	mu       sync.Mutex
	turn     chan struct{}
	answered chan struct{}
}

func (w *wsConn) read(ctx context.Context) {
	defer w.c.CloseNow()
	defer close(w.ended)
	for {
		_, data, err := w.c.Read(ctx)
		if err != nil {
			w.err = err
			if w.silent.Load() && errors.Is(err, net.ErrClosed) {
				w.err = errNoPong
			}
			return
		}
		w.mu.Lock()
		turn := w.turn
		w.answered = turn
		w.mu.Unlock()
		if turn == nil {
			continue
		}
		w.handing.Add(1)
		select {
		case w.msgs <- data:
		case <-turn:
		case <-ctx.Done():
			w.err = ctx.Err()
			return
		}
		w.handing.Add(1)
	}
}

var errNoPong = &net.OpError{Op: "read", Net: "tcp", Err: syscall.ETIMEDOUT}

type progress struct{ heard, handing uint64 }

func (w *wsConn) progress() progress {
	return progress{heard: w.keeper.heard.Load(), handing: w.handing.Load()}
}

func (p progress) reading() bool { return p.handing%2 == 0 }

func running(turn <-chan struct{}) bool {
	select {
	case <-turn:
		return false
	default:
		return true
	}
}

func (w *wsConn) watch(turn <-chan struct{}, sent int) {
	if w.keeper == nil {
		return
	}
	seen, ponged := w.progress(), false
	timer := time.NewTimer(w.quiet + time.Duration(sent)*time.Second/wsSlowestUpload)
	defer timer.Stop()
	for {
		select {
		case <-turn:
			return
		case <-w.ended:
			return
		case <-timer.C:
		}
		now := w.progress()
		_, answers := answersPings.Load(w.host)
		switch {
		case !seen.reading() || now != seen:
			ponged = false
		case answers:
			if w.unanswered(turn, seen) {
				return
			}
			now = w.progress()
		case ponged && running(turn):
			answersPings.Store(w.host, true)
		case w.answeredIn(turn):
			ponged = w.pongs() && running(turn)
			now.heard = w.keeper.heard.Load()
		}
		seen = now
		timer.Reset(w.quiet)
	}
}

func (w *wsConn) answeredIn(turn <-chan struct{}) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.answered == turn
}

func (w *wsConn) pongs() bool {
	ctx, cancel := context.WithTimeout(context.Background(), w.pong)
	defer cancel()
	return w.c.Ping(ctx) == nil
}

func (w *wsConn) unanswered(turn <-chan struct{}, seen progress) bool {
	w.silent.Store(true)
	if w.pongs() || w.progress() != seen || !running(turn) {
		w.silent.Store(false)
		return false
	}
	_ = w.c.CloseNow()
	return true
}

func (w *wsConn) timeoutOr(err error) error {
	if w.keeper != nil {
		if timeout := w.keeper.timeout.Load(); timeout != nil {
			return *timeout
		}
	}
	return err
}

func (w *wsConn) alive() bool {
	select {
	case <-w.ended:
		return false
	default:
		return true
	}
}

func (s *wsSession) current() *wsConn {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn != nil && !s.conn.alive() {
		s.conn = nil
	}
	return s.conn
}

func (s *wsSession) drop(c *wsConn) {
	s.mu.Lock()
	if s.conn == c {
		s.conn = nil
	}
	s.mu.Unlock()
	_ = c.c.CloseNow()
}

func (s *wsSession) Turn(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	ctx, set, a, err := accountFor(ctx, call.Account)
	if err != nil {
		return err
	}
	if a.siwc && codexClient(call.Request) {
		return siwcCodexClient()
	}
	ur, err := buildRequest(call.Request, call.Account.ID, set, a, true)
	if err != nil {
		return err
	}
	var replied, continues bool
	send := func(request []byte) error {
		var m map[string]json.RawMessage
		_ = jsonscan.Unmarshal(request, &m)
		m["type"] = raw("response.create")
		body, err := jsonscan.Marshal(m)
		if err != nil {
			return err
		}
		body = sdk.ApplyPayload(ctx, body)
		var sent struct {
			Previous string `json:"previous_response_id"`
		}
		_ = jsonscan.Unmarshal(body, &sent)
		continues = sent.Previous != ""
		replied, err = s.exchange(ctx, call, ur, body, continues, set, a, out)
		return err
	}
	var refused []reasoningKey
	for {
		err = send(ur.body)
		if replied || continues || !readsForeignReasoning(err) || call.Request.DropPolicy == llm.DropReject {
			break
		}
		dropped, ok := ur.dropRefusedReasoning()
		if !ok {
			return err
		}
		refused = append(refused, dropped...)
	}
	if replied {
		seenReasoning.remember(reasoningRefused, refused...)
	}
	return err
}

func (s *wsSession) exchange(ctx context.Context, call sdk.Call, ur *upstreamRequest, body []byte, continues bool, set settings, a account, out *sdk.Stream) (replied bool, err error) {
	c := s.current()
	dialed := c == nil
	if dialed {
		if continues {
			return false, openairesponses.PreviousResponseNotFound()
		}
		if c, err = s.dial(ctx, call.Request, ur, set, a, out); err != nil {
			return false, err
		}
	}
	turn := make(chan struct{})
	c.mu.Lock()
	c.turn = turn
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.turn = nil
		c.mu.Unlock()
		close(turn)
	}()
	start := time.Now()
	if err := c.c.Write(ctx, websocket.MessageText, body); err != nil {
		defer s.drop(c)
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, c.refusedWrite(ctx, err, start)
	}
	go c.watch(turn, len(body))
	rep := ur.repairs()
	if dialed && codexClient(call.Request) {
		rep.turnState = c.turnState
	}
	rep.followQuota(out, a)
	to := &tellsSent{eventSender: renamer{&reporting{Stream: out, tr: ur.tr, owner: ur.owner}, ur.names}}
	err = s.relay(ctx, c, to, rep)
	var e *llm.Error
	if errors.As(err, &e) && e.ProviderCode != openairesponses.CodePreviousResponseNotFound {
		s.drop(c)
	}
	return to.sent, err
}

type tellsSent struct {
	eventSender
	sent bool
}

func (t *tellsSent) Send(ev llm.Event) error {
	t.sent = true
	return t.eventSender.Send(ev)
}

func (w *wsConn) refusedWrite(ctx context.Context, writeErr error, start time.Time) error {
	heard, ended := false, false
	var readErr error
	patience := time.After(closeFrameWait)
	for !ended {
		select {
		case <-w.msgs:
			heard = true
		case <-w.ended:
			ended, readErr = true, w.err
		case <-patience:
			ended = true
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if !heard && errors.Is(w.timeoutOr(writeErr), syscall.ETIMEDOUT) {
		return sdk.SilentBeforeReply(ctx, "acknowledgement", time.Since(start).Round(time.Millisecond))
	}
	var e *llm.Error
	if err := lostError(readErr); errors.As(err, &e) && e.ProviderCode == openairesponses.CodeMessageTooBig {
		return err
	}
	return openairesponses.UpstreamWebsocketLost()
}

func (s *wsSession) relay(ctx context.Context, c *wsConn, out eventSender, rep *repairs) error {
	b := holdBootstrap(&turnStateSender{eventSender: out, rep: rep})
	return b.end(s.relayFrames(ctx, c, b, rep))
}

func (s *wsSession) relayFrames(ctx context.Context, c *wsConn, out eventSender, rep *repairs) error {
	dec := openairesponses.NewStreamDecoder()
	idleLimit := sdk.IdleTimeout(ctx, wsIdleTimeout)
	firstName, firstLimit := "header", sdk.HeaderTimeout(ctx, wsFirstFrameTimeout)
	if firstLimit <= 0 {
		firstName, firstLimit = "idle", idleLimit
	}
	var timer *time.Timer
	var timerC <-chan time.Time
	if firstLimit > 0 {
		timer = time.NewTimer(firstLimit)
		defer timer.Stop()
		timerC = timer.C
	}
	accountID := ""
	if info, ok := sdk.UpstreamInfo(ctx); ok {
		accountID = info.AccountID
	}
	heard, start := false, time.Now()
	var progressBy time.Time
	var waitingForProgress bool
	for {
		var data []byte
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timerC:
			s.drop(c)
			if !heard {
				return sdk.SilentBeforeReply(ctx, firstName, firstLimit)
			}
			if waitingForProgress {
				limit := streamprogress.Limit(idleLimit)
				sdk.LogTimeout("progress", accountID, limit)
				return &llm.Error{Code: llm.CodeExtensionTimeout, Status: http.StatusGatewayTimeout, Scope: llm.ScopeRequest, Message: streamprogress.Message(limit), Usage: dec.Usage()}
			}
			sdk.LogTimeout("idle", accountID, idleLimit)
			return openairesponses.UpstreamWebsocketLost()
		case data = <-c.msgs:
		case <-c.ended:
			if !heard && errors.Is(c.err, syscall.ETIMEDOUT) {
				s.drop(c)
				return sdk.SilentBeforeReply(ctx, "acknowledgement", time.Since(start).Round(time.Millisecond))
			}
			return lostError(c.err)
		}
		heard = true
		switch {
		case timer == nil:
		case idleLimit > 0:
			if progressBy.IsZero() || !streamprogress.Heartbeat(data) {
				progressBy = time.Now().Add(streamprogress.Limit(idleLimit))
			} else if waitingForProgress {
				break
			}
			remaining := time.Until(progressBy)
			waitingForProgress = remaining <= idleLimit
			timer.Reset(min(idleLimit, remaining))
		default:
			timer.Stop()
			timerC = nil
		}
		rep.frameQuota(data)
		rep.frameTurnState(data)
		repaired, err := rep.apply(data)
		if err != nil {
			return err
		}
		events, err := dec.Decode(repaired)
		if err != nil {
			classified := rep.classify(failedFirst(events, err))
			return llm.MarkContextOverflow(frameError(data, classified, rep.model, rep.modelLevelCooling))
		}
		for _, ev := range events {
			if err := out.Send(ev); err != nil {
				return err
			}
			if ev.Terminal() {
				return nil
			}
		}
	}
}

func lostError(err error) error {
	var ce websocket.CloseError
	if errors.As(err, &ce) {
		switch ce.Code {
		case websocket.StatusMessageTooBig:
			return openairesponses.MessageTooBig(ce.Reason)
		case websocket.StatusAbnormalClosure, websocket.StatusNoStatusRcvd:
		default:
			return &llm.Error{Code: llm.CodeUpstream, Status: http.StatusBadGateway, Scope: llm.ScopeEndpoint,
				Message: "the upstream closed its WebSocket: " + ce.Error()}
		}
	}
	return openairesponses.UpstreamWebsocketLost()
}

func frameError(data []byte, err error, model string, modelLevelCooling bool) error {
	var e *llm.Error
	if !errors.As(err, &e) {
		return err
	}
	status, header, body := frameReply(data)
	if status == 0 {
		return e
	}
	return statusError(status, header, body, model, modelLevelCooling)
}

func frameReply(data []byte) (status int, header http.Header, body []byte) {
	var f struct {
		Type       string          `json:"type"`
		Status     int             `json:"status"`
		StatusCode int             `json:"status_code"`
		Error      json.RawMessage `json:"error"`
		Detail     json.RawMessage `json:"detail"`
		Body       struct {
			Error json.RawMessage `json:"error"`
		} `json:"body"`
	}
	_ = jsonscan.Unmarshal(data, &f)
	status = f.Status
	if status == 0 {
		status = f.StatusCode
	}
	if f.Type != "error" || status < 400 || status > 599 {
		return 0, nil, nil
	}
	errObj := f.Body.Error
	if len(errObj) == 0 {
		errObj = f.Error
	}
	if len(errObj) == 0 && len(f.Detail) > 0 {
		body, _ = jsonscan.Marshal(map[string]json.RawMessage{"detail": f.Detail})
		return status, frameHeaders(data), body
	}
	if len(errObj) == 0 {
		errObj, _ = jsonscan.Marshal(map[string]string{"type": "server_error", "message": http.StatusText(status)})
	}
	body, _ = jsonscan.Marshal(map[string]json.RawMessage{"error": errObj})
	return status, frameHeaders(data), body
}

func frameHeaders(data []byte) http.Header {
	var f struct {
		Headers map[string]json.RawMessage `json:"headers"`
	}
	_ = jsonscan.Unmarshal(data, &f)
	h := http.Header{}
	for k, v := range f.Headers {
		var s string
		if jsonscan.Unmarshal(v, &s) != nil {
			s = string(v)
		}
		h.Set(k, s)
	}
	return h
}

func (s *wsSession) dial(ctx context.Context, req llm.Request, ur *upstreamRequest, set settings, a account, out *sdk.Stream) (*wsConn, error) {
	u := baseURL(set, a) + "/responses"
	if err := a.keyAt(u); err != nil {
		return nil, err
	}
	u, ok := socketURL(u)
	if !ok {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Scope: llm.ScopeCredential, Message: "bad base_url: not an http or https URL"}
	}
	h := http.Header{}
	h.Set("Authorization", "Bearer "+a.token)
	h.Set("OpenAI-Beta", openAIBeta)
	switch {
	case a.siwc:
		var client map[string]string
		if req.Native != nil {
			client = req.Native.Headers
		}
		sid := ur.sessionID
		if sid == "" {
			sid = client["session-id"]
		}
		setSIWCHeaders(h, sid, set)
		if sid == "" && client["x-client-request-id"] != "" {
			h.Set("X-Client-Request-Id", client["x-client-request-id"])
		}
	default:
		if ur.sessionID != "" {
			h["session_id"] = []string{ur.sessionID}
			h["Conversation_id"] = []string{ur.sessionID}
		}
		setClientHeaders(h, req, ur, set, a)
	}
	dctx, cancel := context.WithTimeout(ctx, wsDialTimeout)
	defer cancel()
	var keeper *timeoutKeeper
	dctx = httptrace.WithClientTrace(dctx, &httptrace.ClientTrace{
		GotConn: func(got httptrace.GotConnInfo) { keeper = keeperOf(got.Conn) },
	})
	conn, resp, err := websocket.Dial(dctx, u, &websocket.DialOptions{HTTPClient: wsClient, HTTPHeader: h,
		CompressionMode: websocket.CompressionNoContextTakeover})
	if err != nil {
		if resp != nil && resp.StatusCode != http.StatusSwitchingProtocols {
			reportQuota(out, a, resp.Header)
			if refusesWebSockets(resp.StatusCode) {
				return nil, &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Status: resp.StatusCode,
					ProviderCode: openairesponses.CodeUpstreamWebsocketRefused, Message: "the upstream answered the WebSocket upgrade with " + resp.Status + "; its turns go over HTTP"}
			}
			return nil, replyError(resp, ur.model, set.ModelLevelCooling)
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &llm.Error{Code: llm.CodeUnavailable, Message: "upstream WebSocket unreachable: " + err.Error(), Scope: llm.ScopeEndpoint, Retryable: true}
	}
	conn.SetReadLimit(llm.MaxNonStreamedReplyBytes)
	c := &wsConn{c: conn, host: hostOf(u), keeper: keeper, msgs: make(chan []byte), ended: make(chan struct{}),
		quiet: wsQuietBeforePing, pong: wsPongTimeout}
	if resp != nil {
		c.turnState = resp.Header.Get(turnStateKey)
	}
	go c.read(s.ctx)
	s.mu.Lock()
	s.conn = c
	s.mu.Unlock()
	return c, nil
}

func hostOf(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return address
	}
	return strings.ToLower(u.Host)
}

func socketURL(u string) (string, bool) {
	if rest, ok := wirecase.CutScheme(u, "https"); ok {
		return "wss://" + rest, true
	}
	rest, ok := wirecase.CutScheme(u, "http")
	return "ws://" + rest, ok
}

func websocketsOn(s settings, a account) bool {
	if s.Websockets != nil {
		return *s.Websockets
	}
	return onOpenAIHost(s, a)
}

func refusesWebSockets(status int) bool {
	switch status {
	case http.StatusBadRequest, http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusUpgradeRequired, http.StatusNotImplemented:
		return true
	}
	return false
}

func (s *wsSession) Interrupt(raw json.RawMessage) {
	if c := s.current(); c != nil {
		if err := c.c.Write(s.ctx, websocket.MessageText, raw); err != nil {
			s.drop(c)
		}
	}
}

func (s *wsSession) Close() {
	s.cancel()
	s.mu.Lock()
	c := s.conn
	s.conn = nil
	s.mu.Unlock()
	if c != nil {
		_ = c.c.CloseNow()
	}
}
