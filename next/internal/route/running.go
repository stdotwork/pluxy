package route

import (
	"context"
	"sync"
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

func (s *State) readDue(id string, now time.Time, every time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if at, ok := s.read[id]; ok && now.Sub(at) < every {
		return false
	}
	if s.read == nil {
		s.read = map[string]time.Time{}
	}
	s.read[id] = now
	return true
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

func (r *Router) refreshStopped(ctx context.Context, accounts []*Account, creds Credentials, catalog CatalogFunc) bool {
	if catalog == nil {
		return false
	}
	now := r.now()
	r.mu.RLock()
	running := r.running
	r.mu.RUnlock()
	var stale []*Account
	r.lists.mu.Lock()
	for _, a := range accounts {
		e := r.lists.entries[a.ID]
		if e != nil && isClosed(e.done) && e.list != nil && !now.Before(e.refreshAt) && e.refreshing == nil && running != nil && !running(a.Extension) {
			stale = append(stale, a)
		}
	}
	r.lists.mu.Unlock()
	var wg sync.WaitGroup
	for _, a := range stale {
		wg.Go(func() { r.refreshOne(ctx, a, creds, catalog) })
	}
	wg.Wait()
	return len(stale) > 0
}
