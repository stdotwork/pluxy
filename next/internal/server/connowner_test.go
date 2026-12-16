//go:build linux || darwin

package server

import (
	"net"
	"net/netip"
	"os"
	"testing"
)

func connPair(t *testing.T, network, address, dial string) (client, server net.Conn) {
	ln, err := net.Listen(network, address)
	if err != nil {
		t.Skipf("no %s listener on %s: %v", network, address, err)
	}
	defer ln.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	client, err = net.Dial("tcp", net.JoinHostPort(dial, port))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	server, err = ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	return client, server
}

func addrPort(a net.Addr) netip.AddrPort {
	ap := netip.MustParseAddrPort(a.String())
	return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
}

func TestConnOwnerNamesTheUserThatOpenedTheConnection(t *testing.T) {
	for _, c := range []struct{ name, network, address, dial string }{
		{"IPv4", "tcp4", "127.0.0.1:0", "127.0.0.1"},
		{"IPv6", "tcp6", "[::1]:0", "::1"},
		{"IPv4 to a dual-stack listener", "tcp", ":0", "127.0.0.1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			client, server := connPair(t, c.network, c.address, c.dial)
			uid, ok := connOwner(addrPort(server.RemoteAddr()), addrPort(server.LocalAddr()))
			if !ok || uid != uint32(os.Getuid()) {
				t.Errorf("owner %d (%v), want %d", uid, ok, os.Getuid())
			}
			if _, ok := connOwner(addrPort(server.LocalAddr()), addrPort(server.RemoteAddr())); !ok {
				t.Error("core's own end of the connection is not found")
			}
			elsewhere := netip.AddrPortFrom(addrPort(server.LocalAddr()).Addr(), addrPort(server.LocalAddr()).Port()+1)
			if uid, ok := connOwner(addrPort(server.RemoteAddr()), elsewhere); ok {
				t.Errorf("a connection to another port: owner %d, want none", uid)
			}
			client.Close()
			if uid, ok := connOwner(addrPort(server.RemoteAddr()), addrPort(server.LocalAddr())); ok {
				t.Errorf("after the client closed its end: owner %d, want none", uid)
			}
		})
	}
}
