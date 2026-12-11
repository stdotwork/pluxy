package core

import (
	"context"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"syscall"

	"github.com/stdotwork/pluxy/next/internal/thismachine"
)

func atCore(address, coreURL string) bool {
	if coreURL == "" {
		return false
	}
	if address == coreURL {
		return true
	}
	a, errA := url.Parse(address)
	c, errC := url.Parse(coreURL)
	if errA != nil || errC != nil || a.Scheme != c.Scheme || a.Port() == "" || a.Port() != c.Port() ||
		a.Path != c.Path || a.Opaque != "" || a.User != nil || a.RawQuery != "" || a.Fragment != "" {
		return false
	}
	host := a.Hostname()
	if strings.EqualFold(host, c.Hostname()) {
		return true
	}
	listener, err := netip.ParseAddr(c.Hostname())
	if err != nil || !listener.IsUnspecified() {
		return false
	}
	both := wildcardDualStack()
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return both && thismachine.IsLoopback(host)
	}
	if ip.Unmap().Is4() != listener.Is4() && !both {
		return false
	}
	return thismachine.Has(host)
}

func atCoreV1(address, coreURL string) bool {
	base, ok := strings.CutSuffix(address, "/v1")
	return ok && atCore(base, coreURL)
}

var wildcardDualStack = sync.OnceValue(func() bool {
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var err error
		if cerr := c.Control(func(fd uintptr) { err = allowIPv4(fd) }); cerr != nil {
			return cerr
		}
		return err
	}}
	ln, err := lc.Listen(context.Background(), "tcp6", "[::1]:0")
	if err != nil {
		return false
	}
	ln.Close()
	return true
})
