package link

import (
	"errors"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"syscall"

	"github.com/stdotwork/pluxy/internal/thismachine"
	"github.com/stdotwork/pluxy/management"
)

func CodeUnreached(err error) string {
	var u *unreachableError
	if errors.As(err, &u) && u.code != "" {
		return u.code
	}
	return management.HomeUnreachable
}

func (n *Node) diagnosed(addresses []string, errs map[string]error, err error) error {
	var u *unreachableError
	if !errors.As(err, &u) {
		return err
	}
	ifaces, ierr := thismachine.NetworkAddrs()
	if ierr != nil {
		return err
	}
	code, why := unreached(addresses, errs, ifaces)
	if code == "" {
		return err
	}
	var reasons []string
	for _, a := range addresses {
		if reason := joinTrouble(errs[a]); !slices.Contains(reasons, reason) {
			reasons = append(reasons, reason)
		}
	}
	return &unreachableError{cause: u.cause, code: code, why: why + " (" + strings.Join(reasons, "; ") + ")"}
}

func unreached(addresses []string, errs map[string]error, ifaces []net.Addr) (code, why string) {
	var networks []netip.Prefix
	tailnet := false
	for _, a := range ifaces {
		if p, err := netip.ParsePrefix(a.String()); err == nil {
			p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits())
			if addressKind(p.Addr()) == management.AddressTailnet {
				tailnet = true
			}
			networks = append(networks, p.Masked())
		}
	}
	elsewhere, silent, off := false, false, false
	for _, address := range addresses {
		u, err := url.Parse(address)
		if err != nil {
			return "", ""
		}
		err = errs[address]
		if errors.Is(err, syscall.ECONNREFUSED) {
			return management.HomeNotRunning, "your home's computer answers, but pluxy on it does not. Check that pluxy runs there, and make another join code if its port changed"
		}
		ip, perr := netip.ParseAddr(u.Hostname())
		if perr != nil {
			if strings.HasSuffix(u.Hostname(), ".ts.net") && !tailnet {
				elsewhere = true
				continue
			}
			return "", ""
		}
		here := false
		for _, p := range networks {
			here = here || p.Contains(ip.Unmap()) && !p.Addr().IsLoopback()
		}
		switch kind := addressKind(ip); {
		case kind == management.AddressTailnet && !tailnet, kind == management.AddressHome && !here:
			elsewhere = true
		case kind == management.AddressHome && (errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.EHOSTDOWN)):
			off = true
		case kind != management.AddressOther && timedOut(err):
			silent = true
		default:
			return "", ""
		}
	}
	switch {
	case silent:
		return management.HomeBlocked, "your home does not answer, though this computer is on its network. A firewall there most likely blocks pluxy, or the computer is asleep. Check that it is awake and that its firewall lets pluxy through"
	case off:
		return management.HomeOff, "your home's computer is not on this network now. Check that it is on. If it is, this network keeps its computers apart, as guest networks do: run Tailscale on both"
	case elsewhere:
		return management.HomeElsewhere, "this computer is not on your home's network. Check that both are on the same one, or run Tailscale on both and make another join code"
	}
	return "", ""
}
