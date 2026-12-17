//go:build !linux && !darwin && !windows

package server

import "net/netip"

func openedByRoot(peer, local netip.AddrPort) bool { return false }

func SeesBehindRootProxy() bool { return false }

func openedByThisUser(peer, local netip.AddrPort) connUser { return connUserThis }
