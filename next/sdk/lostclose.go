package sdk

import (
	"errors"
	"net"
	"os"
	"runtime"
	"sync"
	"time"
)

const recheckLostClose = time.Second

type lostCloseConn struct {
	net.Conn
	mu       sync.Mutex
	deadline time.Time
}

func noticeLostClose(conn net.Conn) net.Conn {
	if runtime.GOOS != "windows" {
		return conn
	}
	return &lostCloseConn{Conn: conn}
}

func (c *lostCloseConn) Read(p []byte) (int, error) {
	for {
		c.mu.Lock()
		deadline := c.deadline
		c.mu.Unlock()
		next := time.Now().Add(recheckLostClose)
		if !deadline.IsZero() && deadline.Before(next) {
			next = deadline
		}
		if err := c.Conn.SetReadDeadline(next); err != nil {
			return 0, err
		}
		n, err := c.Conn.Read(p)
		if errors.Is(err, os.ErrDeadlineExceeded) && (deadline.IsZero() || time.Now().Before(deadline)) {
			if n > 0 {
				return n, nil
			}
			continue
		}
		return n, err
	}
}

func (c *lostCloseConn) SetDeadline(t time.Time) error {
	c.setReadDeadline(t)
	return c.Conn.SetDeadline(t)
}

func (c *lostCloseConn) SetReadDeadline(t time.Time) error {
	c.setReadDeadline(t)
	return c.Conn.SetReadDeadline(t)
}

func (c *lostCloseConn) setReadDeadline(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deadline = t
}
