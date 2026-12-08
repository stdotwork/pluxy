package sdk

import (
	"errors"
	"net"
	"os"
	"runtime"
	"sync"
	"time"
)

const readRecheck = time.Second

// On Windows a Unix-socket read posted as the peer closes can wait forever, though a fresh read
// returns the close at once: https://github.com/golang/go/issues/83125
func recheckReads(conn net.Conn) net.Conn {
	if runtime.GOOS != "windows" {
		return conn
	}
	return &recheckConn{Conn: conn, every: readRecheck}
}

type recheckConn struct {
	net.Conn
	every    time.Duration
	mu       sync.Mutex
	deadline time.Time
}

func (c *recheckConn) Read(p []byte) (int, error) {
	for {
		if err := c.armRead(); err != nil {
			return 0, err
		}
		n, err := c.Conn.Read(p)
		if !errors.Is(err, os.ErrDeadlineExceeded) || c.deadlinePassed() {
			return n, err
		}
		if n > 0 {
			return n, nil
		}
	}
}

func (c *recheckConn) SetDeadline(t time.Time) error {
	if err := c.Conn.SetWriteDeadline(t); err != nil {
		return err
	}
	return c.SetReadDeadline(t)
}

func (c *recheckConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deadline = t
	return c.Conn.SetReadDeadline(c.nextRead())
}

func (c *recheckConn) armRead() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.Conn.SetReadDeadline(c.nextRead())
}

func (c *recheckConn) nextRead() time.Time {
	next := time.Now().Add(c.every)
	if !c.deadline.IsZero() && c.deadline.Before(next) {
		return c.deadline
	}
	return next
}

func (c *recheckConn) deadlinePassed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.deadline.IsZero() && !time.Now().Before(c.deadline)
}
