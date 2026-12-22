package sdk

import (
	"context"
	"net"
	"syscall"
	"testing"
)

func TestDialUpstreamLimitsUnackedData(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	c, err := dialUpstream(context.Background(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	raw, err := c.(*net.TCPConn).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	seconds := 0
	var got error
	if err := raw.Control(func(fd uintptr) {
		seconds, got = syscall.GetsockoptInt(int(fd), syscall.IPPROTO_TCP, syscall.TCP_RXT_CONNDROPTIME)
	}); err != nil || got != nil {
		t.Fatal(err, got)
	}
	if seconds != 10 {
		t.Errorf("unacknowledged data limit = %d seconds, want 10", seconds)
	}
}
