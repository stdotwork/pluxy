package route

import (
	"cmp"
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
	asked    time.Time
	limits   map[string]time.Time
}

func (r *accountReading) limitAsked(id string) time.Time {
	if at, ok := r.limits[id]; ok {
		return at
	}
	return r.asked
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

func (s *State) NoteQuota(id string, q *protocol.Quota, asked, at time.Time) QuotaReading {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.noteQuota(id, q, asked, at)
}

func (s *State) noteQuota(id string, q *protocol.Quota, asked, at time.Time) QuotaReading {
	if q == nil {
		r, _ := s.lastQuota(id)
		return r
	}
	next := &accountReading{asked: asked, limits: map[string]time.Time{},
		QuotaReading: QuotaReading{At: at, Checked: at, Source: SourceCheck, Quota: cloneQuota(q)}}
	if prev := s.peek(id).reading; prev != nil && prev.Quota != nil && prev.asked.After(asked) {
		next.asked = prev.asked
		for _, l := range next.Quota.Limits {
			next.limits[l.ID] = asked
		}
		for _, l := range prev.Quota.Limits {
			if said := prev.limitAsked(l.ID); said.After(asked) {
				next.Quota.Limits = withLimit(next.Quota.Limits, l)
				next.limits[l.ID] = said
				next.At, next.Source = prev.At, prev.Source
			}
		}
	}
	s.keepReading(id, next, asked, at)
	return next.QuotaReading
}

func (s *State) NoteReplyQuota(id string, q *protocol.Quota, asked, at time.Time) (r QuotaReading, kept, changed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.peek(id).reading
	if prev == nil || prev.Quota == nil {
		next := &accountReading{asked: asked, QuotaReading: QuotaReading{At: asked, Quota: cloneQuota(q), Source: SourceReply}}
		s.keepReading(id, next, asked, at)
		return next.QuotaReading, true, true
	}
	newest := !prev.asked.After(asked)
	next := &accountReading{asked: prev.asked, limits: map[string]time.Time{},
		QuotaReading: QuotaReading{At: prev.At, Checked: prev.Checked, Source: SourceReply, Quota: cloneQuota(prev.Quota)}}
	next.Quota.Raw = nil
	for _, l := range prev.Quota.Limits {
		next.limits[l.ID] = prev.limitAsked(l.ID)
	}
	if newest {
		next.asked = asked
		next.Quota.Plan = cmp.Or(q.Plan, prev.Quota.Plan)
		next.Quota.PlanTier = cmp.Or(q.PlanTier, prev.Quota.PlanTier)
		next.Quota.PlanEndsAt = cmp.Or(q.PlanEndsAt, prev.Quota.PlanEndsAt)
	}
	taken := newest
	for _, l := range q.Limits {
		if said, ok := next.limits[l.ID]; ok && said.After(asked) {
			continue
		}
		next.Quota.Limits = withLimit(next.Quota.Limits, l)
		next.limits[l.ID], taken = asked, true
	}
	if !taken {
		return prev.QuotaReading, false, false
	}
	if asked.After(next.At) {
		next.At = asked
	}
	s.keepReading(id, next, asked, at)
	return next.QuotaReading, true, !sameQuota(prev.Quota, next.Quota)
}

func (s *State) keepReading(id string, r *accountReading, asked, now time.Time) {
	held := s.readingHolds(id, now)
	defer s.signalHold(id, held, now)
	a := s.account(id)
	r.routable = true
	a.reading = r
	if a.ban == nil {
		s.applyReading(id, r.Quota, asked, now)
	}
}

func withLimit(limits []protocol.QuotaLimit, l protocol.QuotaLimit) []protocol.QuotaLimit {
	if i := slices.IndexFunc(limits, func(o protocol.QuotaLimit) bool { return o.ID == l.ID }); i >= 0 {
		limits[i] = l
		return limits
	}
	return append(limits, l)
}

func cloneQuota(q *protocol.Quota) *protocol.Quota {
	out := *q
	out.Limits, out.Resets = slices.Clone(q.Limits), cloneResets(q.Resets)
	return &out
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
			x.Feature != y.Feature || x.Paid != y.Paid || !slices.Equal(x.Models, y.Models) ||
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

func (r QuotaReading) FreshFor(now time.Time, maxAge time.Duration) time.Duration {
	if r.Quota == nil || now.Sub(r.At) >= maxAge {
		return 0
	}
	left := maxAge - now.Sub(r.At)
	if reset := nextReset(r.Quota, r.At); !reset.IsZero() {
		left = min(left, reset.Sub(now))
	}
	return max(0, left)
}

func (s *State) FreshQuota(id string, now time.Time, maxAge time.Duration) (QuotaReading, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.lastQuota(id)
	if !ok || r.FreshFor(now, maxAge) == 0 {
		return QuotaReading{}, false
	}
	return r, true
}

func (s *State) RestoreReadings(readings map[string]QuotaReading) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, r := range readings {
		if a := s.account(id); a.reading == nil && r.Quota != nil {
			a.reading = &accountReading{QuotaReading: r, routable: true, asked: r.At}
		}
	}
}

func (s *State) ForgetQuota(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.peek(id).forgetQuota()
}

func (a *accountState) forgetQuota() {
	a.reading, a.noQuota, a.readAt = nil, nil, time.Time{}
}

func (s *State) RetainQuotas(known func(id string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, a := range s.accounts {
		if (a.reading != nil || a.noQuota != nil) && !known(id) {
			a.forgetQuota()
		}
	}
}
