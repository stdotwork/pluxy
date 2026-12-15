//go:build !linux

package server

import "net/netip"

func connOwner(peer, local netip.AddrPort) (uint32, bool) { return 0, false }

func SeesBehindRootProxy() bool { return false }
