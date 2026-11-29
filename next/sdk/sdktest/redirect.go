package sdktest

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// RedirectSecret is the value CrossOriginRedirects hands to the client under test to send as its
// credential.
const RedirectSecret = "redirect-probe-secret-5f3a9c71"

// RedirectProbe is one request the client under test makes in CrossOriginRedirects.
type RedirectProbe struct {
	// URL is the base URL of a server that answers every request, on any path, with a redirect to
	// another origin. The request goes to it as the account's base_url would.
	URL string
	// Secret is the credential to send, in every place the client puts one: the Authorization
	// header (as a bearer token or the value itself), a cookie, a header of its own such as
	// X-Api-Key, a field of the request body, the query.
	Secret string
	// RootCAs holds the certificate of the server when URL is https. The client must trust it, for
	// example with sdk.TuneTransport setting TLSClientConfig.
	RootCAs *x509.CertPool
}

// CrossOriginRedirects checks that a client that carries a credential does not send it to another
// origin when the upstream redirects there. For each of the statuses 301, 302, 303, 307 and 308
// it starts a server that redirects every request to another origin and calls send, which makes
// one credentialed request to it through the client under test. The other origin differs from the
// first in its port (both on 127.0.0.1), in its host (127.0.0.2, on the same port; left out with a
// log line when the machine cannot bind 127.0.0.2, see HasOtherLoopbackHost), or in its scheme
// (https to http, on the same host and port). The test fails when the second server receives the
// secret anywhere in the request (URL, header, cookie, basic authentication or body), and when
// send never reaches the first server, which would make the check pass for nothing. What send
// returns is ignored: a client that refuses the redirect may report an error or the 3xx reply.
func CrossOriginRedirects(t testing.TB, send func(ctx context.Context, p RedirectProbe) error) {
	t.Helper()
	for _, status := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		for _, s := range redirectScenarios {
			probeCrossOrigin(t, status, s, send)
		}
	}
}

// HasOtherLoopbackHost reports whether the machine can listen on 127.0.0.2, which
// CrossOriginRedirects needs for its other-host case.
func HasOtherLoopbackHost() bool {
	l, err := net.Listen("tcp", "127.0.0.2:0")
	if err != nil {
		return false
	}
	l.Close()
	return true
}

type redirectScenario struct {
	name  string
	start func(t testing.TB, redirect func(w http.ResponseWriter, r *http.Request, target string), sink http.Handler) (probe RedirectProbe, stop func(), ok bool)
}

var redirectScenarios = []redirectScenario{
	{"another port", startOtherPort},
	{"another host, same port", startOtherHost},
	{"https to http, same host and port", startSchemeChange},
}

func probeCrossOrigin(t testing.TB, status int, s redirectScenario, send func(ctx context.Context, p RedirectProbe) error) {
	t.Helper()
	sink := &redirectSink{}
	var redirected atomic.Int32
	redirect := func(w http.ResponseWriter, r *http.Request, target string) {
		_, _ = io.Copy(io.Discard, r.Body)
		redirected.Add(1)
		http.Redirect(w, r, target, status)
	}
	probe, stop, ok := s.start(t, redirect, sink)
	if !ok {
		return
	}
	defer stop()
	probe.Secret = RedirectSecret
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = send(ctx, probe)
	if redirected.Load() == 0 {
		t.Errorf("redirect %d, %s: the request never reached the redirecting server", status, s.name)
	}
	for _, leak := range sink.leaks() {
		t.Errorf("redirect %d, %s: the credential reached another origin, in %s", status, s.name, leak)
	}
}

func startOtherPort(t testing.TB, redirect func(http.ResponseWriter, *http.Request, string), sink http.Handler) (RedirectProbe, func(), bool) {
	second := httptest.NewServer(sink)
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirect(w, r, second.URL+r.URL.RequestURI())
	}))
	return RedirectProbe{URL: first.URL}, func() { first.Close(); second.Close() }, true
}

func startOtherHost(t testing.TB, redirect func(http.ResponseWriter, *http.Request, string), sink http.Handler) (RedirectProbe, func(), bool) {
	t.Helper()
	var first, second net.Listener
	var err error
	for range 50 {
		if first, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			break
		}
		port := first.Addr().(*net.TCPAddr).Port
		if second, err = net.Listen("tcp", net.JoinHostPort("127.0.0.2", strconv.Itoa(port))); err == nil {
			break
		}
		first.Close()
		first = nil
	}
	if first == nil || second == nil {
		t.Logf("skipping the redirect to another host on the same port: cannot listen on 127.0.0.2 with the first server's port: %v", err)
		return RedirectProbe{}, nil, false
	}
	target := "http://" + second.Addr().String()
	firstSrv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirect(w, r, target+r.URL.RequestURI())
	}))
	secondSrv := httptest.NewUnstartedServer(sink)
	firstSrv.Listener.Close()
	secondSrv.Listener.Close()
	firstSrv.Listener, secondSrv.Listener = first, second
	firstSrv.Start()
	secondSrv.Start()
	return RedirectProbe{URL: firstSrv.URL}, func() { firstSrv.Close(); secondSrv.Close() }, true
}

func startSchemeChange(t testing.TB, redirect func(http.ResponseWriter, *http.Request, string), sink http.Handler) (RedirectProbe, func(), bool) {
	t.Helper()
	cert := httptest.NewUnstartedServer(http.NotFoundHandler())
	cert.StartTLS()
	pair, roots := cert.TLS.Certificates[0], x509.NewCertPool()
	roots.AddCert(cert.Certificate())
	cert.Close()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS != nil {
			redirect(w, r, "http://"+r.Host+r.URL.RequestURI())
			return
		}
		sink.ServeHTTP(w, r)
	})
	plain, secure := newConnQueue(l.Addr()), newConnQueue(l.Addr())
	plainSrv, secureSrv := &http.Server{Handler: handler}, &http.Server{Handler: handler}
	go func() { _ = plainSrv.Serve(plain) }()
	go func() {
		_ = secureSrv.Serve(tls.NewListener(secure, &tls.Config{Certificates: []tls.Certificate{pair}}))
	}()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
				br := bufio.NewReader(c)
				first, err := br.Peek(1)
				if err != nil {
					c.Close()
					return
				}
				_ = c.SetReadDeadline(time.Time{})
				queue := plain
				if first[0] == 0x16 {
					queue = secure
				}
				queue.put(&bufferedConn{Conn: c, r: br})
			}()
		}
	}()
	stop := func() {
		l.Close()
		plainSrv.Close()
		secureSrv.Close()
	}
	return RedirectProbe{URL: "https://" + l.Addr().String(), RootCAs: roots}, stop, true
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.r.Read(p) }

type connQueue struct {
	addr net.Addr
	ch   chan net.Conn
	done chan struct{}
	once sync.Once
}

func newConnQueue(addr net.Addr) *connQueue {
	return &connQueue{addr: addr, ch: make(chan net.Conn), done: make(chan struct{})}
}

func (q *connQueue) put(c net.Conn) {
	select {
	case q.ch <- c:
	case <-q.done:
		c.Close()
	}
}

func (q *connQueue) Accept() (net.Conn, error) {
	select {
	case c := <-q.ch:
		return c, nil
	case <-q.done:
		return nil, net.ErrClosed
	}
}

func (q *connQueue) Close() error {
	q.once.Do(func() { close(q.done) })
	return nil
}

func (q *connQueue) Addr() net.Addr { return q.addr }

type redirectSink struct {
	mu   sync.Mutex
	seen []string
}

func (s *redirectSink) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	var found []string
	if strings.Contains(r.URL.String(), RedirectSecret) {
		found = append(found, "the URL")
	}
	for name, values := range r.Header {
		for _, v := range values {
			if strings.Contains(v, RedirectSecret) {
				found = append(found, "the "+name+" header")
			}
		}
	}
	if user, pass, ok := r.BasicAuth(); ok && strings.Contains(user+pass, RedirectSecret) {
		found = append(found, "basic authentication")
	}
	if strings.Contains(string(body), RedirectSecret) {
		found = append(found, "the body")
	}
	s.mu.Lock()
	s.seen = append(s.seen, found...)
	s.mu.Unlock()
}

func (s *redirectSink) leaks() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.seen...)
}
