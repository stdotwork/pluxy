package link

import (
	"context"
	"encoding/json"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	maxStatusAccounts = 200
	maxStatusPackages = 100
	maxStatusField    = 128
	maxStatusBytes    = maxMessage - 4<<10
	statusEvery       = 5 * time.Second
)

type statusMessage struct {
	Type         string                     `json:"type"`
	Accounts     []management.DeviceAccount `json:"accounts"`
	MoreAccounts int                        `json:"more_accounts,omitempty"`
	Packages     []management.DevicePackage `json:"packages"`
	MorePackages int                        `json:"more_packages,omitempty"`
}

func (m statusMessage) equal(o statusMessage) bool {
	return slices.Equal(m.Accounts, o.Accounts) && slices.Equal(m.Packages, o.Packages) &&
		m.MoreAccounts == o.MoreAccounts && m.MorePackages == o.MorePackages
}

func (n *Node) SetAccountStatus(accounts []management.DeviceAccount) {
	n.mu.Lock()
	n.statusAccounts = slices.Clone(accounts)
	n.mu.Unlock()
	n.pokeStatus()
}

func (n *Node) SetPackageStatus(packages []management.DevicePackage) {
	n.mu.Lock()
	n.statusPackages = slices.Clone(packages)
	n.mu.Unlock()
	n.pokeStatus()
}

func (n *Node) pokeStatus() {
	select {
	case n.statusOut <- struct{}{}:
	default:
	}
}

func (n *Node) sendStatus(ctx context.Context, p *peer) {
	var sent *statusMessage
	for {
		n.mu.Lock()
		cur := boundStatus(n.statusAccounts, n.statusPackages)
		every := n.statusEvery
		n.mu.Unlock()
		if sent == nil || !cur.equal(*sent) {
			if err := p.send(ctx, cur); err != nil {
				log.Printf("link: telling your home this device's accounts and packages: %v", err)
				return
			}
			sent = &cur
			select {
			case <-ctx.Done():
				return
			case <-time.After(every):
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-n.statusOut:
		}
	}
}

func boundStatus(accounts []management.DeviceAccount, packages []management.DevicePackage) statusMessage {
	m := statusMessage{Type: msgStatus, Accounts: []management.DeviceAccount{}, Packages: []management.DevicePackage{}}
	for _, a := range accounts {
		if a, ok := cleanAccount(a); ok {
			m.Accounts = append(m.Accounts, a)
		}
	}
	for _, p := range packages {
		if p, ok := cleanPackage(p); ok {
			m.Packages = append(m.Packages, p)
		}
	}
	slices.SortFunc(m.Accounts, func(a, b management.DeviceAccount) int { return strings.Compare(a.ID, b.ID) })
	slices.SortFunc(m.Packages, func(a, b management.DevicePackage) int { return strings.Compare(a.ID, b.ID) })
	m.Accounts, m.MoreAccounts = keepFirst(m.Accounts, maxStatusAccounts)
	m.Packages, m.MorePackages = keepFirst(m.Packages, maxStatusPackages)
	for {
		b, err := json.Marshal(m)
		if err == nil && len(b) <= maxStatusBytes {
			return m
		}
		switch {
		case len(m.Accounts) > 0:
			m.Accounts, m.MoreAccounts = m.Accounts[:len(m.Accounts)-1], m.MoreAccounts+1
		case len(m.Packages) > 0:
			m.Packages, m.MorePackages = m.Packages[:len(m.Packages)-1], m.MorePackages+1
		default:
			return m
		}
	}
}

func keepFirst[T any](list []T, most int) ([]T, int) {
	if len(list) <= most {
		return list, 0
	}
	return list[:most], len(list) - most
}

func cleanAccount(a management.DeviceAccount) (management.DeviceAccount, bool) {
	a = management.DeviceAccount{ID: cleanTo(a.ID, maxStatusField), Name: cleanTo(a.Name, maxStatusField), Label: cleanTo(a.Label, maxStatusField),
		Extension: cleanTo(a.Extension, maxStatusField), Source: cleanTo(a.Source, maxName), State: cleanTo(a.State, maxName),
		Reason: cleanTo(a.Reason, maxReason), Disabled: a.Disabled}
	return a, a.ID != "" && a.State != ""
}

func cleanPackage(p management.DevicePackage) (management.DevicePackage, bool) {
	p = management.DevicePackage{ID: cleanTo(p.ID, maxStatusField), Version: cleanTo(p.Version, maxName), State: cleanTo(p.State, maxName),
		Error: cleanTo(p.Error, maxReason)}
	return p, protocol.ValidPackageID(p.ID) && p.State != ""
}

func (h *Home) takeStatus(c *homeConn, device string, m statusMessage) {
	accounts, packages := m.Accounts, m.Packages
	more := max(m.MoreAccounts, 0)
	morePackages := max(m.MorePackages, 0)
	if len(accounts) > maxStatusAccounts {
		more += len(accounts) - maxStatusAccounts
	}
	if len(packages) > maxStatusPackages {
		morePackages += len(packages) - maxStatusPackages
	}
	got := boundStatus(accounts[:min(len(accounts), maxStatusAccounts)], packages[:min(len(packages), maxStatusPackages)])
	s := management.DeviceStatus{ReportedAt: h.stamp(), Accounts: got.Accounts, MoreAccounts: min(more+got.MoreAccounts, 1<<20),
		Packages: got.Packages, MorePackages: min(morePackages+got.MorePackages, 1<<20)}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.devices.index(device) < 0 || h.replacedLocked(device, c) {
		return
	}
	h.statuses[device] = s
	h.changed()
}
