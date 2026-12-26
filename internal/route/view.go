package route

import (
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
)

type Cooldown struct {
	Scope        string     `json:"scope"`
	Model        string     `json:"model,omitempty"`
	Kind         string     `json:"kind"`
	Until        time.Time  `json:"until"`
	BackoffLevel int        `json:"backoff_level,omitempty"`
	Error        *llm.Error `json:"error,omitempty"`
}

type Runtime struct {
	Cooldowns     []Cooldown
	CooldownUntil time.Time
	LastError     *llm.Error
	LastErrorAt   time.Time
	Active        int
}

var blockKinds = [numBlockKinds]string{blockRateLimit, blockQuota, blockCooldown}

func (s *State) Runtime(a Account, now time.Time) Runtime {
	s.mu.Lock()
	defer s.mu.Unlock()
	var rt Runtime
	for k, st := range s.scopes {
		if !s.covers(k, &a) {
			continue
		}
		for i, b := range st.blocks {
			if !b.running(now) {
				continue
			}
			rt.Cooldowns = append(rt.Cooldowns, Cooldown{Scope: k.kind, Model: k.model, Kind: blockKinds[i], Until: b.until,
				BackoffLevel: b.level, Error: Brief(b.reason)})
			if k.kind != scopeModel && b.until.After(rt.CooldownUntil) {
				rt.CooldownUntil = b.until
			}
		}
	}
	if until, p := s.pausedUntil(&a, now); p != nil && !until.IsZero() {
		rt.Cooldowns = append(rt.Cooldowns, Cooldown{Scope: ScopeProvider, Kind: blockCooldown, Until: until, BackoffLevel: p.level,
			Error: p.error(now)})
		if until.After(rt.CooldownUntil) {
			rt.CooldownUntil = until
		}
	}
	slices.SortFunc(rt.Cooldowns, func(x, y Cooldown) int {
		if c := y.Until.Compare(x.Until); c != 0 {
			return c
		}
		if c := strings.Compare(x.Scope, y.Scope); c != 0 {
			return c
		}
		if c := strings.Compare(x.Model, y.Model); c != 0 {
			return c
		}
		return strings.Compare(x.Kind, y.Kind)
	})
	acc := s.peek(a.ID)
	if l := acc.last; l != nil {
		rt.LastError, rt.LastErrorAt = Brief(l.err), l.at
	}
	rt.Active = acc.active
	return rt
}

func (s *State) Reset(a Account, now time.Time) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for k, st := range s.scopes {
		if !s.covers(k, &a) {
			continue
		}
		for _, b := range st.blocks {
			if b.running(now) || b.rest.holds(now) {
				n++
			}
		}
		s.drop(k)
	}
	if s.clearPause(&a) {
		n++
	}
	if acc := s.peek(a.ID); acc.ban == nil {
		acc.last = nil
	}
	return n
}

func (s *State) covers(k scopeKey, a *Account) bool {
	if k.kind == scopeEndpoint {
		return k.id == a.endpoint()
	}
	return k.id == a.ID
}

func Brief(e *llm.Error) *llm.Error {
	if e == nil {
		return nil
	}
	c := *e
	c.Raw, c.Usage = nil, nil
	return &c
}
