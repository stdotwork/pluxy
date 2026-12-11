package route

import (
	"slices"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const LeftExtraUsage = "extra_usage"

const providerExtraUsage = "extra_usage"

const extraUsageWhy = "its plan limits are used up and Extra Usage is on: pluxy spends it only when the account's spend_extra_usage is on"

func extraUsageError() *llm.Error {
	return &llm.Error{Code: llm.CodeQuota, Status: 429, ProviderCode: providerExtraUsage, Scope: llm.ScopeCredential, Message: extraUsageWhy}
}

func (s *State) extraUsageHold(a *Account, model string, now time.Time) (time.Time, bool) {
	if a.SpendExtraUsage {
		return time.Time{}, false
	}
	r, ok := s.routable(a.ID)
	if !ok || r.Quota == nil {
		return time.Time{}, false
	}
	var reset time.Time
	open := false
	for _, l := range r.Quota.Limits {
		if l.ExtraUsage {
			open = open || extraUsageOpen(l)
			continue
		}
		if l.Feature || l.Unlimited || l.ResetsAt <= now.Unix() || len(l.Models) > 0 && !slices.Contains(l.Models, model) {
			continue
		}
		if full(l) {
			if t := time.Unix(l.ResetsAt, 0); t.After(reset) {
				reset = t
			}
		}
	}
	if !open || reset.IsZero() {
		return time.Time{}, false
	}
	if limit := now.Add(maxReset); reset.After(limit) {
		reset = limit
	}
	return reset, true
}

func full(l protocol.QuotaLimit) bool {
	return l.UsedPercent != nil && *l.UsedPercent >= 100 || l.Remaining != nil && *l.Remaining <= 0
}

func extraUsageOpen(l protocol.QuotaLimit) bool {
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
