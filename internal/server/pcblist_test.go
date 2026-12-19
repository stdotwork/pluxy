package server

import (
	"encoding/binary"
	"net/netip"
	"os"
	"slices"
	"testing"
)

const (
	tcpsCloseWait        = 5
	recordedUID          = 501
	ipv4ClientInppAt     = 3728
	ipv4ClientSockPCBAt  = 3852
	ipv4ClientUIDAt      = 3888
	ipv4ClientStateAt    = 4164
	ipv4ClientEnd        = 4332
	recordedTimeWaitPeer = "127.0.0.1:61039"
	recordedTimeWaitTo   = "127.0.0.1:61040"
	ipv6ClientFaddrAt    = 2536
	ipv6ClientLaddrAt    = 2552
)

func trimmedRecordedPCBList(t *testing.T) []byte {
	b, err := os.ReadFile("testdata/pcblist_n-trimmed.bin")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestFindPCBOwnerInATrimmedRecordedMacOSList(t *testing.T) {
	list := trimmedRecordedPCBList(t)
	for _, c := range []struct {
		name, peer, local string
		found             bool
	}{
		{"IPv4 client", "127.0.0.1:64217", "127.0.0.1:64216", true},
		{"IPv4 server's end", "127.0.0.1:64216", "127.0.0.1:64217", true},
		{"IPv6 client", "[::1]:64219", "[::1]:64218", true},
		{"IPv4 client of a dual-stack listener", "127.0.0.1:64221", "127.0.0.1:64220", true},
		{"dual-stack listener's end", "127.0.0.1:64220", "127.0.0.1:64221", true},
		{"in TIME_WAIT", recordedTimeWaitPeer, recordedTimeWaitTo, false},
		{"another port", "127.0.0.1:64217", "127.0.0.1:64218", false},
		{"the pair the other way round over IPv6", "[::1]:64218", "[::1]:64219", false},
		{"another address", "127.0.0.2:64217", "127.0.0.1:64216", false},
	} {
		uid, found := findPCBOwner(list, netip.MustParseAddrPort(c.peer), netip.MustParseAddrPort(c.local))
		want := uint32(0)
		if c.found {
			want = recordedUID
		}
		if found != c.found || uid != want {
			t.Errorf("%s: owner %d (%v), want %d (%v)", c.name, uid, found, want, c.found)
		}
	}
}

func TestFindPCBOwnerNamesRoot(t *testing.T) {
	list := trimmedRecordedPCBList(t)
	binary.LittleEndian.PutUint32(list[ipv4ClientUIDAt:], 0)
	uid, found := findPCBOwner(list, netip.MustParseAddrPort("127.0.0.1:64217"), netip.MustParseAddrPort("127.0.0.1:64216"))
	if !found || uid != 0 {
		t.Errorf("owner %d (%v), want root", uid, found)
	}
}

func TestFindPCBOwnerOnlyOfAnEstablishedConnection(t *testing.T) {
	list := trimmedRecordedPCBList(t)
	binary.LittleEndian.PutUint32(list[ipv4ClientStateAt:], tcpsCloseWait)
	if uid, found := findPCBOwner(list, netip.MustParseAddrPort("127.0.0.1:64217"), netip.MustParseAddrPort("127.0.0.1:64216")); found {
		t.Errorf("a connection in CLOSE_WAIT: owner %d, want none", uid)
	}
}

func TestFindPCBOwnerOnlyFromTheConnectionsOwnSocket(t *testing.T) {
	list := trimmedRecordedPCBList(t)
	binary.LittleEndian.PutUint64(list[ipv4ClientSockPCBAt:], 0)
	if uid, found := findPCBOwner(list, netip.MustParseAddrPort("127.0.0.1:64217"), netip.MustParseAddrPort("127.0.0.1:64216")); found {
		t.Errorf("a socket record of another connection: owner %d, want none", uid)
	}
}

func TestFindPCBOwnerSkipsAnEntryWithoutAKernelPCB(t *testing.T) {
	list := trimmedRecordedPCBList(t)
	binary.LittleEndian.PutUint64(list[ipv4ClientInppAt:], 0)
	binary.LittleEndian.PutUint64(list[ipv4ClientSockPCBAt:], 0)
	if uid, found := findPCBOwner(list, netip.MustParseAddrPort("127.0.0.1:64217"), netip.MustParseAddrPort("127.0.0.1:64216")); found {
		t.Errorf("an entry whose xi_inpp and so_pcb are both 0, as Skywalk's userland entries are: owner %d, want none", uid)
	}
}

func TestFindPCBOwnerOfAnIPv6SocketWithIPv4MappedAddresses(t *testing.T) {
	list := trimmedRecordedPCBList(t)
	mapped := netip.MustParseAddr("::ffff:127.0.0.1").As16()
	copy(list[ipv6ClientFaddrAt:], mapped[:])
	copy(list[ipv6ClientLaddrAt:], mapped[:])
	uid, found := findPCBOwner(list, netip.MustParseAddrPort("127.0.0.1:64219"), netip.MustParseAddrPort("127.0.0.1:64218"))
	if !found || uid != recordedUID {
		t.Errorf("owner %d (%v), want %d", uid, found, recordedUID)
	}
}

func TestFindPCBOwnerOfACutListFindsOnlyWholeRecords(t *testing.T) {
	list := trimmedRecordedPCBList(t)
	peer, local := netip.MustParseAddrPort("127.0.0.1:64217"), netip.MustParseAddrPort("127.0.0.1:64216")
	for n := range len(list) {
		uid, found := findPCBOwner(slices.Clone(list[:n]), peer, local)
		if found != (n >= ipv4ClientEnd) || found && uid != recordedUID {
			t.Fatalf("cut at %d: owner %d (%v)", n, uid, found)
		}
	}
}
