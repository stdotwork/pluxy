package sdk

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/protocol"
)

type streamServer struct {
	*httptest.Server
	started chan struct{}
	reply   chan struct{}
	finish  chan struct{}

	mu    sync.Mutex
	conns map[string]net.Conn
	order []string
	dials int
}

func startStreamServer(t *testing.T, configure func(*httptest.Server)) *streamServer {
	t.Helper()
	s := &streamServer{started: make(chan struct{}, 1000), finish: make(chan struct{}), conns: map[string]net.Conn{}}
	s.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.order = append(s.order, r.RemoteAddr)
		reply := s.reply
		s.mu.Unlock()
		s.started <- struct{}{}
		if reply != nil {
			select {
			case <-reply:
			case <-r.Context().Done():
				return
			}
		}
		if r.URL.Path == "/echo" {
			io.Copy(w, r.Body)
			return
		}
		if r.URL.Path == "/empty" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		io.WriteString(w, "first")
		w.(http.Flusher).Flush()
		if r.URL.Path == "/short" {
			return
		}
		select {
		case <-s.finish:
		case <-r.Context().Done():
		}
	}))
	s.EnableHTTP2 = true
	s.Config.ConnState = func(c net.Conn, state http.ConnState) {
		s.mu.Lock()
		defer s.mu.Unlock()
		switch state {
		case http.StateNew:
			s.dials++
			s.conns[c.RemoteAddr().String()] = c
		case http.StateClosed:
			delete(s.conns, c.RemoteAddr().String())
		}
	}
	if configure != nil {
		configure(s.Server)
	}
	s.StartTLS()
	t.Cleanup(s.Close)
	t.Cleanup(sync.OnceFunc(func() { close(s.finish) }))
	return s
}

func (s *streamServer) transport(t *testing.T) upstreamTransport {
	t.Helper()
	base := s.Client().Transport.(*http.Transport).Clone()
	base.ForceAttemptHTTP2 = true
	up := Upstream(base).(upstreamTransport)
	t.Cleanup(up.CloseIdleConnections)
	return up
}

func (s *streamServer) usedBy(from int) map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	used := map[string]int{}
	for _, addr := range s.order[from:] {
		used[addr]++
	}
	return used
}

func spreadLoad(up upstreamTransport) []int {
	up.direct.mu.Lock()
	defer up.direct.mu.Unlock()
	for _, load := range up.direct.origins {
		return slices.Clone(load.running[:])
	}
	return nil
}

func getStream(t *testing.T, ctx context.Context, up upstreamTransport, url string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := up.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func warmUp(t *testing.T, up upstreamTransport, url string) {
	t.Helper()
	resp := getStream(t, t.Context(), up, url+"/short")
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
}

func openStreams(t *testing.T, up upstreamTransport, url string, n int) []*http.Response {
	t.Helper()
	var resps []*http.Response
	for range n {
		resp := getStream(t, t.Context(), up, url)
		t.Cleanup(func() { resp.Body.Close() })
		resps = append(resps, resp)
	}
	return resps
}

func TestSpreadPick(t *testing.T) {
	full := [maxOriginConns]int{}
	for i := range full {
		full[i] = busyRequests
	}
	uneven := full
	uneven[3]--
	for name, c := range map[string]struct {
		load originLoad
		want int
	}{
		"HTTP version not known":                    {originLoad{running: [maxOriginConns]int{100}}, 0},
		"nothing running":                           {originLoad{http2: true}, 0},
		"one below the limit":                       {originLoad{http2: true, running: [maxOriginConns]int{busyRequests - 1}}, 0},
		"at the limit":                              {originLoad{http2: true, running: [maxOriginConns]int{busyRequests}}, 1},
		"the less busy of two":                      {originLoad{http2: true, running: [maxOriginConns]int{4, 6}}, 0},
		"few running, though two are open":          {originLoad{http2: true, running: [maxOriginConns]int{4, 0}}, 0},
		"few running, though the first is busiest":  {originLoad{http2: true, running: [maxOriginConns]int{5, 1}}, 0},
		"every connection full":                     {originLoad{http2: true, running: full}, 0},
		"every connection full but one of the last": {originLoad{http2: true, running: uneven}, 3},
	} {
		for i, n := range c.load.running {
			c.load.open[i] = n > 0
		}
		if got := c.load.pick(); got != c.want {
			t.Errorf("%s: pick() = %d, want %d", name, got, c.want)
		}
	}
}

func TestSpreadSendsOneRequestToAConnectionBeingOpened(t *testing.T) {
	s := &spreadTransport{base: &http.Transport{}}
	first := s.start("https://host:443")
	first.opened(true)
	for range busyRequests - 1 {
		s.start("https://host:443")
	}
	opener := s.start("https://host:443")
	if opener.conn != 1 {
		t.Fatalf("request %d went to connection %d, want 1", busyRequests+1, opener.conn)
	}
	if next := s.start("https://host:443"); next.conn != 0 {
		t.Errorf("while connection 1 was being opened a request went to %d, want 0", next.conn)
	}
	opener.opened(true)
	if next := s.start("https://host:443"); next.conn != 1 {
		t.Errorf("once connection 1 was open a request went to %d, want 1", next.conn)
	}
	failed := s.start("https://other:443")
	failed.opened(true)
	for range busyRequests - 1 {
		s.start("https://other:443")
	}
	s.start("https://other:443").end()
	if retry := s.start("https://other:443"); retry.conn != 1 {
		t.Errorf("after a connection could not be opened the next request went to %d, want 1", retry.conn)
	}
}

func TestSpreadOpensAnotherConnectionOnlyWhenBusy(t *testing.T) {
	s := startStreamServer(t, nil)
	up := s.transport(t)
	warmUp(t, up, s.URL)

	resps := openStreams(t, up, s.URL, busyRequests)
	if used := s.usedBy(0); len(used) != 1 {
		t.Fatalf("%d running requests used %d connections, want 1", busyRequests, len(used))
	}
	resps = append(resps, openStreams(t, up, s.URL, 1)...)
	if used := s.usedBy(0); len(used) != 2 {
		t.Fatalf("%d running requests used %d connections, want 2", len(resps), len(used))
	}
	resps = append(resps, openStreams(t, up, s.URL, 2*busyRequests*maxOriginConns-len(resps))...)
	used := s.usedBy(1)
	if len(used) != maxOriginConns {
		t.Fatalf("%d running requests used %d connections, want %d", len(resps), len(used), maxOriginConns)
	}
	for addr, n := range used {
		if n != 2*busyRequests {
			t.Errorf("connection %s carries %d requests, want %d", addr, n, 2*busyRequests)
		}
	}

	for _, resp := range resps {
		resp.Body.Close()
	}
	if got := spreadLoad(up); slices.Max(got) != 0 {
		t.Fatalf("running requests after all ended = %v", got)
	}
	before := len(s.order)
	openStreams(t, up, s.URL, busyRequests)
	if used := s.usedBy(before); len(used) != 1 {
		t.Errorf("after a quiet time %d requests used %d connections, want 1", busyRequests, len(used))
	}
}

func TestSpreadLearnsHTTP2BeforeTheFirstReply(t *testing.T) {
	s := startStreamServer(t, nil)
	s.reply = make(chan struct{})
	up := s.transport(t)
	var done sync.WaitGroup
	defer done.Wait()
	defer close(s.reply)
	for range busyRequests + 1 {
		done.Go(func() {
			req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, s.URL+"/short", nil)
			resp, err := up.RoundTrip(req)
			if err != nil {
				t.Error(err)
				return
			}
			resp.Body.Close()
		})
		<-s.started
	}
	if used := s.usedBy(0); len(used) != 2 {
		t.Errorf("%d requests still waiting for a reply used %d connections, want 2", busyRequests+1, len(used))
	}
}

func TestSpreadCountsARequestUntilItsBodyEnds(t *testing.T) {
	s := startStreamServer(t, nil)
	up := s.transport(t)
	running := func(want int, when string) {
		t.Helper()
		got := 0
		for _, n := range spreadLoad(up) {
			got += n
		}
		if got != want {
			t.Errorf("%s: %d requests counted as running, want %d", when, got, want)
		}
	}

	resp := getStream(t, t.Context(), up, s.URL+"/short")
	running(1, "body not read")
	io.Copy(io.Discard, resp.Body)
	running(0, "body read to its end")
	resp.Body.Close()
	resp.Body.Close()
	running(0, "body closed twice")

	getStream(t, t.Context(), up, s.URL+"/empty").Body.Close()
	running(0, "reply without a body closed")

	ctx, cancel := context.WithCancel(t.Context())
	resp = getStream(t, ctx, up, s.URL)
	running(1, "stream open")
	cancel()
	if _, err := io.Copy(io.Discard, resp.Body); !errors.Is(err, context.Canceled) {
		t.Errorf("reading a cancelled stream: %v", err)
	}
	running(0, "stream cancelled")

	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
	if _, err := up.RoundTrip(req); err == nil {
		t.Error("a cancelled request succeeded")
	}
	running(0, "request failed")
}

func TestSpreadDropsADeadConnection(t *testing.T) {
	s := startStreamServer(t, nil)
	up := s.transport(t)
	warmUp(t, up, s.URL)
	resps := openStreams(t, up, s.URL, busyRequests+1)
	first := s.order[0]
	s.mu.Lock()
	s.conns[first].Close()
	s.mu.Unlock()
	for _, resp := range resps[:busyRequests] {
		if _, err := io.Copy(io.Discard, resp.Body); err == nil {
			t.Fatal("a stream outlived its connection")
		}
	}
	if got := spreadLoad(up); got[0] != 0 || got[1] != 1 {
		t.Fatalf("running requests after one connection died = %v, want only the one on the second", got)
	}
	before := len(s.order)
	openStreams(t, up, s.URL, 2*busyRequests-1)
	used := s.usedBy(before)
	if used[first] != 0 || len(used) != 2 {
		t.Errorf("requests after connection %s died went to %v, want two others", first, used)
	}
}

func TestSpreadFallsBackWhenAnotherConnectionIsRefused(t *testing.T) {
	s := startStreamServer(t, nil)
	up := s.transport(t)
	var dials atomic.Int64
	up.base.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if dials.Add(1) > 1 {
			return nil, errors.New("too many connections")
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	warmUp(t, up, s.URL)
	openStreams(t, up, s.URL, busyRequests)
	for range 3 {
		body := &closeCounter{Reader: strings.NewReader("turn")}
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, s.URL+"/echo", body)
		resp, err := up.RoundTrip(req)
		if err != nil {
			t.Fatalf("a request failed though an open connection could take it: %v", err)
		}
		got, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(got) != "turn" || body.closed.Load() == 0 {
			t.Errorf("the server got %q and the body was closed %d times", got, body.closed.Load())
		}
	}
	if got := dials.Load(); got != 2 {
		t.Errorf("%d connections were tried, want one refusal to stop more for a while", got)
	}
	up.direct.origins[originKey(mustParse(t, s.URL))].allowedUntil = time.Now()
	resp := getStream(t, t.Context(), up, s.URL+"/short")
	resp.Body.Close()
	if got := dials.Load(); got != 3 {
		t.Errorf("%d connections were tried after the pause, want 3", got)
	}
	if got := spreadLoad(up); got[0] != busyRequests || slices.Max(got[1:]) != 0 {
		t.Errorf("running requests = %v, want %d on the first connection", got, busyRequests)
	}
}

func TestSpreadClosesTheBodyOfARequestCancelledBeforeItsConnection(t *testing.T) {
	s := startStreamServer(t, nil)
	up := s.transport(t)
	ctx, cancel := context.WithCancel(t.Context())
	var dials atomic.Int64
	up.base.DialContext = func(dialCtx context.Context, network, addr string) (net.Conn, error) {
		if dials.Add(1) > 1 {
			cancel()
			<-dialCtx.Done()
			return nil, dialCtx.Err()
		}
		return (&net.Dialer{}).DialContext(dialCtx, network, addr)
	}
	warmUp(t, up, s.URL)
	openStreams(t, up, s.URL, busyRequests)
	body := &closeCounter{Reader: strings.NewReader("turn")}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, s.URL+"/echo", body)
	if _, err := up.RoundTrip(req); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want the cancellation", err)
	}
	if body.closed.Load() == 0 {
		t.Error("the request body was not closed")
	}
}

type closeCounter struct {
	io.Reader
	closed atomic.Int64
}

func (c *closeCounter) Close() error {
	c.closed.Add(1)
	return nil
}

func mustParse(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestSpreadLeavesHTTP1Alone(t *testing.T) {
	s := startStreamServer(t, func(srv *httptest.Server) { srv.EnableHTTP2 = false })
	up := s.transport(t)
	const n = 2 * busyRequests
	for _, resp := range openStreams(t, up, s.URL, n) {
		if _, wrapped := resp.Body.(*runningBody); wrapped {
			t.Fatal("an HTTP/1.1 reply's body is counted")
		}
	}
	if used := s.usedBy(0); len(used) != n {
		t.Errorf("%d HTTP/1.1 requests used %d connections, want one each", n, len(used))
	}
	if len(up.direct.extra) != 0 {
		t.Errorf("HTTP/1.1 requests made %d extra transports", len(up.direct.extra))
	}
}

func TestSpreadKeepsTheServersStreamLimit(t *testing.T) {
	const limit = 3
	s := startStreamServer(t, func(srv *httptest.Server) {
		srv.Config.HTTP2 = &http.HTTP2Config{MaxConcurrentStreams: limit}
	})
	up := s.transport(t)
	warmUp(t, up, s.URL)
	openStreams(t, up, s.URL, 3*busyRequests)
	for addr, n := range s.usedBy(1) {
		if n > limit {
			t.Errorf("connection %s carries %d requests, over the server's limit of %d", addr, n, limit)
		}
	}
}

func TestSpreadOnlyDirectSharedRequests(t *testing.T) {
	for name, tune := range map[string]func(*http.Transport){
		"MaxConnsPerHost":   func(t *http.Transport) { t.MaxConnsPerHost = 1 },
		"DisableKeepAlives": func(t *http.Transport) { t.DisableKeepAlives = true },
	} {
		t.Run(name, func(t *testing.T) {
			s := startStreamServer(t, nil)
			up := s.transport(t)
			tune(up.base)
			warmUp(t, up, s.URL)
			openStreams(t, up, s.URL, busyRequests+1)
			if up.direct.extra != nil || up.direct.origins != nil {
				t.Error("a transport with its own connection rule was spread")
			}
		})
	}
	t.Run("proxy and tracked", func(t *testing.T) {
		s := startStreamServer(t, nil)
		up := s.transport(t)
		proxied, err := up.transport("http://127.0.0.1:1")
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := proxied.(*http.Transport); !ok {
			t.Errorf("a proxied request goes through %T, want the proxy's own transport", proxied)
		}
		ctx, _ := TrackSendContext(t.Context())
		resp := getStream(t, ctx, up, s.URL+"/short")
		resp.Body.Close()
		if up.direct.origins != nil {
			t.Error("a tracked request was counted")
		}
	})
}

func TestSpreadExtraConnectionsCloseWhenIdle(t *testing.T) {
	for _, c := range []struct{ base, want time.Duration }{
		{0, extraIdleTimeout}, {10 * time.Minute, extraIdleTimeout}, {time.Second, time.Second},
	} {
		s := &spreadTransport{base: &http.Transport{IdleConnTimeout: c.base}}
		if got := s.transport(1).IdleConnTimeout; got != c.want {
			t.Errorf("base IdleConnTimeout %v: an extra connection's is %v, want %v", c.base, got, c.want)
		}
	}

	s := startStreamServer(t, nil)
	up := s.transport(t)
	warmUp(t, up, s.URL)
	for _, resp := range openStreams(t, up, s.URL, 2*busyRequests) {
		resp.Body.Close()
	}
	(&http.Client{Transport: up}).CloseIdleConnections()
	deadline := time.Now().Add(10 * time.Second)
	for {
		s.mu.Lock()
		left := len(s.conns)
		s.mu.Unlock()
		if left == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d connections still open after CloseIdleConnections", left)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSpreadForgetsQuietOrigins(t *testing.T) {
	s := &spreadTransport{base: &http.Transport{}}
	busy := s.start("https://busy:443")
	for i := range 10 * maxQuietOrigins {
		s.start(fmt.Sprintf("https://host-%d:443", i)).end()
	}
	if len(s.origins) > maxQuietOrigins+1 {
		t.Errorf("%d origins kept, want at most %d", len(s.origins), maxQuietOrigins+1)
	}
	if s.origins["https://busy:443"] != busy.load {
		t.Error("an origin with a running request was forgotten")
	}
}

func TestSpreadConcurrentRequests(t *testing.T) {
	s := startStreamServer(t, nil)
	up := s.transport(t)
	ctx := context.WithValue(t.Context(), upstreamInfoKey{}, Info{Operation: protocol.OpGenerate})
	var done sync.WaitGroup
	for range 40 {
		done.Go(func() {
			for range 10 {
				req, _ := http.NewRequestWithContext(ctx, http.MethodPost, s.URL+"/short", strings.NewReader("{}"))
				resp, err := up.RoundTrip(req)
				if err != nil {
					t.Error(err)
					return
				}
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
			}
		})
	}
	done.Wait()
	if got := spreadLoad(up); slices.Max(got) != 0 || slices.Min(got) != 0 {
		t.Errorf("running requests after all ended = %v", got)
	}
}
