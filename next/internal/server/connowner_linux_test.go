//go:build linux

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
			client.Close()
			if uid, ok := connOwner(addrPort(server.RemoteAddr()), addrPort(server.LocalAddr())); ok {
				t.Errorf("after the client closed its end: owner %d, want none", uid)
			}
		})
	}
}

func TestFindConnOwner(t *testing.T) {
	peer := netip.MustParseAddrPort("127.0.0.1:40000")
	local := netip.MustParseAddrPort("127.0.0.1:8318")
	const header = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	for _, c := range []struct {
		name, line string
		uid        uint32
		found      bool
	}{
		{"established", "   1: 0100007F:9C40 0100007F:207E 01 00000000:00000000 00:00000000 00000000     0        0 4242 1 0000000000000000 20 4 30 10 -1\n", 0, true},
		{"another user", "   1: 0100007F:9C40 0100007F:207E 01 00000000:00000000 00:00000000 00000000  1000        0 4242 1 0000000000000000 20 4 30 10 -1\n", 1000, true},
		{"closed by its program", "   1: 0100007F:9C40 0100007F:207E 05 00000000:00000000 00:00000000 00000000     0        0 0 1 0000000000000000 20 4 30 10 -1\n", 0, false},
		{"in TIME_WAIT", "   1: 0100007F:9C40 0100007F:207E 06 00000000:00000000 03:00000F5F 00000000     0        0 0 3 0000000000000000\n", 0, false},
		{"established without an inode", "   1: 0100007F:9C40 0100007F:207E 01 00000000:00000000 00:00000000 00000000     0        0 0 1 0000000000000000 20 4 30 10 -1\n", 0, false},
		{"core's end", "   1: 0100007F:207E 0100007F:9C40 01 00000000:00000000 00:00000000 00000000     0        0 4242 1 0000000000000000 20 4 30 10 -1\n", 0, false},
		{"another port", "   1: 0100007F:9C41 0100007F:207E 01 00000000:00000000 00:00000000 00000000     0        0 4242 1 0000000000000000 20 4 30 10 -1\n", 0, false},
		{"IPv4 in IPv6", "   1: 0000000000000000FFFF00000100007F:9C40 0000000000000000FFFF00000100007F:207E 01 00000000:00000000 00:00000000 00000000     0        0 4242 1 0000000000000000 20 4 30 10 -1\n", 0, true},
	} {
		uid, found := findConnOwner([]byte(header+c.line), peer, local)
		if found != c.found || uid != c.uid {
			t.Errorf("%s: owner %d (%v), want %d (%v)", c.name, uid, found, c.uid, c.found)
		}
	}
}
