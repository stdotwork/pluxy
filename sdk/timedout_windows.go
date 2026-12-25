package sdk

import (
	"net"
	"os"
	"syscall"
	"time"
)

// Winsock's own codes for a connection that timed out. syscall.ETIMEDOUT is a number Go invented on
// Windows, so neither code matches it. ERROR_SEM_TIMEOUT is what a socket reports once its
// retransmissions ran out: https://devblogs.microsoft.com/oldnewthing/20140717-00/?p=483
const (
	wsaETIMEDOUT    = syscall.Errno(10060)
	errorSemTimeout = syscall.Errno(121)
)

type winsockTimeout struct{ syscall.Errno }

func (e winsockTimeout) Is(target error) bool {
	return target == syscall.ETIMEDOUT || e.Errno.Is(target)
}

func (e winsockTimeout) Unwrap() error { return e.Errno }

func (winsockTimeout) Timeout() bool { return true }

func (winsockTimeout) Temporary() bool { return true }

func limitUnacked(c net.Conn, _ time.Duration) net.Conn { return timeoutNamingConn{c} }

type timeoutNamingConn struct{ net.Conn }

func (c timeoutNamingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	return n, nameTimeout(err)
}

func (c timeoutNamingConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	return n, nameTimeout(err)
}

func (c timeoutNamingConn) SyscallConn() (syscall.RawConn, error) {
	if raw, ok := c.Conn.(syscall.Conn); ok {
		return raw.SyscallConn()
	}
	return nil, syscall.EINVAL
}

func nameTimeout(err error) error {
	op, ok := err.(*net.OpError)
	if !ok {
		return err
	}
	call, ok := op.Err.(*os.SyscallError)
	if !ok || call.Err != wsaETIMEDOUT && call.Err != errorSemTimeout {
		return err
	}
	named := *op
	named.Err = os.NewSyscallError(call.Syscall, winsockTimeout{call.Err.(syscall.Errno)})
	return &named
}
