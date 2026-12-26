package mcpserver

import (
	"cmp"
	"errors"
	"math"
	"net/url"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/llm"
)

const maxRoutes = 12

type advice struct {
	Model    string           `json:"model,omitempty"`
	Account  string           `json:"account,omitempty"`
	Provider string           `json:"provider,omitempty"`
	Quota    *route.PlanQuota `json:"quota,omitempty"`
	Checked  int              `json:"checked"`
	Partial  bool             `json:"partial,omitempty"`
	Reason   string           `json:"reason"`
	Outlook  *outlook         `json:"outlook,omitempty"`
}

func recommend(c *session, a arguments) (any, error) {
	minutes, ok := a["minutes"].(float64)
	if _, sent := a["minutes"]; sent && (!ok || minutes < 1 || minutes > 1440 || math.Trunc(minutes) != minutes) {
		return nil, errors.New("minutes must be a whole number from 1 to 1440")
	}
	model, provider := a.text("model"), a.text("provider")
	names := []string{model}
	if model == "" {
		var models management.ModelsReply
		if _, err := c.get(Command{Words: "model list"}, "/models", nil, &models); err != nil {
			return nil, err
		}
		names = nil
		for _, m := range models.Models {
			if !m.Chat || provider != "" && m.Extension != provider || slices.Contains(names, m.ID) {
				continue
			}
			names = append(names, m.ID)
			if len(names) > maxRoutes {
				break
			}
		}
	}
	answer := advice{Partial: len(names) > maxRoutes, Reason: "No available chat route found. Check models or try a specific provider."}
	sessionID := c.caller(a).id
	best := -2.0
	var selected route.PlanStep
	now := c.server.now()
	for _, name := range names[:min(len(names), maxRoutes)] {
		q := url.Values{"model": {name}}
		if sessionID != "" {
			q.Set("session", sessionID)
		}
		var plan management.RouteReply
		if _, err := c.get(Command{Words: "route", Args: []string{name}}, "/route", q, &plan); err != nil {
			return nil, err
		}
		answer.Checked++
		if len(plan.Order) == 0 {
			if model != "" {
				answer.Reason = "No available route. Check the model name."
				for _, l := range plan.LeftOut {
					if l.Reason != route.MissNotOffered {
						answer.Reason = cmp.Or(l.Why, l.Reason)
						break
					}
				}
			}
			continue
		}
		first := plan.Order[0]
		if provider != "" && first.Provider != provider {
			continue
		}
		score := -1.0
		if q := first.Quota; q != nil && !q.ReadAt.Before(now.Add(-15*time.Minute)) && (q.ResetsAt == nil || q.ResetsAt.After(now)) {
			score = q.LeftPercent
		}
		if score <= best {
			continue
		}
		best, selected = score, first
		answer.Model, answer.Account, answer.Provider, answer.Quota = name, first.ID, first.Provider, first.Quota
		answer.Reason = "First available route. No recent quota reading."
		if score >= 0 {
			answer.Reason = "Most quota left on the first account among checked routes with recent readings."
		}
	}
	if answer.Account != "" && minutes > 0 {
		var history management.QuotaHistoryReply
		cmd := Command{Words: "account quota-history", Args: []string{answer.Account}, Flags: []string{"--since", "2h"}}
		if _, err := c.get(cmd, accountPath(answer.Account)+"/quota/history", url.Values{"since": {"2h"}}, &history); err != nil {
			return nil, err
		}
		answer.Outlook = forecast(history.Readings, selected.Model, now, time.Duration(minutes)*time.Minute)
	}
	return answer, nil
}

type outlook struct {
	Risk       string     `json:"risk"`
	Reason     string     `json:"reason"`
	Limit      string     `json:"limit,omitempty"`
	ExhaustsAt *time.Time `json:"exhausts_at,omitempty"`
}

func forecast(readings []management.QuotaReply, model string, now time.Time, duration time.Duration) *outlook {
	unknown := &outlook{Risk: "unknown", Reason: "Need recent, rising usage in each applicable window without a reset during the task."}
	if len(readings) < 2 {
		return unknown
	}
	last := readings[len(readings)-1]
	if last.Quota == nil || last.FetchedAt.Before(now.Add(-15*time.Minute)) || last.FetchedAt.After(now) {
		return unknown
	}
	checked, missing := 0, false
	var risk *outlook
	for _, l := range last.Quota.Limits {
		if l.Unlimited || l.Feature || l.Paid || len(l.Models) > 0 && !slices.ContainsFunc(l.Models, func(m string) bool { return route.SameModel(m, model) }) {
			continue
		}
		end := now.Add(duration)
		reset := time.Unix(l.ResetsAt, 0)
		if l.ResetsAt <= 0 || !reset.After(now) {
			missing = true
			continue
		}
		if reset.Before(end) {
			missing = true
			end = reset
		}
		at, ok := depletion(readings, l)
		if !ok {
			missing = true
			continue
		}
		checked++
		if !at.After(end) && (risk == nil || at.Before(*risk.ExhaustsAt)) {
			risk = &outlook{Risk: "high", Reason: "At the recent pace this account may run out before the task ends.", Limit: cmp.Or(l.Label, l.ID), ExhaustsAt: &at}
		}
	}
	if risk != nil {
		return risk
	}
	if missing || checked == 0 {
		return unknown
	}
	return &outlook{Risk: "low", Reason: "At the recent pace the measured limits should last."}
}

func depletion(readings []management.QuotaReply, l llm.QuotaLimit) (time.Time, bool) {
	last := readings[len(readings)-1]
	if l.ID == "" || l.UsedPercent == nil {
		return time.Time{}, false
	}
	used := *l.UsedPercent
	if used >= 100 {
		return last.FetchedAt.UTC(), true
	}
	for _, r := range readings[:len(readings)-1] {
		span := last.FetchedAt.Sub(r.FetchedAt)
		if r.Quota == nil || span < 5*time.Minute || span > 2*time.Hour || r.Quota.Plan != last.Quota.Plan {
			continue
		}
		for _, old := range r.Quota.Limits {
			if old.ID != l.ID || old.ResetsAt != l.ResetsAt || old.UsedPercent == nil || *old.UsedPercent >= used {
				continue
			}
			remaining := float64(span) * (100 - used) / (used - *old.UsedPercent)
			return last.FetchedAt.Add(time.Duration(min(remaining, float64(48*time.Hour)))).UTC().Truncate(time.Second), true
		}
	}
	return time.Time{}, false
}

func lastFailure(c *session, _ arguments) (any, error) {
	var r struct {
		Enabled bool             `json:"enabled"`
		Events  []map[string]any `json:"events"`
	}
	cmd := Command{Words: "usage events", Flags: []string{"--before", "0", "--limit", "1", "--failed", "true"}}
	if _, err := c.get(cmd, "/usage/events", url.Values{"before": {"0"}, "limit": {"1"}, "failed": {"true"}}, &r); err != nil {
		return nil, err
	}
	if len(r.Events) == 0 {
		return map[string]any{"recording": r.Enabled, "failure": nil}, nil
	}
	event := r.Events[0]
	out := map[string]any{}
	for _, k := range []string{"id", "timestamp", "model", "account", "provider", "status", "error_code", "error", "retry_at"} {
		if v, ok := event[k]; ok {
			out[k] = v
		}
	}
	switch event["status"] {
	case float64(429):
		out["next"] = "Check retry_at and the route for another available account."
	case float64(401), float64(403):
		out["next"] = "Check the client key and the account's sign-in status."
	case float64(404):
		out["next"] = "Check the endpoint and the model name against models."
	default:
		out["next"] = "Use request_detail with this id to inspect the attempts."
	}
	return map[string]any{"recording": r.Enabled, "failure": out}, nil
}
