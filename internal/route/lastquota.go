package route

import (
	"slices"
	"time"

	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	SourceCheck = "check"
	SourceReply = "reply"
)

type QuotaReading struct {
	At      time.Time
	Checked time.Time
	Quota   *protocol.Quota
	Source  string
}

type accountReading struct {
	QuotaReading
	routable bool
}

func (s *State) routable(id string) (QuotaReading, bool) {
	r := s.peek(id).reading
	if r == nil {
		return QuotaReading{}, false
	}
	return r.QuotaReading, r.routable
}

func (a *accountState) distrust() {
	if a.reading != nil {
		a.reading.routable = false
	}
}

func (s *State) NoteQuota(id string, q *protocol.Quota, asked, at time.Time) {
	if q == nil {
		return
	}
	kept := *q
	kept.Limits, kept.Resets = slices.Clone(q.Limits), cloneResets(q.Resets)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keepReading(id, QuotaReading{At: at, Checked: at, Quota: &kept, Source: SourceCheck}, asked, at)
}

func (s *State) NoteReplyQuota(id string, q *protocol.Quota, asked, at time.Time) (r QuotaReading, kept, changed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev, had := s.lastQuota(id)
	if had && prev.At.After(asked) {
		return prev, false, false
	}
	var merged protocol.Quota
	if had {
		merged = mergedQuota(prev.Quota, q)
	} else {
		merged = *q
		merged.Limits, merged.Resets = slices.Clone(q.Limits), cloneResets(q.Resets)
	}
	r = QuotaReading{At: asked, Checked: prev.Checked, Quota: &merged, Source: SourceReply}
	s.keepReading(id, r, asked, at)
	return r, true, !had || !sameQuota(prev.Quota, &merged)
}

func (s *State) keepReading(id string, r QuotaReading, asked, now time.Time) {
	held := s.readingHolds(id, now)
	defer s.signalHold(id, held, now)
	a := s.account(id)
	a.reading = &accountReading{QuotaReading: r, routable: true}
	if a.ban == nil {
		s.applyReading(id, r.Quota, asked, now)
	}
}

func mergedQuota(prev, q *protocol.Quota) protocol.Quota {
	out := *prev
	out.Limits, out.Resets, out.Raw = slices.Clone(prev.Limits), cloneResets(prev.Resets), nil
	if q.Plan != "" {
		out.Plan = q.Plan
	}
	if q.PlanTier != "" {
		out.PlanTier = q.PlanTier
	}
	if q.PlanEndsAt != 0 {
		out.PlanEndsAt = q.PlanEndsAt
	}
	for _, l := range q.Limits {
		if i := slices.IndexFunc(out.Limits, func(o protocol.QuotaLimit) bool { return o.ID == l.ID }); i >= 0 {
			out.Limits[i] = l
		} else {
			out.Limits = append(out.Limits, l)
		}
	}
	return out
}

func cloneResets(resets []protocol.QuotaReset) []protocol.QuotaReset {
	out := slices.Clone(resets)
	for i := range out {
		out[i].Clears = slices.Clone(out[i].Clears)
	}
	return out
}

func sameQuota(a, b *protocol.Quota) bool {
	if a.Plan != b.Plan || a.PlanTier != b.PlanTier || a.PlanEndsAt != b.PlanEndsAt || len(a.Limits) != len(b.Limits) {
		return false
	}
	if !slices.EqualFunc(a.Resets, b.Resets, func(x, y protocol.QuotaReset) bool {
		return x.ID == y.ID && x.Label == y.Label && x.Left == y.Left && x.ExpiresAt == y.ExpiresAt &&
			x.Usable == y.Usable && x.Reason == y.Reason && slices.Equal(x.Clears, y.Clears)
	}) {
		return false
	}
	for i := range a.Limits {
		x, y := &a.Limits[i], &b.Limits[i]
		if x.ID != y.ID || x.ResetsAt != y.ResetsAt || x.Unlimited != y.Unlimited || x.WindowSeconds != y.WindowSeconds ||
			!sameAmount(x.UsedPercent, y.UsedPercent) || !sameAmount(x.Used, y.Used) || !sameAmount(x.Limit, y.Limit) || !sameAmount(x.Remaining, y.Remaining) {
			return false
		}
	}
	return true
}

func sameAmount(a, b *float64) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

func (s *State) LastQuota(id string) (QuotaReading, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastQuota(id)
}

func (s *State) lastQuota(id string) (QuotaReading, bool) {
	if r := s.peek(id).reading; r != nil {
		return r.QuotaReading, true
	}
	return QuotaReading{}, false
}

func (s *State) FreshQuota(id string, now time.Time, maxAge time.Duration) (QuotaReading, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.lastQuota(id)
	if !ok || r.Quota == nil || now.Sub(r.At) >= maxAge || resetBetween(r.Quota, r.At, now) {
		return QuotaReading{}, false
	}
	return r, true
}

func (s *State) RestoreReadings(readings map[string]QuotaReading) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, r := range readings {
		if a := s.account(id); a.reading == nil && r.Quota != nil {
			a.reading = &accountReading{QuotaReading: r, routable: true}
		}
	}
}

func (s *State) ForgetQuota(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.peek(id).reading = nil
}

func (s *State) RetainQuotas(known func(id string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, a := range s.accounts {
		if a.reading != nil && !known(id) {
			a.reading = nil
		}
	}
}
