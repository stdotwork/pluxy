package core

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/thismachine"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	quietOutage   = time.Hour
	standInsShown = 20
)

func (c *Core) outages(now time.Time) []management.Outage {
	out := []management.Outage{}
	for _, o := range c.state.Outages(now) {
		if o.StandIn == "" && now.Sub(o.LastFailed) > quietOutage {
			continue
		}
		accounts := make([]string, len(o.Accounts))
		for i, id := range o.Accounts {
			accounts[i] = c.state.PublicID(id)
		}
		out = append(out, management.Outage{Provider: o.Provider, Since: o.Since.UTC(), LastFailed: o.LastFailed.UTC(), NextTry: o.NextTry.UTC(),
			Accounts: accounts, FailedRequests: c.failedOn(o.Provider, o.Since), Status: o.Status, Code: o.Code,
			Unreached: o.Unreached, OthersWork: o.OthersWork, StandIn: o.StandIn})
	}
	return out
}

func (c *Core) failedOn(provider string, since time.Time) int {
	failed := true
	n := 0
	for _, e := range c.usage.Events(usage.Filter{Failed: &failed}, 0, -1).Events {
		if endedAfter(e, since) && failedBy(e, provider) {
			n++
		}
	}
	return n
}

func endedAfter(e usage.Event, since time.Time) bool {
	latestEnd := e.Timestamp.Add(time.Duration(e.LatencyMS+1) * time.Millisecond)
	return latestEnd.After(since)
}

func failedBy(e usage.Event, provider string) bool {
	return e.Provider == provider ||
		slices.ContainsFunc(e.Tried, func(t llm.Tried) bool { return t.Provider == provider }) ||
		slices.ContainsFunc(e.LeftOut, func(l llm.LeftOut) bool { return l.Provider == provider && l.State == route.LeftPaused })
}

func (c *Core) standInsFor(ctx context.Context, provider string, failing []management.Outage) []management.StandIn {
	used := map[string]int{}
	for _, e := range c.usage.Events(usage.Filter{Since: time.Now().Add(-24 * time.Hour)}, 0, -1).Events {
		if !e.Failed {
			used[e.UpstreamModel]++
			used[e.Model]++
		}
	}
	working, paid := map[string]bool{}, map[string]bool{}
	s, release := c.acquire()
	defer release()
	now := time.Now()
	for _, a := range s.Router.Accounts() {
		working[a.ID] = !slices.ContainsFunc(failing, func(o management.Outage) bool { return o.Provider == a.Extension }) &&
			c.state.Health(a, now, route.Hold{}).State == route.HealthOK
		paid[a.ID] = costsPerUse(a)
	}
	out := []management.StandIn{}
	for _, m := range s.Router.ServedModels(ctx) {
		if m.Chat && !m.Virtual && m.From == "" && m.Extension != provider && slices.ContainsFunc(m.Accounts, func(id string) bool { return working[id] }) {
			out = append(out, management.StandIn{Model: m.ID, Provider: m.Extension,
				CostsPerUse: slices.ContainsFunc(m.Accounts, func(id string) bool { return paid[id] })})
		}
	}
	slices.SortStableFunc(out, func(a, b management.StandIn) int {
		if a.CostsPerUse != b.CostsPerUse {
			if a.CostsPerUse {
				return 1
			}
			return -1
		}
		return cmp.Compare(used[b.Model], used[a.Model])
	})
	return out[:min(len(out), standInsShown)]
}

func costsPerUse(a route.Account) bool {
	kind := a.Kind
	if a.Credential != nil {
		kind = a.Credential.Kind
	}
	if kind != protocol.CredentialAPIKey && kind != "service_account" {
		return false
	}
	u, err := url.Parse(a.Endpoint)
	if err != nil || u.Hostname() == "" {
		return true
	}
	addr, _ := netip.ParseAddr(u.Hostname())
	return !thismachine.IsLoopback(u.Hostname()) && !addr.IsPrivate()
}

func (c *Core) handleOutages(m *server.Management) {
	m.Handle("GET /outages", func(w http.ResponseWriter, r *http.Request) {
		out := c.outages(time.Now())
		for i := range out {
			out[i].StandIns = c.standInsFor(r.Context(), out[i].Provider, out)
		}
		respond.JSON(w, http.StatusOK, management.OutagesReply{Outages: out})
	})

	m.Handle("PUT /outages/{publisher}/{name}/stand-in", func(w http.ResponseWriter, r *http.Request) {
		provider := r.PathValue("publisher") + "/" + r.PathValue("name")
		var req management.StandInRequest
		if !respond.ReadStrict(w, r, &req) {
			return
		}
		if req.Model == "" {
			respond.Error(w, http.StatusUnprocessableEntity, "refused", "name the model that answers until the provider recovers")
			return
		}
		s, release := c.acquire()
		err := s.Router.StandIn(r.Context(), provider, req.Model)
		release()
		if errors.Is(err, route.ErrNotFailing) {
			respond.Error(w, http.StatusConflict, "conflict", fmt.Sprintf("%s is not failing, so nothing needs to stand in for it", provider))
			return
		}
		if err != nil {
			code := "refused"
			if errors.Is(err, route.ErrUnserved) {
				code = "unserved"
			}
			respond.Error(w, http.StatusUnprocessableEntity, code, err.Error())
			return
		}
		log.Printf("routing: %s answers for %s until it recovers", req.Model, provider)
		w.WriteHeader(http.StatusNoContent)
	})

	m.Handle("DELETE /outages/{publisher}/{name}/stand-in", func(w http.ResponseWriter, r *http.Request) {
		provider := r.PathValue("publisher") + "/" + r.PathValue("name")
		if !c.state.EndStandIn(provider) {
			respond.Error(w, http.StatusNotFound, "not_found", fmt.Sprintf("no model stands in for %s", provider))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func (c *Core) publishOutages() {
	now := map[string]management.Outage{}
	for _, o := range c.outages(time.Now()) {
		now[o.Provider] = o
	}
	last := c.accountViews.outages
	c.accountViews.outages = now
	publish := func(change management.OutageChanged) {
		if err := c.events.Publish(management.EventOutageChanged, change); err != nil {
			log.Printf("events: %v", err)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(now)) {
		was, had := last[id]
		if o := now[id]; !had || was.StandIn != o.StandIn || was.OthersWork != o.OthersWork || was.Unreached != o.Unreached {
			publish(management.OutageChanged{Outage: o})
		}
	}
	for _, id := range slices.Sorted(maps.Keys(last)) {
		if _, still := now[id]; !still {
			was := last[id]
			was.FailedRequests = c.failedOn(id, was.Since)
			publish(management.OutageChanged{Outage: was, Over: true, Answered: c.state.AnsweredSince(id, was.Since)})
		}
	}
}
