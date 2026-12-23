//go:build darwin || (linux && !386 && !s390x)

package sdk

import (
	"net"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	unackedWritePiece = 32 << 10
	guardedWritePiece = 4 << 10
)

func limitUnacked(c net.Conn, limit time.Duration) net.Conn {
	tcp, ok := c.(*net.TCPConn)
	if !ok {
		return c
	}
	raw, err := tcp.SyscallConn()
	if err != nil {
		return c
	}
	return &unackedConn{Conn: c, raw: raw, limit: limit, active: time.Now()}
}

type unackedConn struct {
	net.Conn
	raw   syscall.RawConn
	limit time.Duration
	dead  atomic.Bool

	mu          sync.Mutex
	active      time.Time
	guarding    bool
	since       time.Time
	outstanding int
	next        *time.Timer
}

func (c *unackedConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.mu.Lock()
	c.active = time.Now()
	c.mu.Unlock()
	return n, c.orTimedOut("read", err)
}

func (c *unackedConn) Write(p []byte) (int, error) {
	c.guardIfQuiet()
	written := 0
	for {
		piece := p[written:min(len(p), written+c.writePiece())]
		n, err := c.Conn.Write(piece)
		written += n
		c.addOutstanding(n)
		if err != nil || written == len(p) {
			return written, c.orTimedOut("write", err)
		}
	}
}

func (c *unackedConn) orTimedOut(op string, err error) error {
	if err == nil || !c.dead.Load() {
		return err
	}
	return &net.OpError{Op: op, Net: "tcp", Source: c.LocalAddr(), Addr: c.RemoteAddr(), Err: os.NewSyscallError(op, syscall.ETIMEDOUT)}
}

func (c *unackedConn) guardIfQuiet() {
	c.mu.Lock()
	defer c.mu.Unlock()
	quiet := time.Since(c.active) >= c.limit/5
	c.active = time.Now()
	if c.guarding || !quiet {
		return
	}
	unacked, err := unackedBytes(c.raw)
	if err != nil {
		return
	}
	c.guarding, c.since, c.outstanding = true, time.Now(), unacked
	c.next = time.AfterFunc(c.limit/10, c.check)
}

func (c *unackedConn) writePiece() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.guarding {
		return guardedWritePiece
	}
	return unackedWritePiece
}

func (c *unackedConn) addOutstanding(n int) {
	c.mu.Lock()
	c.outstanding += n
	c.mu.Unlock()
}

func (c *unackedConn) check() {
	c.mu.Lock()
	defer c.mu.Unlock()
	unacked, err := unackedBytes(c.raw)
	if err != nil || unacked < c.outstanding {
		c.guarding = false
		return
	}
	if waited := time.Since(c.since); waited >= 2*c.limit || waited >= c.limit && resentEnough(c.raw) {
		c.dead.Store(true)
		c.Conn.Close()
		return
	}
	c.next.Reset(c.limit / 10)
}
