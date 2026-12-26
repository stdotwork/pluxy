package core

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
)

func alertChanges(before, current map[string]string, back bool) []string {
	if before == nil {
		return nil
	}
	messages := map[string]bool{}
	for id, message := range current {
		if _, known := before[id]; !known && message != "" {
			messages[message] = true
		}
		_, wasOut := before["out/"+strings.TrimPrefix(id, "ready/")]
		if back && strings.HasPrefix(id, "ready/") && wasOut {
			messages["An account has quota again. See Accounts."] = true
		}
	}
	return slices.Sorted(maps.Keys(messages))
}

func quotaConditions(out map[string]string, a management.Account, low int, now time.Time) {
	if a.Quota == nil || a.Quota.Quota == nil || a.Disabled {
		return
	}
	for _, l := range a.Quota.Quota.Limits {
		if l.Paid || l.Feature || l.Unlimited || l.UsedPercent == nil {
			continue
		}
		id := a.ID + "\x00" + l.ID
		if l.ResetsAt != 0 && l.ResetsAt <= now.Unix() {
			if *l.UsedPercent >= 100 {
				out["out/"+id] = ""
			}
			continue
		}
		left := 100 - *l.UsedPercent
		if left <= 0 {
			out["out/"+id] = "A quota limit is used up. See Accounts."
			if low == 0 {
				out["out/"+id] = ""
			}
		} else {
			out["ready/"+id] = ""
			if low > 0 && left <= float64(low) {
				out["low/"+id] = fmt.Sprintf("A limit has %d%% or less left. See Accounts.", low)
			}
		}
	}
}

func (c *Core) alertConditions(r alertRules, now time.Time) map[string]string {
	out := map[string]string{}
	c.spending.conditions(out, now)
	if r.Low > 0 || r.Back || r.Login {
		m := c.served.Load()
		if m == nil {
			m = c.newManagement()
		}
		for _, a := range m.Views() {
			if a.Disabled {
				continue
			}
			if r.Login && a.Health.State == route.HealthNeedsLogin {
				out["login/"+a.ID] = "A sign-in ended. Sign in again in Accounts."
			}
			if r.Low > 0 || r.Back {
				quotaConditions(out, a, r.Low, now)
			}
		}
	}
	if r.Outage {
		for _, o := range c.state.Outages(now) {
			if now.Sub(o.LastFailed) <= quietOutage {
				out["provider/"+o.Provider] = "A provider is failing. See Home for alternatives."
			}
		}
	}
	if len(r.Offline) > 0 {
		if list, err := c.home.List(); err == nil {
			for _, d := range list.Devices {
				if !d.Online && d.LastSeen != nil && now.Sub(*d.LastSeen) >= 5*time.Minute && slices.Contains(r.Offline, d.ID) {
					out["device/"+d.ID] = "A computer has been offline for five minutes. See Devices."
				}
			}
		}
	}
	if r.Requests > 0 || r.Spend > 0 {
		activityConditions(out, r, c.usage.Events(usage.Filter{Since: now.Add(-time.Hour)}, 0, -1).Events, now)
	}
	return out
}

func activityConditions(out map[string]string, r alertRules, events []usage.Event, now time.Time) {
	counts := map[string]int{}
	var cost float64
	for _, e := range events {
		if e.Timestamp.After(now) || now.Sub(e.Timestamp) > time.Hour {
			continue
		}
		if !e.Subscription() && e.CostUSD != nil {
			cost += *e.CostUSD
		}
		if r.Requests > 0 && e.KeyID != "" && now.Sub(e.Timestamp) <= 5*time.Minute {
			counts[e.KeyID]++
			if counts[e.KeyID] == r.Requests {
				out["requests/"+e.KeyID] = fmt.Sprintf("A client key reached its five-minute request threshold (%d). See Requests.", r.Requests)
			}
		}
	}
	if r.Spend > 0 && cost >= r.Spend {
		out["spend"] = fmt.Sprintf("Estimated API spend reached $%.2f in an hour. See Usage.", r.Spend)
	}
}

func (a *alertStore) active() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	messages := map[string]bool{}
	for _, msg := range a.seen {
		if msg != "" {
			messages[msg] = true
		}
	}
	return slices.Sorted(maps.Keys(messages))
}
