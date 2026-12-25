package sdk

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	stuckUploads     = 2
	unsentLimit      = 16 << 10
	stuckAfter       = 500 * time.Millisecond
	slowRoundTrips   = 8
	mostPatience     = 5 * time.Second
	busyMemory       = 10 * time.Second
	handshakeMemory  = 10 * time.Minute
	maxOriginConns   = 6
	extraIdleTimeout = 90 * time.Second
	openAtLeast      = 3 * time.Second
	refusedPause     = time.Minute
	maxQuietOrigins  = 64
)

type spreadTransport struct {
	base *http.Transport

	mu      sync.Mutex
	extra   []*http.Transport
	origins map[string]*originLoad
}

type originLoad struct {
	http2       bool
	uploading   [maxOriginConns]int
	runs        map[*spreadRun]struct{}
	open        [maxOriginConns]bool
	picks       uint64
	lastPick    [maxOriginConns]uint64
	inUse       int
	lastBusy    time.Time
	handshake   time.Duration
	handshakeAt time.Time

	allowed      int
	allowedUntil time.Time
}

func (s *spreadTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL == nil || !strings.EqualFold(req.URL.Scheme, "https") || s.base.DisableKeepAlives || s.base.MaxConnsPerHost > 0 {
		return s.base.RoundTrip(req)
	}
	run := s.start(originKey(req.URL))
	resp, err := run.roundTrip(req, run.openWithin())
	run.sent()
	if err != nil {
		return nil, err
	}
	run.answered(resp.ProtoMajor == 2)
	return resp, nil
}

func (r *spreadRun) roundTrip(req *http.Request, openWithin time.Duration) (*http.Response, error) {
	var handshake atomic.Int64
	began := time.Now()
	traced := req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
		TLSHandshakeStart: func() { handshake.Store(int64(time.Since(began))) },
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
			if err == nil {
				r.shookHands(time.Since(began) - time.Duration(handshake.Load()))
			}
		},
		GotConn: func(got httptrace.GotConnInfo) {
			r.opened(negotiatedHTTP2(got.Conn))
		},
	}))
	if r.conn == 0 {
		return r.transport.RoundTrip(r.reportSent(traced))
	}
	resp, err, unopened := r.openWith(traced, openWithin)
	if !unopened {
		return resp, err
	}
	if req.Context().Err() != nil {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, err
	}
	r.refused()
	return r.transport.RoundTrip(r.reportSent(traced))
}

func (r *spreadRun) reportSent(req *http.Request) *http.Request {
	return req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
		WroteRequest: func(httptrace.WroteRequestInfo) { r.sent() },
	}))
}

const (
	connectionOpening int32 = iota
	connectionOpened
	connectionGivenUp
)

type connectionAttempt struct {
	state  atomic.Int32
	cancel context.CancelFunc
}

func (a *connectionAttempt) giveUp() {
	if a.state.CompareAndSwap(connectionOpening, connectionGivenUp) {
		a.cancel()
	}
}

func (a *connectionAttempt) arrived(conn net.Conn) {
	if a.state.CompareAndSwap(connectionOpening, connectionOpened) || a.state.Load() == connectionOpened {
		return
	}
	a.cancel()
	if !negotiatedHTTP2(conn) {
		conn.Close()
	}
}

func (r *spreadRun) openWith(req *http.Request, within time.Duration) (resp *http.Response, err error, unopened bool) {
	ctx, cancel := context.WithCancel(req.Context())
	attempt := &connectionAttempt{cancel: cancel}
	limit := time.AfterFunc(within, attempt.giveUp)
	defer limit.Stop()
	first := req.WithContext(httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(got httptrace.GotConnInfo) { attempt.arrived(got.Conn) },
		WroteRequest: func(httptrace.WroteRequestInfo) {
			if attempt.state.Load() == connectionOpened {
				r.sent()
			}
		},
	}))
	if req.Body != nil && req.Body != http.NoBody {
		first.Body = unsentBody{req.Body, &attempt.state}
	}
	resp, err = r.transport.RoundTrip(first)
	if err != nil {
		cancel()
		return nil, err, attempt.state.Load() != connectionOpened
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		resp.Body = &closingBody{ReadCloser: resp.Body, done: cancel}
	}
	return resp, nil, false
}

type unsentBody struct {
	io.ReadCloser
	state *atomic.Int32
}

func (b unsentBody) Read(p []byte) (int, error) {
	if b.state.Load() != connectionOpened {
		return 0, context.Canceled
	}
	return b.ReadCloser.Read(p)
}

func (b unsentBody) Close() error {
	if b.state.Load() != connectionOpened {
		return nil
	}
	return b.ReadCloser.Close()
}

type spreadRun struct {
	spread    *spreadTransport
	origin    string
	load      *originLoad
	conn      int
	transport *http.Transport
	connected time.Time
	done      bool
}

func (s *spreadTransport) start(origin string) *spreadRun {
	s.mu.Lock()
	defer s.mu.Unlock()
	load := s.origins[origin]
	if load == nil {
		if s.origins == nil {
			s.origins = map[string]*originLoad{}
		}
		load = &originLoad{runs: map[*spreadRun]struct{}{}}
		s.origins[origin] = load
	}
	conn := load.pick()
	load.uploading[conn]++
	run := &spreadRun{spread: s, origin: origin, load: load, conn: conn, transport: s.transport(conn)}
	load.runs[run] = struct{}{}
	return run
}

func (r *spreadRun) opened(http2 bool) {
	r.spread.mu.Lock()
	defer r.spread.mu.Unlock()
	r.load.open[r.conn] = true
	r.connected = time.Now()
	r.load.http2 = r.load.http2 || http2
}

func (r *spreadRun) shookHands(took time.Duration) {
	r.spread.mu.Lock()
	defer r.spread.mu.Unlock()
	now := time.Now()
	if took < r.load.handshake || now.Sub(r.load.handshakeAt) > handshakeMemory {
		r.load.handshake, r.load.handshakeAt = took, now
	}
}

func (r *spreadRun) answered(http2 bool) {
	r.spread.mu.Lock()
	defer r.spread.mu.Unlock()
	r.load.http2 = http2
}

func (r *spreadRun) openWithin() time.Duration {
	r.spread.mu.Lock()
	defer r.spread.mu.Unlock()
	return r.load.patience(openAtLeast)
}

func (r *spreadRun) refused() {
	s := r.spread
	s.mu.Lock()
	defer s.mu.Unlock()
	r.load.leave(r.conn)
	r.load.allowed, r.load.allowedUntil = r.conn, time.Now().Add(refusedPause)
	r.conn, r.transport, r.connected = 0, s.base, time.Time{}
	r.load.uploading[0]++
}

func (r *spreadRun) sent() {
	s := r.spread
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.done {
		return
	}
	r.done = true
	delete(r.load.runs, r)
	r.load.leave(r.conn)
	if len(s.origins) > maxQuietOrigins && r.load.uploading == [maxOriginConns]int{} {
		delete(s.origins, r.origin)
	}
}

func (l *originLoad) leave(conn int) {
	l.uploading[conn]--
	if l.uploading[conn] == 0 {
		l.open[conn] = false
	}
}

func (l *originLoad) pick() int {
	if !l.http2 {
		return 0
	}
	now := time.Now()
	allowed := maxOriginConns
	if now.Before(l.allowedUntil) {
		allowed = l.allowed
	}
	inUse := min(max(l.inUse, 1), allowed)
	if now.Sub(l.lastBusy) > busyMemory {
		inUse = 1
	}
	conn, opening := l.leastUploading(inUse)
	if l.stuck(conn, now) >= stuckUploads {
		l.lastBusy = now
		if inUse < allowed && !opening {
			conn = inUse
			inUse++
		}
	}
	l.inUse = inUse
	l.picks++
	l.lastPick[conn] = l.picks
	return conn
}

func (l *originLoad) patience(least time.Duration) time.Duration {
	return min(max(least, slowRoundTrips*l.handshake), mostPatience)
}

func (l *originLoad) stuck(conn int, now time.Time) int {
	limit := l.patience(stuckAfter)
	stuck := 0
	for run := range l.runs {
		if run.conn == conn && !run.connected.IsZero() && now.Sub(run.connected) > limit {
			stuck++
		}
	}
	return stuck
}

func (l *originLoad) leastUploading(inUse int) (least int, opening bool) {
	least = -1
	for i, n := range l.uploading[:inUse] {
		if n > 0 && !l.open[i] {
			opening = true
			continue
		}
		if least < 0 || n < l.uploading[least] || n == l.uploading[least] && l.lastPick[i] < l.lastPick[least] {
			least = i
		}
	}
	return max(least, 0), opening
}

func (s *spreadTransport) transport(conn int) *http.Transport {
	if conn == 0 {
		return s.base
	}
	for len(s.extra) < conn {
		t := s.base.Clone()
		keepHTTP2(t, s.base)
		if t.IdleConnTimeout <= 0 || t.IdleConnTimeout > extraIdleTimeout {
			t.IdleConnTimeout = extraIdleTimeout
		}
		s.extra = append(s.extra, t)
	}
	return s.extra[conn-1]
}

func negotiatedHTTP2(conn net.Conn) bool {
	c, ok := conn.(interface{ ConnectionState() tls.ConnectionState })
	return ok && c.ConnectionState().NegotiatedProtocol == "h2"
}

func (s *spreadTransport) CloseIdleConnections() {
	s.base.CloseIdleConnections()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.extra {
		t.CloseIdleConnections()
	}
}

func originKey(u *url.URL) string {
	return strings.ToLower(u.Scheme + "://" + u.Hostname() + ":" + originPort(u))
}
