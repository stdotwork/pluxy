package route

import (
	"context"
	"time"
)

func (r *Router) UseRunning(f func(extension string) bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.running = f
}

func (r *Router) runs(a *Account) bool {
	r.mu.RLock()
	f := r.running
	r.mu.RUnlock()
	return f == nil || f(a.Extension)
}

func (s *State) want(id string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.wanted == nil {
		s.wanted = map[string]time.Time{}
	}
	fresh := !s.wanted[id].After(now.Add(-s.checkEvery))
	s.wanted[id] = now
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
	return s.wanted[id].After(now.Add(-s.checkEvery))
}

const (
	resetSettle  = time.Minute
	checkedEvery = 12
)

func (s *State) readDue(id string, now time.Time, every time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	tried, wasTried := s.read[id]
	if s.readingFresh(id, now, every) || wasTried && now.Sub(tried) < every && !s.resetSince(id, tried, now) {
		return false
	}
	if s.read == nil {
		s.read = map[string]time.Time{}
	}
	s.read[id] = now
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
	for _, l := range r.Quota.Limits {
		if l.ResetsAt <= 0 || l.Feature || l.Unlimited {
			continue
		}
		if due := time.Unix(l.ResetsAt, 0).Add(resetSettle); due.After(read) && !now.Before(due) {
			return true
		}
	}
	return false
}

func (s *State) forgetWanted(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, at := range s.wanted {
		if !at.After(now.Add(-s.checkEvery)) {
			delete(s.wanted, id)
		}
	}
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
