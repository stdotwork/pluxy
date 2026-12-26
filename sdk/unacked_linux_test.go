//go:build !386 && !s390x

package sdk

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const deadPathChild = "SDK_TEST_DEAD_PATH_CHILD"

func TestRequestOnDeadPathFailsSoon(t *testing.T) { inOwnNetwork(t, requestsOnDeadPath) }

func TestUnacknowledgedRequestIsSentOnceMore(t *testing.T) { inOwnNetwork(t, unacknowledgedRequests) }

func inOwnNetwork(t *testing.T, test func(*testing.T)) {
	if os.Getenv(deadPathChild) != "" {
		test(t)
		return
	}
	t.Parallel()
	if _, err := exec.LookPath("ip"); err != nil {
		t.Skip("needs the ip command")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v")
	cmd.Env = append(os.Environ(), deadPathChild+"=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWNET,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
	}
	out, err := cmd.CombinedOutput()
	if cmd.Process == nil {
		t.Skipf("no network namespace here: %v", err)
	}
	t.Logf("%s", out)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "--- SKIP") {
		t.Skip("no network namespace here")
	}
}

const (
	nearAddr = "10.99.0.1"
	farAddr  = "10.99.0.2"
)

type farSide struct {
	run  chan func()
	held atomic.Int32
}

func ip(args string) error {
	out, err := exec.Command("ip", strings.Fields(args)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("ip %s: %w: %s", args, err, out)
	}
	return nil
}

func newFarSide(t *testing.T) *farSide {
	t.Helper()
	f := &farSide{run: make(chan func())}
	ready := make(chan error)
	go func() {
		runtime.LockOSThread()
		ready <- syscall.Unshare(syscall.CLONE_NEWNET)
		for fn := range f.run {
			fn()
		}
	}()
	if err := <-ready; err != nil {
		t.Skipf("no second network namespace: %v", err)
	}
	t.Cleanup(func() { close(f.run) })
	tid := 0
	f.do(func() { tid = syscall.Gettid() })
	for _, args := range []string{
		"link set lo up",
		"link add near type veth peer name far",
		fmt.Sprintf("link set far netns %d", tid),
		"addr add " + nearAddr + "/24 dev near",
		"link set near up",
	} {
		if err := ip(args); err != nil {
			t.Skip(err)
		}
	}
	f.must(t, "addr add "+farAddr+"/24 dev far")
	f.must(t, "link set far up")
	f.acceptWithoutARouteBack(t)
	return f
}

func (f *farSide) acceptWithoutARouteBack(t *testing.T) {
	t.Helper()
	for _, dev := range []string{"all", "far"} {
		var err error
		f.do(func() { err = os.WriteFile("/proc/sys/net/ipv4/conf/"+dev+"/rp_filter", []byte("0"), 0o644) })
		if err != nil {
			t.Skip(err)
		}
	}
}

func (f *farSide) do(fn func()) {
	done := make(chan struct{})
	f.run <- func() { defer close(done); fn() }
	<-done
}

func (f *farSide) must(t *testing.T, args string) {
	t.Helper()
	var err error
	f.do(func() { err = ip(args) })
	if err != nil {
		t.Fatal(err)
	}
}

func (f *farSide) serve(t *testing.T, tls bool) string {
	t.Helper()
	var ln net.Listener
	var err error
	f.do(func() { ln, err = net.Listen("tcp", farAddr+":0") })
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/hold" {
			f.held.Add(1)
			<-r.Context().Done()
			return
		}
		if r.Header.Get("Upgrade") == "" {
			io.Copy(io.Discard, r.Body)
			io.WriteString(w, r.Proto)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		for {
			kind, msg, err := c.Read(context.Background())
			if err != nil || c.Write(context.Background(), kind, msg) != nil {
				return
			}
		}
	}))
	srv.Listener.Close()
	srv.Listener = ln
	srv.EnableHTTP2 = tls
	if tls {
		srv.StartTLS()
	} else {
		srv.Start()
	}
	t.Cleanup(srv.CloseClientConnections)
	return srv.URL
}

func generateCtx(proxy string) context.Context {
	call := protocol.Call{Op: protocol.OpGenerate, Account: &protocol.Account{ID: "a", ProxyURL: proxy}}
	ctx, _ := withUpstreamInfo(context.Background(), call)
	return ctx
}

func postBody(ctx context.Context, client *http.Client, url string, body io.Reader) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, body)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, err = io.Copy(io.Discard, resp.Body)
	return err
}

type cutBody struct {
	left int
	cut  func()
}

func (b *cutBody) Read(p []byte) (int, error) {
	if b.left == 0 {
		return 0, io.EOF
	}
	b.left--
	if b.left == 20 {
		time.Sleep(50 * time.Millisecond)
		b.cut()
	}
	return len(p), nil
}

func requestsOnDeadPath(t *testing.T) {
	unackedLimit = 2 * time.Second
	shortResendLimits(t, 500*time.Millisecond, 500*time.Millisecond)
	far := newFarSide(t)
	const block = "blackhole " + nearAddr + "/32"
	newClient := func() *http.Client {
		return NewClient(TuneTransport(func(t *http.Transport) { t.TLSClientConfig = insecureTLS() }))
	}
	client, uploader := newClient(), newClient()
	h1, h2, proxy := far.serve(t, false), far.serve(t, true), far.serve(t, false)

	for _, url := range []string{h1, h2} {
		body := &cutBody{left: 40, cut: func() {
			far.must(t, "route add "+block)
			time.AfterFunc(unackedLimit*3/2, func() { far.must(t, "route del "+block) })
		}}
		start := time.Now()
		if err := postBody(generateCtx(""), uploader, url, body); err != nil {
			t.Errorf("an upload with a gap in its middle: %v", err)
		}
		if took := time.Since(start); took < unackedLimit*3/2 {
			t.Errorf("the upload took %v, so it did not meet the gap", took)
		}
	}

	ws, _, err := websocket.Dial(context.Background(), far.serve(t, false), &websocket.DialOptions{HTTPClient: client})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	hello := func(url string) func(context.Context) error {
		return func(ctx context.Context) error { return postBody(ctx, client, url, strings.NewReader("hello")) }
	}
	sends := map[string]struct {
		ctx  context.Context
		send func(context.Context) error
	}{
		"proxy":    {generateCtx(proxy), hello("http://upstream.test")},
		"HTTP/1.1": {generateCtx(""), hello(h1)},
		"HTTP/2":   {generateCtx(""), hello(h2)},
		"WebSocket": {context.Background(), func(ctx context.Context) error {
			if err := ws.Write(ctx, websocket.MessageText, []byte("hello")); err != nil {
				return err
			}
			_, _, err := ws.Read(ctx)
			return err
		}},
	}
	for name, s := range sends {
		if err := s.send(s.ctx); err != nil {
			t.Fatalf("%s on a live path: %v", name, err)
		}
	}
	small, err := dialUpstream(context.Background(), "tcp", strings.TrimPrefix(h1, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer small.Close()
	if err := small.(*unackedConn).Conn.(*net.TCPConn).SetWriteBuffer(1); err != nil {
		t.Fatal(err)
	}
	const waiting = 3
	type result struct {
		name string
		took time.Duration
		err  error
	}
	results := make(chan result, waiting+len(sends)+1)
	var start time.Time
	var sending sync.WaitGroup
	run := func(name string, send func() error) {
		sending.Go(func() {
			err := send()
			results <- result{name, time.Since(start), err}
		})
	}
	for i := range waiting {
		name := fmt.Sprintf("HTTP/2 waiting %d", i+1)
		s := sends["HTTP/2"]
		s.ctx = generateCtx("")
		s.send = hello(h2 + "/hold")
		sends[name] = s
	}
	start = time.Now()
	for name, s := range sends {
		if strings.HasPrefix(name, "HTTP/2 waiting") {
			run(name, func() error { return s.send(s.ctx) })
		}
	}
	for far.held.Load() < waiting {
		time.Sleep(5 * time.Millisecond)
	}
	far.must(t, "route add "+block)
	time.Sleep(unackedLimit / 4)
	for name, s := range sends {
		if !strings.HasPrefix(name, "HTTP/2 waiting") {
			run(name, func() error { return s.send(s.ctx) })
		}
	}
	run("blocked write", func() error {
		_, err := small.Write(make([]byte, 1<<20))
		return err
	})
	sending.Wait()
	close(results)
	for r := range results {
		t.Logf("%s failed after %v: %v", r.name, r.took, r.err)
		if !strings.Contains(r.err.Error(), syscall.ETIMEDOUT.Error()) {
			t.Errorf("%s: error %v, want it to name ETIMEDOUT", r.name, r.err)
		}
		if r.took > unackedLimit*2+time.Second {
			t.Errorf("%s: took %v, want about %v", r.name, r.took, unackedLimit)
		}
		if r.name == "WebSocket" || r.name == "blocked write" {
			continue
		}
		e := retrySafeTimeout(sends[r.name].ctx, &llm.Error{Code: llm.CodeUnavailable, Retryable: Retryable(r.err)})
		want := llm.CodeUnavailable
		if strings.HasPrefix(r.name, "HTTP/2 waiting") {
			want = llm.CodeExtensionTimeout
		}
		if e.Code != want || !e.Retryable {
			t.Errorf("%s: core gets code %s, retryable %v; want a retry-safe %s", r.name, e.Code, e.Retryable, want)
		}
	}
	if n := far.held.Load(); n != waiting {
		t.Errorf("the upstream got %d waiting requests, want each of the %d once", n, waiting)
	}
	far.must(t, "route del "+block)
	for _, url := range []string{h1, h2} {
		if err := postBody(generateCtx(""), client, url, strings.NewReader("hello")); err != nil {
			t.Errorf("after the path came back: %v", err)
		}
	}
}

type pausedBody struct {
	io.Reader
	at    int
	pause func()
}

func (b *pausedBody) Read(p []byte) (int, error) {
	if b.at == 0 {
		b.pause()
	}
	if b.at > 0 {
		p = p[:min(len(p), b.at)]
	}
	n, err := b.Reader.Read(p)
	b.at -= n
	return n, err
}

type countingServer struct {
	*httptest.Server
	started, whole atomic.Int32
	reset, hold    atomic.Bool
	silent         atomic.Bool
}

func (f *farSide) serveCounting(t *testing.T, tls bool) *countingServer {
	t.Helper()
	var ln net.Listener
	var err error
	f.do(func() { ln, err = net.Listen("tcp", farAddr+":0") })
	if err != nil {
		t.Fatal(err)
	}
	s := &countingServer{}
	s.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/warm" {
			return
		}
		first := s.started.Add(1) == 1
		if _, err := io.Copy(io.Discard, r.Body); err == nil {
			s.whole.Add(1)
		}
		if first && s.hold.Load() || s.silent.Load() {
			<-r.Context().Done()
		}
		if s.reset.Load() {
			panic(http.ErrAbortHandler)
		}
	}))
	s.Listener.Close()
	s.Listener = ln
	s.EnableHTTP2 = tls
	if tls {
		s.StartTLS()
	} else {
		s.Start()
	}
	t.Cleanup(s.CloseClientConnections)
	return s
}

func unacknowledgedRequests(t *testing.T) {
	unackedLimit = time.Second
	shortResendLimits(t, 500*time.Millisecond, 500*time.Millisecond)
	far := newFarSide(t)
	cutRequests := func(change string) {
		if err := ip("route " + change + " blackhole " + farAddr + "/32"); err != nil {
			t.Fatal(err)
		}
	}
	cutReplies := func(change string) { far.must(t, "route "+change+" blackhole "+nearAddr+"/32") }
	const large = 1 << 20
	for _, c := range []struct {
		name           string
		size           int
		cut            func(change string)
		staysDead      bool
		resendFails    bool
		resendSilent   bool
		partlyAcked    bool
		alreadyWaiting bool
		answered       bool
		retryable      bool
		sends          int32
		whole          int32
	}{
		{name: "requests lost", size: 5, cut: cutRequests, answered: true, sends: 1, whole: 1},
		{name: "requests lost, large", size: large, cut: cutRequests, answered: true, sends: 1, whole: 1},
		{name: "replies lost", size: 5, cut: cutReplies, answered: true, sends: 2, whole: 2},
		{name: "replies lost, large", size: large, cut: cutReplies, answered: true, sends: 2, whole: 1},
		{name: "no new connection", size: 5, cut: cutRequests, staysDead: true, retryable: true},
		{name: "resend fails", size: 5, cut: cutRequests, resendFails: true, sends: 1, whole: 1},
		{name: "resend gets no reply, replies lost", size: 5, cut: cutReplies, resendSilent: true, sends: 2, whole: 2},
		{name: "partly acknowledged upload", size: large, cut: cutRequests, partlyAcked: true, answered: true, sends: 2, whole: 1},
		{name: "already with the server", size: 5, cut: cutRequests, alreadyWaiting: true, retryable: true, sends: 1, whole: 1},
	} {
		for _, http2 := range []bool{false, true} {
			if c.alreadyWaiting && !http2 {
				continue
			}
			t.Run(fmt.Sprintf("%s, HTTP/2 %v", c.name, http2), func(t *testing.T) {
				s := far.serveCounting(t, http2)
				s.reset.Store(c.resendFails)
				s.hold.Store(c.alreadyWaiting)
				s.silent.Store(c.resendSilent)
				var dials atomic.Int32
				var restore sync.Once
				mend := func() { restore.Do(func() { c.cut("del") }) }
				client := NewClient(TuneTransport(func(tr *http.Transport) {
					tr.TLSClientConfig = insecureTLS()
					dial := tr.DialContext
					tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
						if dials.Add(1) > 1 && !c.staysDead {
							mend()
						}
						return dial(ctx, network, addr)
					}
				}))
				if err := postBody(generateCtx(""), client, s.URL+"/warm", strings.NewReader("warm")); err != nil {
					t.Fatal(err)
				}
				time.Sleep(unackedLimit / 2)

				ctx := generateCtx("")
				if c.resendSilent {
					ctx, _ = withUpstreamInfo(context.Background(), protocol.Call{Op: protocol.OpGenerate, Request: &llm.Request{Stream: true},
						Account: &protocol.Account{ID: "a", Timeouts: &protocol.Timeouts{HeaderMS: msPtr(4 * unackedLimit.Milliseconds())}}})
				}
				content := strings.Repeat("x", c.size)
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.URL, strings.NewReader(content))
				if err != nil {
					t.Fatal(err)
				}
				if c.partlyAcked {
					req.Body = io.NopCloser(&pausedBody{Reader: strings.NewReader(content), at: 64 << 10, pause: func() {
						time.Sleep(unackedLimit / 2)
						c.cut("add")
					}})
				}
				result := make(chan error, 1)
				post := func() {
					resp, err := client.Do(req)
					if err == nil {
						resp.Body.Close()
					}
					result <- err
				}
				if c.alreadyWaiting {
					go post()
					for s.whole.Load() == 0 {
						time.Sleep(5 * time.Millisecond)
					}
					time.Sleep(unackedLimit / 2)
					c.cut("add")
					go postBody(generateCtx(""), client, s.URL+"/warm", strings.NewReader("joins"))
				} else {
					if !c.partlyAcked {
						c.cut("add")
					}
					go post()
				}
				err = <-result
				mend()
				e := retrySafeTimeout(ctx, &llm.Error{Code: llm.CodeUnavailable, Retryable: Retryable(err)})
				if (err == nil) != c.answered || err != nil && e.Retryable != c.retryable {
					t.Errorf("error %v, retryable %v; want answered %v, retryable %v", err, e.Retryable, c.answered, c.retryable)
				}
				if started, whole := s.started.Load(), s.whole.Load(); started != c.sends || whole != c.whole {
					t.Errorf("the server started %d requests and got %d whole, want %d and %d", started, whole, c.sends, c.whole)
				}
			})
		}
	}

	t.Run("several at once, HTTP/2", func(t *testing.T) {
		const requests = 5
		s := far.serveCounting(t, true)
		var dials atomic.Int32
		var restore sync.Once
		mend := func() { restore.Do(func() { cutReplies("del") }) }
		client := NewClient(TuneTransport(func(tr *http.Transport) {
			tr.TLSClientConfig = insecureTLS()
			dial := tr.DialContext
			tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				if dials.Add(1) > 1 {
					mend()
				}
				return dial(ctx, network, addr)
			}
		}))
		if err := postBody(generateCtx(""), client, s.URL+"/warm", strings.NewReader("warm")); err != nil {
			t.Fatal(err)
		}
		time.Sleep(unackedLimit / 2)
		cutReplies("add")
		var answered atomic.Int32
		var sending sync.WaitGroup
		for range requests {
			sending.Go(func() {
				ctx := generateCtx("")
				err := postBody(ctx, client, s.URL, strings.NewReader("hello"))
				if err == nil {
					answered.Add(1)
				} else if e := retrySafeTimeout(ctx, &llm.Error{Code: llm.CodeUnavailable, Retryable: Retryable(err)}); !e.Retryable {
					t.Errorf("a request that was not sent again ended as %v, not retryable", err)
				}
			})
		}
		sending.Wait()
		mend()
		if runs := s.started.Load(); answered.Load() == 0 || runs != requests+answered.Load() {
			t.Errorf("%d of %d requests answered after %d runs; want each run once on the dead connection and each answered one once more", answered.Load(), requests, runs)
		}
	})
}
