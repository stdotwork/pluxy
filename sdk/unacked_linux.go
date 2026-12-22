//go:build !386 && !s390x

package sdk

import (
	"net"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

const deadAfterRetransmits = 3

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
	dead  atomic.Bool

	mu       sync.Mutex
	watching bool
	heard    time.Time
	next     *time.Timer
}

func (c *unackedConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	return n, c.orTimedOut("read", err)
}

func (c *unackedConn) Write(p []byte) (int, error) {
	c.watch()
	n, err := c.Conn.Write(p)
	c.watch()
	return n, c.orTimedOut("write", err)
}

func (c *unackedConn) orTimedOut(op string, err error) error {
	if err == nil || !c.dead.Load() {
		return err
	}
	return &net.OpError{Op: op, Net: "tcp", Source: c.LocalAddr(), Addr: c.RemoteAddr(), Err: os.NewSyscallError(op, syscall.ETIMEDOUT)}
}

func (c *unackedConn) watch() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.watching {
		return
	}
	c.watching = true
	c.heard = time.Now()
	c.next = time.AfterFunc(c.limit/10, c.check)
}

func (c *unackedConn) check() {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, err := readSendState(c.raw)
	if err != nil || s.queuedBytes == 0 {
		c.watching = false
		return
	}
	now := time.Now()
	if s.packetsInFlight == 0 {
		c.heard = now
	} else if ack := now.Add(-s.sinceLastAck); ack.After(c.heard) {
		c.heard = ack
	}
	if now.Sub(c.heard) >= c.limit && s.retransmits >= deadAfterRetransmits {
		c.dead.Store(true)
		c.Conn.Close()
		return
	}
	c.next.Reset(c.limit / 10)
}

type sendState struct {
	queuedBytes     int32
	packetsInFlight uint32
	retransmits     uint8
	sinceLastAck    time.Duration
}

func readSendState(raw syscall.RawConn) (sendState, error) {
	var s sendState
	var info syscall.TCPInfo
	size := uint32(syscall.SizeofTCPInfo)
	var errno syscall.Errno
	err := raw.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TIOCOUTQ, uintptr(unsafe.Pointer(&s.queuedBytes)))
		if errno == 0 {
			_, _, errno = syscall.Syscall6(syscall.SYS_GETSOCKOPT, fd, syscall.IPPROTO_TCP, syscall.TCP_INFO,
				uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&size)), 0)
		}
	})
	if err != nil {
		return s, err
	}
	if errno != 0 {
		return s, errno
	}
	s.packetsInFlight, s.retransmits = info.Unacked, info.Retransmits
	s.sinceLastAck = time.Duration(info.Last_ack_recv) * time.Millisecond
	return s, nil
}
