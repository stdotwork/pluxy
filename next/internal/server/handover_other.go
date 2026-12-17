//go:build !linux

package server

import "net/netip"

func heldByTailscale(peer, local netip.AddrPort) bool { return false }
