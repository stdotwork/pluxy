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

func TestRequestOnDeadPathFailsSoon(t *testing.T) {
	if os.Getenv(deadPathChild) != "" {
		requestsOnDeadPath(t)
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
	return f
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
