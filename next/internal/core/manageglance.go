package core

import (
	"cmp"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/internal/cred"
	"github.com/stdotwork/pluxy/next/internal/manage/respond"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/management"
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
		if s == nil {
			return ext
		}
		return c.providerTitle(s, ext)
	}
	return buildGlance(views, installed, title, now)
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

func buildGlance(views []management.Account, installed map[string]bool, title func(string) string, now time.Time) management.GlanceReply {
	type provider struct {
		title    string
		accounts int
		limits   map[string]*poolLimit
	}
	providers := map[string]*provider{}
	needsYou := 0
	for _, a := range views {
		if accountNeedsYou(a, installed) {
			needsYou++
			continue
		}
		if a.Disabled || a.QuotaOnly || a.Quota == nil || a.Quota.Quota == nil {
			continue
		}
		p := providers[a.Extension]
		if p == nil {
			p = &provider{title: title(a.Extension), limits: map[string]*poolLimit{}}
			providers[a.Extension] = p
		}
		p.accounts++
		for _, l := range a.Quota.Quota.Limits {
			if l.ID == "" || len(l.Models) > 0 || l.Feature {
				continue
			}
			pct, ok := usedPercent(l)
			if !ok {
				continue
			}
			pl := p.limits[l.ID]
			if pl == nil {
				pl = &poolLimit{label: cmp.Or(l.Label, l.ID)}
				p.limits[l.ID] = pl
			}
			pl.members = append(pl.members, poolMember{left: leftPercent(pct), resetsAt: l.ResetsAt})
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
				ID:          id,
				Label:       pl.label,
				LeftPercent: int(left),
				ResetsAt:    resets,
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
