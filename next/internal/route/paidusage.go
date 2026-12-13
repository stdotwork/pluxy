package route

import (
	"slices"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const LeftPaidUsage = "paid_usage"

const providerPaidUsage = "paid_usage"

const paidUsageWhy = "its plan limits are used up and paid extra usage is available: pluxy spends it only when the account's spend_paid_usage is on"

const paidReadEvery = time.Minute

func paidUsageError() *llm.Error {
	return &llm.Error{Code: llm.CodeQuota, Status: 429, ProviderCode: providerPaidUsage, Scope: llm.ScopeCredential, Message: paidUsageWhy}
}

func (s *State) paidUsageHold(a *Account, model string, now time.Time) (until time.Time, windowMinutes int64, held bool) {
	if a.SpendPaidUsage {
		return time.Time{}, 0, false
	}
	r, ok := s.routable(a.ID)
	if !ok || r.Quota == nil {
		return time.Time{}, 0, false
	}
	open := false
	for _, l := range r.Quota.Limits {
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
	if limit := now.Add(maxReset); until.After(limit) {
		until, windowMinutes = limit, 0
	}
	return until, windowMinutes, true
}

func (s *State) paidReadDue(a *Account, every time.Duration) time.Duration {
	if a.SpendPaidUsage || every <= paidReadEvery {
		return every
	}
	r, ok := s.routable(a.ID)
	if !ok || r.Quota == nil || r.Source == SourceReply || !s.served[a.ID].After(r.At) {
		return every
	}
	if slices.ContainsFunc(r.Quota.Limits, func(l protocol.QuotaLimit) bool { return l.Paid && paidUsageOpen(l) }) {
		return paidReadEvery
	}
	return every
}

func planLimit(l protocol.QuotaLimit, model string, now time.Time) bool {
	return !l.Paid && !l.Feature && !l.Unlimited && l.ResetsAt > now.Unix() && (len(l.Models) == 0 || slices.Contains(l.Models, model))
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
