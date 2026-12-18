//go:build linux

package server

import (
	"net/netip"
	"testing"
)

func TestFindConnSocket(t *testing.T) {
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
		{"shut down for writing by its program", "   1: 0100007F:9C40 0100007F:207E 04 00000000:00000000 00:00000000 00000000  1000        0 4242 1 0000000000000000 20 4 30 10 -1\n", 1000, true},
		{"shut down for writing, the other end acknowledged", "   1: 0100007F:9C40 0100007F:207E 05 00000000:00000000 00:00000000 00000000     0        0 4242 1 0000000000000000 20 4 30 10 -1\n", 0, true},
		{"in TIME_WAIT", "   1: 0100007F:9C40 0100007F:207E 06 00000000:00000000 03:00000F5F 00000000     0        0 0 3 0000000000000000\n", 0, false},
		{"established without an inode", "   1: 0100007F:9C40 0100007F:207E 01 00000000:00000000 00:00000000 00000000     0        0 0 1 0000000000000000 20 4 30 10 -1\n", 0, false},
		{"core's end", "   1: 0100007F:207E 0100007F:9C40 01 00000000:00000000 00:00000000 00000000     0        0 4242 1 0000000000000000 20 4 30 10 -1\n", 0, false},
		{"another port", "   1: 0100007F:9C41 0100007F:207E 01 00000000:00000000 00:00000000 00000000     0        0 4242 1 0000000000000000 20 4 30 10 -1\n", 0, false},
		{"IPv4 in IPv6", "   1: 0000000000000000FFFF00000100007F:9C40 0000000000000000FFFF00000100007F:207E 01 00000000:00000000 00:00000000 00000000     0        0 4242 1 0000000000000000 20 4 30 10 -1\n", 0, true},
	} {
		s, found := findConnSocket([]byte(header+c.line), peer, local)
		if uid := s.uid; found != c.found || uid != c.uid || found && s.inode != "4242" {
			t.Errorf("%s: owner %d (%v), want %d (%v)", c.name, uid, found, c.uid, c.found)
		}
	}
}
