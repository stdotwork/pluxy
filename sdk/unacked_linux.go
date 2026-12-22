package sdk

import (
	"net"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const tcpUserTimeout = 0x12

func limitUnacked(c net.Conn, limit time.Duration) net.Conn {
	tcp, ok := c.(*net.TCPConn)
	if !ok {
		return c
	}
	raw, err := tcp.SyscallConn()
	if err != nil {
		return c
	}
	return &unackedConn{Conn: c, raw: raw, limit: limit}
}

type unackedConn struct {
	net.Conn
	raw   syscall.RawConn
	limit time.Duration

	mu      sync.Mutex
	limited bool
	wrote   time.Time
	quiet   *time.Timer
}

func (c *unackedConn) Write(p []byte) (int, error) {
	c.limitThisWrite()
	return c.Conn.Write(p)
}

func (c *unackedConn) limitThisWrite() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.wrote = time.Now()
	if c.limited {
		return
	}
	if setUserTimeout(c.raw, c.limit) != nil {
		return
	}
	c.limited = true
	c.quiet = time.AfterFunc(c.limit, c.unlimitOnceAcked)
}

// Linux resets a socket with TCP_USER_TIMEOUT after one unanswered keep-alive probe, not TCP_KEEPCNT:
// https://github.com/torvalds/linux/blob/v6.18/net/ipv4/tcp_timer.c (tcp_keepalive_timer).
func (c *unackedConn) unlimitOnceAcked() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if left := c.limit - time.Since(c.wrote); left > 0 {
		c.quiet.Reset(left)
		return
	}
	unacked, err := unackedBytes(c.raw)
	if err != nil {
		return
	}
	if unacked > 0 {
		c.quiet.Reset(c.limit)
		return
	}
	if setUserTimeout(c.raw, 0) == nil {
		c.limited = false
	}
}

func setUserTimeout(raw syscall.RawConn, d time.Duration) error {
	var set error
	err := raw.Control(func(fd uintptr) {
		set = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_TCP, tcpUserTimeout, int(d.Milliseconds()))
	})
	if err != nil {
		return err
	}
	return set
}

func unackedBytes(raw syscall.RawConn) (int32, error) {
	var n int32
	var errno syscall.Errno
	err := raw.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TIOCOUTQ, uintptr(unsafe.Pointer(&n)))
	})
	if err != nil {
		return 0, err
	}
	if errno != 0 {
		return 0, errno
	}
	return n, nil
}
