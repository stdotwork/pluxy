package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/contrib"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/format/openaichat"
	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type socketTurn struct {
	s     *wsSocket
	g     *Generation
	ctx   context.Context
	r     *http.Request
	trace *trace
	model string
	mode  string

	native  map[string]json.RawMessage
	body    []byte
	asSent  llm.Request
	whole   bool
	history openairesponses.TranscriptTurn
	replay  *llm.Request

	live       *wsTurn
	opened     []Session
	ranAs      string
	session    Session
	sessionExt string
	sessionOf  string
	answered   route.Attempt

	output    []json.RawMessage
	completed json.RawMessage
}

func (s *wsSocket) runTurn(g *Generation, msg map[string]json.RawMessage, model, mode string, origin uint64) bool {
	arrived := time.Now()
	t := &socketTurn{s: s, g: g, ctx: s.ctx, trace: &trace{id: s.id}, model: model, mode: mode, native: msg}
	t.r = withTrace(s.r, t.trace)
	msg["model"], _ = json.Marshal(model)
	t.body, _ = json.Marshal(msg)
	if g.RequestLog != nil {
		turnLog := g.RequestLog.newCapture()
		s.capture.Store(turnLog)
		defer func() {
			s.capture.Store(nil)
			g.RequestLog.write(&requestEntry{at: arrived, method: t.r.Method, url: t.r.URL, client: ClientIP(t.r), headers: t.r.Header, body: t.body,
				trace: t.trace, reply: turnLog, replyTitle: "WEBSOCKET MESSAGES"})
		}()
	}
	if e := t.read(); e != nil {
		return s.refuseTurn(t.trace, e)
	}
	return t.run(arrived, origin)
}

func (t *socketTurn) read() *llm.Error {
	s, g := t.s, t.g
	if g.Contributions != nil {
		t.ctx = contrib.WithInfo(s.ctx, &contrib.Info{ID: t.trace.id, Entry: contrib.EntryWebSocket, Format: llm.FormatOpenAIResponses, Size: len(t.body), Header: t.r.Header})
		b := contrib.Body{Entry: contrib.EntryWebSocket, Format: llm.FormatOpenAIResponses, HTTP: t.r, Bytes: t.body}
		e := g.Contributions.Body(t.ctx, &b)
		t.body = b.Bytes
		if e != nil {
			return e
		}
		clear(t.native)
		if err := json.Unmarshal(t.body, &t.native); err != nil {
			return clientError(http.StatusBadRequest, "the request is not a JSON object after the extensions' edits: "+err.Error())
		}
	}
	req, e := t.parse(t.body)
	if e != nil {
		return e
	}
	t.asSent = req

	if t.mode == "" && s.lastMode == wsModeSession && jsonString(t.native["previous_response_id"]) == "" {
		s.transcript.Reset()
	}
	onSession := t.mode == wsModeSession
	if t.whole = !onSession || s.transcript.Started(); t.whole {
		t.history, e = s.transcript.Next(t.native)
		if e == nil && len(t.history.Body) > MaxRequestBody {
			e = conversationTooLarge()
		}
		switch {
		case e != nil && onSession:
			t.whole, t.history = false, openairesponses.TranscriptTurn{}
		case e != nil:
			return e
		case !onSession:
			if e := t.parseHistory(); e != nil {
				return e
			}
		}
	}
	if onSession {
		return t.requestPhase(&t.asSent)
	}
	return t.requestPhase(t.replay)
}

func (t *socketTurn) parse(body []byte) (llm.Request, *llm.Error) {
	req, err := openairesponses.ParseRequest(body)
	if err != nil {
		return req, asLLMError(err)
	}
	req.DropPolicy = t.g.Config.DropPolicy
	TakeThinkingSuffix(&req)
	t.s.nativeHeaders(&req)
	return req, nil
}

func (t *socketTurn) parseHistory() *llm.Error {
	req, e := t.parse(t.history.Body)
	if e != nil {
		return e
	}
	markParsed(&req)
	t.replay = &req
	return nil
}

func (t *socketTurn) requestPhase(req *llm.Request) *llm.Error {
	if t.g.Contributions == nil {
		return nil
	}
	return t.g.requestPhase(t.ctx, t.r, contrib.EntryWebSocket, llm.FormatOpenAIResponses, req)
}

func (t *socketTurn) run(arrived time.Time, origin uint64) bool {
	s, g, r := t.s, t.g, t.r
	ctx, cancel := context.WithCancel(WithRequestLink(t.ctx, origin))
	defer cancel()
	if g.RequestLog != nil && g.RequestLog.All {
		ctx = t.trace.captureUpstream(ctx, g.RequestLog.Redact)
	}
	entry := g.Requests.beginTurn(r, g, t.trace, arrived, t.asSent.Model, cancel, origin)
	defer g.Requests.end(entry)
	ctx = host.WithProgress(ctx, entry.progress)
	t.live = &wsTurn{cancel: cancel}
	s.setTurn(t.live)
	defer s.setTurn(nil)

	turnReq := t.asSent
	turnReq.Stream = true
	m := g.newMeter(r, arrived, turnReq, clientToken(r, false))
	if m != nil {
		m.socket = true
	}
	if !t.history.Warmup {
		m.announce()
	}
	rr := t.routed(g, m)
	rr.Attempting = func(a route.Attempt) {
		t.answered = a
		t.trace.attempt(a)
		m.attempt(a, t.trace.id)
	}
	rr.AttemptFailed = m.attemptFailed
	if s.codexClient {
		go s.keepAlive(ctx, keepAliveAfter)
	}
	stream := meterStream(g.Router.Generate(host.WithPayloadClient(ctx, askedModel(t.asSent), r.Header), rr), m)
	if g.Contributions != nil {
		stream = g.replyPhase(ctx, r, contrib.EntryWebSocket, t.asSent.Model, stream)
	}
	defer stream.Close()
	ev := stream.Next()
	t.keepSession()

	req := t.asSent
	if t.ranAs == wsModeHTTP {
		req = llm.Request{}
		if t.replay != nil {
			req = *t.replay
		}
	}
	if model := t.answered.ReplyModel; model == "" {
		req.Model = askedModel(req)
	} else if ev.Type != llm.EventError {
		stream, ev, req.Model = replyModelStream{stream, model}, withReplyModel(ev, model), model
	}
	sw := openairesponses.NewMessageWriter(t.send, req)
	sw.KeepOutput = g.info(t.answered.Extension).KeepsLiteOutput && liteTurn(t.asSent)
	defer func() { logTranslation(r, nil, sw) }()
	if ev.Type != llm.EventError && t.ranAs == wsModeHTTP && t.history.Warmup {
		m.drop()
	}
	last, on := t.relay(stream, ev, sw, m)
	if last == nil {
		return on
	}
	t.settle(*last)
	return true
}

func (s *wsSocket) setTurn(t *wsTurn) {
	s.mu.Lock()
	s.turn = t
	s.mu.Unlock()
}

func (t *socketTurn) routed(g *Generation, m *meter) route.Request {
	s := t.s
	session, parent := sessionKey(t.r, t.body)
	rr := route.Request{LLM: t.asSent, Tenant: tenant(t.r), Caller: g.routedCaller(t.r, m, nil), Session: session, Parent: parent, Pin: strings.TrimSpace(t.r.Header.Get(PinHeader))}
	switch {
	case rr.Pin != "":
	case t.whole:
		rr.Prefer = s.pinned
	default:
		rr.Pin = s.pinned
	}
	switch t.mode {
	case wsModeSession:
		switch {
		case !t.whole && (rr.Pin == "" || rr.Pin == s.pinned):
			rr.Pin = s.session.AccountID()
		case t.whole && rr.Pin == "":
			rr.Prefer = s.session.AccountID()
		}
		rr.Attempt = t.continueSession
	case wsModeHTTP:
		rr.LLM, rr.Attempt = *t.replay, t.resend
	default:
		rr.Attempt = func(ctx context.Context, ext string, a protocol.Account, req llm.Request) route.Stream {
			return t.onSession(ctx, ext, a, req, false)
		}
	}
	return rr
}

func (t *socketTurn) runs(mode string, on Session, ext string) {
	t.ranAs, t.session, t.sessionExt = mode, on, ext
	if on != nil {
		t.sessionOf = on.AccountID()
	}
	t.s.mu.Lock()
	t.live.mode, t.live.session, t.live.responseID = mode, on, ""
	t.s.mu.Unlock()
}

func (t *socketTurn) fails(e *llm.Error) route.Stream {
	t.runs("", nil, "")
	return failedTurn(e)
}

func (t *socketTurn) wholeRequest(req llm.Request) (llm.Request, *llm.Error) {
	if t.replay == nil {
		if e := t.parseHistory(); e != nil {
			return llm.Request{}, e
		}
		if e := t.requestPhase(t.replay); e != nil {
			return llm.Request{}, e
		}
	}
	send := route.Renamed(*t.replay, req.Model)
	send.Caller = req.Caller
	if s := req.Options.ThinkingSuffix; s != "" {
		send.Options.ThinkingSuffix, send.Options.ReasoningEffort = s, req.Options.ReasoningEffort
	}
	return send, nil
}

func (t *socketTurn) overHTTP(ctx context.Context, ext string, a protocol.Account, req llm.Request) route.Stream {
	if t.history.Warmup {
		t.runs(wsModeHTTP, nil, "")
		return newWarmup(t.model)
	}
	send, e := t.wholeRequest(req)
	if e != nil {
		return t.fails(e)
	}
	t.runs(wsModeHTTP, nil, "")
	return t.g.Attempt(ctx, ext, a, send)
}

func (t *socketTurn) resend(ctx context.Context, ext string, a protocol.Account, req llm.Request) route.Stream {
	if !t.s.sessionTakes(t.history.Body) {
		return t.overHTTP(ctx, ext, a, req)
	}
	send, e := t.wholeRequest(req)
	if e != nil {
		return t.fails(e)
	}
	return t.onSession(ctx, ext, a, createMessage(send), true)
}

func (t *socketTurn) continueSession(ctx context.Context, ext string, a protocol.Account, req llm.Request) route.Stream {
	switch {
	case t.s.sessionOn(ext, a):
		return t.turnOn(ctx, t.s.session, ext, a, req, false)
	case t.whole:
		return t.resend(ctx, ext, a, req)
	}
	return t.fails(openairesponses.PreviousResponseNotFound())
}

func (s *wsSocket) sessionOn(ext string, a protocol.Account) bool {
	return s.session != nil && s.sessionExt == ext && s.session.AccountID() == a.ID && !s.session.Ended()
}

func (t *socketTurn) turnOn(ctx context.Context, on Session, ext string, a protocol.Account, req llm.Request, replayed bool) route.Stream {
	t.runs(wsModeSession, on, ext)
	if !t.whole {
		return on.Turn(ctx, a, req)
	}
	return &sessionOrHTTP{Stream: on.Turn(ctx, a, req), refused: func(e *llm.Error) route.Stream {
		return t.afterRefusal(ctx, ext, a, req, replayed, e)
	}}
}

func (t *socketTurn) onSession(ctx context.Context, ext string, a protocol.Account, req llm.Request, replayed bool) route.Stream {
	s, key := t.s, ext+"\x00"+a.ID
	if s.noSession[key] {
		return t.overHTTP(ctx, ext, a, req)
	}
	if s.sessionOn(ext, a) {
		return t.turnOn(ctx, s.session, ext, a, req, replayed)
	}
	if t.g.OpenSession == nil {
		return t.overHTTP(ctx, ext, a, req)
	}
	opened, e := t.g.OpenSession(ctx, ext, a, protocol.SessionInfo{Format: protocol.SessionOpenAIResponses})
	switch {
	case e == nil:
		t.opened = append(t.opened, opened)
		return t.turnOn(ctx, opened, ext, a, req, replayed)
	case e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential:
		return t.fails(e)
	}
	s.noSession[key] = true
	return t.overHTTP(ctx, ext, a, req)
}

func (t *socketTurn) afterRefusal(ctx context.Context, ext string, a protocol.Account, req llm.Request, replayed bool, e *llm.Error) route.Stream {
	s := t.s
	switch {
	case e.ProviderCode == openairesponses.CodeUpstreamWebsocketRefused:
		s.noSession[ext+"\x00"+a.ID] = true
	case replayed && e.Status == http.StatusRequestEntityTooLarge:
		s.tooBig = len(t.history.Body)
	case replayed && e.ProviderCode == openairesponses.CodeInvalidEncryptedContent && req.DropPolicy != llm.DropReject:
	default:
		return nil
	}
	log.Printf("%s: account %s: %s", logPrefix(s.r), a.ID, e.Message)
	if t.session != nil && t.session == s.session {
		s.endSession()
	}
	if t.g.Router != nil && t.g.Router.HoldsForPaidUsage(a.ID, req.Model) {
		return failedTurn(route.PaidUsageRefusal())
	}
	return t.overHTTP(ctx, ext, a, req)
}

func (s *wsSocket) endSession() {
	if s.session != nil {
		s.session.Close()
		s.session, s.sessionExt = nil, ""
	}
}

func (t *socketTurn) keepSession() {
	s := t.s
	if t.session != nil && t.session != s.session {
		s.endSession()
		s.session, s.sessionExt = t.session, t.sessionExt
	}
	for _, o := range t.opened {
		if o != s.session {
			o.Close()
		}
	}
}

func (t *socketTurn) send(typ string, data []byte) error {
	var d struct {
		Item     json.RawMessage `json:"item"`
		Response struct {
			ID     string          `json:"id"`
			Output json.RawMessage `json:"output"`
		} `json:"response"`
	}
	switch typ {
	case "response.subscription_usage":
		return nil
	case "response.metadata", "codex.rate_limits":
		if !t.s.codexClient {
			return nil
		}
	case "response.created":
		if json.Unmarshal(data, &d) == nil {
			t.s.mu.Lock()
			t.live.responseID = d.Response.ID
			t.s.mu.Unlock()
		}
	case "response.output_item.done":
		if json.Unmarshal(data, &d) == nil && len(d.Item) > 0 {
			t.output = append(t.output, d.Item)
		}
	case "response.completed", "response.incomplete":
		if json.Unmarshal(data, &d) == nil {
			t.completed = d.Response.Output
			if d.Response.ID != "" {
				t.s.mu.Lock()
				t.live.responseID = d.Response.ID
				t.s.mu.Unlock()
			}
		}
		t.s.setTurn(nil)
	case "response.failed":
		t.s.setTurn(nil)
	}
	return t.s.send(data)
}

func (t *socketTurn) relay(stream route.Stream, ev llm.Event, sw *openairesponses.StreamWriter, m *meter) (last *llm.Event, on bool) {
	for {
		if ev.Type == llm.EventError {
			t.s.mu.Lock()
			interrupted, started := t.live.interrupted, t.live.responseID
			t.s.mu.Unlock()
			if interrupted == "" {
				return nil, t.failed(ev.Error, sw, m, started)
			}
			m.fail(ev.Error, http.StatusOK)
			if t.s.send(openairesponses.InterruptedMessage(interrupted, t.output)) != nil {
				return nil, false
			}
			t.completed = marshalItems(t.output)
			return &ev, true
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
			return nil, false
		}
		if m != nil {
			m.sent = http.StatusOK
		}
		if ev.Terminal() {
			return &ev, true
		}
		if ev = end; !ahead {
			ev = stream.Next()
		}
	}
}

func (t *socketTurn) failed(e *llm.Error, sw *openairesponses.StreamWriter, m *meter, responseID string) bool {
	if t.ranAs == wsModeSession && e.ProviderCode == openairesponses.CodeUpstreamWebsocketLost {
		t.s.pinned = t.sessionOf
		t.s.epoch.Add(1)
		t.s.transcript.Reset()
	}
	status, _ := openaichat.ErrorResponse(e)
	m.fail(e, status)
	if e.Code != llm.CodeCancelled {
		t.trace.failed = true
	}
	return t.s.turnFailed(t.r, e, sw, responseID)
}

func (t *socketTurn) settle(last llm.Event) {
	s := t.s
	onSession := t.ranAs == wsModeSession
	s.lastModel, s.lastMode = t.model, wsModeHTTP
	if onSession {
		s.lastMode = wsModeSession
	}
	if len(t.output) > 0 && !hasItems(t.completed) {
		t.completed = marshalItems(t.output)
	}
	if t.completed == nil {
		t.completed = json.RawMessage("[]")
	}
	if t.mode != "" && t.ranAs == wsModeHTTP {
		s.endSession()
	}
	switch {
	case onSession:
		s.pinned = t.sessionOf
	case s.pinned != "" && t.answered.Account != "":
		s.pinned = t.answered.Account
	}
	kept := t.history
	if onSession && t.mode == "" {
		var fresh openairesponses.Transcript
		if h, e := fresh.Next(t.native); e == nil {
			kept = h
		}
	}
	switch {
	case onSession && (!t.whole || len(kept.Body)+len(t.completed) > wsTranscriptLimit):
		s.transcript.Reset()
	case kept.Warmup:
		s.transcript.Warmup(kept.Body, warmupID(last))
	default:
		s.transcript.CommitResponse(kept.Body, t.completed, t.live.responseID)
	}
}
