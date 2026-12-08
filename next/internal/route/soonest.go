package route

import (
	"context"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const defaultQuotaRefresh = 30 * time.Minute

func (c *Config) QuotaRefresh() time.Duration {
	if c.QuotaRefreshMS == nil {
		return defaultQuotaRefresh
	}
	return time.Duration(*c.QuotaRefreshMS) * time.Millisecond
}

type Rank struct {
	Reset         *time.Time `json:"reset,omitempty"`
	WindowSeconds int64      `json:"window_seconds,omitempty"`
	FullUntil     *time.Time `json:"full_until,omitempty"`
}

const (
	rankKnown = iota
	rankUnknown
	rankFull
)

func (r Rank) order() (class int, key int64) {
	switch {
	case r.FullUntil != nil:
		return rankFull, r.FullUntil.Unix()
	case r.Reset != nil:
		return rankKnown, r.Reset.Unix()
	}
	return rankUnknown, 0
}

func rankOf(limits []protocol.QuotaLimit, model string, now time.Time) Rank {
	var r Rank
	var longest *protocol.QuotaLimit
	var fullUntil int64
	for i := range limits {
		l := &limits[i]
		if l.Feature || l.Unlimited || l.ResetsAt <= now.Unix() || len(l.Models) > 0 && !slices.Contains(l.Models, model) {
			continue
		}
		if l.UsedPercent != nil && *l.UsedPercent >= 100 || l.Remaining != nil && *l.Remaining <= 0 {
			fullUntil = max(fullUntil, l.ResetsAt)
		}
		if longest == nil || spentFirst(l, longest) {
			longest = l
		}
	}
	if longest != nil {
		t := time.Unix(longest.ResetsAt, 0).UTC().Round(time.Hour)
		r.Reset, r.WindowSeconds = &t, longest.WindowSeconds
	}
	if fullUntil > 0 {
		t := time.Unix(fullUntil, 0).UTC()
		r.FullUntil = &t
	}
	return r
}

func spentFirst(l, than *protocol.QuotaLimit) bool {
	if l.WindowSeconds != than.WindowSeconds {
		return l.WindowSeconds > than.WindowSeconds
	}
	if own, theirs := len(l.Models) > 0, len(than.Models) > 0; own != theirs {
		return own
	}
	return l.ResetsAt > than.ResetsAt
}

func (s *State) noteReading(id string, q *protocol.Quota, e *llm.Error, asked, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case e != nil && e.Code == llm.CodeUnsupported:
		s.distrust(id)
	case e != nil || q == nil:
	default:
		r := s.readings[id].QuotaReading
		if r.Quota == nil || r.At.Before(asked) {
			kept := *q
			kept.Limits = slices.Clone(q.Limits)
			r.At, r.Quota = now, &kept
			if r.Checked.IsZero() {
				r.Checked, r.Source = now, SourceCheck
			}
		}
		s.readings[id] = accountReading{QuotaReading: r, routable: true}
		s.applyReading(id, q, asked, now)
	}
}

func (s *State) rank(a *Account, model string, now time.Time) Rank {
	s.mu.Lock()
	r, ok := s.routable(a.ID)
	s.mu.Unlock()
	if !ok {
		return Rank{}
	}
	return rankOf(r.Quota.Limits, model, now)
}

func (s *State) ranker(models map[*Account]string) func(*Account, time.Time) Rank {
	return func(a *Account, now time.Time) Rank { return s.rank(a, models[a], now) }
}

func soonest(cands []*Account, rank func(*Account, time.Time) Rank, now time.Time) []*Account {
	var best []*Account
	bestClass, bestKey := 0, int64(0)
	for _, c := range cands {
		class, key := rank(c, now).order()
		switch {
		case best == nil || class < bestClass || class == bestClass && key < bestKey:
			best, bestClass, bestKey = []*Account{c}, class, key
		case class == bestClass && key == bestKey:
			best = append(best, c)
		}
	}
	return best
}

func (r *Router) Refresh(ctx context.Context) {
	every := r.cfg.QuotaRefresh()
	if r.picker.strategy != StrategySoonestReset && !ExtensionStrategy(r.cfg.Strategy) || every <= 0 {
		return
	}
	accounts, _ := r.snapshot()
	r.mu.RLock()
	rd := r.readings
	r.mu.RUnlock()
	if rd == nil {
		return
	}
	s := r.state
	routes := map[string]bool{}
	for _, a := range accounts {
		routes[a.ID] = true
		if s.IsBanned(a.ID) || ctx.Err() != nil || !r.runs(a) || !s.readDue(a.ID, r.now(), every) {
			continue
		}
		asked := r.now()
		q, e := rd.Reading(ctx, *a)
		s.noteReading(a.ID, q, e, asked, r.now())
	}
	s.mu.Lock()
	for id := range s.readings {
		if !routes[id] {
			s.distrust(id)
		}
	}
	for id := range s.read {
		if !routes[id] {
			delete(s.read, id)
		}
	}
	s.mu.Unlock()
}
