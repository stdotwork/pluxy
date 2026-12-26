package route

import (
	"slices"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const LeftPaidUsage = "paid_usage"

const providerPaidUsage = "paid_usage"

const paidUsageWhy = "its plan limits are used up and paid extra usage is available: pluxy spends it only when the account's spend_paid_usage is on"

const paidReadEvery = time.Minute

func paidUsageError() *llm.Error {
	return &llm.Error{Code: llm.CodeQuota, Status: 429, ProviderCode: providerPaidUsage, Scope: llm.ScopeCredential, Message: paidUsageWhy}
}

func (s *State) PaidExtra(a *Account, model string, now time.Time) bool {
	if !a.SpendPaidUsage {
		return false
	}
	r, ok := s.LastQuota(a.ID)
	if !ok || r.Quota == nil {
		return false
	}
	_, _, paid := paidHold(r.Quota, model, now)
	return paid
}

func (s *State) paidUsageHold(a *Account, model string, now time.Time) (until time.Time, windowMinutes int64, held bool) {
	if a.SpendPaidUsage {
		return time.Time{}, 0, false
	}
	r, ok := s.routable(a.ID)
	if !ok || r.Quota == nil {
		return time.Time{}, 0, false
	}
	return paidHold(r.Quota, model, now)
}

func paidHold(q *protocol.Quota, model string, now time.Time) (until time.Time, windowMinutes int64, held bool) {
	open := false
	for _, l := range q.Limits {
		if l.Paid {
			open = open || paidUsageOpen(l)
			continue
		}
		if !planLimit(l, model, now) || !full(l) {
			continue
		}
		if t := time.Unix(l.ResetsAt, 0); t.After(until) {
			until, windowMinutes = t, l.WindowSeconds/60
		}
	}
	if !open || until.IsZero() {
		return time.Time{}, 0, false
	}
	if limit := now.Add(believableReset(windowMinutes)); until.After(limit) {
		until = limit
	}
	return until, windowMinutes, true
}

func (s *State) coveredByPlan(a *Account, model string, now time.Time) bool {
	if a.kind() != protocol.CredentialOAuth {
		return false
	}
	if !a.SpendPaidUsage {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.routable(a.ID)
	return ok && r.Quota != nil && planHasRoom(r.Quota, model, now)
}

func planHasRoom(q *protocol.Quota, model string, now time.Time) bool {
	room := false
	for _, l := range q.Limits {
		if !planLimit(l, model, now) {
			continue
		}
		if full(l) {
			return false
		}
		room = true
	}
	return room
}

func (s *State) readingHolds(id string, now time.Time) bool {
	r, ok := s.routable(id)
	if !ok || r.Quota == nil {
		return false
	}
	_, _, held := paidHold(r.Quota, "", now)
	return held
}

func (s *State) paidReadDue(a *Account, every time.Duration) time.Duration {
	if a.SpendPaidUsage || every <= paidReadEvery {
		return every
	}
	r, ok := s.routable(a.ID)
	if !ok || r.Quota == nil || r.Source == SourceReply || !s.peek(a.ID).servedAt.After(r.At) {
		return every
	}
	if !slices.ContainsFunc(r.Quota.Limits, func(l protocol.QuotaLimit) bool { return l.Paid && paidUsageOpen(l) }) {
		return every
	}
	wait := paidReadEvery
	if tried := s.peek(a.ID).readAt; tried.After(r.At) {
		wait = max(wait, tried.Sub(r.At))
	}
	return min(wait, every)
}

func planLimit(l protocol.QuotaLimit, model string, now time.Time) bool {
	return !l.Paid && !l.Feature && !l.Unlimited && l.ResetsAt > now.Unix() && limitCovers(l, model)
}

func limitCovers(l protocol.QuotaLimit, model string) bool {
	return len(l.Models) == 0 || slices.ContainsFunc(l.Models, func(m string) bool { return SameModel(m, model) })
}

func full(l protocol.QuotaLimit) bool {
	return l.UsedPercent != nil && *l.UsedPercent >= 100 || l.Remaining != nil && *l.Remaining <= 0
}

func paidUsageOpen(l protocol.QuotaLimit) bool {
	switch {
	case l.Unlimited:
		return true
	case l.UsedPercent != nil:
		return *l.UsedPercent < 100
	case l.Remaining != nil:
		return *l.Remaining > 0
	}
	return false
}

func (s *State) served(id string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.account(id).servedAt = now
}

func (s *State) signalHold(id string, was bool, now time.Time) {
	if s.readingHolds(id, now) != was {
		s.notify()
	}
}

func (r *Router) HoldsForPaidUsage(id, model string) bool {
	accounts, _ := r.snapshot()
	for _, a := range accounts {
		if a.ID == id {
			r.state.mu.Lock()
			defer r.state.mu.Unlock()
			_, _, held := r.state.paidUsageHold(a, model, r.now())
			return held
		}
	}
	return false
}

func PaidUsageRefusal() *llm.Error { return paidUsageError() }
