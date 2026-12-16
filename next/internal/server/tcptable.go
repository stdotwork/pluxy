package server

import (
	"encoding/binary"
	"net/netip"
)

// The tables GetExtendedTcpTable writes for TCP_TABLE_OWNER_MODULE_ALL: a count padded to 8 bytes,
// then MIB_TCPROW_OWNER_MODULE (IPv4) or MIB_TCP6ROW_OWNER_MODULE (IPv6) rows, ports in network byte
// order in the low 16 bits, read as Tailscale's netstat reads them.
// https://learn.microsoft.com/en-us/windows/win32/api/tcpmib/ns-tcpmib-mib_tcprow_owner_module
// https://learn.microsoft.com/en-us/windows/win32/api/tcpmib/ns-tcpmib-mib_tcp6row_owner_module
// https://github.com/tailscale/tailscale/blob/v1.106.6/net/netstat/netstat_windows.go
type tcpTableLayout struct {
	rowSize, state, localAddr, localPort, remoteAddr, remotePort, pid, created, addrLen int
}

var (
	tcp4Table = tcpTableLayout{rowSize: 160, state: 0, localAddr: 4, localPort: 8, remoteAddr: 12, remotePort: 16, pid: 20, created: 24, addrLen: 4}
	tcp6Table = tcpTableLayout{rowSize: 192, localAddr: 0, localPort: 20, remoteAddr: 24, remotePort: 44, state: 48, pid: 52, created: 56, addrLen: 16}
)

const (
	tcpTableRows     = 8
	mibTCPStateEstab = 5
)

type tcpOwner struct {
	pid     uint32
	created int64
}

func findTCPTableOwner(table []byte, l tcpTableLayout, peer, local netip.AddrPort) (tcpOwner, bool) {
	if len(table) < tcpTableRows {
		return tcpOwner{}, false
	}
	n := int(binary.LittleEndian.Uint32(table))
	if n > (len(table)-tcpTableRows)/l.rowSize {
		return tcpOwner{}, false
	}
	for i := range n {
		row := table[tcpTableRows+i*l.rowSize : tcpTableRows+(i+1)*l.rowSize]
		if binary.LittleEndian.Uint32(row[l.state:]) != mibTCPStateEstab {
			continue
		}
		if l.addrPort(row, l.localAddr, l.localPort) == peer && l.addrPort(row, l.remoteAddr, l.remotePort) == local {
			return tcpOwner{binary.LittleEndian.Uint32(row[l.pid:]), int64(binary.LittleEndian.Uint64(row[l.created:]))}, true
		}
	}
	return tcpOwner{}, false
}

func (l tcpTableLayout) addrPort(row []byte, addr, port int) netip.AddrPort {
	a, _ := netip.AddrFromSlice(row[addr : addr+l.addrLen])
	return netip.AddrPortFrom(a.Unmap(), binary.BigEndian.Uint16(row[port:]))
}
