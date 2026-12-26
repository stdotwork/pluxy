//go:build !386 && !s390x

package sdk

import (
	"errors"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

const (
	unackedWritePiece = 32 << 10
	guardedWritePiece = 4 << 10
	minResends        = 4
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
	return &unackedConn{Conn: c, tcp: tcp, raw: raw, limit: limit, active: time.Now()}
}

type unackedConn struct {
	net.Conn
	tcp   *net.TCPConn
	raw   syscall.RawConn
	limit time.Duration
	dead  atomic.Bool
	ended atomic.Pointer[ackedBytes]

	mu          sync.Mutex
	active      time.Time
	guarding    bool
	since       time.Time
	outstanding int
	next        *time.Timer
}

func (c *unackedConn) SyscallConn() (syscall.RawConn, error) { return c.raw, nil }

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
	if err == nil {
		return nil
	}
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		c.noteEnd()
	}
	if !c.dead.Load() {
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
		c.noteEnd()
		c.dead.Store(true)
		_ = c.tcp.SetLinger(0)
		c.Conn.Close()
		return
	}
	c.next.Reset(c.limit / 10)
}

func unackedBytes(raw syscall.RawConn) (int, error) {
	var n int32
	var errno syscall.Errno
	err := raw.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TIOCOUTQ, uintptr(unsafe.Pointer(&n)))
	})
	if err == nil && errno != 0 {
		err = errno
	}
	return int(n), err
}

type tcpInfo struct {
	syscall.TCPInfo
	pacingRate, maxPacingRate, bytesAcked uint64
}

func readTCPInfo(raw syscall.RawConn) (tcpInfo, uintptr) {
	var info tcpInfo
	size := uint32(unsafe.Sizeof(info))
	var errno syscall.Errno
	err := raw.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall6(syscall.SYS_GETSOCKOPT, fd, syscall.IPPROTO_TCP, syscall.TCP_INFO,
			uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&size)), 0)
	})
	if err != nil || errno != 0 {
		return tcpInfo{}, 0
	}
	return info, uintptr(size)
}

func resentEnough(raw syscall.RawConn) bool {
	info, size := readTCPInfo(raw)
	return size > 0 && info.Retransmits >= minResends
}

func (c *unackedConn) ackedBytes() ackedBytes {
	if ended := c.ended.Load(); ended != nil {
		return *ended
	}
	info, size := readTCPInfo(c.raw)
	return ackedBytes{count: info.bytesAcked, known: size >= unsafe.Sizeof(info)}
}

func (c *unackedConn) noteEnd() {
	acked := c.ackedBytes()
	c.ended.CompareAndSwap(nil, &acked)
}
