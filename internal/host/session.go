package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func HoldsSessions(info protocol.Info) bool {
	return info.ProtocolMinor >= 1 && slices.Contains(info.Operations, protocol.OpSession)
}

type Session struct {
	ext       *Extension
	conn      net.Conn
	accountID string

	frames  chan sessionFrame
	done    chan struct{}
	closing chan struct{}

	writeMu sync.Mutex

	mu         sync.Mutex
	creds      []*protocol.Credential
	pieces     pieces
	running    bool
	closeAfter bool
	closed     bool
	onClose    []func()
}

type sessionFrame struct {
	reply protocol.Reply
}

func (e *Extension) OpenSession(ctx context.Context, account protocol.Account, info protocol.SessionInfo) (*Session, *llm.Error) {
	if !HoldsSessions(e.info) {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Message: fmt.Sprintf("extension %s holds no sessions", e.manifest.ID)}
	}
	select {
	case <-e.exited:
		return nil, &llm.Error{Code: llm.CodeExtensionUnavailable, Message: fmt.Sprintf("extension %s is not running", e.manifest.ID)}
	default:
	}
	proxy, perr := e.outbound(&account, clientHeaders(ctx))
	if perr != nil {
		return nil, perr
	}
	e.resolveTimeouts(&account, defaultHeaderTimeoutMS, true)
	held, rev := e.holdAccount(account)
	creds := append(held, proxy)
	redact := e.live(e.redactorFor("account "+account.ID, creds...), rev)
	conn, err := e.connect(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil, &llm.Error{Code: llm.CodeCancelled, Message: "the request was cancelled"}
		}
		return nil, &llm.Error{Code: llm.CodeExtensionUnavailable, Message: fmt.Sprintf("extension %s is not reachable: %v", e.manifest.ID, err)}
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	call := protocol.Call{Type: protocol.TypeCall, ID: e.nextID(), Op: protocol.OpSession, Account: &account, Session: &info}
	if err := protocol.WriteFrame(conn, call); err != nil {
		conn.Close()
		return nil, e.sessionReadError(ctx, redact, err)
	}
	var reply protocol.Reply
	if err := protocol.ReadFrame(conn, &reply); err != nil {
		conn.Close()
		return nil, e.sessionReadError(ctx, redact, err)
	}
	switch reply.Type {
	case protocol.TypeSessionReady:
	case llm.EventError:
		conn.Close()
		if reply.Error == nil {
			return nil, e.protocolError("an error frame without an error")
		}
		ev := e.normalizeEvent(e.accountPieces(account).event(redact.Event(reply.Event)))
		return nil, ev.Error
	default:
		conn.Close()
		return nil, e.protocolError(fmt.Sprintf("a session call was answered with %q", redact.String(reply.Type)))
	}
	if !stop() {
		return nil, &llm.Error{Code: llm.CodeCancelled, Message: "the request was cancelled"}
	}
	s := &Session{ext: e, conn: conn, accountID: account.ID, pieces: e.accountPieces(account), frames: make(chan sessionFrame), done: make(chan struct{}), closing: make(chan struct{})}
	for _, c := range creds {
		if c != nil {
			s.creds = append(s.creds, c)
		}
	}
	go s.read()
	return s, nil
}

func (e *Extension) protocolError(what string) *llm.Error {
	return &llm.Error{Code: llm.CodeExtensionProtocol, Message: fmt.Sprintf("extension %s broke the protocol: %s", e.manifest.ID, what)}
}

const rawPartsCut = "the connection ended after raw.part events, with no event to take them"

func (e *Extension) joinError(r *liveRedactor, err error) *llm.Error {
	if errors.Is(err, protocol.ErrRawTooLarge) {
		return &llm.Error{Code: llm.CodeUpstream, Message: fmt.Sprintf("the upstream reply passed %d MiB, the most core takes for one reply", llm.MaxNonStreamedReplyBytes>>20)}
	}
	return redacted(r, e.protocolError(err.Error()))
}

func redacted(r *liveRedactor, e *llm.Error) *llm.Error {
	e.Message = r.String(e.Message)
	return e
}

func (e *Extension) sessionReadError(ctx context.Context, redact *liveRedactor, err error) *llm.Error {
	s := &Stream{ctx: ctx, ext: e, redact: redact}
	return s.readError(err)
}

func (s *Session) read() {
	defer close(s.done)
	defer s.Close()
	for {
		var f sessionFrame
		if err := protocol.ReadFrame(s.conn, &f.reply); err != nil {
			return
		}
		select {
		case s.frames <- f:
		case <-s.closing:
			return
		}
	}
}

func (s *Session) AccountID() string { return s.accountID }

func (s *Session) Done() <-chan struct{} { return s.done }

func (s *Session) Ended() bool {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return true
	}
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

func (s *Session) Turn(ctx context.Context, account protocol.Account, req llm.Request) *SessionStream {
	t := &SessionStream{s: s, ctx: ctx, capture: capture(ctx, s.ext.info), account: account.ID}
	refuse := func(e *llm.Error) *SessionStream {
		t.ended = true
		t.fail(e)
		return t
	}
	if account.ID != s.accountID {
		return refuse(&llm.Error{Code: llm.CodeInternal, Message: "the session got a turn for another account"})
	}
	proxy, perr := s.ext.outbound(&account, clientHeaders(ctx))
	if perr != nil {
		return refuse(perr)
	}
	watch := s.ext.resolveTimeouts(&account, defaultHeaderTimeoutMS+promptWaitMS(req), true)
	alive := s.ext.info.ProtocolMinor >= AliveMinor
	if alive {
		t.watch = watchdog(watch, true)
	}
	rules, perr := s.ext.payload(ctx, req, payloadTurnMinor)
	if perr != nil {
		return refuse(perr)
	}
	req, t.lost = downgradeToolResults(s.ext.info.ProtocolMinor, s.ext.manifest.ID, req)
	if perr := refuseDowngrade(s.ext.manifest.ID, s.ext.info.ProtocolMinor, req, t.lost); perr != nil {
		return refuse(perr)
	}
	req, allowedErr := downgradeAllowedTools(s.ext.info.ProtocolMinor, req)
	if allowedErr != nil {
		return refuse(allowedErr)
	}
	req, tierLost := downgradeServiceTier(s.ext.info.ProtocolMinor, s.ext.manifest.ID, req)
	if perr := refuseServiceTier(s.ext.manifest.ID, s.ext.info.ProtocolMinor, req, tierLost); perr != nil {
		return refuse(perr)
	}
	t.lost = append(t.lost, tierLost...)
	req, candLost := downgradeCandidateCount(s.ext.info.ProtocolMinor, s.ext.manifest.ID, req)
	if perr := refuseCandidateCount(s.ext.manifest.ID, s.ext.info.ProtocolMinor, req, candLost); perr != nil {
		return refuse(perr)
	}
	t.lost = append(t.lost, candLost...)
	req, topKLost := downgradeTopKModalities(s.ext.info.ProtocolMinor, s.ext.manifest.ID, req)
	if perr := refuseTopKModalities(s.ext.manifest.ID, s.ext.info.ProtocolMinor, req, topKLost); perr != nil {
		return refuse(perr)
	}
	t.lost = append(t.lost, topKLost...)
	req = downgradeWebSearch(s.ext.info.ProtocolMinor, req)
	req = downgradeCodeExecution(s.ext.info.ProtocolMinor, req)
	s.mu.Lock()
	switch {
	case s.closed:
		s.mu.Unlock()
		return refuse(&llm.Error{Code: llm.CodeExtensionUnavailable, Message: "the session has ended"})
	case s.running:
		s.mu.Unlock()
		return refuse(&llm.Error{Code: llm.CodeInternal, Message: "a turn is already running on this session"})
	}
	held, rev := s.ext.holdAccount(account)
	for _, c := range held {
		if c != nil && !slices.ContainsFunc(s.creds, func(o *protocol.Credential) bool { return sameCredential(o, c) }) {
			s.creds = append(s.creds, c)
		}
	}
	if proxy != nil && !slices.ContainsFunc(s.creds, func(o *protocol.Credential) bool { return sameCredential(o, proxy) }) {
		s.creds = append(s.creds, proxy)
	}
	s.pieces = s.pieces.add(s.ext.accountPieces(account))
	s.running = true
	t.redact = s.ext.live(s.ext.redactorFor("session "+s.accountID, s.creds...), rev)
	t.pieces = s.pieces.clone()
	s.mu.Unlock()

	select {
	case f := <-s.frames:
		s.Close()
		t.end()
		t.fail(s.ext.protocolError(fmt.Sprintf("a %q frame between turns", t.redact.String(f.reply.Type))))
		return t
	default:
	}
	t.stop = context.AfterFunc(ctx, s.Close)
	t.join.Allowed = s.ext.info.ProtocolMinor >= protocol.RawPartsMinor
	s.writeMu.Lock()
	err := protocol.WriteFrame(s.conn, protocol.Call{Type: protocol.TypeSessionTurn, Account: &account, Request: &req, Capture: t.capture != nil, Payload: rules, Alive: alive,
		RawParts: t.join.Allowed})
	s.writeMu.Unlock()
	if err != nil {
		if errors.Is(err, protocol.ErrFrameTooLarge) {
			t.end()
			t.fail(&llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusRequestEntityTooLarge, Scope: llm.ScopeRequest,
				Message: "request is too large to pass to the provider extension"})
			return t
		}
		s.Close()
		t.fail((&Stream{ctx: ctx, ext: s.ext, redact: t.redact}).readError(err))
	}
	return t
}

func (s *Session) Interrupt(raw []byte) {
	s.mu.Lock()
	running := s.running && !s.closed
	s.mu.Unlock()
	if !running {
		return
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := protocol.WriteFrame(s.conn, protocol.Call{Type: protocol.TypeSessionInterrupt, Raw: raw}); err != nil {
		go s.Close()
	}
}

func (s *Session) CloseWhenIdle() {
	s.mu.Lock()
	if s.running {
		s.closeAfter = true
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	s.Close()
}

func (s *Session) OnClose(f func()) {
	s.mu.Lock()
	if !s.closed {
		s.onClose = append(s.onClose, f)
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	f()
}

func (s *Session) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	close(s.closing)
	fs := s.onClose
	s.onClose = nil
	s.mu.Unlock()
	s.conn.Close()
	for _, f := range fs {
		f()
	}
}

type SessionStream struct {
	s       *Session
	ctx     context.Context
	redact  *liveRedactor
	pieces  pieces
	held    heldCapture
	seq     llm.Sequence
	stop    func() bool
	final   *llm.Event
	mu      sync.Mutex
	ended   bool
	capture CaptureFunc
	account string
	watch   time.Duration
	started bool
	alives  atomic.Int64
	lost    []llm.Loss
	join    protocol.RawJoin
}

func (t *SessionStream) Alives() int { return int(t.alives.Load()) }

func (t *SessionStream) fail(e *llm.Error) {
	ev := llm.Event{Type: llm.EventError, Error: e}
	t.final = &ev
}

func (t *SessionStream) end() {
	t.mu.Lock()
	if t.ended {
		t.mu.Unlock()
		return
	}
	t.ended = true
	t.mu.Unlock()
	ds, failed := t.held.take()
	for _, d := range ds {
		t.capture(t.account, t.pieces.diagnostic(d, failed))
	}
	if t.stop != nil {
		t.stop()
	}
	s := t.s
	s.mu.Lock()
	s.running = false
	closeNow := s.closeAfter
	s.mu.Unlock()
	if closeNow {
		s.Close()
	}
}

func (t *SessionStream) Next() llm.Event {
	if t.final != nil {
		return *t.final
	}
	s := t.s
	var f sessionFrame
	var timer *time.Timer
	var timeout <-chan time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		if t.watch > 0 {
			if timer == nil {
				timer = time.NewTimer(t.watch)
				timeout = timer.C
			} else {
				timer.Reset(t.watch)
			}
		}
		select {
		case f = <-s.frames:
		case <-s.done:
			t.end()
			e := (&Stream{ctx: t.ctx, ext: s.ext}).readError(net.ErrClosed)
			if e.Code == llm.CodeExtensionCrashed && t.join.Waiting() {
				e = s.ext.protocolError(rawPartsCut)
			}
			t.fail(e)
			return *t.final
		case <-timeout:
			s.Close()
			t.end()
			t.fail(s.ext.timedOut(t.account, t.watch, t.started))
			return *t.final
		}
		if f.reply.Type != protocol.TypeDiagnostic {
			reportProgress(t.ctx, f.reply.Type)
		}
		if f.reply.Type == protocol.TypeAlive {
			t.alives.Add(1)
			continue
		}
		if f.reply.Type == protocol.TypeDiagnostic {
			if t.capture != nil && f.reply.Diagnostic != nil {
				t.held.hold(t.redact.diagnostic(*f.reply.Diagnostic))
			}
			continue
		}
		part, err := t.join.Take(&f.reply.Event)
		if err != nil {
			s.Close()
			t.end()
			t.fail(s.ext.joinError(t.redact, err))
			return *t.final
		}
		if !part {
			break
		}
	}
	if err := t.seq.Check(f.reply.Event); err != nil {
		s.Close()
		t.end()
		t.fail(redacted(t.redact, s.ext.protocolError(err.Error())))
		return *t.final
	}
	if f.reply.Type == llm.EventResponseStart {
		t.started = true
	}
	f.reply.Event = t.s.ext.takeQuota(t.account, f.reply.Event, t.redact, t.pieces)
	ev := withLosses(t.s.ext.normalizeEvent(t.pieces.event(t.redact.Event(f.reply.Event))), t.lost)
	if ev.Terminal() {
		if ev.Type == llm.EventFinish {
			t.held.succeed()
		}
		t.final = &ev
		t.end()
	}
	return ev
}

func (t *SessionStream) Close() {
	t.mu.Lock()
	ended := t.ended
	t.mu.Unlock()
	if !ended {
		t.s.Close()
		t.end()
	}
}

func sameCredential(a, b *protocol.Credential) bool {
	return a.Kind == b.Kind && a.APIKey == b.APIKey && a.AccessToken == b.AccessToken && a.RefreshToken == b.RefreshToken &&
		a.ExpiresAt == b.ExpiresAt && a.RefreshAt == b.RefreshAt && string(a.Data) == string(b.Data)
}

func (e *Extension) endpointReplyRaw(raw json.RawMessage) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return raw, nil
	}
	_, hasStatus := fields["status"]
	_, hasHeaders := fields["headers"]
	if !hasStatus && !hasHeaders {
		return raw, nil
	}
	if e.info.ProtocolMinor >= protocol.EndpointStatusMinor {
		var typed struct {
			Status  *int              `json:"status"`
			Headers map[string]string `json:"headers"`
		}
		if err := json.Unmarshal(raw, &typed); err != nil {
			return nil, errors.New("an endpoint reply's status is not an integer or its headers are not an object of strings")
		}
		return raw, nil
	}
	delete(fields, "status")
	delete(fields, "headers")
	out, err := json.Marshal(fields)
	return out, err
}
