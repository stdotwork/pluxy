package link

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

var (
	ErrDeviceAway = errors.New("that computer is not connected now")
	ErrDeviceOld  = errors.New("that computer runs a pluxy too old to be asked: update pluxy on it")
)

func (n *Node) SetMissing(providers []management.MissingProvider) {
	n.mu.Lock()
	n.missing = boundMissing(providers)
	n.mu.Unlock()
	select {
	case n.missingOut <- struct{}{}:
	default:
	}
}

func (n *Node) OnInstall(f func()) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.onInstall = f
}

func boundMissing(providers []management.MissingProvider) []management.MissingProvider {
	out := []management.MissingProvider{}
	for _, p := range slices.SortedStableFunc(slices.Values(providers), func(a, b management.MissingProvider) int { return strings.Compare(a.ID, b.ID) }) {
		if len(out) == maxMissing {
			break
		}
		if !protocol.ValidPackageID(p.ID) || len(out) > 0 && out[len(out)-1].ID == p.ID {
			continue
		}
		out = append(out, management.MissingProvider{ID: p.ID, Title: cleanTo(p.Title, maxStatusField), State: cleanTo(p.State, maxName), Why: cleanTo(p.Why, maxReason), RetryAt: p.RetryAt})
	}
	return out
}

func sameMissing(a, b []management.MissingProvider) bool {
	return slices.EqualFunc(a, b, func(a, b management.MissingProvider) bool {
		return a.ID == b.ID && a.Title == b.Title && a.State == b.State && a.Why == b.Why &&
			(a.RetryAt == b.RetryAt || a.RetryAt != nil && b.RetryAt != nil && a.RetryAt.Equal(*b.RetryAt))
	})
}

func missingIDs(providers []management.MissingProvider) []string {
	ids := []string{}
	for _, p := range providers {
		ids = append(ids, p.ID)
	}
	return ids
}

func (n *Node) sendMissing(ctx context.Context, p *peer) {
	var sent []management.MissingProvider
	for first := true; ; first = false {
		n.mu.Lock()
		cur := n.missing
		n.mu.Unlock()
		if first || !sameMissing(cur, sent) {
			if cur == nil {
				cur = []management.MissingProvider{}
			}
			if err := p.send(ctx, missingMessage{Type: msgMissing, Extensions: missingIDs(cur), Providers: cur}); err != nil {
				log.Printf("link: telling your home which providers this device lacks: %v", err)
				return
			}
			sent = cur
		}
		select {
		case <-ctx.Done():
			return
		case <-n.missingOut:
		}
	}
}

type providerReport struct {
	providers []management.MissingProvider
	at        time.Time
}

func (h *Home) takeMissing(c *homeConn, device string, m missingMessage) {
	providers := m.Providers
	if providers == nil {
		for _, id := range m.Extensions {
			providers = append(providers, management.MissingProvider{ID: id})
		}
	}
	providers = boundMissing(providers)
	ids := missingIDs(providers)
	h.mu.Lock()
	defer h.mu.Unlock()
	i := h.devices.index(device)
	if i < 0 || h.replacedLocked(device, c) {
		return
	}
	c.installs = m.Providers != nil
	changed := !sameMissing(h.missing[device].providers, providers)
	if changed {
		h.missing[device] = providerReport{providers: providers, at: h.stamp()}
	}
	if !slices.Equal(ids, h.devices.list[i].Missing) && len(ids)+len(h.devices.list[i].Missing) > 0 {
		devices := slices.Clone(h.devices.list)
		devices[i].Missing, devices[i].MissingAt = ids, nil
		if len(ids) > 0 {
			at := h.missing[device].at
			devices[i].MissingAt = &at
		}
		if err := h.putDevices(devices); err != nil {
			log.Printf("error: %v", err)
		}
		changed = true
	}
	if changed {
		h.changed()
	}
}

func (h *Home) AskToInstall(ctx context.Context, device string) (management.Device, error) {
	if h.devices.broken != nil {
		return management.Device{}, h.devices.broken
	}
	h.mu.Lock()
	i := h.devices.index(device)
	if i < 0 {
		h.mu.Unlock()
		return management.Device{}, ErrNotFound
	}
	view, c := h.view(h.devices.list[i]), h.conns[device]
	able := c != nil && c.installs
	h.mu.Unlock()
	switch {
	case c == nil:
		return management.Device{}, ErrDeviceAway
	case !able:
		return management.Device{}, ErrDeviceOld
	}
	if err := c.send(ctx, message{Type: msgInstall}); err != nil {
		return management.Device{}, ErrDeviceAway
	}
	return view, nil
}
