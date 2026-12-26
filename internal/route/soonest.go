package route

import (
	"cmp"
	"math"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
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
	worth         float64
}

const (
	rankKnown = iota
	rankUnknown
	rankFull
)

func (r Rank) class() int {
	switch {
	case r.FullUntil != nil:
		return rankFull
	case r.WindowSeconds > 0 || r.Reset != nil:
		return rankKnown
	}
	return rankUnknown
}

func (r Rank) before(o Rank) bool {
	if a, b := r.class(), o.class(); a != b {
		return a < b
	}
	if r.FullUntil != nil {
		return r.FullUntil.Before(*o.FullUntil)
	}
	return r.worth > o.worth
}

const shortWindow = 24 * time.Hour

func rankOf(limits []protocol.QuotaLimit, model string, now time.Time) Rank {
	var r Rank
	var longest *protocol.QuotaLimit
	var longestLeft float64
	room := 1.0
	for _, l := range limits {
		if l.Paid || l.Feature || l.Unlimited || !limitCovers(l, model) {
			continue
		}
		left := shareLeft(l)
		if l.ResetsAt <= now.Unix() {
			if l.WindowSeconds <= 0 || l.UsedPercent == nil && l.Remaining == nil {
				continue
			}
			if l.ResetsAt > 0 {
				l.ResetsAt, left = 0, 1
			}
		} else if full(l) {
			if t := time.Unix(l.ResetsAt, 0).UTC(); r.FullUntil == nil || t.After(*r.FullUntil) {
				r.FullUntil = &t
			}
		}
		if l.WindowSeconds > 0 && l.WindowSeconds <= int64(shortWindow/time.Second) {
			room = min(room, left)
		}
		if longest == nil || spentFirst(&l, longest) {
			longest, longestLeft = &l, left
		}
	}
	if longest == nil {
		return r
	}
	r.WindowSeconds = longest.WindowSeconds
	window := time.Duration(cmp.Or(longest.WindowSeconds, int64(7*24*3600))) * time.Second
	wait := window
	if longest.ResetsAt > 0 {
		t := time.Unix(longest.ResetsAt, 0).UTC().Round(time.Hour)
		r.Reset, wait = &t, t.Sub(now.Round(time.Hour))
	}
	r.worth = room * longestLeft * math.Sqrt(window.Hours()) / max(1, wait.Hours())
	return r
}

func shareLeft(l protocol.QuotaLimit) float64 {
	switch {
	case l.UsedPercent != nil:
		return max(0, 1-*l.UsedPercent/100)
	case l.Remaining != nil && l.Limit != nil && *l.Limit > 0:
		return max(0, min(1, *l.Remaining / *l.Limit))
	}
	return 1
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
		s.peek(id).distrust()
	case e != nil || q == nil:
	default:
		held := s.readingHolds(id, now)
		defer s.signalHold(id, held, now)
		r, _ := s.lastQuota(id)
		if r.Quota == nil || r.At.Before(asked) {
			kept := *q
			kept.Limits, kept.Resets = slices.Clone(q.Limits), cloneResets(q.Resets)
			r.At, r.Quota = now, &kept
			if r.Checked.IsZero() {
				r.Checked, r.Source = now, SourceCheck
			}
		}
		s.account(id).reading = &accountReading{QuotaReading: r, routable: true}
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
	var first Rank
	for _, c := range cands {
		r := rank(c, now)
		switch {
		case best == nil || r.before(first):
			best, first = []*Account{c}, r
		case !first.before(r):
			best = append(best, c)
		}
	}
	return best
}
