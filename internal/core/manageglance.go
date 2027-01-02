package core

import (
	"cmp"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/accountview"
	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func (c *Core) handleGlance(m *server.Management) {
	m.Handle("GET /glance", func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusOK, c.glance(m.Views(), time.Now()))
	})
}

func (c *Core) glance(views []management.Account, now time.Time) management.GlanceReply {
	s := c.cur.Load()
	installed := c.installedExtensions()
	title := func(ext string) string {
		return c.providerTitle(s, ext)
	}
	r := buildGlance(views, installed, title, now)
	r.Notices = append(c.stateTrouble(), c.crashingProviders(title)...)
	r.Notices = append(r.Notices, c.offeredUpdates()...)
	r.Notices = append(r.Notices, goneKeyNotices(views)...)
	r.Alerts = c.alerts.active()
	r.LinkRequests = c.home.Waiting()
	return r
}

func (c *Core) crashingProviders(title func(ext string) string) []string {
	var notices []string
	for _, e := range c.Status().Extensions {
		if e.Current && (e.State == host.StateQuarantined || e.State == host.StateCrashed && e.Crashes > 1) {
			notices = append(notices, fmt.Sprintf("%s does not answer: %s keeps stopping (%s). pluxy starts it again by itself; pluxy log show says more",
				title(e.ID), e.ID, cleanText(e.LastError)))
		}
	}
	return notices
}

func goneKeyNotices(views []management.Account) []string {
	var notices []string
	for _, a := range views {
		if len(a.GoneKeys) > 0 {
			notices = append(notices, fmt.Sprintf("Account %s is %s", cleanText(cmp.Or(a.Name, a.ID)), accountview.GoneKeys(a)))
		}
	}
	return notices
}

func (c *Core) installedExtensions() map[string]bool {
	exts := c.Status().Extensions
	installed := make(map[string]bool, len(exts))
	for _, e := range exts {
		installed[e.ID] = true
	}
	return installed
}

func accountNeedsYou(a management.Account, installed map[string]bool) bool {
	if a.Disabled {
		return false
	}
	switch a.Health.State {
	case management.HealthNeedsLogin, management.HealthBanned, management.HealthBroken:
		return true
	}
	if a.State == cred.StateReauth || a.State == cred.StateHeld {
		return true
	}
	return a.Extension != "" && !installed[a.Extension]
}

func glanceLimits(limits []protocol.QuotaLimit) []protocol.QuotaLimit {
	var plain, grouped []protocol.QuotaLimit
	for _, l := range limits {
		switch {
		case l.ID == "" || l.Feature || l.Paid:
		case len(l.Models) > 0:
			if l.WindowSeconds > 0 {
				grouped = append(grouped, l)
			}
		default:
			plain = append(plain, l)
		}
	}
	if len(plain) > 0 {
		return plain
	}
	tightest := map[int64]protocol.QuotaLimit{}
	for _, l := range grouped {
		pct, ok := usedPercent(l)
		if !ok {
			continue
		}
		if had, ok := tightest[l.WindowSeconds]; ok {
			if hadPct, _ := usedPercent(had); hadPct >= pct {
				continue
			}
		}
		tightest[l.WindowSeconds] = l
	}
	out := make([]protocol.QuotaLimit, 0, len(tightest))
	for seconds, l := range tightest {
		l.ID, l.Label = "window_"+strconv.FormatInt(seconds, 10), windowLabel(seconds, l.Label)
		out = append(out, l)
	}
	return out
}

func windowLabel(seconds int64, fallback string) string {
	switch {
	case seconds == 5*3600:
		return "5-hour limit"
	case seconds == 86400:
		return "Daily limit"
	case seconds == 7*86400:
		return "Weekly limit"
	case seconds >= 28*86400 && seconds <= 31*86400:
		return "Monthly limit"
	}
	return fallback
}

func kindRank(kind string) int {
	switch kind {
	case "":
		return 0
	case protocol.CredentialAPIKey:
		return 1
	}
	return 2
}

func servingKinds(views []management.Account) map[string]string {
	type best struct {
		priority int
		kind     string
	}
	picked := map[string]best{}
	for _, a := range views {
		if a.QuotaOnly {
			continue
		}
		cur, ok := picked[a.Extension]
		if !ok || a.Priority > cur.priority || (a.Priority == cur.priority && kindRank(a.Kind) > kindRank(cur.kind)) {
			picked[a.Extension] = best{priority: a.Priority, kind: a.Kind}
		}
	}
	kinds := make(map[string]string, len(picked))
	for ext, b := range picked {
		kinds[ext] = b.kind
	}
	return kinds
}

func buildGlance(views []management.Account, installed map[string]bool, title func(string) string, now time.Time) management.GlanceReply {
	type limit struct {
		poolLimit
		reporting, grouped, lastAccount int
	}
	type provider struct {
		title    string
		accounts int
		limits   map[string]*limit
	}
	providers := map[string]*provider{}
	serving := servingKinds(views)
	needsYou := 0
	for _, a := range views {
		if accountNeedsYou(a, installed) {
			needsYou++
			continue
		}
		if a.Disabled || a.QuotaOnly || a.Quota == nil || a.Quota.Quota == nil {
			continue
		}
		if want, ok := serving[a.Extension]; ok && a.Kind != want {
			continue
		}
		var matched []struct {
			limit protocol.QuotaLimit
			pct   float64
		}
		for _, l := range glanceLimits(a.Quota.Quota.Limits) {
			if pct, ok := usedPercent(l); ok {
				matched = append(matched, struct {
					limit protocol.QuotaLimit
					pct   float64
				}{l, pct})
			}
		}
		if len(matched) == 0 {
			continue
		}
		p := providers[a.Extension]
		if p == nil {
			p = &provider{title: title(a.Extension), limits: map[string]*limit{}}
			providers[a.Extension] = p
		}
		p.accounts++
		for _, m := range matched {
			l := m.limit
			pl := p.limits[l.ID]
			if pl == nil {
				label := l.Label
				if label == "" && l.WindowSeconds > 0 {
					label = windowLabel(l.WindowSeconds, l.ID)
				}
				pl = &limit{poolLimit: poolLimit{label: cmp.Or(label, l.ID)}}
				p.limits[l.ID] = pl
			}
			if pl.lastAccount != p.accounts {
				pl.lastAccount = p.accounts
				pl.reporting++
				if len(l.Models) > 0 {
					pl.grouped++
				}
			}
			pl.members = append(pl.members, poolMember{left: leftPercent(m.pct), resetsAt: l.ResetsAt})
		}
	}
	pools := make([]management.GlancePool, 0, len(providers))
	for ext, p := range providers {
		if len(p.limits) == 0 {
			continue
		}
		limits := make([]management.GlanceLimit, 0, len(p.limits))
		for id, pl := range p.limits {
			left, resets := pooled(pl.members, now)
			limits = append(limits, management.GlanceLimit{
				ID:                 id,
				Label:              pl.label,
				LeftPercent:        int(left),
				ResetsAt:           resets,
				ReportingAccounts:  pl.reporting,
				ModelGroupAccounts: pl.grouped,
			})
		}
		slices.SortFunc(limits, func(a, b management.GlanceLimit) int {
			return cmp.Or(cmp.Compare(a.LeftPercent, b.LeftPercent), strings.Compare(a.ID, b.ID))
		})
		pools = append(pools, management.GlancePool{
			Extension: ext,
			Title:     p.title,
			Accounts:  p.accounts,
			Limits:    limits,
		})
	}
	slices.SortFunc(pools, func(a, b management.GlancePool) int {
		return cmp.Or(strings.Compare(a.Title, b.Title), strings.Compare(a.Extension, b.Extension))
	})
	return management.GlanceReply{NeedsYou: needsYou, Pools: pools}
}
