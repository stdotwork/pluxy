package route

import (
	"cmp"
	"maps"
	"slices"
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
	for key, p := range s.pauses {
		if p.until.IsZero() || p.failing.accounts == nil {
			continue
		}
		o := Outage{Provider: p.provider, Since: p.failing.first, LastFailed: p.failing.last, NextTry: p.until,
			Accounts: slices.Sorted(maps.Keys(p.failing.accounts)), Unreached: p.failing.unreached, StandIn: s.standIns[p.provider]}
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

func (s *State) StandIn(provider, model string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.notify()
	if model == "" {
		_, had := s.standIns[provider]
		delete(s.standIns, provider)
		return had
	}
	if !s.failingLocked(provider) {
		return false
	}
	if s.standIns == nil {
		s.standIns = map[string]string{}
	}
	s.standIns[provider] = model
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

func (s *State) standInFor(a *Account) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.standIns) == 0 {
		return ""
	}
	if p := s.pauses[s.upstreamOf(a)]; p == nil || p.until.IsZero() {
		return ""
	}
	return s.standIns[a.Extension]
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
		model := r.state.standInFor(t.a)
		if model == "" || slices.ContainsFunc(steps, func(s Step) bool { return SameModel(s.Model, model) }) {
			continue
		}
		return append(slices.Clone(steps), Step{Model: model}), true
	}
	return steps, false
}
