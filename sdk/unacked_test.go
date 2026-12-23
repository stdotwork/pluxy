//go:build darwin || (linux && !386 && !s390x)

package sdk

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"
	"time"
)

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

func (c *unackedConn) isGuarding() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.guarding
}

func waitUnguarded(t *testing.T, c *unackedConn) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for c.isGuarding() {
		if time.Now().After(deadline) {
			t.Fatal("still guarding a connection whose data is acknowledged")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestDialUpstreamLimitsUnackedData(t *testing.T) {
	client, _ := dialPair(t)
	c := client.(*unackedConn)
	if c.limit != 10*time.Second {
		t.Errorf("limit = %v, want 10s", c.limit)
	}
	if c.isGuarding() {
		t.Error("guarding a connection that sent nothing")
	}
}

func quietConn(t *testing.T, limit time.Duration) (c *unackedConn, server net.Conn) {
	t.Helper()
	client, server := dialPair(t)
	c = limitUnacked(client.(*unackedConn).Conn, limit).(*unackedConn)
	time.Sleep(limit / 4)
	return c, server
}

func TestGuardStartsAfterQuietAndEndsOnceDataIsAcked(t *testing.T) {
	c, _ := quietConn(t, time.Second)
	if _, err := c.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if !c.isGuarding() {
		t.Fatal("not guarding after a write to a quiet connection")
	}
	waitUnguarded(t, c)
	if _, err := c.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if c.isGuarding() {
		t.Error("guarding a write to a connection that was just in use")
	}
}

func TestRunningUploadIsNotGuarded(t *testing.T) {
	const limit = 400 * time.Millisecond
	c, server := quietConn(t, limit)
	const size = 64 << 20
	wrote := make(chan error, 1)
	go func() {
		_, err := c.Write(make([]byte, size))
		wrote <- err
	}()
	select {
	case err := <-wrote:
		t.Fatalf("write to a peer that does not read ended: %v", err)
	case <-time.After(3 * limit):
	}
	if c.isGuarding() {
		t.Error("guarding an upload whose first data was acknowledged")
	}
	if n, err := io.CopyN(io.Discard, server, size); err != nil {
		t.Fatalf("the peer got %d of %d bytes: %v", n, size, err)
	}
	if err := <-wrote; err != nil {
		t.Fatal(err)
	}
}

func smallSocket(_, _ string, raw syscall.RawConn) error {
	var errs [3]error
	err := raw.Control(func(fd uintptr) {
		errs[0] = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_SNDBUF, 4<<10)
		errs[1] = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF, 4<<10)
		errs[2] = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_TCP, syscall.TCP_MAXSEG, 536)
	})
	return errors.Join(err, errs[0], errs[1], errs[2])
}

func TestBlockedFirstWriteToASlowPeerSurvives(t *testing.T) {
	t.Parallel()
	ln, err := (&net.ListenConfig{Control: smallSocket}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	client, err := (&net.Dialer{Control: smallSocket}).Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	const limit = time.Second
	c := limitUnacked(client, limit).(*unackedConn)
	time.Sleep(limit / 4)
	const size = 34 << 10
	wrote := make(chan error, 1)
	start := time.Now()
	go func() {
		_, err := c.Write(make([]byte, size))
		wrote <- err
	}()
	got := 0
	for piece := make([]byte, 512); got < size; time.Sleep(100 * time.Millisecond) {
		n, err := server.Read(piece)
		if err != nil {
			t.Fatalf("the connection ended after %v and %d of %d bytes: %v", time.Since(start), got, size, err)
		}
		got += n
	}
	if err := <-wrote; err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took < 5*limit/2 {
		t.Errorf("the peer took %v to read it all, too fast to show a blocked write", took)
	}
}

func TestConnectionWithRunningStreamsIsNotGuarded(t *testing.T) {
	stop := make(chan struct{})
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for {
			io.WriteString(w, "data")
			w.(http.Flusher).Flush()
			if r.URL.Path != "/stream" {
				return
			}
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	defer close(stop)
	const limit = time.Second
	dialed := make(chan *unackedConn, 10)
	client := NewClient(TuneTransport(func(tr *http.Transport) {
		tr.TLSClientConfig = insecureTLS()
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := (&net.Dialer{}).DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			u := limitUnacked(c, limit).(*unackedConn)
			dialed <- u
			return u, nil
		}
	}))
	defer client.CloseIdleConnections()
	for range 3 {
		resp, err := client.Get(srv.URL + "/stream")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		go io.Copy(io.Discard, resp.Body)
	}
	c := <-dialed
	for range 5 {
		time.Sleep(limit / 4)
		resp, err := client.Post(srv.URL, "text/plain", strings.NewReader("hello"))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if c.isGuarding() {
			t.Fatal("guarding a connection on which replies are streaming")
		}
	}
	if len(dialed) != 0 {
		t.Error("the requests did not share one connection")
	}
}
