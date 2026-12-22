package sdk

import (
	"net"
	"syscall"
	"time"
)

const tcpMaxRT = 5

func limitUnacked(c net.Conn, limit time.Duration) net.Conn {
	if tcp, ok := c.(*net.TCPConn); ok {
		if raw, err := tcp.SyscallConn(); err == nil {
			_ = raw.Control(func(fd uintptr) {
				_ = syscall.SetsockoptInt(syscall.Handle(fd), syscall.IPPROTO_TCP, tcpMaxRT, int(limit/time.Second))
			})
		}
	}
	return c
}
