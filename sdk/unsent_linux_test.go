package sdk

import (
	"context"
	"net"
	"net/http"
	"syscall"
	"testing"
)

func TestNewClientLimitsUnsentData(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var base *http.Transport
	NewClient(TuneTransport(func(tr *http.Transport) { base = tr }))
	c, err := base.DialContext(context.Background(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	raw, err := c.(syscall.Conn).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var got int
	var getErr error
	if err := raw.Control(func(fd uintptr) {
		got, getErr = syscall.GetsockoptInt(int(fd), syscall.IPPROTO_TCP, tcpNotSentLowat)
	}); err != nil || getErr != nil {
		t.Fatal(err, getErr)
	}
	if got != unsentLimit {
		t.Errorf("TCP_NOTSENT_LOWAT = %d, want %d", got, unsentLimit)
	}
}
