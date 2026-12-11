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

func paidUsageError() *llm.Error {
	return &llm.Error{Code: llm.CodeQuota, Status: 429, ProviderCode: providerPaidUsage, Scope: llm.ScopeCredential, Message: paidUsageWhy}
}

func (s *State) paidUsageHold(a *Account, model string, now time.Time) (time.Time, bool) {
	if a.SpendPaidUsage {
		return time.Time{}, false
	}
	r, ok := s.routable(a.ID)
	if !ok || r.Quota == nil {
		return time.Time{}, false
	}
	var reset time.Time
	open := false
	for _, l := range r.Quota.Limits {
		if l.Paid {
			open = open || paidUsageOpen(l)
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
