package sdk

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type brokenConn struct {
	net.Conn
	errno  syscall.Errno
	broken *atomic.Bool
}

func (c brokenConn) fail(op, call string) error {
	return &net.OpError{Op: op, Net: "tcp", Source: c.LocalAddr(), Addr: c.RemoteAddr(), Err: os.NewSyscallError(call, c.errno)}
}

func (c brokenConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if c.broken.Load() {
		return 0, c.fail("read", "wsarecv")
	}
	return n, err
}

func (c brokenConn) Write(p []byte) (int, error) {
	if c.broken.Load() {
		return 0, c.fail("write", "wsasend")
	}
	return c.Conn.Write(p)
}

func brokenPipe(t *testing.T, errno syscall.Errno) net.Conn {
	t.Helper()
	near, far := net.Pipe()
	far.Close()
	t.Cleanup(func() { near.Close() })
	broken := &atomic.Bool{}
	broken.Store(true)
	return limitUnacked(brokenConn{near, errno, broken}, 0)
}

func TestWinsockTimeoutsAreTimeouts(t *testing.T) {
	for _, errno := range []syscall.Errno{wsaETIMEDOUT, errorSemTimeout} {
		c := brokenPipe(t, errno)
		_, readErr := c.Read(make([]byte, 1))
		_, writeErr := c.Write([]byte("x"))
		for op, err := range map[string]error{"read": readErr, "write": writeErr} {
			var opErr *net.OpError
			if !errors.As(err, &opErr) || opErr.Op != op || !opErr.Timeout() {
				t.Errorf("errno %d: %s error %v is not a %s that timed out", errno, op, err, op)
			}
			if !errors.Is(err, syscall.ETIMEDOUT) || !errors.Is(err, errno) {
				t.Errorf("errno %d: %s error %v does not match both ETIMEDOUT and the original", errno, op, err)
			}
			if !strings.Contains(err.Error(), errno.Error()) {
				t.Errorf("errno %d: %s error %q does not keep Windows' own message", errno, op, err)
			}
		}
	}
}

func TestOtherWinsockErrorsStayAsTheyAre(t *testing.T) {
	_, err := brokenPipe(t, syscall.WSAECONNRESET).Read(make([]byte, 1))
	var opErr *net.OpError
	if !errors.As(err, &opErr) || opErr.Timeout() || errors.Is(err, syscall.ETIMEDOUT) || !errors.Is(err, syscall.WSAECONNRESET) {
		t.Errorf("a reset became %v", err)
	}
}

func TestDialedConnectionNamesTimeoutsAndKeepsItsSocket(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	c, err := dialUpstream(t.Context(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	named, ok := c.(timeoutNamingConn)
	if !ok {
		t.Fatalf("dialUpstream returned a %T", c)
	}
	if raw, err := named.SyscallConn(); err != nil || raw == nil {
		t.Errorf("SyscallConn = %v, %v", raw, err)
	}
}

func TestRequestOnATimedOutConnectionIsRetrySafeOnWindows(t *testing.T) {
	client := NewClient(TuneTransport(func(tr *http.Transport) {
		tr.DialContext = func(context.Context, string, string) (net.Conn, error) {
			near, far := net.Pipe()
			broken := &atomic.Bool{}
			go func() {
				io.ReadFull(far, make([]byte, 1))
				broken.Store(true)
				far.Close()
			}()
			return limitUnacked(brokenConn{near, wsaETIMEDOUT, broken}, 0), nil
		}
	}))
	ctx, _ := withUpstreamInfo(t.Context(), protocol.Call{Op: protocol.OpGenerate, Account: &protocol.Account{ID: "a"}})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://upstream.test", strings.NewReader("hello"))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err == nil {
		resp.Body.Close()
		t.Fatal("the request succeeded")
	}
	e := retrySafeTimeout(ctx, &llm.Error{Code: llm.CodeUnavailable, Retryable: Retryable(err)})
	if e.Code != llm.CodeExtensionTimeout || !e.Retryable {
		t.Errorf("core gets code %s, retryable %v for %v; want a retry-safe extension_timeout", e.Code, e.Retryable, err)
	}
}
