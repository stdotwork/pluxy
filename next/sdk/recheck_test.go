package sdk

import (
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"testing"
	"time"
)

type missedCloseConn struct {
	net.Conn
	mu       sync.Mutex
	deadline time.Time
	reads    int
}

func (c *missedCloseConn) Read([]byte) (int, error) {
	c.mu.Lock()
	c.reads++
	first := c.reads == 1
	c.mu.Unlock()
	if !first {
		return 0, io.EOF
	}
	for {
		c.mu.Lock()
		deadline := c.deadline
		c.mu.Unlock()
		if !deadline.IsZero() && !time.Now().Before(deadline) {
			return 0, os.ErrDeadlineExceeded
		}
		time.Sleep(time.Millisecond)
	}
}

func (c *missedCloseConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deadline = t
	return nil
}

func readWithin(t *testing.T, conn net.Conn, limit time.Duration) error {
	t.Helper()
	got := make(chan error, 1)
	go func() {
		_, err := conn.Read(make([]byte, 8))
		got <- err
	}()
	select {
	case err := <-got:
		return err
	case <-time.After(limit):
		t.Fatalf("read did not return within %v", limit)
		return nil
	}
}

func TestRecheckConnReturnsACloseTheFirstReadMissed(t *testing.T) {
	conn := &recheckConn{Conn: &missedCloseConn{}, every: 20 * time.Millisecond}
	if err := readWithin(t, conn, 5*time.Second); err != io.EOF {
		t.Fatalf("read = %v, want EOF", err)
	}

	conn = &recheckConn{Conn: &missedCloseConn{}, every: 20 * time.Millisecond}
	go func() {
		time.Sleep(5 * time.Millisecond)
		_ = conn.SetReadDeadline(time.Time{})
	}()
	if err := readWithin(t, conn, 5*time.Second); err != io.EOF {
		t.Fatalf("read after the deadline was cleared = %v, want EOF", err)
	}
}

func socketPair(t *testing.T) (net.Conn, net.Conn) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		c, _ := l.Accept()
		accepted <- c
	}()
	dialed, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	theirs := <-accepted
	if theirs == nil {
		t.Fatal("accept failed")
	}
	return dialed, theirs
}

func TestRecheckConnKeepsDataAndEOF(t *testing.T) {
	ours, theirs := socketPair(t)
	conn := &recheckConn{Conn: ours, every: 20 * time.Millisecond}
	defer conn.Close()
	go func() {
		_, _ = theirs.Write([]byte("frame"))
		time.Sleep(100 * time.Millisecond)
		_, _ = theirs.Write([]byte(" after rechecks"))
		theirs.Close()
	}()
	got, err := io.ReadAll(conn)
	if err != nil || string(got) != "frame after rechecks" {
		t.Fatalf("read %q, %v; want every byte, then EOF", got, err)
	}
}

func TestRecheckConnKeepsCallerDeadlines(t *testing.T) {
	for name, set := range map[string]func(net.Conn, time.Time) error{
		"read": net.Conn.SetReadDeadline,
		"both": net.Conn.SetDeadline,
	} {
		t.Run(name, func(t *testing.T) {
			ours, theirs := net.Pipe()
			defer theirs.Close()
			conn := &recheckConn{Conn: ours, every: time.Hour}
			defer conn.Close()
			if err := set(conn, time.Now().Add(50*time.Millisecond)); err != nil {
				t.Fatal(err)
			}
			if err := readWithin(t, conn, 5*time.Second); !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatalf("read past a deadline = %v, want it exceeded", err)
			}

			if err := set(conn, time.Time{}); err != nil {
				t.Fatal(err)
			}
			go func() {
				time.Sleep(20 * time.Millisecond)
				_ = set(conn, time.Now())
			}()
			if err := readWithin(t, conn, 5*time.Second); !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatalf("read with a deadline set while it waited = %v, want it exceeded", err)
			}
		})
	}
}
