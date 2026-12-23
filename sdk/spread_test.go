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
		if r.URL.Path == "/upload" {
			select {
			case <-s.finish:
			case <-r.Context().Done():
			}
			return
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
	s.Config.HTTP2 = &http.HTTP2Config{MaxReceiveBufferPerConnection: 64 << 20, MaxReceiveBufferPerStream: 64 << 10}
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
		return slices.Clone(load.uploading[:])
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

func startUploads(s *spreadTransport, n int) (conns []int) {
	for range n {
		run := s.start("https://host:443")
		run.opened(true)
		conns = append(conns, run.conn)
	}
	return conns
}

func TestSpreadKeepsOneConnectionWhileUploadsFinish(t *testing.T) {
	s := &spreadTransport{base: &http.Transport{}}
	for range 100 {
		run := s.start("https://host:443")
		run.opened(true)
		run.sent()
		if run.conn != 0 {
			t.Fatalf("a request went to connection %d though every upload before it had finished", run.conn)
		}
	}
	if got := startUploads(s, busyUploads); slices.Max(got) != 0 {
		t.Errorf("%d unfinished uploads used connections %v, want only 0", busyUploads, got)
	}
}

func TestSpreadOpensConnectionsAsUploadsPileUp(t *testing.T) {
	s := &spreadTransport{base: &http.Transport{}}
	startUploads(s, busyUploads*maxOriginConns)
	load := s.origins["https://host:443"]
	for i, n := range load.uploading {
		if n != busyUploads {
			t.Errorf("connection %d has %d unfinished uploads, want %d", i, n, busyUploads)
		}
	}
	if got := startUploads(s, maxOriginConns); slices.Max(load.uploading[:]) != busyUploads+1 {
		t.Errorf("past the last connection requests went to %v, want one each", got)
	}
}

func TestSpreadGoesBackToOneConnection(t *testing.T) {
	s := &spreadTransport{base: &http.Transport{}}
	var runs []*spreadRun
	for range busyUploads + 1 {
		run := s.start("https://host:443")
		run.opened(true)
		runs = append(runs, run)
	}
	for _, run := range runs {
		run.sent()
	}
	used := map[int]bool{}
	next := func() int {
		run := s.start("https://host:443")
		run.opened(true)
		run.sent()
		return run.conn
	}
	for range 4 {
		used[next()] = true
	}
	if len(used) != 2 {
		t.Errorf("just after uploads piled up requests used %d connections, want both open ones", len(used))
	}
	load := s.origins["https://host:443"]
	load.lastBusy = time.Now().Add(-busyMemory - time.Second)
	for range 4 {
		if conn := next(); conn != 0 {
			t.Errorf("%v after uploads last piled up a request went to connection %d, want 0", busyMemory, conn)
		}
	}
}
func TestSpreadSendsOneRequestToAConnectionBeingOpened(t *testing.T) {
	s := &spreadTransport{base: &http.Transport{}}
	startUploads(s, busyUploads)
	opener := s.start("https://host:443")
	if opener.conn != 1 {
		t.Fatalf("with %d unfinished uploads a request went to connection %d, want 1", busyUploads, opener.conn)
	}
	if next := s.start("https://host:443"); next.conn != 0 {
		t.Errorf("while connection 1 was being opened a request went to %d, want 0", next.conn)
	}
	opener.opened(true)
	if next := s.start("https://host:443"); next.conn != 1 {
		t.Errorf("once connection 1 was open a request went to %d, want 1", next.conn)
	}
}
func pileUp(t *testing.T, s *streamServer, up upstreamTransport, n int) {
	t.Helper()
	for len(s.started) > 0 {
		<-s.started
	}
	ctx, cancel := context.WithCancel(t.Context())
	var done sync.WaitGroup
	t.Cleanup(done.Wait)
	t.Cleanup(cancel)
	for range n {
		done.Go(func() {
			req, _ := http.NewRequestWithContext(ctx, http.MethodPost, s.URL+"/upload", strings.NewReader(strings.Repeat("x", 1<<20)))
			if resp, err := up.RoundTrip(req); err == nil {
				resp.Body.Close()
			}
		})
		<-s.started
	}
}

func TestSpreadRunningRepliesShareOneConnection(t *testing.T) {
	s := startStreamServer(t, nil)
	up := s.transport(t)
	openStreams(t, up, s.URL, 40)
	if used := s.usedBy(0); len(used) != 1 {
		t.Errorf("40 running replies used %d connections, want 1", len(used))
	}
}

func TestSpreadUnfinishedUploadsUseMoreConnections(t *testing.T) {
	s := startStreamServer(t, nil)
	up := s.transport(t)
	warmUp(t, up, s.URL)
	pileUp(t, s, up, busyUploads+1)
	if used := s.usedBy(0); len(used) != 2 {
		t.Errorf("%d unfinished uploads used %d connections, want 2", busyUploads+1, len(used))
	}
}
func TestSpreadCountsARequestUntilItIsSent(t *testing.T) {
	s := startStreamServer(t, nil)
	up := s.transport(t)
	none := func(when string) {
		t.Helper()
		if got := spreadLoad(up); slices.Max(got) != 0 || slices.Min(got) != 0 {
			t.Errorf("%s: unfinished uploads = %v, want none", when, got)
		}
	}
	resp := getStream(t, t.Context(), up, s.URL)
	none("reply running")
	resp.Body.Close()
	none("reply closed")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
	if _, err := up.RoundTrip(req); err == nil {
		t.Error("a cancelled request succeeded")
	}
	none("request failed")
}
func TestSpreadDropsADeadConnection(t *testing.T) {
	s := startStreamServer(t, nil)
	up := s.transport(t)
	warmUp(t, up, s.URL)
	pileUp(t, s, up, busyUploads+1)
	s.mu.Lock()
	first := s.order[0]
	s.conns[first].Close()
	before := len(s.order)
	s.mu.Unlock()
	deadline := time.Now().Add(10 * time.Second)
	for slices.Max(spreadLoad(up)) > 1 {
		if time.Now().After(deadline) {
			t.Fatalf("unfinished uploads after their connection died = %v", spreadLoad(up))
		}
		time.Sleep(5 * time.Millisecond)
	}
	openStreams(t, up, s.URL, 4)
	if used := s.usedBy(before); used[first] != 0 {
		t.Errorf("%d requests went to the dead connection", used[first])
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
	pileUp(t, s, up, busyUploads)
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
	if got := spreadLoad(up); got[0] != busyUploads || slices.Max(got[1:]) != 0 {
		t.Errorf("unfinished uploads = %v, want %d on the first connection", got, busyUploads)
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
	pileUp(t, s, up, busyUploads)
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
	const n = 2 * busyUploads
	pileUp(t, s, up, n)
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
		srv.Config.HTTP2.MaxConcurrentStreams = limit
	})
	up := s.transport(t)
	warmUp(t, up, s.URL)
	pileUp(t, s, up, 3*busyUploads)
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
			openStreams(t, up, s.URL, busyUploads+1)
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
	t.Run("uploads", func(t *testing.T) { pileUp(t, s, up, 2*busyUploads) })
	deadline := time.Now().Add(10 * time.Second)
	for {
		(&http.Client{Transport: up}).CloseIdleConnections()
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
		s.start(fmt.Sprintf("https://host-%d:443", i)).sent()
	}
	if len(s.origins) > maxQuietOrigins+1 {
		t.Errorf("%d origins kept, want at most %d", len(s.origins), maxQuietOrigins+1)
	}
	if s.origins["https://busy:443"] != busy.load {
		t.Error("an origin with an unfinished upload was forgotten")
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
		t.Errorf("unfinished uploads after all ended = %v", got)
	}
}
