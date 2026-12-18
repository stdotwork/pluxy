package route

import (
	"cmp"
	"slices"
	"sync"
	"time"
)

var maxPins = 10_000

type SessionPin struct {
	Session string
	Account string
	Expires time.Time
}

type pinned struct {
	account string
	expires time.Time
}

type sessionPins struct {
	mu   sync.Mutex
	pins map[string]pinned
}

func newSessionPins() *sessionPins {
	return &sessionPins{pins: map[string]pinned{}}
}

func (p *sessionPins) set(session, account string, now time.Time, ttl time.Duration) SessionPin {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.pins[session]; !ok && len(p.pins) >= maxPins {
		evictOne(p.pins, now, func(e pinned) time.Time { return e.expires }, nil)
	}
	e := pinned{account: account, expires: now.Add(ttl)}
	p.pins[session] = e
	return SessionPin{Session: session, Account: account, Expires: e.expires}
}

func (p *sessionPins) drop(session string, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	e, ok := p.pins[session]
	delete(p.pins, session)
	return ok && e.expires.After(now)
}

func (p *sessionPins) peek(session string, now time.Time) (SessionPin, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	e, ok := p.pins[session]
	if !ok || !e.expires.After(now) {
		return SessionPin{}, false
	}
	return SessionPin{Session: session, Account: e.account, Expires: e.expires}, true
}

func (p *sessionPins) empty() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.pins) == 0
}

func (p *sessionPins) touch(session string, now time.Time, ttl time.Duration) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	e, ok := p.pins[session]
	if !ok {
		return "", false
	}
	if !e.expires.After(now) {
		delete(p.pins, session)
		return "", false
	}
	e.expires = now.Add(ttl)
	p.pins[session] = e
	return e.account, true
}

func (p *sessionPins) list(now time.Time) []SessionPin {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []SessionPin
	for s, e := range p.pins {
		if !e.expires.After(now) {
			delete(p.pins, s)
			continue
		}
		out = append(out, SessionPin{Session: s, Account: e.account, Expires: e.expires})
	}
	slices.SortFunc(out, func(a, b SessionPin) int { return cmp.Compare(a.Session, b.Session) })
	return out
}

func (p *sessionPins) accounts() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var ids []string
	for _, e := range p.pins {
		if !slices.Contains(ids, e.account) {
			ids = append(ids, e.account)
		}
	}
	return ids
}

func (p *sessionPins) dropAccounts(gone []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for s, e := range p.pins {
		if slices.Contains(gone, e.account) {
			delete(p.pins, s)
		}
	}
}

func (s *State) RetainPins(known func(id string) bool) {
	var gone []string
	for _, id := range s.pins.accounts() {
		if !known(id) {
			gone = append(gone, id)
		}
	}
	if len(gone) > 0 {
		s.pins.dropAccounts(gone)
	}
}

func (r *Router) PinSession(session, account string) SessionPin {
	return r.state.pins.set(session, account, r.now(), r.cfg.AffinityTTL())
}

func (r *Router) UnpinSession(session string) bool {
	return r.state.pins.drop(session, r.now())
}

func (r *Router) SessionPins() []SessionPin {
	return r.state.pins.list(r.now())
}
