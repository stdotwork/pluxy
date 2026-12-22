package sdk

import (
	"net"
	"syscall"
	"time"
)

func limitUnacked(c net.Conn, limit time.Duration) net.Conn {
	if tcp, ok := c.(*net.TCPConn); ok {
		if raw, err := tcp.SyscallConn(); err == nil {
			_ = raw.Control(func(fd uintptr) {
				_ = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_TCP, syscall.TCP_RXT_CONNDROPTIME, int(limit/time.Second))
			})
		}
	}
	return c
}
