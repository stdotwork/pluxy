package route

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
)

type Outage struct {
	Provider   string
	Since      time.Time
	LastFailed time.Time
	NextTry    time.Time
	Accounts   []string
	Status     int
	Code       string
	Unreached  bool
	OthersWork bool
	StandIn    string
}

type failing struct {
	first, last time.Time
	accounts    map[string]bool
	unreached   bool
	answeredAt  time.Time
}

func (f *failing) add(id string, e *llm.Error, now time.Time) {
	if f.accounts == nil {
		f.first, f.accounts, f.unreached = now, map[string]bool{}, true
	}
	f.last = now
	f.accounts[id] = true
	f.unreached = f.unreached && neverConnected(e)
}

func (s *State) Outages(now time.Time) []Outage {
	s.mu.Lock()
	defer s.mu.Unlock()
	found := map[string]Outage{}
	oldestFailureFirst := func(a, b string) int {
		return cmp.Or(s.pauses[a].failing.last.Compare(s.pauses[b].failing.last), strings.Compare(a, b))
	}
	for _, key := range slices.SortedFunc(maps.Keys(s.pauses), oldestFailureFirst) {
		p := s.pauses[key]
		if p.until.IsZero() || p.failing.accounts == nil {
			continue
		}
		o := Outage{Provider: p.provider, Since: p.failing.first, LastFailed: p.failing.last, NextTry: p.until,
			Accounts: slices.Sorted(maps.Keys(p.failing.accounts)), Unreached: p.failing.unreached, StandIn: s.standIns[p.provider].Model}
		if p.reason != nil {
			o.Status, o.Code = p.reason.Status, p.reason.Code
		}
		for other, q := range s.pauses {
			if other != key && q.until.IsZero() && !q.failing.answeredAt.Before(o.Since) {
				o.OthersWork = true
			}
		}
		if had, ok := found[p.provider]; ok {
			o.Accounts = slices.Compact(slices.Sorted(slices.Values(slices.Concat(o.Accounts, had.Accounts))))
			o.OthersWork = o.OthersWork || had.OthersWork
			o.Unreached = o.Unreached && had.Unreached
			if had.Since.Before(o.Since) {
				o.Since = had.Since
			}
		}
		found[p.provider] = o
	}
	return slices.SortedFunc(maps.Values(found), func(a, b Outage) int { return cmp.Compare(a.Provider, b.Provider) })
}

func (s *State) tellFirstAnswer(key string, before time.Time) {
	for other, p := range s.pauses {
		if other != key && !p.until.IsZero() && p.failing.accounts != nil && before.Before(p.failing.first) {
			s.notify()
			return
		}
	}
}

func (s *State) AnsweredSince(provider string, t time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.pauses {
		if p.provider == provider && p.until.IsZero() && p.failing.answeredAt.After(t) {
			return true
		}
	}
	return false
}

func (s *State) EndStandIn(provider string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.notify()
	_, had := s.standIns[provider]
	delete(s.standIns, provider)
	return had
}

func (s *State) standInWith(provider string, step Step) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.notify()
	if !s.failingLocked(provider) {
		return false
	}
	if s.standIns == nil {
		s.standIns = map[string]Step{}
	}
	s.standIns[provider] = step
	return true
}

func (s *State) failingLocked(provider string) bool {
	for _, p := range s.pauses {
		if p.provider == provider && !p.until.IsZero() {
			return true
		}
	}
	return false
}

func (r *Router) standInFor(a *Account) (Step, bool) {
	s := r.state
	s.mu.Lock()
	defer s.mu.Unlock()
	step, chosen := s.standIns[a.Extension]
	if !chosen {
		return Step{}, false
	}
	p := s.pauses[s.upstreamOf(a)]
	if p == nil || p.until.IsZero() {
		return Step{}, false
	}
	if cutoff, due := s.sweepCutoff(r.now()); due && p.idle(cutoff, s.oldest()) {
		return Step{}, false
	}
	return step, true
}

func (s *State) dropStandInLocked(provider string) {
	if !s.failingLocked(provider) {
		delete(s.standIns, provider)
	}
}

func (r *Router) withStandIn(steps []Step, accounts []*Account, served map[string][]string) ([]Step, bool) {
	if len(steps) >= MaxChainSteps {
		return steps, false
	}
	for _, t := range r.targets(steps, accounts, served) {
		standIn, chosen := r.standInFor(t.a)
		if !chosen || slices.ContainsFunc(steps, func(s Step) bool { return SameModel(s.Model, standIn.Model) }) {
			continue
		}
		return append(slices.Clone(steps), standIn), true
	}
	return steps, false
}
