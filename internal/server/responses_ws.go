package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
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
	g, release := s.src.Acquire()
	defer release()
	if current := linkGeneration(s.src); current != s.linkGen {
		s.endSession()
		s.transcript.Reset()
		s.pinned, s.lastModel, s.lastMode = "", "", ""
		clear(s.noSession)
		s.tooBig = 0
		s.linkGen = current
	}
	if msg.linkGen != s.linkGen || msg.epoch < s.epoch.Load() {
		return s.sendError(openairesponses.PreviousResponseNotFound()) == nil
	}
	return s.handle(g, msg.data, msg.linkGen)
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

const codexNeverRetries = "invalid_prompt"

func stopsCodex(r *http.Request, e *llm.Error) *llm.Error {
	if !route.PaidTwiceIfRetried(e) || !isCodexClient(r) {
		return e
	}
	x := *e
	x.Code, x.Status, x.ProviderCode, x.Raw = llm.CodeInvalidRequest, http.StatusBadRequest, codexNeverRetries, nil
	return &x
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

	linkGen    uint64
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
	data    []byte
	epoch   uint64
	linkGen uint64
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
		origin := linkGeneration(s.src)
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
		case queue <- wsMessage{data: data, epoch: s.epoch.Load(), linkGen: origin}:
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

func (s *wsSocket) keepAlive(turn context.Context, every time.Duration) {
	began := time.Now()
	t := time.NewTimer(every)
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
		if quiet >= every {
			if s.send([]byte(keepAliveMessage)) != nil {
				return
			}
			quiet = 0
		}
		t.Reset(every - quiet)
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
	} else if s.quotaStops(e) || route.PaidTwiceIfRetried(e) {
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
	case t.responseID != id && (t.responseID != "" || t.mode != wsModeSession):
		s.mu.Unlock()
		_ = s.sendError(clientError(http.StatusBadRequest, "response.interrupt does not target the active upstream response"))
		return
	case t.mode == wsModeSession:
		sess := t.session
		s.mu.Unlock()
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

func (s *wsSocket) handle(g *Generation, data []byte, origin uint64) bool {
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
		if s.session != nil && !s.session.Ended() {
			return s.runTurn(g, msg, model, wsModeSession, origin)
		}
		if !s.transcript.Started() {
			return refuse(openairesponses.PreviousResponseNotFound())
		}
	}
	if continues {
		return s.runTurn(g, msg, model, wsModeHTTP, origin)
	}
	return s.runTurn(g, msg, model, "", origin)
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
	e = stopsCodex(s.r, e)
	switch e.ProviderCode {
	case openairesponses.CodeUpstreamWebsocketLost, openairesponses.CodePreviousResponseNotFound:
		if e.Code != llm.CodeInvalidRequest || e.ProviderCode == openairesponses.CodePreviousResponseNotFound {
			return s.sendError(e) == nil
		}
	case openairesponses.CodeMessageTooBig:
		_ = s.conn.Close(websocket.StatusMessageTooBig, cutReason(e.Message))
		return false
	}
	if exposed(e) || !e.QuotaResetsAt.IsZero() || retryableReset(e) != nil || s.quotaStops(e) || route.PaidTwiceIfRetried(e) {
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
	if final := finalRefusal(e); final != "" {
		b.Error["code"] = final
		return b.Error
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

func finalRefusal(e *llm.Error) string {
	if e.Scope != llm.ScopeRequest || e.Retryable {
		return ""
	}
	return e.ProviderCode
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
