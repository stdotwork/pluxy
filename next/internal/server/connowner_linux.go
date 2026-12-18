//go:build linux

package server

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"net/netip"
	"strconv"
	"strings"
)

func SeesBehindRootProxy() bool { return true }

func connOwner(peer, local netip.AddrPort) (uint32, bool) {
	s, ok := connSocket(peer, local)
	return s.uid, ok
}

type procSocket struct {
	uid   uint32
	inode string
}

// Linux lists a socket its program has closed (TIME_WAIT, or FIN_WAIT2 once closed) with uid 0 and
// inode 0, whoever opened it, so only a socket with an inode names its owner. One its program has
// only shut down for writing (FIN_WAIT1, FIN_WAIT2) keeps its inode and owner.
// https://github.com/torvalds/linux/blob/v6.12/net/ipv4/tcp_ipv4.c#L2948
func findConnSocket(table []byte, peer, local netip.AddrPort) (procSocket, bool) {
	for line := range bytes.Lines(table) {
		f := strings.Fields(string(line))
		if len(f) < 10 || f[9] == "0" {
			continue
		}
		from, ok := procAddrPort(f[1])
		if !ok || from != peer {
			continue
		}
		if to, ok := procAddrPort(f[2]); !ok || to != local {
			continue
		}
		uid, err := strconv.ParseUint(f[7], 10, 32)
		return procSocket{uint32(uid), f[9]}, err == nil
	}
	return procSocket{}, false
}

// /proc/net/tcp prints an address as 32-bit words in the kernel's byte order, each as hex.
// https://www.kernel.org/doc/Documentation/networking/proc_net_tcp.txt
func procAddrPort(s string) (netip.AddrPort, bool) {
	h, p, ok := strings.Cut(s, ":")
	if !ok {
		return netip.AddrPort{}, false
	}
	port, err := strconv.ParseUint(p, 16, 16)
	if err != nil {
		return netip.AddrPort{}, false
	}
	raw, err := hex.DecodeString(h)
	if err != nil || len(raw) != 4 && len(raw) != 16 {
		return netip.AddrPort{}, false
	}
	for i := 0; i < len(raw); i += 4 {
		binary.NativeEndian.PutUint32(raw[i:], binary.BigEndian.Uint32(raw[i:]))
	}
	a, _ := netip.AddrFromSlice(raw)
	return netip.AddrPortFrom(a.Unmap(), uint16(port)), true
}
