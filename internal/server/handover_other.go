//go:build !linux

package server

import "net/netip"

func handOverOf(peer, local netip.AddrPort) handOver { return handOver{} }
