package core

import (
	"context"
	"net/netip"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/internal/thismachine"
	"github.com/stdotwork/pluxy/management"
)

const addressesTold = 5 * time.Minute

func (c *Core) pokeAddresses() {
	select {
	case c.addressesDue <- struct{}{}:
	default:
	}
}

func (c *Core) tellDevicesAddresses(ctx context.Context) {
	t := time.NewTicker(addressesTold)
	defer t.Stop()
	for {
		if c.home.AnyOnline() {
			if addresses := c.addressesForDevices(ctx); ctx.Err() == nil {
				c.home.ShareAddresses(addresses)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-c.addressesDue:
		case <-t.C:
		}
	}
}

func (c *Core) addressesForDevices(ctx context.Context) []management.HomeAddress {
	out := c.homeAddresses(ctx).Addresses
	snap := c.cur.Load()
	if snap == nil {
		return out
	}
	running, _ := c.networkListen()
	next := pendingListen(snap, running)
	if next == "" && snap.fileTLS == snap.Config.TLS {
		return out
	}
	if next == "" {
		next = running
	}
	afterRestart := link.HomeAddresses(next, snap.fileTLS.Enable, thismachine.NetworkAddrs, wildcardDualStack(), func(a netip.Addr) bool {
		return c.network.EncryptsWithin(ctx, a, addressesReused)
	})
	for _, a := range afterRestart.Addresses {
		if !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

func (c *Core) codeAddresses(ctx context.Context, given string) ([]string, error) {
	var out []string
	if given != "" {
		address, err := link.GivenAddress(given)
		if err != nil {
			return nil, err
		}
		out = append(out, address)
	}
	for _, a := range c.addressesForDevices(ctx) {
		if address, err := link.NormalizeAddress(a.URL); err == nil && !slices.Contains(out, address) {
			out = append(out, address)
		}
	}
	if len(out) == 0 {
		return nil, &link.HomeError{Code: "not_reachable", Message: "no other computer can reach this pluxy, so a join code would link none: let it listen beyond this computer (pluxy settings set listen=0.0.0.0:7589), share it on your tailnet (pluxy network share tailscale), or give the address other computers reach it at"}
	}
	return out, nil
}
