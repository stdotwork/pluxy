package server

import (
	"encoding/binary"
	"net/netip"
)

// The records of macOS's net.inet.tcp.pcblist_n sysctl, packed to 4 bytes, little-endian but for
// ports and addresses, each padded to 8 bytes, as XNU defines and writes them in
// https://github.com/apple-oss-distributions/xnu/blob/xnu-12377.121.6/bsd/netinet/in_pcb.h (xinpgen,
// xinpcb_n), bsd/sys/socketvar.h (xsocket_n), bsd/netinet/tcp_var.h (xtcpcb_n) and
// bsd/netinet/in_pcblist.c, read the way netstat reads them:
// https://github.com/apple-oss-distributions/network_cmds/blob/network_cmds-741.100.2/netstat.tproj/inet.c
const (
	xinpgenSize = 24

	xsoSocket = 0x001
	xsoInpcb  = 0x010
	xsoTCPCB  = 0x020

	xinpcbInpp      = 8
	xinpcbFport     = 16
	xinpcbLport     = 18
	xinpcbVflag     = 44
	xinpcbFaddr     = 48
	xinpcbLaddr     = 64
	xinpcbAddrsEnd  = 80
	xsocketPCB      = 28
	xsocketUID      = 64
	xtcpcbState     = 36
	inpIPv4         = 0x1
	inpIPv6         = 0x2
	tcpsEstablished = 4
)

type pcbEntry struct {
	local, foreign netip.AddrPort
	pcb, sockPCB   uint64
	uid            uint32
	state          uint32
}

func findPCBOwner(list []byte, peer, local netip.AddrPort) (uint32, bool) {
	if len(list) < xinpgenSize {
		return 0, false
	}
	off := roundUp8(binary.LittleEndian.Uint32(list))
	var e pcbEntry
	var seen uint32
	for off+8 <= len(list) {
		size := binary.LittleEndian.Uint32(list[off:])
		if size <= xinpgenSize || off+int(size) > len(list) {
			break
		}
		rec := list[off : off+int(size)]
		kind := binary.LittleEndian.Uint32(rec[4:])
		if seen&kind != 0 {
			e, seen = pcbEntry{}, 0
		}
		if !e.read(kind, rec) {
			return 0, false
		}
		seen |= kind
		if seen&(xsoInpcb|xsoSocket|xsoTCPCB) == xsoInpcb|xsoSocket|xsoTCPCB {
			if e.state == tcpsEstablished && e.pcb != 0 && e.pcb == e.sockPCB && e.local == peer && e.foreign == local {
				return e.uid, true
			}
			e, seen = pcbEntry{}, 0
		}
		off += roundUp8(size)
	}
	return 0, false
}

func (e *pcbEntry) read(kind uint32, rec []byte) bool {
	switch kind {
	case xsoInpcb:
		if len(rec) < xinpcbAddrsEnd {
			return false
		}
		e.pcb = binary.LittleEndian.Uint64(rec[xinpcbInpp:])
		la, fa := pcbAddrs(rec[xinpcbVflag], rec[xinpcbLaddr:xinpcbAddrsEnd], rec[xinpcbFaddr:xinpcbLaddr])
		e.local = netip.AddrPortFrom(la, binary.BigEndian.Uint16(rec[xinpcbLport:]))
		e.foreign = netip.AddrPortFrom(fa, binary.BigEndian.Uint16(rec[xinpcbFport:]))
	case xsoSocket:
		if len(rec) < xsocketUID+4 {
			return false
		}
		e.sockPCB = binary.LittleEndian.Uint64(rec[xsocketPCB:])
		e.uid = binary.LittleEndian.Uint32(rec[xsocketUID:])
	case xsoTCPCB:
		if len(rec) < xtcpcbState+4 {
			return false
		}
		e.state = binary.LittleEndian.Uint32(rec[xtcpcbState:])
	}
	return true
}

func pcbAddrs(vflag byte, local, foreign []byte) (netip.Addr, netip.Addr) {
	switch {
	case vflag&inpIPv4 != 0:
		return netip.AddrFrom4([4]byte(local[12:16])), netip.AddrFrom4([4]byte(foreign[12:16]))
	case vflag&inpIPv6 != 0:
		return netip.AddrFrom16([16]byte(local)).Unmap(), netip.AddrFrom16([16]byte(foreign)).Unmap()
	}
	return netip.Addr{}, netip.Addr{}
}

func roundUp8(n uint32) int { return int((n + 7) &^ 7) }
