package route

import (
	"context"
	"time"

	"github.com/stdotwork/pluxy/sdk/protocol"
)

type HoldFunc func(ctx context.Context, extension string) (context.Context, func(), bool)

func (r *Router) UseHold(f HoldFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hold = f
}

func (r *Router) holdRunning(ctx context.Context, a *Account) (context.Context, func(), bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.holdLocked(ctx, a)
}

func (r *Router) holdLocked(ctx context.Context, a *Account) (context.Context, func(), bool) {
	if r.hold == nil {
		return ctx, func() {}, true
	}
	return r.hold(ctx, a.Extension)
}

func (s *State) want(id string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.account(id)
	fresh := !a.wantedAt.After(now.Add(-s.checkEvery))
	a.wantedAt = now
	if fresh {
		s.Wake()
	}
}

func (s *State) Wake() {
	select {
	case s.wakes <- struct{}{}:
	default:
	}
}

func (s *State) Wakes() <-chan struct{} { return s.wakes }

func (s *State) wantedRecently(id string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.peek(id).wantedAt.After(now.Add(-s.checkEvery))
}

const (
	resetSettle  = time.Minute
	checkedEvery = 12
)

func (s *State) readDue(a *Account, now time.Time, every time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stale(scopeCredential, a) {
		return false
	}
	id := a.ID
	every = s.paidReadDue(a, every)
	acc := s.account(id)
	if tried := acc.readAt; s.readingFresh(id, now, every) || !tried.IsZero() && now.Sub(tried) < every && !s.resetSince(id, tried, now) {
		return false
	}
	acc.readAt = now
	return true
}

func (s *State) readingFresh(id string, now time.Time, every time.Duration) bool {
	r, ok := s.routable(id)
	if !ok {
		return false
	}
	return now.Sub(r.At) < every && now.Sub(r.Checked) < checkedEvery*every && !s.resetSince(id, r.At, now)
}

func (s *State) resetSince(id string, read, now time.Time) bool {
	r, ok := s.routable(id)
	if !ok {
		return false
	}
	next := nextReset(r.Quota, read)
	return !next.IsZero() && !now.Before(next)
}

func nextReset(q *protocol.Quota, read time.Time) time.Time {
	var until time.Time
	for _, l := range q.Limits {
		if l.ResetsAt <= 0 || l.Feature || l.Unlimited {
			continue
		}
		if due := time.Unix(l.ResetsAt, 0).Add(resetSettle); due.After(read) && (until.IsZero() || due.Before(until)) {
			until = due
		}
	}
	return until
}

func (r *Router) Refresh(ctx context.Context) {
	every := r.cfg.QuotaRefresh()
	if every <= 0 {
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
		if s.IsBanned(a.ID) || ctx.Err() != nil {
			continue
		}
		held, release, ok := r.holdRunning(ctx, a)
		if !ok {
			continue
		}
		if s.readDue(a, r.now(), every) {
			asked := r.now()
			q, e := rd.Reading(held, *a)
			s.noteReading(a, q, e, asked, r.now())
		}
		release()
	}
	s.mu.Lock()
	for id, a := range s.accounts {
		if !routes[id] {
			a.distrust()
			a.readAt = time.Time{}
		}
	}
	s.mu.Unlock()
}
