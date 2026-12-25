package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/stdotwork/pluxy/internal/contrib"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/format/openaichat"
	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type Session interface {
	AccountID() string
	Ended() bool
	Turn(ctx context.Context, account protocol.Account, req llm.Request) Stream
	Interrupt(raw []byte)
	Close()
}

type OpenSessionFunc func(ctx context.Context, extension string, account protocol.Account, info protocol.SessionInfo) (Session, *llm.Error)

const wsQueue = 16

// a close message's payload is at most 125 bytes, two of which are the code.
// https://www.rfc-editor.org/rfc/rfc6455#section-5.5
const wsCloseReasonMax = 123

var codexOriginators = []string{"codex desktop", "codex-tui", "codex_cli_rs"}

func serveResponsesWebSocket(w http.ResponseWriter, r *http.Request, src Source, keys *throttle) {
	g, release := src.Acquire()
	cfg := g.Config
	release()
	if e := keys.refused(cfg, r, false); e != nil {
		responsesFormat.writeError(w, e)
		return
	}
	r, t := requestTrace(r)
	w.Header().Set(TraceHeader, t.id)
	if ts := r.Header.Get("X-Codex-Turn-State"); ts != "" {
		w.Header().Set("X-Codex-Turn-State", ts)
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionNoContextTakeover,
		InsecureSkipVerify: len(cfg.ClientKeys) > 0})
	if err != nil {
		return
	}
	conn.SetReadLimit(MaxRequestBody)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	s := &wsSocket{conn: conn, r: r, src: src, ctx: ctx, noSession: map[string]bool{}, codexClient: isCodexClient(r), id: t.id,
		room: make(chan struct{}, 1)}
	defer s.close()
	queue := make(chan wsMessage, wsQueue)
	go s.read(queue, cancel)
	for {
		select {
		case <-ctx.Done():
			return
		case msg := <-queue:
			if !s.serve(msg) {
				return
			}
		}
	}
}

func (s *wsSocket) serve(msg wsMessage) bool {
	s.unqueue(len(msg.data))
	if msg.epoch < s.epoch.Load() {
		return s.sendError(openairesponses.PreviousResponseNotFound()) == nil
	}
	return s.handle(msg.data)
}

func (s *wsSocket) unqueue(n int) {
	s.queued.Add(-int64(n))
	select {
	case s.room <- struct{}{}:
	default:
	}
}

func (s *wsSocket) waitRoom(n int) bool {
	for q := s.queued.Load(); q > 0 && q+int64(n) > MaxRequestBody; q = s.queued.Load() {
		select {
		case <-s.room:
		case <-s.ctx.Done():
			return false
		}
	}
	s.queued.Add(int64(n))
	return true
}

func isCodexClient(r *http.Request) bool {
	ua := strings.TrimSpace(r.Header.Get("User-Agent"))
	if strings.HasPrefix(ua, "Codex Desktop/") || strings.HasPrefix(ua, "codex-tui/") || ua == "codex_cli_rs" ||
		strings.HasPrefix(ua, "codex_cli_rs/") || strings.HasPrefix(ua, "codex_exec/") {
		return true
	}
	o := strings.ToLower(strings.TrimSpace(r.Header.Get("Originator")))
	for _, c := range codexOriginators {
		if o == c || strings.HasPrefix(o, c+"/") {
			return true
		}
	}
	return false
}

type wsSocket struct {
	conn        *websocket.Conn
	r           *http.Request
	src         Source
	ctx         context.Context
	codexClient bool
	id          string

	session    Session
	sessionExt string
	noSession  map[string]bool
	tooBig     int
	transcript openairesponses.Transcript
	pinned     string
	lastModel  string
	lastMode   string

	epoch atomic.Uint64

	mu   sync.Mutex
	turn *wsTurn

	capture atomic.Pointer[capture]

	queued atomic.Int64
	room   chan struct{}

	lastSent atomic.Int64
}

type wsMessage struct {
	data  []byte
	epoch uint64
}

const (
	wsModeSession = "session"
	wsModeHTTP    = "http"
)

type wsTurn struct {
	mode        string
	session     Session
	responseID  string
	cancel      context.CancelFunc
	interrupted string
}

func (s *wsSocket) read(queue chan<- wsMessage, cancel context.CancelFunc) {
	defer cancel()
	for {
		_, data, err := s.conn.Read(s.ctx)
		if err != nil {
			return
		}
		var m struct {
			Type string `json:"type"`
		}
		if json.Valid(data) && json.Unmarshal(data, &m) == nil && m.Type == openairesponses.MessageInterrupt {
			s.interrupt(data)
			continue
		}
		if !s.waitRoom(len(data)) {
			return
		}
		select {
		case queue <- wsMessage{data: data, epoch: s.epoch.Load()}:
		case <-s.ctx.Done():
			return
		}
	}
}

func (s *wsSocket) close() {
	if s.session != nil {
		s.session.Close()
	}
	_ = s.conn.CloseNow()
}

func (s *wsSocket) send(data []byte) error {
	if c := s.capture.Load(); c != nil {
		_, _ = c.Write(data)
		_, _ = c.Write([]byte("\n"))
	}
	err := s.conn.Write(s.ctx, websocket.MessageText, data)
	s.lastSent.Store(time.Now().UnixNano())
	return err
}

func (s *wsSocket) keepAlive(turn context.Context) {
	began := time.Now()
	t := time.NewTimer(keepAliveAfter)
	defer t.Stop()
	for {
		select {
		case <-turn.Done():
			return
		case <-t.C:
		}
		quiet := time.Since(began)
		if sent := time.Unix(0, s.lastSent.Load()); sent.After(began) {
			quiet = time.Since(sent)
		}
		if quiet >= keepAliveAfter {
			if s.send([]byte(keepAliveMessage)) != nil {
				return
			}
			quiet = 0
		}
		t.Reset(keepAliveAfter - quiet)
	}
}

func (s *wsSocket) sendError(e *llm.Error) error {
	status, body := openaichat.ErrorResponse(e)
	var b struct {
		Error map[string]json.RawMessage `json:"error"`
	}
	obj := map[string]json.RawMessage(nil)
	if json.Unmarshal(e.Raw, &b) == nil && b.Error != nil && (e.ProviderCode != llm.ProviderContextLengthExceeded ||
		string(b.Error["code"]) == `"`+llm.ProviderContextLengthExceeded+`"`) {
		obj = b.Error
		reset := map[string]any{}
		e.QuotaReset(reset)
		for k, v := range reset {
			obj[k], _ = json.Marshal(v)
		}
	} else if b.Error = nil; json.Unmarshal(body, &b) == nil {
		obj = b.Error
		if e.ProviderCode == "" {
			delete(obj, "code")
		}
	}
	if e.Explain != nil && obj != nil {
		e.Explain.Trace = s.id
		obj["pluxy"], _ = json.Marshal(e.Explain)
	}
	m := map[string]any{"type": "error", "status": status, "error": obj}
	if u := e.UsageLimit; u != nil {
		h := map[string]string{}
		for _, kv := range u.Headers() {
			h[kv[0]] = kv[1]
		}
		m["headers"] = h
	} else if h := retryableReset(e); h != nil {
		m["headers"] = h
	} else if s.quotaStops(e) {
		m["headers"] = map[string]string{"X-Should-Retry": "false"}
	} else if !e.QuotaResetsAt.IsZero() && e.RetryAfterMS > 0 {
		m["headers"] = map[string]string{"Retry-After": retryAfter(e.RetryAfterMS)}
	}
	if e.RefusedBy != "" {
		h, _ := m["headers"].(map[string]string)
		if h == nil {
			h = map[string]string{}
		}
		h[refusedByHeader] = e.RefusedBy
		m["headers"] = h
	}
	if e == errClientKey {
		m["headers"] = map[string]string{"X-Should-Retry": "false"}
	}
	msg, _ := json.Marshal(m)
	return s.send(msg)
}

func (s *wsSocket) refuseTurn(t *trace, e *llm.Error) bool {
	if e.Code != llm.CodeCancelled {
		t.failed = true
	}
	return s.sendError(e) == nil
}

func clientError(status int, msg string) *llm.Error {
	return &llm.Error{Code: llm.CodeInvalidRequest, Status: status, Scope: llm.ScopeRequest, Message: msg}
}

func (s *wsSocket) interrupt(data []byte) {
	g, release := s.src.Acquire()
	e := refused(g.Config, s.r, false)
	release()
	if e != nil {
		_ = s.sendError(e)
		return
	}
	var m struct {
		ResponseID any `json:"response_id"`
	}
	_ = json.Unmarshal(data, &m)
	id, _ := m.ResponseID.(string)
	if strings.TrimSpace(id) == "" {
		_ = s.sendError(clientError(http.StatusBadRequest, "response.interrupt requires response_id"))
		return
	}
	s.mu.Lock()
	t := s.turn
	switch {
	case t == nil:
		s.mu.Unlock()
		_ = s.sendError(clientError(http.StatusBadRequest, "no active upstream websocket for response.interrupt"))
		return
	case t.mode == wsModeSession:
		known := t.responseID
		sess := t.session
		s.mu.Unlock()
		if known != "" && known != id {
			_ = s.sendError(clientError(http.StatusBadRequest, "response.interrupt does not target the active upstream response"))
			return
		}
		sess.Interrupt(data)
		return
	default:
		if t.interrupted == "" {
			t.interrupted = id
			t.cancel()
		}
		s.mu.Unlock()
	}
}

func (s *wsSocket) handle(data []byte) bool {
	g, release := s.src.Acquire()
	defer release()
	if e := refused(g.Config, s.r, false); e != nil {
		return s.sendError(e) == nil
	}
	var msg map[string]json.RawMessage
	if json.Unmarshal(data, &msg) != nil || msg == nil {
		msg = map[string]json.RawMessage{}
	}
	typ := jsonString(msg["type"])
	prev := jsonString(msg["previous_response_id"])
	refuse := func(e *llm.Error) bool { return s.sendError(e) == nil }
	switch typ {
	case openairesponses.MessageCreate, openairesponses.MessageAppend:
	default:
		return refuse(clientError(http.StatusBadRequest, "unsupported websocket request type: "+typ))
	}
	started := s.lastMode != ""
	continues := prev != "" || typ == openairesponses.MessageAppend
	switch {
	case typ == openairesponses.MessageAppend && !started && !s.transcript.Started():
		return refuse(clientError(http.StatusBadRequest, "websocket request received before response.create"))
	case prev != "" && !started && !s.transcript.Started():
		return refuse(openairesponses.PreviousResponseNotFound())
	}
	if in, ok := msg["input"]; ok && !isJSONArray(in) {
		return refuse(clientError(http.StatusBadRequest, "websocket request requires array field: input"))
	}
	model := jsonString(msg["model"])
	if model == "" {
		model = s.lastModel
	}
	if model == "" {
		return refuse(clientError(http.StatusBadRequest, "missing model in response.create request"))
	}

	if continues && s.lastMode == wsModeSession {
		if s.session == nil || s.session.Ended() {
			return refuse(openairesponses.PreviousResponseNotFound())
		}
		return s.runTurn(g, msg, model, wsModeSession)
	}
	if continues {
		return s.runTurn(g, msg, model, wsModeHTTP)
	}
	return s.runTurn(g, msg, model, "")
}

var wsTranscriptLimit = MaxRequestBody

type sessionOrHTTP struct {
	route.Stream
	refused func(*llm.Error) route.Stream
}

func (t *sessionOrHTTP) Next() llm.Event {
	ev := t.Stream.Next()
	if t.refused == nil {
		return ev
	}
	fallback := t.refused
	t.refused = nil
	if ev.Type != llm.EventError {
		return ev
	}
	overHTTP := fallback(ev.Error)
	if overHTTP == nil {
		return ev
	}
	t.Stream.Close()
	t.Stream = overHTTP
	return t.Stream.Next()
}

func (s *wsSocket) sessionTakes(conversation []byte) bool {
	return (s.tooBig == 0 || len(conversation) < s.tooBig) && !bytes.Contains(conversation, []byte(`"item_reference"`))
}

func createMessage(req llm.Request) llm.Request {
	if req.Native == nil {
		return req
	}
	fields, ok := bytes.CutPrefix(req.Native.Body, []byte(`{"`))
	if !ok {
		return req
	}
	n := *req.Native
	n.Body = append([]byte(`{"type":"`+openairesponses.MessageCreate+`","`), fields...)
	n.Parsed = nil
	req.Native = &n
	return req
}

func jsonString(v json.RawMessage) string {
	var s string
	_ = json.Unmarshal(v, &s)
	return strings.TrimSpace(s)
}

func isJSONArray(v json.RawMessage) bool {
	v = json.RawMessage(strings.TrimSpace(string(v)))
	return len(v) > 0 && v[0] == '['
}

func (s *wsSocket) runTurn(g *Generation, msg map[string]json.RawMessage, model, mode string) bool {
	arrived := time.Now()
	native := msg
	native["model"], _ = json.Marshal(model)
	nativeBody, _ := json.Marshal(native)
	turnTrace := &trace{id: s.id}
	r := withTrace(s.r, turnTrace)
	if g.RequestLog != nil {
		turnLog := g.RequestLog.newCapture()
		s.capture.Store(turnLog)
		defer func() {
			s.capture.Store(nil)
			g.RequestLog.write(&requestEntry{at: arrived, method: r.Method, url: r.URL, client: ClientIP(r), headers: r.Header, body: nativeBody,
				trace: turnTrace, reply: turnLog, replyTitle: "WEBSOCKET MESSAGES"})
		}()
	}
	turnCtx := s.ctx
	if g.Contributions != nil {
		turnCtx = contrib.WithInfo(s.ctx, &contrib.Info{ID: turnTrace.id, Entry: contrib.EntryWebSocket, Format: llm.FormatOpenAIResponses, Size: len(nativeBody), Header: r.Header})
		b := contrib.Body{Entry: contrib.EntryWebSocket, Format: llm.FormatOpenAIResponses, HTTP: r, Bytes: nativeBody}
		e := g.Contributions.Body(turnCtx, &b)
		nativeBody = b.Bytes
		if e != nil {
			return s.refuseTurn(turnTrace, e)
		}
		clear(native)
		if err := json.Unmarshal(nativeBody, &native); err != nil {
			return s.refuseTurn(turnTrace, clientError(http.StatusBadRequest, "the request is not a JSON object after the extensions' edits: "+err.Error()))
		}
	}
	sessReq, err := openairesponses.ParseRequest(nativeBody)
	if err != nil {
		return s.refuseTurn(turnTrace, asLLMError(err))
	}
	sessReq.DropPolicy = g.Config.DropPolicy
	TakeThinkingSuffix(&sessReq)
	s.nativeHeaders(&sessReq)

	if mode == "" && s.lastMode == wsModeSession && jsonString(native["previous_response_id"]) == "" {
		s.transcript.Reset()
	}
	var httpTurn openairesponses.TranscriptTurn
	var httpReq llm.Request
	parsed := false
	parseWhole := func() *llm.Error {
		req, err := openairesponses.ParseRequest(httpTurn.Body)
		if err != nil {
			return asLLMError(err)
		}
		markParsed(&req)
		req.DropPolicy = g.Config.DropPolicy
		TakeThinkingSuffix(&req)
		s.nativeHeaders(&req)
		httpReq, parsed = req, true
		if mode == wsModeSession && g.Contributions != nil {
			return g.requestPhase(turnCtx, r, contrib.EntryWebSocket, llm.FormatOpenAIResponses, &httpReq)
		}
		return nil
	}
	whole := mode != wsModeSession || s.transcript.Started()
	if whole {
		var e *llm.Error
		httpTurn, e = s.transcript.Next(native)
		if e == nil && len(httpTurn.Body) > MaxRequestBody {
			e = conversationTooLarge()
		}
		if e == nil && mode != wsModeSession {
			e = parseWhole()
		}
		switch {
		case e != nil && mode != wsModeSession:
			return s.refuseTurn(turnTrace, e)
		case e != nil:
			whole, httpTurn = false, openairesponses.TranscriptTurn{}
		}
	}
	if g.Contributions != nil {
		phased := &httpReq
		if mode == wsModeSession {
			phased = &sessReq
		}
		if e := g.requestPhase(turnCtx, r, contrib.EntryWebSocket, llm.FormatOpenAIResponses, phased); e != nil {
			return s.refuseTurn(turnTrace, e)
		}
	}

	ctx, cancel := context.WithCancel(turnCtx)
	defer cancel()
	if g.RequestLog != nil && g.RequestLog.All {
		ctx = turnTrace.captureUpstream(ctx, g.RequestLog.Redact)
	}
	entry := g.Requests.beginTurn(r, g, turnTrace, arrived, sessReq.Model, cancel)
	defer g.Requests.end(entry)
	ctx = host.WithProgress(ctx, entry.progress)
	turn := &wsTurn{cancel: cancel}
	var opened []Session
	var sess Session
	var sessExt string
	chosen := ""
	ranOn := ""
	attempted := func(m string, on Session, ext string) {
		chosen, sess, sessExt = m, on, ext
		if on != nil {
			ranOn = on.AccountID()
		}
		s.mu.Lock()
		turn.mode, turn.session, turn.responseID = m, on, ""
		s.mu.Unlock()
	}
	session, parent := sessionKey(r, nativeBody)
	rr := route.Request{LLM: sessReq, Tenant: tenant(r), Session: session, Parent: parent, Pin: strings.TrimSpace(r.Header.Get(PinHeader))}
	if rr.Pin == "" && whole {
		rr.Prefer = s.pinned
	} else if rr.Pin == "" {
		rr.Pin = s.pinned
	}
	wholeRequest := func(req llm.Request) (llm.Request, *llm.Error) {
		if !parsed {
			if e := parseWhole(); e != nil {
				return llm.Request{}, e
			}
		}
		send := route.Renamed(httpReq, req.Model)
		send.Caller = req.Caller
		if s := req.Options.ThinkingSuffix; s != "" {
			send.Options.ThinkingSuffix, send.Options.ReasoningEffort = s, req.Options.ReasoningEffort
		}
		return send, nil
	}
	overHTTP := func(ctx context.Context, ext string, a protocol.Account, req llm.Request) route.Stream {
		if httpTurn.Warmup {
			attempted(wsModeHTTP, nil, "")
			return newWarmup(model)
		}
		send, e := wholeRequest(req)
		if e != nil {
			attempted("", nil, "")
			return failedTurn(e)
		}
		attempted(wsModeHTTP, nil, "")
		return g.Attempt(ctx, ext, a, send)
	}
	refusedOn := func(ctx context.Context, ext string, a protocol.Account, req llm.Request, replayed bool) func(*llm.Error) route.Stream {
		return func(e *llm.Error) route.Stream {
			switch {
			case e.ProviderCode == openairesponses.CodeUpstreamWebsocketRefused:
				s.noSession[ext+"\x00"+a.ID] = true
			case replayed && e.Status == http.StatusRequestEntityTooLarge:
				s.tooBig = len(httpTurn.Body)
			case replayed && e.ProviderCode == openairesponses.CodeInvalidEncryptedContent && req.DropPolicy != llm.DropReject:
			default:
				return nil
			}
			log.Printf("%s: account %s: %s", logPrefix(s.r), a.ID, e.Message)
			if sess != nil && sess == s.session {
				s.session.Close()
				s.session, s.sessionExt = nil, ""
			}
			if g.Router != nil && g.Router.HoldsForPaidUsage(a.ID, req.Model) {
				return failedTurn(route.PaidUsageRefusal())
			}
			return overHTTP(ctx, ext, a, req)
		}
	}
	onSession := func(ctx context.Context, ext string, a protocol.Account, req llm.Request, replayed bool) route.Stream {
		key := ext + "\x00" + a.ID
		refused := refusedOn(ctx, ext, a, req, replayed)
		if s.session != nil && !s.session.Ended() && s.sessionExt == ext && s.session.AccountID() == a.ID && !s.noSession[key] {
			attempted(wsModeSession, s.session, ext)
			return &sessionOrHTTP{Stream: s.session.Turn(ctx, a, req), refused: refused}
		}
		if g.OpenSession != nil && !s.noSession[key] {
			ns, e := g.OpenSession(ctx, ext, a, protocol.SessionInfo{Format: protocol.SessionOpenAIResponses})
			if e == nil {
				opened = append(opened, ns)
				attempted(wsModeSession, ns, ext)
				return &sessionOrHTTP{Stream: ns.Turn(ctx, a, req), refused: refused}
			}
			if e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential {
				attempted("", nil, "")
				return failedTurn(e)
			}
			s.noSession[key] = true
		}
		return overHTTP(ctx, ext, a, req)
	}
	replay := func(ctx context.Context, ext string, a protocol.Account, req llm.Request) route.Stream {
		if !s.sessionTakes(httpTurn.Body) {
			return overHTTP(ctx, ext, a, req)
		}
		send, e := wholeRequest(req)
		if e != nil {
			attempted("", nil, "")
			return failedTurn(e)
		}
		return onSession(ctx, ext, a, createMessage(send), true)
	}
	switch mode {
	case wsModeSession:
		switch {
		case !whole && (rr.Pin == "" || rr.Pin == s.pinned):
			rr.Pin = s.session.AccountID()
		case whole && rr.Pin == "":
			rr.Prefer = s.session.AccountID()
		}
		rr.Attempt = func(ctx context.Context, ext string, a protocol.Account, req llm.Request) route.Stream {
			if s.session != nil && ext == s.sessionExt && a.ID == s.session.AccountID() && !s.session.Ended() {
				attempted(wsModeSession, s.session, ext)
				if !whole {
					return s.session.Turn(ctx, a, req)
				}
				return &sessionOrHTTP{Stream: s.session.Turn(ctx, a, req), refused: refusedOn(ctx, ext, a, req, false)}
			}
			if whole {
				return replay(ctx, ext, a, req)
			}
			attempted("", nil, "")
			return failedTurn(openairesponses.PreviousResponseNotFound())
		}
	case wsModeHTTP:
		rr.LLM = httpReq
		rr.Attempt = replay
	default:
		rr.Attempt = func(ctx context.Context, ext string, a protocol.Account, req llm.Request) route.Stream {
			return onSession(ctx, ext, a, req, false)
		}
	}
	s.mu.Lock()
	s.turn = turn
	s.mu.Unlock()
	endTurn := func() {
		s.mu.Lock()
		s.turn = nil
		s.mu.Unlock()
	}
	defer endTurn()

	turnReq := sessReq
	turnReq.Stream = true
	m := g.newMeter(r, arrived, turnReq, clientToken(r, false))
	if m != nil {
		m.socket = true
	}
	if !httpTurn.Warmup {
		m.announce()
	}
	var answered struct{ extension, replyModel, account string }
	rr.Attempting = func(a route.Attempt) {
		answered.extension, answered.replyModel, answered.account = a.Extension, a.ReplyModel, a.Account
		turnTrace.attempt(a)
		m.attempt(a, turnTrace.id)
	}
	rr.AttemptFailed = m.attemptFailed
	if s.codexClient {
		go s.keepAlive(ctx)
	}
	stream := meterStream(g.Router.Generate(host.WithPayloadClient(ctx, askedModel(sessReq), r.Header), rr), m)
	if g.Contributions != nil {
		stream = g.replyPhase(ctx, r, contrib.EntryWebSocket, sessReq.Model, stream)
	}
	defer stream.Close()
	ev := stream.Next()
	if sess != nil && sess != s.session {
		if s.session != nil {
			s.session.Close()
		}
		s.session, s.sessionExt = sess, sessExt
	}
	for _, o := range opened {
		if o != s.session {
			o.Close()
		}
	}

	req := sessReq
	if chosen == wsModeHTTP {
		req = httpReq
	}
	if model := answered.replyModel; model != "" && ev.Type != llm.EventError {
		stream, ev, req.Model = replyModelStream{stream, model}, withReplyModel(ev, model), model
	}
	var output []json.RawMessage
	var completed json.RawMessage
	sw := openairesponses.NewMessageWriter(func(typ string, data []byte) error {
		switch typ {
		case "response.subscription_usage":
			return nil
		case "response.metadata", "codex.rate_limits":
			if !s.codexClient {
				return nil
			}
		case "response.created":
			var d struct {
				Response struct {
					ID string `json:"id"`
				} `json:"response"`
			}
			if json.Unmarshal(data, &d) == nil {
				s.mu.Lock()
				turn.responseID = d.Response.ID
				s.mu.Unlock()
			}
		case "response.output_item.done":
			var d struct {
				Item json.RawMessage `json:"item"`
			}
			if json.Unmarshal(data, &d) == nil && len(d.Item) > 0 {
				output = append(output, d.Item)
			}
		case "response.completed", "response.incomplete":
			var d struct {
				Response struct {
					Output json.RawMessage `json:"output"`
				} `json:"response"`
			}
			if json.Unmarshal(data, &d) == nil {
				completed = d.Response.Output
			}
			endTurn()
		case "response.failed":
			endTurn()
		}
		return s.send(data)
	}, req)
	sw.KeepOutput = g.info(answered.extension).KeepsLiteOutput && liteTurn(sessReq)
	defer func() { logTranslation(r, nil, sw) }()
	if ev.Type != llm.EventError && chosen == wsModeHTTP && httpTurn.Warmup {
		m.drop()
	}
	for {
		if ev.Type == llm.EventError {
			s.mu.Lock()
			id := turn.interrupted
			s.mu.Unlock()
			if id == "" {
				if chosen == wsModeSession && ev.Error.ProviderCode == openairesponses.CodeUpstreamWebsocketLost {
					s.pinned = ranOn
					s.epoch.Add(1)
					s.transcript.Reset()
				}
				status, _ := openaichat.ErrorResponse(ev.Error)
				m.fail(ev.Error, status)
				if ev.Error.Code != llm.CodeCancelled {
					turnTrace.failed = true
				}
				s.mu.Lock()
				started := turn.responseID
				s.mu.Unlock()
				return s.turnFailed(r, ev.Error, sw, started)
			}
			m.fail(ev.Error, http.StatusOK)
			if s.send(openairesponses.InterruptedMessage(id, output)) != nil {
				return false
			}
			completed = marshalItems(output)
			break
		}
		end, ahead := ev, opensWithEnd(ev)
		if ahead {
			if end = stream.Next(); end.Type == llm.EventError {
				ev = end
				continue
			}
		}
		if end.Type == llm.EventFinish {
			m.finish(end)
		}
		if err := sw.Write(ev); err != nil {
			if e := (*llm.Error)(nil); errors.As(err, &e) {
				ev = llm.Event{Type: llm.EventError, Error: e}
				continue
			}
			return false
		}
		if m != nil {
			m.sent = http.StatusOK
		}
		if ev.Terminal() {
			break
		}
		if ahead {
			ev = end
		} else {
			ev = stream.Next()
		}
	}
	s.lastModel = model
	s.lastMode = wsModeHTTP
	if chosen == wsModeSession {
		s.lastMode = wsModeSession
	}
	if len(output) > 0 && !hasItems(completed) {
		completed = marshalItems(output)
	}
	if completed == nil {
		completed = json.RawMessage("[]")
	}
	if mode != "" && chosen == wsModeHTTP && s.session != nil {
		s.session.Close()
		s.session, s.sessionExt = nil, ""
	}
	switch {
	case chosen == wsModeSession:
		s.pinned = ranOn
	case s.pinned != "" && answered.account != "":
		s.pinned = answered.account
	}
	kept := httpTurn
	if chosen == wsModeSession && mode == "" {
		var fresh openairesponses.Transcript
		if t, e := fresh.Next(native); e == nil {
			kept = t
		}
	}
	switch {
	case chosen == wsModeSession && (!whole || len(kept.Body)+len(completed) > wsTranscriptLimit):
		s.transcript.Reset()
	case kept.Warmup:
		s.transcript.Warmup(kept.Body, warmupID(ev))
	default:
		s.transcript.Commit(kept.Body, completed)
	}
	return true
}

func opensWithEnd(ev llm.Event) bool {
	if ev.Type != llm.EventResponseStart || ev.Response == nil || ev.Response.Format != llm.FormatOpenAIResponses {
		return false
	}
	var d struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(ev.Raw, &d)
	return d.Type == "response.completed" || d.Type == "response.incomplete"
}

func liteTurn(req llm.Request) bool {
	if req.Native == nil {
		return false
	}
	var m map[string]json.RawMessage
	_ = json.Unmarshal(req.Native.Body, &m)
	return openairesponses.LiteRequest(req.Native.Headers, m)
}

func hasItems(list json.RawMessage) bool {
	var items []json.RawMessage
	return json.Unmarshal(list, &items) == nil && len(items) > 0
}

func marshalItems(items []json.RawMessage) json.RawMessage {
	if items == nil {
		items = []json.RawMessage{}
	}
	b, _ := json.Marshal(items)
	return b
}

func (s *wsSocket) nativeHeaders(req *llm.Request) {
	if req.Native == nil {
		return
	}
	for _, h := range responsesFormat.headers {
		if v := s.r.Header.Values(h); len(v) > 0 {
			if req.Native.Headers == nil {
				req.Native.Headers = map[string]string{}
			}
			req.Native.Headers[h] = strings.Join(v, ",")
		}
	}
}

func (s *wsSocket) turnFailed(r *http.Request, e *llm.Error, sw *openairesponses.StreamWriter, responseID string) bool {
	if e.Code == llm.CodeCancelled {
		return false
	}
	logFailure(r, e)
	switch e.ProviderCode {
	case openairesponses.CodeUpstreamWebsocketLost, openairesponses.CodePreviousResponseNotFound:
		if e.Code != llm.CodeInvalidRequest || e.ProviderCode == openairesponses.CodePreviousResponseNotFound {
			return s.sendError(e) == nil
		}
	case openairesponses.CodeMessageTooBig:
		_ = s.conn.Close(websocket.StatusMessageTooBig, cutReason(e.Message))
		return false
	}
	if exposed(e) || !e.QuotaResetsAt.IsZero() || retryableReset(e) != nil || s.quotaStops(e) {
		_ = s.sendError(e)
		return false
	}
	if sw.Errored() {
		return false
	}
	if sw.Fail(responseID, s.failedError(e)) == nil {
		_ = s.conn.Close(websocket.StatusInternalError, "the turn failed")
	}
	return false
}

func (s *wsSocket) failedError(e *llm.Error) map[string]any {
	_, body := openaichat.ErrorResponse(e)
	var b struct {
		Error map[string]any `json:"error"`
	}
	if json.Unmarshal(body, &b) != nil || b.Error == nil {
		b.Error = map[string]any{}
	}
	msg, _ := b.Error["message"].(string)
	if cause, _ := b.Error["code"].(string); cause != "" {
		msg += " (code " + cause + ", trace " + s.id + ")"
	}
	b.Error["message"] = msg
	b.Error["code"] = failedCode(e)
	if e.Explain != nil {
		e.Explain.Trace = s.id
		b.Error["pluxy"] = e.Explain
	}
	return b.Error
}

func failedCode(e *llm.Error) string {
	if e.Code == llm.CodeRateLimit || e.Status == http.StatusTooManyRequests {
		return "rate_limit_exceeded"
	}
	return "server_error"
}

func (s *wsSocket) quotaStops(e *llm.Error) bool {
	if !route.WaitCannotHelp(e) {
		return false
	}
	if !e.QuotaResetsAt.IsZero() || e.Exhausted.Until.IsZero() {
		return true
	}
	if s.src == nil {
		return false
	}
	g, release := s.src.Acquire()
	defer release()
	return g.Config.Routing.QuotaResponseMode != route.QuotaRetryable
}

func exposed(e *llm.Error) bool {
	switch e.Status {
	case 401, 402, 403, 429:
		return false
	case 400, 409, 413, 422:
		return true
	}
	var b struct {
		Error struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	return e.Status >= 400 && json.Unmarshal(e.Raw, &b) == nil && b.Error.Type == "invalid_request_error"
}

func cutReason(s string) string {
	if len(s) <= wsCloseReasonMax {
		return s
	}
	cut := wsCloseReasonMax
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func conversationTooLarge() *llm.Error {
	return &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusRequestEntityTooLarge, Scope: llm.ScopeRequest,
		Message: "the conversation on this websocket is larger than the request limit; start a new conversation"}
}

func failedTurn(e *llm.Error) route.Stream {
	return &eventsStream{evs: []llm.Event{{Type: llm.EventError, Error: e}}}
}

type eventsStream struct {
	evs []llm.Event
	i   int
}

func (w *eventsStream) Next() llm.Event {
	ev := w.evs[w.i]
	if w.i < len(w.evs)-1 {
		w.i++
	}
	return ev
}

func (w *eventsStream) Close() {}

func newWarmup(model string) route.Stream {
	id := "resp_prewarm_" + rand.Text()
	created := time.Now().Unix()
	msgs := openairesponses.WarmupMessages(id, model, created)
	return &eventsStream{evs: []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: id, Model: model, Created: created, Format: llm.FormatOpenAIResponses}, Raw: msgs[0]},
		{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop, RawReason: "completed"}, Raw: msgs[1]},
	}}
}

func warmupID(ev llm.Event) string {
	var d struct {
		Response struct {
			ID string `json:"id"`
		} `json:"response"`
	}
	_ = json.Unmarshal(ev.Raw, &d)
	return d.Response.ID
}
