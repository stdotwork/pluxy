//go:build darwin || (linux && !386 && !s390x)

package sdk

import (
	"context"
	"io"
	"net"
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
