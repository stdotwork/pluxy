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

func openedByThisUser(peer, local netip.AddrPort) connUser {
	uid, ok := connOwner(peer, local)
	switch {
	case !ok:
		return connUserUnknown
	case uid == uint32(os.Getuid()):
		return connUserThis
	}
	return connUserOther
}
