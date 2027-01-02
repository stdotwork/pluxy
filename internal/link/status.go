package link

import (
	"context"
	"encoding/json"
	"log"
	"reflect"
	"slices"
	"sort"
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
	RoutingReceipt string                     `json:"routing_receipt,omitempty"`
	RoutingState   string                     `json:"routing_state,omitempty"`
	Tools          []management.DeviceTool    `json:"tools,omitempty"`
	Type           string                     `json:"type"`
	Accounts       []management.DeviceAccount `json:"accounts"`
	MoreAccounts   int                        `json:"more_accounts,omitempty"`
	Packages       []management.DevicePackage `json:"packages"`
	MorePackages   int                        `json:"more_packages,omitempty"`
}

func (m statusMessage) equal(o statusMessage) bool {
	return m.RoutingReceipt == o.RoutingReceipt && m.RoutingState == o.RoutingState && slices.Equal(m.Tools, o.Tools) &&
		reflect.DeepEqual(m.Accounts, o.Accounts) && slices.Equal(m.Packages, o.Packages) &&
		m.MoreAccounts == o.MoreAccounts && m.MorePackages == o.MorePackages
}

func (n *Node) SetToolStatus(clients []management.SetupClient) {
	var tools []management.DeviceTool
	for _, c := range clients {
		if c.State == management.ClientStateConfigured || c.State == management.ClientStateNeedsUpdate {
			tools = append(tools, management.DeviceTool{ID: c.ID, Name: c.Name, State: c.State})
		}
	}
	if previous := n.statusTools.Swap(&tools); previous == nil || !slices.Equal(*previous, tools) {
		n.pokeStatus()
	}
}

func (n *Node) AccountReporter() func([]management.DeviceAccount) {
	n.mu.Lock()
	l := n.link
	n.mu.Unlock()
	return func(accounts []management.DeviceAccount) {
		n.mu.Lock()
		defer n.mu.Unlock()
		if n.link != l {
			return
		}
		n.statusAccounts = slices.Clone(accounts)
		n.pokeStatus()
	}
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
		if n.online != p {
			n.mu.Unlock()
			return
		}
		var tools []management.DeviceTool
		if v := n.statusTools.Load(); v != nil {
			tools = *v
		}
		cur := boundStatus(n.statusAccounts, n.statusPackages, tools, n.routing.stateNow(), n.routing.receipt)
		every := n.statusEvery
		n.mu.Unlock()
		if sent == nil || !cur.equal(*sent) {
			if err := p.send(ctx, cur); err != nil {
				log.Printf("link: sending this device's status to your home: %v", err)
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

func boundStatus(accounts []management.DeviceAccount, packages []management.DevicePackage, tools []management.DeviceTool, routing, receipt string) statusMessage {
	m := statusMessage{Type: msgStatus, Accounts: []management.DeviceAccount{}, Packages: []management.DevicePackage{}}
	switch routing {
	case management.RoutingUnknown, management.RoutingApplying, management.RoutingApplied,
		management.RoutingRejected, management.RoutingIncompatible, management.RoutingFailed:
		m.RoutingState, m.RoutingReceipt = routing, receipt
	}
	for _, t := range tools[:min(len(tools), 24)] {
		if t.State != management.ClientStateConfigured && t.State != management.ClientStateNeedsUpdate {
			continue
		}
		if id := clean(t.ID); id != "" {
			m.Tools = append(m.Tools, management.DeviceTool{ID: id, Name: clean(t.Name), State: t.State})
		}
	}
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
	fits := func(report statusMessage) bool {
		b, err := json.Marshal(report)
		return err == nil && len(b) <= maxStatusBytes
	}
	if fits(m) {
		return m
	}
	trim := func(drop int) statusMessage {
		report := m
		accounts := min(drop, len(m.Accounts))
		packages := drop - accounts
		report.Accounts = m.Accounts[:len(m.Accounts)-accounts]
		report.MoreAccounts += accounts
		report.Packages = m.Packages[:len(m.Packages)-packages]
		report.MorePackages += packages
		return report
	}
	drop := sort.Search(len(m.Accounts)+len(m.Packages), func(drop int) bool { return fits(trim(drop)) })
	out := trim(drop)
	out.Accounts = slices.Clone(out.Accounts)
	out.Packages = slices.Clone(out.Packages)
	return out
}

func keepFirst[T any](list []T, most int) ([]T, int) {
	if len(list) <= most {
		return list, 0
	}
	return list[:most], len(list) - most
}

func cleanAccount(a management.DeviceAccount) (management.DeviceAccount, bool) {
	var homeID string
	if a.Source == "home" && a.HomeAccountID != a.ID {
		homeID = cleanTo(a.HomeAccountID, maxStatusField)
	}
	a = management.DeviceAccount{ID: cleanTo(a.ID, maxStatusField), HomeAccountID: homeID,
		Name: cleanTo(a.Name, maxStatusField), Label: cleanTo(a.Label, maxStatusField),
		Extension: cleanTo(a.Extension, maxStatusField), Source: cleanTo(a.Source, maxName), State: cleanTo(a.State, maxName),
		Reason: cleanTo(a.Reason, maxReason), Disabled: a.Disabled, QuotaOnly: a.QuotaOnly}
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
	got := boundStatus(accounts[:min(len(accounts), maxStatusAccounts)], packages[:min(len(packages), maxStatusPackages)], m.Tools, m.RoutingState, "")
	s := management.DeviceStatus{RoutingState: got.RoutingState, Tools: got.Tools, ReportedAt: h.stamp(),
		Accounts: got.Accounts, MoreAccounts: min(more+got.MoreAccounts, 1<<20),
		Packages: got.Packages, MorePackages: min(morePackages+got.MorePackages, 1<<20)}
	h.mu.Lock()
	defer h.mu.Unlock()
	if c == nil || c.relinked || h.conns[device] != c || h.devices.index(device) < 0 {
		return
	}
	c.reported = true
	if m.RoutingReceipt != "" && m.RoutingReceipt == c.settings.receipt {
		c.settings.state = got.RoutingState
	}
	h.statuses[device] = s
	h.changed()
}
