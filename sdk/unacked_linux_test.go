package sdk

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/stdotwork/pluxy/sdk/protocol"
)

func userTimeout(t *testing.T, c *unackedConn) time.Duration {
	t.Helper()
	var ms int
	var got error
	if err := c.raw.Control(func(fd uintptr) {
		ms, got = syscall.GetsockoptInt(int(fd), syscall.IPPROTO_TCP, tcpUserTimeout)
	}); err != nil || got != nil {
		t.Fatal(err, got)
	}
	return time.Duration(ms) * time.Millisecond
}

func waitUserTimeout(t *testing.T, c *unackedConn, want time.Duration) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for userTimeout(t, c) != want {
		if time.Now().After(deadline) {
			t.Fatalf("TCP_USER_TIMEOUT = %v, want %v", userTimeout(t, c), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func dialPair(t *testing.T) (client, server net.Conn) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	client, err = dialUpstream(context.Background(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	server, err = ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	return client, server
}

func TestDialUpstreamLimitsUnackedData(t *testing.T) {
	client, _ := dialPair(t)
	c := client.(*unackedConn)
	if got := userTimeout(t, c); got != 0 {
		t.Errorf("before a write TCP_USER_TIMEOUT = %v, want 0", got)
	}
	if _, err := c.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if got := userTimeout(t, c); got != 10*time.Second {
		t.Errorf("after a write TCP_USER_TIMEOUT = %v, want 10s", got)
	}
}

func TestUnackedLimitEndsOnceDataIsAcked(t *testing.T) {
	client, _ := dialPair(t)
	const limit = 100 * time.Millisecond
	c := limitUnacked(client.(*unackedConn).Conn, limit).(*unackedConn)
	for range 2 {
		if _, err := c.Write([]byte("x")); err != nil {
			t.Fatal(err)
		}
		waitUserTimeout(t, c, 0)
	}
}

func TestUnackedLimitStaysWhileDataIsUnacked(t *testing.T) {
	client, server := dialPair(t)
	const limit = 2 * time.Second
	c := limitUnacked(client.(*unackedConn).Conn, limit).(*unackedConn)
	c.SetWriteDeadline(time.Now().Add(200 * time.Millisecond))
	if _, err := c.Write(make([]byte, 64<<20)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("write to a peer that does not read = %v, want a full buffer", err)
	}
	c.mu.Lock()
	c.wrote = time.Now().Add(-limit)
	c.mu.Unlock()
	c.unlimitOnceAcked()
	if got := userTimeout(t, c); got != limit {
		t.Errorf("with data unacknowledged TCP_USER_TIMEOUT = %v, want %v", got, limit)
	}
	go io.Copy(io.Discard, server)
	waitUserTimeout(t, c, 0)
}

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

type farSide struct{ run chan func() }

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

func requestsOnDeadPath(t *testing.T) {
	unackedLimit = 2 * time.Second
	far := newFarSide(t)
	client := NewClient(TuneTransport(func(t *http.Transport) { t.TLSClientConfig = insecureTLS() }))
	post := func(url, proxy string) error {
		call := protocol.Call{Op: protocol.OpGenerate, Account: &protocol.Account{ID: "a", ProxyURL: proxy}}
		ctx, _ := withUpstreamInfo(context.Background(), call)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader("hello"))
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
	h1, h2, proxy := far.serve(t, false), far.serve(t, true), far.serve(t, false)
	ws, _, err := websocket.Dial(context.Background(), far.serve(t, false), &websocket.DialOptions{HTTPClient: client})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	sends := map[string]func() error{
		"proxy":    func() error { return post("http://upstream.test", proxy) },
		"HTTP/1.1": func() error { return post(h1, "") },
		"HTTP/2":   func() error { return post(h2, "") },
		"WebSocket": func() error {
			if err := ws.Write(context.Background(), websocket.MessageText, []byte("hello")); err != nil {
				return err
			}
			_, _, err := ws.Read(context.Background())
			return err
		},
	}
	for name, send := range sends {
		for range 2 {
			if err := send(); err != nil {
				t.Fatalf("%s on a live path: %v", name, err)
			}
		}
	}
	far.must(t, "route add blackhole "+nearAddr+"/32")
	type result struct {
		name string
		took time.Duration
		err  error
	}
	results := make(chan result)
	for name, send := range sends {
		go func() {
			start := time.Now()
			err := send()
			results <- result{name, time.Since(start), err}
		}()
	}
	for range sends {
		r := <-results
		t.Logf("%s failed after %v: %v", r.name, r.took, r.err)
		if !errors.Is(r.err, syscall.ETIMEDOUT) {
			t.Errorf("%s: error %v, want ETIMEDOUT", r.name, r.err)
		}
		if Retryable(r.err) {
			t.Errorf("%s: a request the upstream may have received is called retryable", r.name)
		}
		if r.took > 5*time.Second {
			t.Errorf("%s: took %v, want about %v", r.name, r.took, unackedLimit)
		}
	}
	far.must(t, "route del blackhole "+nearAddr+"/32")
	for _, url := range []string{h1, h2} {
		if err := post(url, ""); err != nil {
			t.Errorf("after the path came back: %v", err)
		}
	}
}
