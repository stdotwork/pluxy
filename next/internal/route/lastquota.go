package route

import (
	"slices"
	"time"

	"github.com/stdotwork/pluxy/next/protocol"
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

func (s *State) NoteQuota(id string, q *protocol.Quota, asked, at time.Time) {
	if q == nil {
		return
	}
	kept := *q
	kept.Limits = slices.Clone(q.Limits)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keepReading(id, QuotaReading{At: at, Checked: at, Quota: &kept, Source: SourceCheck}, asked, at)
}

func (s *State) NoteReplyQuota(id string, q *protocol.Quota, asked, at time.Time) (r QuotaReading, kept, changed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev, had := s.quotas[id]
	if had && prev.At.After(asked) {
		return prev, false, false
	}
	var merged protocol.Quota
	if had {
		merged = mergedQuota(prev.Quota, q)
	} else {
		merged = *q
		merged.Limits = slices.Clone(q.Limits)
	}
	r = QuotaReading{At: asked, Checked: prev.Checked, Quota: &merged, Source: SourceReply}
	s.keepReading(id, r, asked, at)
	return r, true, !had || !sameQuota(prev.Quota, &merged)
}

func (s *State) keepReading(id string, r QuotaReading, asked, now time.Time) {
	s.quotas[id] = r
	if s.usage == nil {
		s.usage = map[string]usageReading{}
	}
	s.usage[id] = usageReading{limits: r.Quota.Limits, at: r.At}
	if _, banned := s.bans[id]; !banned {
		s.applyReading(id, r.Quota, asked, now)
	}
}

func mergedQuota(prev, q *protocol.Quota) protocol.Quota {
	out := *prev
	out.Limits, out.Raw = slices.Clone(prev.Limits), nil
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

func sameQuota(a, b *protocol.Quota) bool {
	if a.Plan != b.Plan || a.PlanTier != b.PlanTier || a.PlanEndsAt != b.PlanEndsAt || len(a.Limits) != len(b.Limits) {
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
	r, ok := s.quotas[id]
	return r, ok
}

func (s *State) Readings() map[string]QuotaReading {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]QuotaReading, len(s.quotas))
	for id, r := range s.quotas {
		out[id] = r
	}
	return out
}

func (s *State) RestoreReadings(readings map[string]QuotaReading) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, r := range readings {
		if _, ok := s.quotas[id]; ok || r.Quota == nil {
			continue
		}
		s.quotas[id] = r
		if s.usage == nil {
			s.usage = map[string]usageReading{}
		}
		if _, ok := s.usage[id]; !ok {
			s.usage[id] = usageReading{limits: r.Quota.Limits, at: r.At}
		}
	}
}

func (s *State) ForgetQuota(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.quotas, id)
}

func (s *State) RetainQuotas(known func(id string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id := range s.quotas {
		if !known(id) {
			delete(s.quotas, id)
		}
	}
}
