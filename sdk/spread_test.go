package sdk

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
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
	seen  map[string]int
}

func startStreamServer(t *testing.T, configure func(*httptest.Server)) *streamServer {
	t.Helper()
	s := &streamServer{started: make(chan struct{}, 1000), finish: make(chan struct{}), conns: map[string]net.Conn{}, seen: map[string]int{}}
	s.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.order = append(s.order, r.RemoteAddr)
		s.seen[r.URL.RawQuery]++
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
		if r.URL.Path == "/switch" {
			w.Header().Set("Connection", "Upgrade")
			w.Header().Set("Upgrade", "echo")
			w.WriteHeader(http.StatusSwitchingProtocols)
			c, rw, err := w.(http.Hijacker).Hijack()
			if err != nil {
				return
			}
			defer c.Close()
			io.CopyN(c, rw, 4)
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
	up.proxies.direct.mu.Lock()
	defer up.proxies.direct.mu.Unlock()
	for _, load := range up.proxies.direct.origins {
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

func (s *spreadTransport) passTime(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, load := range s.origins {
		for run := range load.runs {
			run.connected = run.connected.Add(-d)
		}
	}
}

func TestSpreadKeepsOneConnectionUnlessUploadsAreStuck(t *testing.T) {
	s := &spreadTransport{base: &http.Transport{}}
	if got := startUploads(s, 40); slices.Max(got) != 0 {
		t.Errorf("40 uploads that just began used connections %v, want only 0", got)
	}
	one := &spreadTransport{base: &http.Transport{}}
	startUploads(one, stuckUploads-1)
	one.passTime(2 * stuckAfter)
	if got := startUploads(one, 1); got[0] != 0 {
		t.Errorf("with %d stuck uploads a request went to connection %d, want 0", stuckUploads-1, got[0])
	}
}

func TestSpreadOpensConnectionsWhileUploadsStayStuck(t *testing.T) {
	s := &spreadTransport{base: &http.Transport{}}
	most := 0
	for range 10 * maxOriginConns {
		most = max(most, slices.Max(startUploads(s, stuckUploads)))
		s.passTime(2 * stuckAfter)
	}
	if most != maxOriginConns-1 {
		t.Errorf("the last connection used is %d, want %d", most, maxOriginConns-1)
	}
	load := s.origins["https://host:443"]
	if low, high := slices.Min(load.uploading[:]), slices.Max(load.uploading[:]); high-low > stuckUploads {
		t.Errorf("unfinished uploads per connection = %v, want them spread evenly", load.uploading)
	}
}

func TestSpreadWaitsLongerOnASlowLink(t *testing.T) {
	for _, c := range []struct{ handshake, stuck time.Duration }{
		{0, stuckAfter},
		{10 * time.Millisecond, stuckAfter},
		{150 * time.Millisecond, 1200 * time.Millisecond},
		{time.Minute, mostPatience},
	} {
		s := &spreadTransport{base: &http.Transport{}}
		run := s.start("https://host:443")
		if c.handshake > 0 {
			run.shookHands(c.handshake)
			run.shookHands(c.handshake + time.Second)
		}
		run.opened(true)
		startUploads(s, stuckUploads-1)
		s.passTime(c.stuck - 200*time.Millisecond)
		if got := startUploads(s, 1); got[0] != 0 {
			t.Errorf("handshake %v: another connection opened before %v", c.handshake, c.stuck)
		}
		s.passTime(300 * time.Millisecond)
		if got := startUploads(s, 1); got[0] != 1 {
			t.Errorf("handshake %v: no other connection after %v", c.handshake, c.stuck)
		}
	}
}

func TestSpreadForgetsAnOldHandshake(t *testing.T) {
	s := &spreadTransport{base: &http.Transport{}}
	run := s.start("https://host:443")
	run.shookHands(20 * time.Millisecond)
	run.shookHands(200 * time.Millisecond)
	if got := run.load.handshake; got != 20*time.Millisecond {
		t.Errorf("handshake = %v, want the fastest, 20ms", got)
	}
	run.load.handshakeAt = time.Now().Add(-handshakeMemory - time.Second)
	run.shookHands(200 * time.Millisecond)
	if got := run.load.handshake; got != 200*time.Millisecond {
		t.Errorf("handshake = %v once the fastest was over %v old, want the new one, 200ms", got, handshakeMemory)
	}
}

func TestSpreadGoesBackToOneConnection(t *testing.T) {
	s := &spreadTransport{base: &http.Transport{}}
	var runs []*spreadRun
	for range stuckUploads + 1 {
		run := s.start("https://host:443")
		run.opened(true)
		runs = append(runs, run)
		s.passTime(2 * stuckAfter)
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
		t.Errorf("just after uploads were stuck requests used %d connections, want both open ones", len(used))
	}
	load := s.origins["https://host:443"]
	load.lastBusy = time.Now().Add(-busyMemory - time.Second)
	for range 4 {
		if conn := next(); conn != 0 {
			t.Errorf("%v after uploads were last stuck a request went to connection %d, want 0", busyMemory, conn)
		}
	}
}
func TestSpreadTakesTurnsWithinOneClockTick(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &spreadTransport{base: &http.Transport{}}
		var runs []*spreadRun
		for range stuckUploads + 1 {
			run := s.start("https://host:443")
			run.opened(true)
			runs = append(runs, run)
			s.passTime(2 * stuckAfter)
		}
		for _, run := range runs {
			run.sent()
		}
		tick := time.Now()
		var conns []int
		for range 6 {
			run := s.start("https://host:443")
			run.opened(true)
			run.sent()
			conns = append(conns, run.conn)
		}
		if !time.Now().Equal(tick) {
			t.Fatal("the clock moved between the requests")
		}
		if want := []int{0, 1, 0, 1, 0, 1}; !slices.Equal(conns, want) {
			t.Errorf("requests within one clock tick went to connections %v, want them to take turns: %v", conns, want)
		}
	})
}

func TestSpreadSendsOneRequestToAConnectionBeingOpened(t *testing.T) {
	s := &spreadTransport{base: &http.Transport{}}
	startUploads(s, stuckUploads)
	s.passTime(2 * stuckAfter)
	opener := s.start("https://host:443")
	if opener.conn != 1 {
		t.Fatalf("with %d stuck uploads a request went to connection %d, want 1", stuckUploads, opener.conn)
	}
	if next := s.start("https://host:443"); next.conn != 0 {
		t.Errorf("while connection 1 was being opened a request went to %d, want 0", next.conn)
	}
	opener.opened(true)
	if next := s.start("https://host:443"); next.conn != 1 {
		t.Errorf("once connection 1 was open a request went to %d, want 1", next.conn)
	}
}
func pileUpStuck(t *testing.T, s *streamServer, up upstreamTransport, n int) {
	t.Helper()
	pileUp(t, s, up, n)
	up.proxies.direct.passTime(2 * stuckAfter)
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
	pileUpStuck(t, s, up, stuckUploads)
	pileUp(t, s, up, 1)
	if used := s.usedBy(0); len(used) != 2 {
		t.Errorf("after %d stuck uploads the next used %d connections in all, want 2", stuckUploads, len(used))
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
	pileUpStuck(t, s, up, stuckUploads)
	pileUp(t, s, up, 1)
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
	pileUpStuck(t, s, up, stuckUploads)
	for range 3 {
		s.mu.Lock()
		before := len(s.order)
		s.mu.Unlock()
		body := &closeCounter{Reader: strings.NewReader("turn")}
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, s.URL+"/echo", body)
		resp, err := up.RoundTrip(req)
		if err != nil {
			t.Fatalf("a request failed though an open connection could take it: %v", err)
		}
		got, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(got) != "turn" || body.closed.Load() != 1 {
			t.Errorf("the server got %q and the body was closed %d times, want once", got, body.closed.Load())
		}
		sent := 0
		for _, n := range s.usedBy(before) {
			sent += n
		}
		if sent != 1 {
			t.Errorf("the server got the request %d times, want once", sent)
		}
	}
	if got := dials.Load(); got != 2 {
		t.Errorf("%d connections were tried, want one refusal to stop more for a while", got)
	}
	up.proxies.direct.origins[originKey(mustParse(t, s.URL))].allowedUntil = time.Now()
	resp := getStream(t, t.Context(), up, s.URL+"/short")
	resp.Body.Close()
	if got := dials.Load(); got != 3 {
		t.Errorf("%d connections were tried after the pause, want 3", got)
	}
	if got := spreadLoad(up); got[0] != stuckUploads || slices.Max(got[1:]) != 0 {
		t.Errorf("unfinished uploads = %v, want %d on the first connection", got, stuckUploads)
	}
}

func TestSpreadGivesUpOnAConnectionThatHangs(t *testing.T) {
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { silent.Close() })
	for name, hang := range map[string]func(context.Context) (net.Conn, error){
		"connect": func(ctx context.Context) (net.Conn, error) {
			select {
			case <-ctx.Done():
			case <-t.Context().Done():
			}
			return nil, errors.New("connect timed out")
		},
		"handshake": func(ctx context.Context) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", silent.Addr().String())
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := startStreamServer(t, nil)
			up := s.transport(t)
			var dials atomic.Int64
			up.base.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				if dials.Add(1) > 1 {
					return hang(ctx)
				}
				return (&net.Dialer{}).DialContext(ctx, network, addr)
			}
			warmUp(t, up, s.URL)
			pileUpStuck(t, s, up, stuckUploads)
			for i, most := range []time.Duration{openAtLeast + 2*time.Second, time.Second} {
				s.mu.Lock()
				before := len(s.order)
				s.mu.Unlock()
				body := &closeCounter{Reader: strings.NewReader("turn")}
				req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, s.URL+"/echo", body)
				began := time.Now()
				resp, err := up.RoundTrip(req)
				if err != nil {
					t.Fatalf("request %d failed though an open connection could take it: %v", i+1, err)
				}
				got, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				if took := time.Since(began); took > most {
					t.Errorf("request %d took %v, want at most %v", i+1, took, most)
				}
				sent := 0
				for _, n := range s.usedBy(before) {
					sent += n
				}
				if string(got) != "turn" || sent != 1 || body.closed.Load() != 1 {
					t.Errorf("request %d: the server got %q %d times and the body was closed %d times, want once each", i+1, got, sent, body.closed.Load())
				}
			}
			if got := dials.Load(); got != 2 {
				t.Errorf("%d connections were tried, want no more after the one that hung", got)
			}
		})
	}
}

func TestSpreadKeepsARequestWhoseConnectionArrived(t *testing.T) {
	t.Parallel()
	s := startStreamServer(t, nil)
	up := s.transport(t)
	warmUp(t, up, s.URL)
	pileUpStuck(t, s, up, stuckUploads)
	resp := openStreams(t, up, s.URL, 1)[0]
	ended := make(chan error, 1)
	go func() {
		_, err := io.Copy(io.Discard, resp.Body)
		ended <- err
	}()
	select {
	case err := <-ended:
		t.Errorf("a reply on an extra connection ended: %v", err)
	case <-time.After(openAtLeast + 500*time.Millisecond):
	}
	if used := s.usedBy(0); len(used) != 2 {
		t.Errorf("requests used %d connections, want 2", len(used))
	}
}

func TestSpreadSendsOnceWhenTheConnectionAndTheLimitMeet(t *testing.T) {
	const tries = 300
	for _, http2 := range []bool{true, false} {
		s := startStreamServer(t, func(srv *httptest.Server) { srv.EnableHTTP2 = http2 })
		up := s.transport(t)
		opens := make([]time.Duration, 0, 20)
		attempt := func(id string, within time.Duration) (body *closeCounter, took time.Duration, unopened bool) {
			own := &http.Transport{TLSClientConfig: up.base.TLSClientConfig.Clone(), ForceAttemptHTTP2: true}
			defer own.CloseIdleConnections()
			run := up.proxies.direct.start("https://host:443")
			defer run.sent()
			run.transport = own
			body = &closeCounter{Reader: strings.NewReader("turn")}
			began := time.Now()
			ctx := onGotConn(t.Context(), func(httptrace.GotConnInfo) { took = time.Since(began) })
			req, _ := http.NewRequestWithContext(ctx, http.MethodPost, s.URL+"/echo?"+id, body)
			resp, err, unopened := run.openWith(req, within)
			if err == nil {
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
			}
			return body, took, unopened
		}
		for range cap(opens) {
			_, took, _ := attempt("timing", time.Minute)
			opens = append(opens, took)
		}
		slices.Sort(opens)
		low, high := opens[0]/2, opens[len(opens)-1]
		bodies, givenUp := map[string]*closeCounter{}, map[string]bool{}
		for i := range tries {
			id := fmt.Sprint(i)
			bodies[id], _, givenUp[id] = attempt(id, low+(high-low)*time.Duration(i)/tries)
		}
		time.Sleep(200 * time.Millisecond)
		s.mu.Lock()
		unsent := 0
		for id, body := range bodies {
			want := 1
			if givenUp[id] {
				want = 0
				unsent++
			}
			if got := s.seen[id]; got != want {
				t.Errorf("HTTP/2 %v: the server got request %s %d times, want %d", http2, id, got, want)
			}
			if got := body.closed.Load(); got != int64(want) {
				t.Errorf("HTTP/2 %v: the body of request %s was closed %d times, want %d", http2, id, got, want)
			}
		}
		s.mu.Unlock()
		t.Logf("HTTP/2 %v: %d of %d given up", http2, unsent, tries)
	}
}

func TestSpreadSendsNothingWhenTheConnectionArrivesBeforeTheCancel(t *testing.T) {
	for _, http2 := range []bool{true, false} {
		s := startStreamServer(t, func(srv *httptest.Server) { srv.EnableHTTP2 = http2 })
		up := s.transport(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		attempt := &connectionAttempt{cancel: cancel}
		attempt.state.Store(connectionGivenUp)
		req, _ := http.NewRequestWithContext(onGotConn(ctx, func(got httptrace.GotConnInfo) {
			if ctx.Err() != nil {
				t.Error("the context was cancelled before the connection arrived")
			}
			attempt.arrived(got.Conn)
		}), http.MethodGet, s.URL+"/short?late", nil)
		if resp, err := up.base.RoundTrip(req); err == nil {
			resp.Body.Close()
			t.Errorf("HTTP/2 %v: a request that was given up was answered", http2)
		}
		time.Sleep(50 * time.Millisecond)
		s.mu.Lock()
		if got := s.seen["late"]; got != 0 {
			t.Errorf("HTTP/2 %v: the server got a request that was given up %d times", http2, got)
		}
		s.mu.Unlock()
	}
}

func TestSpreadCountsReturnToZeroWhenAConnectionArrivesLate(t *testing.T) {
	const tries = 300
	for _, c := range []struct{ http2, body bool }{{true, true}, {true, false}, {false, true}, {false, false}} {
		s := startStreamServer(t, nil)
		up := s.transport(t)
		warmUp(t, up, s.URL)
		var protocols http.Protocols
		protocols.SetHTTP1(!c.http2)
		protocols.SetHTTP2(c.http2)
		connections := 0
		send := func(id string, within time.Duration) (body *closeCounter, took time.Duration) {
			own := up.base.Clone()
			own.Protocols = &protocols
			if !c.http2 {
				own.TLSClientConfig.NextProtos = []string{"http/1.1"}
			}
			defer own.CloseIdleConnections()
			run := up.proxies.direct.start(originKey(mustParse(t, s.URL)))
			up.proxies.direct.mu.Lock()
			run.load.uploading[run.conn]--
			run.load.uploading[1]++
			run.conn, run.transport = 1, own
			up.proxies.direct.mu.Unlock()
			began := time.Now()
			ctx := onGotConn(t.Context(), func(httptrace.GotConnInfo) {
				connections++
				took = time.Since(began)
			})
			req, _ := http.NewRequestWithContext(ctx, http.MethodPost, s.URL+"/echo?"+id, nil)
			if c.body {
				body = &closeCounter{Reader: strings.NewReader("turn")}
				req.Body = body
			}
			resp, err := run.roundTrip(req, within)
			run.sent()
			if err != nil {
				t.Errorf("%+v: request %s failed: %v", c, id, err)
				return body, took
			}
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			return body, took
		}
		opens := make([]time.Duration, 20)
		for i := range opens {
			_, opens[i] = send("timing", time.Minute)
		}
		slices.Sort(opens)
		low, high := opens[0]/2, opens[len(opens)-1]
		connections = 0
		for i := range tries {
			id := fmt.Sprint(i)
			body, _ := send(id, low+(high-low)*time.Duration(i)/tries)
			s.mu.Lock()
			if got := s.seen[id]; got != 1 {
				t.Errorf("%+v: the server got request %s %d times, want once", c, id, got)
			}
			s.mu.Unlock()
			if body != nil && body.closed.Load() != 1 {
				t.Errorf("%+v: the body of request %s was closed %d times, want once", c, id, body.closed.Load())
			}
		}
		time.Sleep(50 * time.Millisecond)
		if got := spreadLoad(up); slices.Max(got) != 0 || slices.Min(got) != 0 {
			t.Errorf("%+v: unfinished uploads after all ended = %v, want none", c, got)
		}
		t.Logf("%+v: %d of %d connections arrived after they were given up", c, connections-tries, tries)
	}
}

func TestSpreadIgnoresALateReportFromAGivenUpAttempt(t *testing.T) {
	s := startStreamServer(t, nil)
	up := s.transport(t)
	run := up.proxies.direct.start(originKey(mustParse(t, s.URL)))
	run.load.uploading[0]--
	run.load.uploading[1]++
	run.conn = 1
	var late *httptrace.ClientTrace
	run.transport = &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		late = httptrace.ContextClientTrace(ctx)
		return nil, errors.New("refused")
	}}
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, s.URL, nil)
	if _, _, unopened := run.openWith(req, time.Minute); !unopened {
		t.Fatal("a refused connection was reported as open")
	}
	run.refused()
	late.WroteRequest(httptrace.WroteRequestInfo{Err: net.ErrClosed})
	if got := spreadLoad(up); got[0] != 1 || got[1] != 0 {
		t.Errorf("after a late report unfinished uploads = %v, want the one on the first connection", got)
	}
	run.sent()
	if got := spreadLoad(up); slices.Max(got) != 0 || slices.Min(got) != 0 {
		t.Errorf("unfinished uploads after all ended = %v, want none", got)
	}
}

func TestSpreadReleasesTheContextOfAnExtraConnection(t *testing.T) {
	for _, http2 := range []bool{true, false} {
		s := startStreamServer(t, func(srv *httptest.Server) { srv.EnableHTTP2 = http2 })
		up := s.transport(t)
		parent, cancel := context.WithCancel(t.Context())
		defer cancel()
		run := up.proxies.direct.start(originKey(mustParse(t, s.URL)))
		defer run.sent()
		for _, path := range []string{"/short", "/switch"} {
			if http2 && path == "/switch" {
				continue
			}
			req, _ := http.NewRequestWithContext(parent, http.MethodGet, s.URL+path, nil)
			if path == "/switch" {
				req.Header.Set("Connection", "Upgrade")
				req.Header.Set("Upgrade", "echo")
			}
			resp, err, _ := run.openWith(req, time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			if path == "/switch" {
				rw, ok := resp.Body.(io.ReadWriteCloser)
				if !ok {
					t.Fatalf("the body of a 101 reply is %T, which cannot be written", resp.Body)
				}
				got := make([]byte, 4)
				if _, err := io.WriteString(rw, "ping"); err != nil {
					t.Error(err)
				}
				if _, err := io.ReadFull(rw, got); err != nil || string(got) != "ping" {
					t.Errorf("over a 101 reply got %q, %v, want ping", got, err)
				}
				rw.Close()
				continue
			}
			child := resp.Request.Context()
			io.Copy(io.Discard, resp.Body)
			if child.Err() != nil {
				t.Errorf("HTTP/2 %v: the context ended before the body was closed", http2)
			}
			resp.Body.Close()
			if child.Err() == nil || parent.Err() != nil {
				t.Errorf("HTTP/2 %v: after the body was closed the child's error is %v and the parent's %v, want only the child ended", http2, child.Err(), parent.Err())
			}
		}
	}
}

func TestSpreadClientLeavingDoesNotStopFurtherConnections(t *testing.T) {
	s := startStreamServer(t, nil)
	up := s.transport(t)
	ctx, cancel := context.WithCancel(t.Context())
	var dials atomic.Int64
	up.base.DialContext = func(dialCtx context.Context, network, addr string) (net.Conn, error) {
		if dials.Add(1) == 2 {
			cancel()
			return nil, context.Canceled
		}
		return (&net.Dialer{}).DialContext(dialCtx, network, addr)
	}
	warmUp(t, up, s.URL)
	pileUpStuck(t, s, up, stuckUploads)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.URL+"/short", nil)
	if _, err := up.RoundTrip(req); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want the cancellation", err)
	}
	openStreams(t, up, s.URL, 1)
	if used := s.usedBy(0); len(used) != 2 || dials.Load() != 3 {
		t.Errorf("after a client left, requests used %d connections in %d dials, want 2 in 3", len(used), dials.Load())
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
	pileUpStuck(t, s, up, stuckUploads)
	body := &closeCounter{Reader: strings.NewReader("turn")}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, s.URL+"/echo", body)
	if _, err := up.RoundTrip(req); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want the cancellation", err)
	}
	if got := body.closed.Load(); got != 1 {
		t.Errorf("the request body was closed %d times, want once", got)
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

func TestSpreadCountsReturnToZeroAfterConnectionsAreLost(t *testing.T) {
	s := startStreamServer(t, nil)
	up := s.transport(t)
	warmUp(t, up, s.URL)
	pileUpStuck(t, s, up, stuckUploads)
	pileUp(t, s, up, 3)
	if got := spreadLoad(up); got[0] == 0 || got[1] == 0 {
		t.Fatalf("unfinished uploads = %v, want some on both connections", got)
	}
	s.mu.Lock()
	for _, c := range s.conns {
		c.Close()
	}
	s.mu.Unlock()
	deadline := time.Now().Add(10 * time.Second)
	for {
		up.proxies.direct.mu.Lock()
		load := up.proxies.direct.origins[originKey(mustParse(t, s.URL))]
		uploading, runs := load.uploading, len(load.runs)
		up.proxies.direct.mu.Unlock()
		if uploading == [maxOriginConns]int{} && runs == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("after both connections were lost unfinished uploads = %v, with %d requests kept", uploading, runs)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestSpreadLeavesHTTP1Alone(t *testing.T) {
	s := startStreamServer(t, func(srv *httptest.Server) { srv.EnableHTTP2 = false })
	up := s.transport(t)
	const n = 2*stuckUploads + 1
	pileUpStuck(t, s, up, n-1)
	pileUp(t, s, up, 1)
	if used := s.usedBy(0); len(used) != n {
		t.Errorf("%d HTTP/1.1 requests used %d connections, want one each", n, len(used))
	}
	if len(up.proxies.direct.extra) != 0 {
		t.Errorf("HTTP/1.1 requests made %d extra transports", len(up.proxies.direct.extra))
	}
}

func TestSpreadKeepsTheServersStreamLimit(t *testing.T) {
	const limit = 3
	s := startStreamServer(t, func(srv *httptest.Server) {
		srv.Config.HTTP2.MaxConcurrentStreams = limit
	})
	up := s.transport(t)
	warmUp(t, up, s.URL)
	pileUp(t, s, up, 4*limit)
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
			openStreams(t, up, s.URL, stuckUploads+1)
			if up.proxies.direct.extra != nil || up.proxies.direct.origins != nil {
				t.Error("a transport with its own connection rule was spread")
			}
		})
	}
	t.Run("proxy and tracked", func(t *testing.T) {
		s := startStreamServer(t, nil)
		up := s.transport(t)
		proxied, err := up.transport("http://127.0.0.1:1", nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := proxied.(*http.Transport); !ok {
			t.Errorf("a proxied request goes through %T, want the proxy's own transport", proxied)
		}
		ctx, _ := TrackSendContext(t.Context())
		resp := getStream(t, ctx, up, s.URL+"/short")
		resp.Body.Close()
		if up.proxies.direct.origins != nil {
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
	t.Run("uploads", func(t *testing.T) {
		pileUpStuck(t, s, up, stuckUploads)
		pileUp(t, s, up, 1)
	})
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
