//go:build linux || darwin

package server

import (
	"net/netip"
	"os"
)

func openedByRoot(peer, local netip.AddrPort) bool {
	uid, ok := connOwner(peer, local)
	return ok && uid == 0
}

func openedByAnotherUser(peer, local netip.AddrPort) bool {
	uid, ok := connOwner(peer, local)
	return ok && uid != uint32(os.Getuid())
}
