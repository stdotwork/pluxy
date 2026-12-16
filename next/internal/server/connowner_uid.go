//go:build linux || darwin

package server

import "net/netip"

func openedByRoot(peer, local netip.AddrPort) bool {
	uid, ok := connOwner(peer, local)
	return ok && uid == 0
}
