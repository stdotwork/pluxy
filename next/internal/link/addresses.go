package link

import (
	"net"
	"net/netip"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/next/internal/thismachine"
	"github.com/stdotwork/pluxy/next/management"
)

var tailnetV4, tailnetV6 = netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("fd7a:115c:a1e0::/48")

func addressKind(a netip.Addr) string {
	a = a.Unmap()
	switch {
	case tailnetV4.Contains(a) || tailnetV6.Contains(a):
		return management.AddressTailnet
	case a.IsPrivate() || a.IsLinkLocalUnicast():
		return management.AddressHome
	}
	return management.AddressOther
}

func KindRank(kind string) int {
	switch kind {
	case management.AddressTailnet:
		return 0
	case management.AddressHome:
		return 1
	}
	return 2
}

func HomeAddresses(listen string, tls bool, interfaces func() ([]net.Addr, error), dualStack bool, encrypted func(netip.Addr) bool) management.HomeAddresses {
	host, port, err := net.SplitHostPort(listen)
	if err != nil || port == "" || port == "0" {
		return management.HomeAddresses{Addresses: []management.HomeAddress{}, Why: management.WhyNoAddress}
	}
	host = strings.Trim(host, "[]")
	scheme := "http"
	if tls {
		scheme = "https"
	}
	build := func(h string) string {
		return scheme + "://" + net.JoinHostPort(strings.ReplaceAll(h, "%", "%25"), port)
	}
	ip, parseErr := netip.ParseAddr(host)
	out := management.HomeAddresses{Addresses: []management.HomeAddress{}}
	if parseErr != nil {
		if thismachine.IsLoopback(host) {
			out.Why = management.WhyLoopback
			return out
		}
		if host == "" {
			ip = netip.IPv6Unspecified()
		} else {
			out.Addresses = append(out.Addresses, management.HomeAddress{URL: build(host), Kind: management.AddressOther})
			out.Reachable = true
			return out
		}
	}
	var candidates []netip.Addr
	switch {
	case ip.IsUnspecified():
		wantV4, wantV6 := ip.Is4() || dualStack, ip.Is6() && !ip.Is4In6()
		addrs, err := interfaces()
		if err != nil {
			out.Why = management.WhyNoAddress
			return out
		}
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			own, ok := netip.AddrFromSlice(n.IP)
			if !ok {
				continue
			}
			own = own.Unmap()
			if thismachine.IsLoopback(own.String()) || own.IsUnspecified() || own.IsMulticast() || own.IsLinkLocalMulticast() {
				continue
			}
			if own.Is6() && own.IsLinkLocalUnicast() {
				continue
			}
			if own.Is6() && !wantV6 || own.Is4() && !wantV4 {
				continue
			}
			if !slices.Contains(candidates, own) {
				candidates = append(candidates, own)
			}
		}
	case thismachine.IsLoopback(ip.String()):
		out.Why = management.WhyLoopback
		return out
	default:
		candidates = []netip.Addr{ip.Unmap()}
	}
	refused := false
	for _, c := range candidates {
		if scheme == "http" && !onHomeNetwork(c) && (encrypted == nil || !encrypted(c)) {
			refused = true
			continue
		}
		out.Addresses = append(out.Addresses, management.HomeAddress{URL: build(c.String()), Kind: addressKind(c)})
	}
	slices.SortStableFunc(out.Addresses, func(a, b management.HomeAddress) int {
		if d := KindRank(a.Kind) - KindRank(b.Kind); d != 0 {
			return d
		}
		return strings.Compare(a.URL, b.URL)
	})
	out.Reachable = len(out.Addresses) > 0
	switch {
	case out.Reachable:
	case refused:
		out.Why = management.WhyNeedsHTTPS
	default:
		out.Why = management.WhyNoAddress
	}
	return out
}
