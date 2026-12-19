//go:build darwin

package server

import (
	"errors"
	"net/netip"
	"syscall"
)

func SeesBehindRootProxy() bool { return true }

func connOwner(peer, local netip.AddrPort) (uint32, bool) {
	for range 3 {
		list, err := syscall.Sysctl("net.inet.tcp.pcblist_n")
		if err == nil {
			return findPCBOwner([]byte(list), peer, local)
		}
		if !errors.Is(err, syscall.ENOMEM) {
			break
		}
	}
	return 0, false
}
