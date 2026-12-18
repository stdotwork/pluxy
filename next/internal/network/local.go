package network

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/next/internal/link"
	"github.com/stdotwork/pluxy/next/management"
)

type Local struct {
	Listen     func() (listen string, tls bool)
	Shown      func(listen string) string
	Interfaces func() ([]net.Addr, error)
	DualStack  bool
	Encrypted  func(ctx context.Context, addr netip.Addr, within time.Duration) bool
}

func (Local) ID() string { return management.NetworkLocal }

func (Local) Label() string { return "Local network" }

func (Local) Direct() bool { return true }

func (Local) Encrypts(context.Context, netip.Addr) bool { return false }

func (l Local) Status(ctx context.Context) management.NetworkMethod {
	return l.RecentStatus(ctx, EncryptsFresh)
}

func (l Local) RecentStatus(ctx context.Context, within time.Duration) management.NetworkMethod {
	listen, tls := l.Listen()
	scheme := "http"
	if tls {
		scheme = "https"
	}
	shown := listen
	if l.Shown != nil {
		shown = l.Shown(listen)
	}
	detail, _ := json.Marshal(management.LocalDetail{Listen: shown, Scheme: scheme})
	s := management.NetworkMethod{State: management.LocalReachable, Detail: detail}
	encrypted := func(a netip.Addr) bool { return l.Encrypted != nil && l.Encrypted(ctx, a, within) }
	got := link.HomeAddresses(listen, tls, l.Interfaces, l.DualStack, encrypted)
	for _, a := range got.Addresses {
		s.Addresses = append(s.Addresses, management.NetworkAddress(a))
	}
	if !got.Reachable {
		s.State = got.Why
		s.Problem = localProblem(got.Why, listen)
	}
	return s
}

func localProblem(why, listen string) *management.NetworkProblem {
	port := "7589"
	if _, p, err := net.SplitHostPort(listen); err == nil && p != "" && p != "0" {
		port = p
	}
	switch why {
	case management.LocalLoopback:
		return &management.NetworkProblem{Code: why,
			Message: "pluxy listens only on this computer, so no other computer can reach it on the local network.",
			Fix:     "open it to other computers in Settings, Network, or run pluxy settings set listen=0.0.0.0:" + port + " (it says when pluxy restart is needed)"}
	case management.LocalNeedsHTTPS:
		return &management.NetworkProblem{Code: why,
			Message: "pluxy's addresses are on no home network or tailnet, and other computers reach those only over https.",
			Fix:     "turn on Use HTTPS in Settings, Network, so pluxy's addresses are https ones"}
	}
	return &management.NetworkProblem{Code: management.LocalNoAddress,
		Message: "this computer has no network address other computers could reach pluxy at.",
		Fix:     "connect this computer to a network, then check again"}
}

func ReachedAt(listen string, tls, dualStack bool, own []netip.Addr, name string) []management.NetworkAddress {
	nets := make([]net.Addr, 0, len(own))
	for _, a := range own {
		nets = append(nets, &net.IPNet{IP: a.AsSlice(), Mask: net.CIDRMask(a.BitLen(), a.BitLen())})
	}
	got := link.HomeAddresses(listen, tls, func() ([]net.Addr, error) { return nets, nil }, dualStack, func(a netip.Addr) bool { return slices.Contains(own, a) })
	var out []management.NetworkAddress
	for _, a := range got.Addresses {
		u, err := url.Parse(a.URL)
		if err != nil {
			continue
		}
		if ip, err := netip.ParseAddr(u.Hostname()); err == nil && slices.Contains(own, ip.Unmap()) {
			out = append(out, management.NetworkAddress(a))
		}
	}
	if len(out) == 0 || name == "" {
		return out
	}
	u, _ := url.Parse(out[0].URL)
	named := management.NetworkAddress{URL: u.Scheme + "://" + net.JoinHostPort(name, u.Port()), Kind: out[0].Kind}
	return append([]management.NetworkAddress{named}, out...)
}
