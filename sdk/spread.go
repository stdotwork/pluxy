package sdk

import (
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	busyRequests     = 8
	maxOriginConns   = 6
	extraIdleTimeout = 90 * time.Second
	maxQuietOrigins  = 64
)

type spreadTransport struct {
	base *http.Transport

	mu      sync.Mutex
	extra   []*http.Transport
	origins map[string]*originLoad
}

type originLoad struct {
	http2   bool
	running [maxOriginConns]int
}

func (s *spreadTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL == nil || s.base.DisableKeepAlives || s.base.MaxConnsPerHost > 0 {
		return s.base.RoundTrip(req)
	}
	run := s.start(originKey(req.URL))
	if !run.http2 {
		req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
			GotConn: func(got httptrace.GotConnInfo) {
				if negotiatedHTTP2(got.Conn) {
					run.learned(true)
				}
			},
		}))
	}
	resp, err := run.transport.RoundTrip(req)
	if err != nil {
		run.end()
		return nil, err
	}
	run.learned(resp.ProtoMajor == 2)
	if resp.ProtoMajor != 2 {
		run.end()
		return resp, nil
	}
	resp.Body = &runningBody{ReadCloser: resp.Body, end: sync.OnceFunc(run.end)}
	return resp, nil
}

type spreadRun struct {
	spread    *spreadTransport
	origin    string
	load      *originLoad
	conn      int
	transport *http.Transport
	http2     bool
}

func (s *spreadTransport) start(origin string) spreadRun {
	s.mu.Lock()
	defer s.mu.Unlock()
	load := s.origins[origin]
	if load == nil {
		if s.origins == nil {
			s.origins = map[string]*originLoad{}
		}
		load = &originLoad{}
		s.origins[origin] = load
	}
	conn := load.pick()
	load.running[conn]++
	return spreadRun{spread: s, origin: origin, load: load, conn: conn, transport: s.transport(conn), http2: load.http2}
}

func (r spreadRun) learned(http2 bool) {
	r.spread.mu.Lock()
	defer r.spread.mu.Unlock()
	r.load.http2 = http2
}

func (r spreadRun) end() {
	s := r.spread
	s.mu.Lock()
	defer s.mu.Unlock()
	r.load.running[r.conn]--
	if len(s.origins) > maxQuietOrigins && r.load.total() == 0 {
		delete(s.origins, r.origin)
	}
}

func (l *originLoad) total() int {
	total := 0
	for _, n := range l.running {
		total += n
	}
	return total
}

func (l *originLoad) pick() int {
	if !l.http2 {
		return 0
	}
	needed := min(l.total()/busyRequests+1, maxOriginConns)
	least := 0
	for i, n := range l.running[:needed] {
		if n < l.running[least] {
			least = i
		}
	}
	return least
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

type runningBody struct {
	io.ReadCloser
	end func()
}

func (b *runningBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		b.end()
	}
	return n, err
}

func (b *runningBody) Close() error {
	err := b.ReadCloser.Close()
	b.end()
	return err
}
