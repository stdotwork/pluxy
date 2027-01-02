package link

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/management"
)

const (
	HomeSettingsFile = "home-settings.json"
	SettingsFormat   = 1
	msgSettings      = "settings"
	tellsRouting     = "routing_receipt"
	maxHomePackages  = 256
	maxHomeConfig    = 1 << 20
)

type HomePackage struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
	Version string `json:"version,omitempty"`

	Source packages.Source `json:"source,omitzero"`
}

type HomeSettings struct {
	Config   json.RawMessage `json:"config,omitempty"`
	Packages []HomePackage   `json:"packages"`
}

type settingsMessage struct {
	Type           string `json:"type"`
	Format         int    `json:"format"`
	RoutingReceipt string `json:"routing_receipt,omitempty"`
	HomeSettings
}

func (s HomeSettings) Empty() bool { return len(s.Config) == 0 && len(s.Packages) == 0 }

func (s HomeSettings) equal(o HomeSettings) bool {
	return bytes.Equal(s.Config, o.Config) && slices.Equal(s.Packages, o.Packages)
}

func (s HomeSettings) invalid() error {
	if len(s.Config) == 0 {
		return errors.New("it carries no config")
	}
	if len(s.Config) > maxHomeConfig {
		return fmt.Errorf("its config is larger than %d bytes", maxHomeConfig)
	}
	var probe map[string]json.RawMessage
	if json.Unmarshal(s.Config, &probe) != nil || probe == nil {
		return errors.New("its config is not a JSON object")
	}
	if len(s.Packages) > maxHomePackages {
		return fmt.Errorf("it names more than %d extensions", maxHomePackages)
	}
	return nil
}

func (s HomeSettings) checked() HomeSettings {
	out := HomeSettings{Packages: []HomePackage{}}
	var compact bytes.Buffer
	if json.Compact(&compact, s.Config) == nil {
		out.Config = compact.Bytes()
	}
	for _, p := range s.Packages {
		publisher, name, ok := strings.Cut(p.ID, "/")
		if !ok || !wordy(publisher, maxName) || !wordy(name, maxName) || slices.ContainsFunc(out.Packages, func(o HomePackage) bool { return o.ID == p.ID }) {
			continue
		}
		if !host.ValidVersion(p.Version) {
			p.Version = ""
		}
		if p.Source.Check() != nil || p.Source.ID != "" && p.Source.ID != p.ID {
			p.Source = packages.Source{}
		}
		out.Packages = append(out.Packages, p)
	}
	return out
}

func (h *Home) ShareSettings(s HomeSettings) {
	h.share(func() bool {
		changed := h.sharedSettings.share(s)
		if changed && len(h.conns) != 0 {
			h.changed()
		}
		return changed
	})
}

type settingsDelivery struct {
	revision uint64
	limit    *[]string
	receipt  string
	state    string
}

func (d settingsDelivery) matches(revision uint64, limit *[]string) bool {
	return d.revision == revision && d.limit == limit
}

func (h *Home) sendSettings(ctx context.Context, c *homeConn, limit *[]string) error {
	h.mu.Lock()
	s, filter := h.sharedSettings, h.onLimited
	if !s.set || c.settings.matches(s.rev, limit) {
		h.mu.Unlock()
		return nil
	}
	m := settingsMessage{Type: msgSettings, Format: SettingsFormat, HomeSettings: s.value}
	if c.tellsRouting {
		m.RoutingReceipt = randomText(12)
	}
	c.settings = settingsDelivery{revision: s.rev, limit: limit, receipt: m.RoutingReceipt}
	h.mu.Unlock()
	if limit != nil && filter != nil {
		m.HomeSettings = filter(m.HomeSettings, *limit)
	}
	return c.send(ctx, m)
}

func (n *Node) HomeSettings() HomeSettings {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.settings.value
}

type RoutingRevision uint64

func (n *Node) OnSettings(take func(HomeSettings, RoutingRevision) bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.settings.on = func(s HomeSettings) {
		next := n.routing.latest + 1
		if take(s, next) {
			n.routing.latest = next
			n.routing.state = management.RoutingApplying
		}
	}
}

func (n *Node) CheckRestoredRouting(matches func(json.RawMessage) bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.link != nil && !n.settings.value.Empty() {
		n.routing.matchesRestored = matches
	}
}

type routingSync struct {
	matchesRestored func(json.RawMessage) bool
	latest, settled RoutingRevision
	state, refusal  string
	receipt         string
	last            time.Time
}

func (r routingSync) stateNow() string {
	if r.refusal != "" {
		return r.refusal
	}
	return cmpOr(r.state, management.RoutingUnknown)
}

func (r routingSync) status() *management.RoutingSync {
	s := &management.RoutingSync{State: r.stateNow()}
	if !r.last.IsZero() {
		at := r.last
		s.LastAppliedAt = &at
	}
	return s
}

func (n *Node) receiveSettings(p *peer, l *homeLink, raw json.RawMessage) {
	var m settingsMessage
	err := json.Unmarshal(raw, &m)
	n.mu.Lock()
	defer n.finishRoutingChange(n.routing)
	if n.link != l || n.online != p {
		return
	}
	n.routing.receipt = ""
	if wordy(m.RoutingReceipt, 16) {
		n.routing.receipt = m.RoutingReceipt
	}
	switch {
	case err != nil || m.Format != SettingsFormat:
		log.Printf("error: link: your home's settings message cannot be read (format %d, this pluxy reads %d), so the settings it applies stay as they were: %v", m.Format, SettingsFormat, err)
		n.routing.refusal = management.RoutingIncompatible
		if err != nil || m.Format == 0 {
			n.routing.refusal = management.RoutingRejected
		}
	case !n.settings.set(l.HomeID, l.LeaseLink, m.HomeSettings):
		n.routing.refusal = management.RoutingRejected
	default:
		n.routing.refusal = ""
		r := &n.routing
		if r.state == "" && r.receipt != "" && r.matchesRestored != nil && r.matchesRestored(m.Config) {
			r.state = management.RoutingApplied
		}
	}
}

func (n *Node) RoutingResult(rev RoutingRevision, applied bool) {
	n.mu.Lock()
	defer n.finishRoutingChange(n.routing)
	if rev <= n.routing.settled || rev > n.routing.latest {
		return
	}
	if applied {
		n.routing.settled = rev
		n.routing.last = n.now().UTC()
	}
	if rev == n.routing.latest {
		if applied {
			n.routing.state = management.RoutingApplied
		} else {
			n.routing.state = management.RoutingFailed
		}
	}
}

func (n *Node) finishRoutingChange(was routingSync) {
	stateChanged := was.stateNow() != n.routing.stateNow()
	changed := stateChanged || was.last != n.routing.last
	report := stateChanged || was.receipt != n.routing.receipt
	f := n.onChange
	n.mu.Unlock()
	if report {
		n.pokeStatus()
	}
	if changed && f != nil {
		f()
	}
}

func newKeptSettings(path string, validConfig func(json.RawMessage) error) keptCopy[HomeSettings] {
	empty := HomeSettings{Packages: []HomePackage{}}
	return keptCopy[HomeSettings]{file: jsonFile[homeCopy[HomeSettings]]{path: path}, what: "settings", value: empty, empty: empty,
		equal: HomeSettings.equal, check: HomeSettings.checked,
		reject: func(s HomeSettings) error {
			if err := s.invalid(); err != nil {
				return err
			}
			return validConfig(s.Config)
		}}
}
