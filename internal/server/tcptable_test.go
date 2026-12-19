package server

import (
	"encoding/binary"
	"net/netip"
	"os"
	"testing"
)

type tcpTableRow struct {
	state         uint32
	owner         tcpOwner
	local, remote netip.AddrPort
}

func tcpTableBytes(l tcpTableLayout, rows ...tcpTableRow) []byte {
	b := make([]byte, tcpTableRows+len(rows)*l.rowSize)
	binary.LittleEndian.PutUint32(b, uint32(len(rows)))
	for i, r := range rows {
		row := b[tcpTableRows+i*l.rowSize:]
		binary.LittleEndian.PutUint32(row[l.state:], r.state)
		binary.LittleEndian.PutUint32(row[l.pid:], r.owner.pid)
		binary.LittleEndian.PutUint64(row[l.created:], uint64(r.owner.created))
		for _, end := range []struct {
			ap         netip.AddrPort
			addr, port int
		}{{r.local, l.localAddr, l.localPort}, {r.remote, l.remoteAddr, l.remotePort}} {
			if l.addrLen == 4 {
				a := end.ap.Addr().As4()
				copy(row[end.addr:], a[:])
			} else {
				a := end.ap.Addr().As16()
				copy(row[end.addr:], a[:])
			}
			binary.BigEndian.PutUint16(row[end.port:], end.ap.Port())
		}
	}
	return b
}

func TestFindTCPTableOwner(t *testing.T) {
	ap := netip.MustParseAddrPort
	owner := tcpOwner{pid: 4242, created: 134419234690438342}
	other := tcpOwner{pid: 7, created: 134419234690438000}
	for _, c := range []struct {
		name        string
		layout      tcpTableLayout
		rows        []tcpTableRow
		peer, local string
		found       bool
	}{
		{"IPv4", tcp4Table, []tcpTableRow{
			{mibTCPStateEstab, other, ap("127.0.0.1:8318"), ap("127.0.0.1:40000")},
			{mibTCPStateEstab, owner, ap("127.0.0.1:40000"), ap("127.0.0.1:8318")},
		}, "127.0.0.1:40000", "127.0.0.1:8318", true},
		{"IPv6", tcp6Table, []tcpTableRow{
			{mibTCPStateEstab, other, ap("[::1]:40001"), ap("[::1]:8318")},
			{mibTCPStateEstab, owner, ap("[::1]:40000"), ap("[::1]:8318")},
		}, "[::1]:40000", "[::1]:8318", true},
		{"IPv4 in an IPv6 row", tcp6Table, []tcpTableRow{
			{mibTCPStateEstab, owner, ap("[::ffff:127.0.0.1]:40000"), ap("[::ffff:127.0.0.1]:8318")},
		}, "127.0.0.1:40000", "127.0.0.1:8318", true},
		{"core's own end", tcp4Table, []tcpTableRow{
			{mibTCPStateEstab, owner, ap("127.0.0.1:8318"), ap("127.0.0.1:40000")},
		}, "127.0.0.1:40000", "127.0.0.1:8318", false},
		{"in TIME_WAIT", tcp4Table, []tcpTableRow{
			{11, owner, ap("127.0.0.1:40000"), ap("127.0.0.1:8318")},
		}, "127.0.0.1:40000", "127.0.0.1:8318", false},
		{"in FIN_WAIT2, closed by its program", tcp4Table, []tcpTableRow{
			{7, owner, ap("127.0.0.1:40000"), ap("127.0.0.1:8318")},
		}, "127.0.0.1:40000", "127.0.0.1:8318", false},
		{"another port", tcp4Table, []tcpTableRow{
			{mibTCPStateEstab, owner, ap("127.0.0.1:40001"), ap("127.0.0.1:8318")},
		}, "127.0.0.1:40000", "127.0.0.1:8318", false},
		{"another address", tcp4Table, []tcpTableRow{
			{mibTCPStateEstab, owner, ap("127.0.0.2:40000"), ap("127.0.0.1:8318")},
		}, "127.0.0.1:40000", "127.0.0.1:8318", false},
		{"a connection to another port of core", tcp4Table, []tcpTableRow{
			{mibTCPStateEstab, owner, ap("127.0.0.1:40000"), ap("127.0.0.1:8319")},
		}, "127.0.0.1:40000", "127.0.0.1:8318", false},
	} {
		got, found := findTCPTableOwner(tcpTableBytes(c.layout, c.rows...), c.layout, ap(c.peer), ap(c.local))
		want := tcpOwner{}
		if c.found {
			want = owner
		}
		if found != c.found || got != want {
			t.Errorf("%s: owner %+v (%v), want %+v (%v)", c.name, got, found, want, c.found)
		}
	}
}

func TestFindTCPTableOwnerInACutShortTable(t *testing.T) {
	peer, local := netip.MustParseAddrPort("127.0.0.1:40000"), netip.MustParseAddrPort("127.0.0.1:8318")
	full := tcpTableBytes(tcp4Table, tcpTableRow{mibTCPStateEstab, tcpOwner{4242, 1}, peer, local})
	if _, ok := findTCPTableOwner(full, tcp4Table, peer, local); !ok {
		t.Fatal("the whole table: no owner")
	}
	for _, n := range []int{0, 3, tcpTableRows, len(full) - 1} {
		if o, ok := findTCPTableOwner(full[:n], tcp4Table, peer, local); ok {
			t.Errorf("the first %d bytes: owner %+v, want none", n, o)
		}
	}
	more := append([]byte{}, full...)
	binary.LittleEndian.PutUint32(more, 2)
	if o, ok := findTCPTableOwner(more, tcp4Table, peer, local); ok {
		t.Errorf("a count past the rows: owner %+v, want none", o)
	}
}

func TestFindTCPTableOwnerInTrimmedRecordedWindowsTables(t *testing.T) {
	ap := netip.MustParseAddrPort
	for _, c := range []struct {
		name, file  string
		layout      tcpTableLayout
		peer, local string
		want        tcpOwner
		found       bool
	}{
		{"a standard user's program", "v4", tcp4Table, "127.0.0.1:51622", "127.0.0.1:51608", tcpOwner{2164, 134419261438069334}, true},
		{"a LocalSystem scheduled task", "v4", tcp4Table, "127.0.0.1:51623", "127.0.0.1:51608", tcpOwner{9024, 134419261438568881}, true},
		{"a standard user's batch task", "v4", tcp4Table, "127.0.0.1:51624", "127.0.0.1:51608", tcpOwner{6988, 134419261439969355}, true},
		{"tailscaled's child", "v4", tcp4Table, "127.0.0.1:51625", "127.0.0.1:51608", tcpOwner{6216, 134419261451613123}, true},
		{"the listener's end", "v4", tcp4Table, "127.0.0.1:51608", "127.0.0.1:51622", tcpOwner{2492, 134419261438073140}, true},
		{"IPv4 to a dual-stack listener", "v4", tcp4Table, "127.0.0.1:51631", "127.0.0.1:51630", tcpOwner{8332, 134419261466606801}, true},
		{"IPv6", "v6", tcp6Table, "[::1]:51627", "[::1]:51626", tcpOwner{8332, 134419261466597464}, true},
		{"the listening socket", "v4", tcp4Table, "127.0.0.1:51608", "0.0.0.0:0", tcpOwner{}, false},
		{"in TIME_WAIT", "v4", tcp4Table, "10.1.0.106:49779", "104.208.203.88:443", tcpOwner{}, false},
		{"another port", "v4", tcp4Table, "127.0.0.1:51622", "127.0.0.1:51609", tcpOwner{}, false},
	} {
		table, err := os.ReadFile("testdata/tcptable-owner-module-" + c.file + "-trimmed.bin")
		if err != nil {
			t.Fatal(err)
		}
		got, found := findTCPTableOwner(table, c.layout, ap(c.peer), ap(c.local))
		if found != c.found || got != c.want {
			t.Errorf("%s: owner %+v (%v), want %+v (%v)", c.name, got, found, c.want, c.found)
		}
	}
}
