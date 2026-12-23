package core

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/internal/link"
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
	afterRestart := link.HomeAddresses(next, snap.fileTLS.Enable, net.InterfaceAddrs, wildcardDualStack(), func(a netip.Addr) bool {
		return c.network.EncryptsWithin(ctx, a, addressesReused)
	})
	for _, a := range afterRestart.Addresses {
		if !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}
