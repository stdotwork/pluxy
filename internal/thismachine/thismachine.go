package thismachine

import (
	"net"
	"net/netip"
	"strings"
)

func IsLoopback(host string) bool {
	h := bare(host)
	if strings.EqualFold(strings.TrimSuffix(h, "."), "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(h)
	return err == nil && ip.IsLoopback()
}

func Has(host string) bool {
	if IsLoopback(host) {
		return true
	}
	ip, err := netip.ParseAddr(bare(host))
	if err != nil || ip.IsUnspecified() {
		return false
	}
	ip = ip.Unmap()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			if own, ok := netip.AddrFromSlice(n.IP); ok && own.Unmap() == ip {
				return true
			}
		}
	}
	return false
}

func bare(host string) string {
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		return host[1 : len(host)-1]
	}
	return host
}
