package sdk

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/internal/streamprogress"
	"github.com/stdotwork/pluxy/sdk/protocol"
	"github.com/stdotwork/pluxy/sdk/wirecase"
)

const (
	DefaultHeaderTimeout = 60 * time.Second
	DefaultIdleTimeout   = 5 * time.Minute
	DefaultTotalTimeout  = 10 * time.Minute
)

const (
	timeoutHeader   = "header"
	timeoutIdle     = "idle"
	timeoutProgress = "progress"
	timeoutTotal    = "total"
)

var (
	timeoutLogMu sync.Mutex
	timeoutLog   io.Writer = os.Stderr
)

// LogTimeout writes a log line naming which timeout limit fired (header, idle, progress, total or
// acknowledgement), the account, and the limit's value.
func LogTimeout(limit, accountID string, value time.Duration) {
	timeoutLogMu.Lock()
	w := timeoutLog
	timeoutLogMu.Unlock()
	if w == nil {
		return
	}
	if accountID == "" {
		fmt.Fprintf(w, "upstream timeout: %s limit (%s) exceeded\n", limit, value)
		return
	}
	fmt.Fprintf(w, "upstream timeout: %s limit (%s) exceeded on account %q\n", limit, value, accountID)
}

type timeoutError struct {
	afterResend atomic.Bool

	kind      string
	limit     time.Duration
	account   string
	retryable bool
	uploading bool
}

func (e *timeoutError) Error() string {
	switch e.kind {
	case timeoutHeader:
		if e.uploading {
			return fmt.Sprintf("upstream request upload stalled for %s", e.limit)
		}
		return fmt.Sprintf("upstream response header timeout after %s", e.limit)
	case timeoutProgress:
		return streamprogress.Message(e.limit)
	case timeoutIdle:
		return fmt.Sprintf("upstream stream idle timeout after %s", e.limit)
	default:
		return fmt.Sprintf("upstream request timeout after %s", e.limit)
	}
}

func (e *timeoutError) Timeout() bool { return true }

func (e *timeoutError) Temporary() bool { return true }

// Retryable reports whether err from an upstream HTTP request happened before the upstream could
// have processed or answered the request: a failed dial, a timeout of the call or the connection
// before any response byte or, for a request made through Upstream with a handler's context, any
// other failure to get it a connection (a failed TLS handshake, a certificate that does not verify,
// a proxy that refused). That last kind leaves out a request whose context ended first and one that
// follows a redirect, since the server that redirected it may have run it. A failed dial counts
// whatever came before it, even when the request followed a redirect or net/http had sent it on an
// earlier connection.
func Retryable(err error) bool {
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" {
		return true
	}
	var unsent neverSentError
	if errors.As(err, &unsent) {
		return true
	}
	var unacked *unackedError
	if errors.As(err, &unacked) {
		return true
	}
	var te *timeoutError
	return errors.As(err, &te) && te.retryable && !te.afterResend.Load()
}

type timeoutRecord struct {
	mu         sync.Mutex
	cut        *timeoutError
	mayHaveRun bool
	answerLost bool
}

type timeoutRecordKey struct{}

func timeoutRecordFrom(ctx context.Context) *timeoutRecord {
	r, _ := ctx.Value(timeoutRecordKey{}).(*timeoutRecord)
	return r
}

func (r *timeoutRecord) note(ctx context.Context, e *timeoutError) {
	if r == nil || !e.retryable || mayHaveSent(ctx) {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.mayHaveRun {
		e.afterResend.Store(true)
		return
	}
	r.cut = e
}

func (r *timeoutRecord) markSentAgain() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.mayHaveRun = true
	if r.cut != nil {
		r.cut.afterResend.Store(true)
		r.cut = nil
	}
}

func (r *timeoutRecord) reset() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.cut, r.mayHaveRun, r.answerLost = nil, false, false
	r.mu.Unlock()
}

func (r *timeoutRecord) markAnswerLost() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.answerLost = true
	r.mu.Unlock()
}

func (r *timeoutRecord) lostAnswer() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.answerLost
}

func (r *timeoutRecord) wasCut() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cut != nil
}

func hasTimeouts(info Info) bool {
	if info.Timeouts != nil {
		return true
	}
	switch info.Operation {
	case protocol.OpGenerate, protocol.OpCountTokens, protocol.OpEndpoint, protocol.OpSession, protocol.TypeSessionTurn:
		return true
	}
	return false
}

// IdleTimeout returns the idle timeout for ctx from its UpstreamInfo, or fallback when none is
// configured. A returned duration of 0 means the idle limit is turned off.
func IdleTimeout(ctx context.Context, fallback time.Duration) time.Duration {
	info, ok := UpstreamInfo(ctx)
	if !ok || !hasTimeouts(info) {
		return fallback
	}
	_, idle, _ := resolvedTimeouts(info)
	return idle
}

// HeaderTimeout returns the header timeout for ctx from its UpstreamInfo, or fallback when none is
// configured. A returned duration of 0 means the header limit is turned off.
func HeaderTimeout(ctx context.Context, fallback time.Duration) time.Duration {
	info, ok := UpstreamInfo(ctx)
	if !ok || !hasTimeouts(info) {
		return fallback
	}
	header, _, _ := resolvedTimeouts(info)
	return header
}

// SilentBeforeReply returns the error for an upstream that sent nothing back for value after a
// request went to it on a connection that was already open, such as a turn on a WebSocket, which
// has no response headers of its own. limit names the limit that ran out ("header", "idle" or, when
// the connection failed with syscall.ETIMEDOUT, "acknowledgement"), as LogTimeout writes
// it. It logs the timeout, and the error is sent to core as a retry-safe
// extension_timeout, as a header timeout of an HTTP request is, so core moves the request to
// another account.
func SilentBeforeReply(ctx context.Context, limit string, value time.Duration) error {
	info, _ := UpstreamInfo(ctx)
	te := &timeoutError{kind: limit, limit: value, account: info.AccountID, retryable: true}
	timeoutRecordFrom(ctx).note(ctx, te)
	LogTimeout(limit, info.AccountID, value)
	return te
}

func resolvedTimeouts(info Info) (header, idle, total time.Duration) {
	header = DefaultHeaderTimeout
	idle = DefaultIdleTimeout
	total = DefaultTotalTimeout
	t := info.Timeouts
	if t == nil {
		return header, idle, total
	}
	if t.HeaderMS != nil {
		header = max(0, time.Duration(*t.HeaderMS)*time.Millisecond)
	}
	if t.IdleMS != nil {
		idle = max(0, time.Duration(*t.IdleMS)*time.Millisecond)
	}
	if t.TotalMS != nil {
		total = max(0, time.Duration(*t.TotalMS)*time.Millisecond)
	}
	return header, idle, total
}

func isStreamedRequest(req *http.Request, info Info) bool {
	if info.Stream {
		return true
	}
	if strings.Contains(strings.ToLower(req.Header.Get("Accept")), "text/event-stream") {
		return true
	}
	if strings.HasPrefix(strings.ToLower(req.Header.Get("Content-Type")), "application/connect+proto") {
		return true
	}
	if req.URL != nil && strings.Contains(req.URL.Path, "streamGenerateContent") {
		return true
	}
	return false
}

type timeoutTransport struct {
	next http.RoundTripper
	info Info
}

func (t timeoutTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	timeoutRecordFrom(req.Context()).reset()
	headerLimit, idleLimit, totalLimit := resolvedTimeouts(t.info)
	wsUpgrade := t.info.Operation == protocol.OpSession || strings.EqualFold(req.Header.Get("Upgrade"), "websocket")
	if wsUpgrade {
		return t.roundTripHeaderOnly(req, headerLimit)
	}
	if isStreamedRequest(req, t.info) {
		return t.roundTripStreamed(req, headerLimit, idleLimit)
	}
	return t.roundTripTotal(req, t.nonStreamedHeaderLimit(headerLimit), totalLimit)
}

func (t timeoutTransport) nonStreamedHeaderLimit(headerLimit time.Duration) time.Duration {
	if t.info.Timeouts == nil || t.info.Timeouts.HeaderMS == nil {
		return 0
	}
	return headerLimit
}

func (t timeoutTransport) roundTripWithHeaderLimit(req *http.Request, headerLimit time.Duration) (*http.Response, context.Context, context.CancelCauseFunc, error) {
	parentCtx := req.Context()
	rtCtx, rtCancel := context.WithCancelCause(parentCtx)
	sendCtx := rtCtx
	var wait *headerWait
	if headerLimit > 0 {
		wait = startHeaderWait(parentCtx, rtCancel, headerLimit, t.info.AccountID)
		sendCtx = httptrace.WithClientTrace(rtCtx, &httptrace.ClientTrace{
			WroteRequest: func(i httptrace.WroteRequestInfo) {
				if i.Err == nil {
					wait.sent()
				}
			},
		})
		req = withBodyProgress(req, func() func(int) { return func(int) { wait.sending() } })
	}
	resp, err := t.next.RoundTrip(req.WithContext(sendCtx))
	te := wait.stop()
	if err != nil {
		rtCancel(nil)
		if te != nil && parentCtx.Err() == nil {
			return nil, nil, nil, te
		}
		return nil, nil, nil, err
	}
	if te != nil && parentCtx.Err() == nil {
		if resp != nil && resp.Body != nil {
			resp.Body.Close()
		}
		rtCancel(nil)
		return nil, nil, nil, te
	}
	return resp, rtCtx, rtCancel, nil
}

type headerWait struct {
	parentCtx context.Context
	cancel    context.CancelCauseFunc
	limit     time.Duration
	accountID string

	mu        sync.Mutex
	timer     *time.Timer
	deadline  time.Time
	uploading bool
	done      bool
	fired     *timeoutError
}

func startHeaderWait(parentCtx context.Context, cancel context.CancelCauseFunc, limit time.Duration, accountID string) *headerWait {
	w := &headerWait{parentCtx: parentCtx, cancel: cancel, limit: limit, accountID: accountID}
	w.mu.Lock()
	w.deadline = time.Now().Add(limit)
	w.timer = time.AfterFunc(limit, w.fire)
	w.mu.Unlock()
	return w
}

func (w *headerWait) sending() { w.restart(true) }

func (w *headerWait) sent() { w.restart(false) }

func (w *headerWait) restart(uploading bool) {
	w.mu.Lock()
	if !w.done && w.fired == nil {
		w.deadline = time.Now().Add(w.limit)
		w.uploading = uploading
	}
	w.mu.Unlock()
}

func (w *headerWait) fire() {
	w.mu.Lock()
	if w.done || w.fired != nil || w.parentCtx.Err() != nil {
		w.mu.Unlock()
		return
	}
	if left := time.Until(w.deadline); left > 0 {
		w.timer.Reset(left)
		w.mu.Unlock()
		return
	}
	te := &timeoutError{kind: timeoutHeader, limit: w.limit, account: w.accountID, retryable: true, uploading: w.uploading}
	w.fired = te
	w.mu.Unlock()
	timeoutRecordFrom(w.parentCtx).note(w.parentCtx, te)
	LogTimeout(timeoutHeader, w.accountID, w.limit)
	w.cancel(te)
}

func (w *headerWait) stop() *timeoutError {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	w.done = true
	te := w.fired
	w.mu.Unlock()
	w.timer.Stop()
	return te
}

const uploadPiece = 16 << 10

func withBodyProgress(req *http.Request, start func() func(n int)) *http.Request {
	if req.Body == nil || req.Body == http.NoBody {
		return req
	}
	r := *req
	r.Body = progressBody{ReadCloser: req.Body, progress: start()}
	if get := req.GetBody; get != nil {
		r.GetBody = func() (io.ReadCloser, error) {
			b, err := get()
			if err != nil || b == nil || b == http.NoBody {
				return b, err
			}
			return progressBody{ReadCloser: b, progress: start()}, nil
		}
	}
	return &r
}

type progressBody struct {
	io.ReadCloser
	progress func(n int)
}

func (b progressBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p[:min(len(p), uploadPiece)])
	if n > 0 {
		b.progress(n)
	}
	return n, err
}

func cancelOnClose(rc io.ReadCloser, cancel func()) io.ReadCloser {
	if rwc, ok := rc.(io.ReadWriteCloser); ok {
		return cancelOnCloseRWBody{ReadWriteCloser: rwc, cancel: cancel}
	}
	return cancelOnCloseBody{ReadCloser: rc, cancel: cancel}
}

func wrapResponseBody(resp *http.Response, onDone func(), wrapNormal func(io.ReadCloser) io.ReadCloser) *http.Response {
	if resp.Body == nil || resp.Body == http.NoBody {
		onDone()
		return resp
	}
	if resp.StatusCode == http.StatusSwitchingProtocols || wrapNormal == nil {
		resp.Body = cancelOnClose(resp.Body, onDone)
		return resp
	}
	resp.Body = wrapNormal(resp.Body)
	return resp
}

func (t timeoutTransport) roundTripHeaderOnly(req *http.Request, headerLimit time.Duration) (*http.Response, error) {
	if headerLimit <= 0 {
		return t.next.RoundTrip(req)
	}
	resp, _, rtCancel, err := t.roundTripWithHeaderLimit(req, headerLimit)
	if err != nil {
		return nil, err
	}
	return wrapResponseBody(resp, func() { rtCancel(nil) }, nil), nil
}

func (t timeoutTransport) roundTripStreamed(req *http.Request, headerLimit, idleLimit time.Duration) (*http.Response, error) {
	if headerLimit <= 0 && idleLimit <= 0 {
		return t.next.RoundTrip(req)
	}
	resp, rtCtx, rtCancel, err := t.roundTripWithHeaderLimit(req, headerLimit)
	if err != nil {
		return nil, err
	}
	var wrapNormal func(io.ReadCloser) io.ReadCloser
	if idleLimit > 0 {
		parentCtx := req.Context()
		wrapNormal = func(rc io.ReadCloser) io.ReadCloser {
			return newIdleTimeoutBody(rc, parentCtx, rtCtx, rtCancel, idleLimit, t.info.AccountID, wirecase.IsEventStream(resp.Header.Get("Content-Type")))
		}
	}
	return wrapResponseBody(resp, func() { rtCancel(nil) }, wrapNormal), nil
}

func (t timeoutTransport) roundTripTotal(req *http.Request, headerLimit, totalLimit time.Duration) (*http.Response, error) {
	if totalLimit <= 0 && headerLimit <= 0 {
		return t.next.RoundTrip(req)
	}
	if totalLimit <= 0 {
		return t.roundTripHeaderOnly(req, headerLimit)
	}
	parentCtx := req.Context()
	totalCtx, totalCancel := context.WithCancelCause(parentCtx)
	state := &totalTimeoutState{
		parentCtx: parentCtx,
		rtCtx:     totalCtx,
		cancel:    totalCancel,
		limit:     totalLimit,
		accountID: t.info.AccountID,
	}
	state.start()
	sending := withBodyProgress(req, func() func(int) { return func(int) { state.uploaded() } })
	sendCtx := httptrace.WithClientTrace(totalCtx, &httptrace.ClientTrace{
		WroteRequest: func(i httptrace.WroteRequestInfo) {
			if i.Err == nil {
				state.uploaded()
			}
		},
	})
	resp, _, rtCancel, err := t.roundTripWithHeaderLimit(sending.WithContext(sendCtx), headerLimit)
	state.mu.Lock()
	te := state.fired
	if te != nil && parentCtx.Err() == nil {
		state.mu.Unlock()
		if resp != nil && resp.Body != nil {
			resp.Body.Close()
		}
		if rtCancel != nil {
			rtCancel(nil)
		}
		state.stop()
		return nil, te
	}
	state.headersDone = true
	state.mu.Unlock()
	if err != nil {
		state.stop()
		return nil, err
	}
	if resp.StatusCode == http.StatusSwitchingProtocols {
		state.disarm()
	}
	cleanup := func() {
		rtCancel(nil)
		state.stop()
	}
	return wrapResponseBody(resp, cleanup, func(rc io.ReadCloser) io.ReadCloser {
		return &totalTimeoutBody{rc: rc, state: state, onClose: func() { rtCancel(nil) }}
	}), nil
}

type cancelOnCloseBody struct {
	io.ReadCloser
	cancel func()
}

func (b cancelOnCloseBody) Close() error {
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}

type cancelOnCloseRWBody struct {
	io.ReadWriteCloser
	cancel func()
}

func (b cancelOnCloseRWBody) Close() error {
	err := b.ReadWriteCloser.Close()
	b.cancel()
	return err
}

type idleTimeoutBody struct {
	rc                 io.ReadCloser
	parentCtx          context.Context
	rtCtx              context.Context
	cancel             context.CancelCauseFunc
	limit              time.Duration
	accountID          string
	events             streamprogress.SSE
	progressBy         time.Time
	waitingForProgress bool

	mu     sync.Mutex
	timer  *time.Timer
	gen    uint64
	closed bool
	read   bool
	fired  *timeoutError
}

func newIdleTimeoutBody(rc io.ReadCloser, parentCtx, rtCtx context.Context, cancel context.CancelCauseFunc, limit time.Duration, accountID string, events bool) *idleTimeoutBody {
	b := &idleTimeoutBody{
		rc:        rc,
		parentCtx: parentCtx,
		rtCtx:     rtCtx,
		cancel:    cancel,
		limit:     limit,
		accountID: accountID,
	}
	if events {
		b.progressBy = time.Now().Add(streamprogress.Limit(limit))
	}
	b.mu.Lock()
	b.armLocked()
	b.mu.Unlock()
	return b
}

func (b *idleTimeoutBody) armLocked() {
	b.gen++
	g := b.gen
	if b.timer != nil {
		b.timer.Stop()
	}
	wait := b.limit
	kind := timeoutIdle
	if remaining := time.Until(b.progressBy); !b.progressBy.IsZero() && remaining <= wait {
		kind, wait = timeoutProgress, remaining
	}
	b.waitingForProgress = kind == timeoutProgress
	b.timer = time.AfterFunc(wait, func() {
		b.fire(g, kind)
	})
}

func (b *idleTimeoutBody) fire(g uint64, kind string) {
	b.mu.Lock()
	if b.closed || b.gen != g || b.fired != nil || b.parentCtx.Err() != nil {
		b.mu.Unlock()
		return
	}
	limit := b.limit
	if kind == timeoutProgress {
		limit = streamprogress.Limit(limit)
	}
	te := &timeoutError{kind: kind, limit: limit, account: b.accountID, retryable: !b.read}
	b.fired = te
	b.mu.Unlock()
	timeoutRecordFrom(b.parentCtx).note(b.parentCtx, te)
	LogTimeout(kind, b.accountID, limit)
	b.cancel(te)
}

func (b *idleTimeoutBody) Read(p []byte) (int, error) {
	n, err := b.rc.Read(p)
	b.mu.Lock()
	fired := b.fired
	if n > 0 {
		b.read = true
	}
	switch {
	case err == io.EOF:
		if b.timer != nil {
			b.timer.Stop()
		}
		b.gen++
	case n > 0 && err == nil && fired == nil && !b.closed:
		if !b.progressBy.IsZero() && b.events.Progress(p[:n]) {
			b.progressBy = time.Now().Add(streamprogress.Limit(b.limit))
		} else if b.waitingForProgress {
			break
		}
		b.armLocked()
	}
	b.mu.Unlock()
	if err != nil && err != io.EOF {
		if fired != nil && b.parentCtx.Err() == nil {
			return n, fired
		}
		if cause := context.Cause(b.rtCtx); cause != nil && b.parentCtx.Err() == nil {
			var te *timeoutError
			if errors.As(cause, &te) {
				return n, te
			}
		}
	}
	return n, err
}

func (b *idleTimeoutBody) Close() error {
	b.mu.Lock()
	if !b.closed {
		b.closed = true
		b.gen++
		if b.timer != nil {
			b.timer.Stop()
		}
	}
	b.mu.Unlock()
	err := b.rc.Close()
	b.cancel(nil)
	return err
}

type totalTimeoutState struct {
	parentCtx context.Context
	rtCtx     context.Context
	cancel    context.CancelCauseFunc
	limit     time.Duration
	accountID string

	mu          sync.Mutex
	timer       *time.Timer
	deadline    time.Time
	headersDone bool
	closed      bool
	fired       *timeoutError
}

func (s *totalTimeoutState) start() {
	s.mu.Lock()
	s.deadline = time.Now().Add(s.limit)
	s.timer = time.AfterFunc(s.limit, s.fire)
	s.mu.Unlock()
}

func (s *totalTimeoutState) uploaded() {
	s.mu.Lock()
	if !s.closed && !s.headersDone && s.fired == nil {
		s.deadline = time.Now().Add(s.limit)
	}
	s.mu.Unlock()
}

func (s *totalTimeoutState) fire() {
	s.mu.Lock()
	if s.closed || s.fired != nil || s.parentCtx.Err() != nil {
		s.mu.Unlock()
		return
	}
	if left := time.Until(s.deadline); left > 0 {
		s.timer.Reset(left)
		s.mu.Unlock()
		return
	}
	te := &timeoutError{kind: timeoutTotal, limit: s.limit, account: s.accountID, retryable: !s.headersDone}
	s.fired = te
	s.mu.Unlock()
	timeoutRecordFrom(s.parentCtx).note(s.parentCtx, te)
	LogTimeout(timeoutTotal, s.accountID, s.limit)
	s.cancel(te)
}

func (s *totalTimeoutState) disarm() {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		if s.timer != nil {
			s.timer.Stop()
		}
	}
	s.mu.Unlock()
}

func (s *totalTimeoutState) stop() {
	s.disarm()
	s.cancel(nil)
}

type totalTimeoutBody struct {
	rc      io.ReadCloser
	state   *totalTimeoutState
	onClose func()
}

func (b *totalTimeoutBody) Read(p []byte) (int, error) {
	n, err := b.rc.Read(p)
	if err == io.EOF {
		b.state.disarm()
		return n, err
	}
	if err != nil {
		b.state.mu.Lock()
		fired := b.state.fired
		b.state.mu.Unlock()
		if fired != nil && b.state.parentCtx.Err() == nil {
			return n, fired
		}
		if cause := context.Cause(b.state.rtCtx); cause != nil && b.state.parentCtx.Err() == nil {
			var te *timeoutError
			if errors.As(cause, &te) {
				return n, te
			}
		}
	}
	return n, err
}

func (b *totalTimeoutBody) Close() error {
	b.state.disarm()
	err := b.rc.Close()
	if b.onClose != nil {
		b.onClose()
	}
	b.state.cancel(nil)
	return err
}
