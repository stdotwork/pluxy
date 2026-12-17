//go:build !linux

package server

import "net/netip"

func heldByUserspaceTailscale(peer, local netip.AddrPort) bool { return false }
