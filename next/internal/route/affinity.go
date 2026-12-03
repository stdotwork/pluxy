package route

import (
	"sync"
	"time"
)

type affinity struct {
	mu       sync.Mutex
	bindings map[affinityKey]binding
	tails    map[tailKey]tailEntry
	openings map[openingKey]openingEntry
	since    map[string]uint64
	revs     map[string]uint64
}

type affinityKey struct{ tenant, model, session string }

type binding struct {
	account string
	model   string
	expires time.Time
	tail    tailKey
	hasTail bool
}

type tailKey struct {
	tenant, model string
	sys, pair     uint64
}

type tailEntry struct {
	session string
	expires time.Time
	shared  bool
}

type openingKey struct {
	tenant, model string
	opening       uint64
}

type openingEntry struct {
	account string
	model   string
	expires time.Time
}

const (
	maxBindings = 100_000
	maxOpenings = 10_000
)

func newAffinity() *affinity {
	return &affinity{
		bindings: map[affinityKey]binding{},
		tails:    map[tailKey]tailEntry{},
		openings: map[openingKey]openingEntry{},
		since:    map[string]uint64{},
		revs:     map[string]uint64{},
	}
}

func (f *affinity) lookup(k affinityKey, now time.Time) (binding, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.bindings[k]
	if !ok || !b.expires.After(now) {
		return binding{}, false
	}
	return b, true
}

func (f *affinity) dropTail(session string, b binding) {
	if !b.hasTail {
		return
	}
	if e, ok := f.tails[b.tail]; ok && !e.shared && e.session == session {
		delete(f.tails, b.tail)
	}
}

func (f *affinity) bind(k affinityKey, a *Account, model string, sys, tail uint64, hasTail bool, now time.Time, ttl time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if a.gen < f.since[a.ID] || a.rev < f.revs[a.ID] {
		return
	}
	prev, hadPrev := f.bindings[k]
	if !hadPrev && len(f.bindings) >= maxBindings {
		for key, b := range f.bindings {
			if !b.expires.After(now) {
				f.dropTail(key.session, b)
				delete(f.bindings, key)
			}
		}
		if len(f.bindings) >= maxBindings {
			return
		}
	}
	exp := now.Add(ttl)
	b := binding{account: a.ID, model: model, expires: exp}
	if hasTail {
		b.tail = tailKey{tenant: k.tenant, model: k.model, sys: sys, pair: tail}
		b.hasTail = true
	}
	f.bindings[k] = b

	if hadPrev && prev.hasTail && (!hasTail || prev.tail != b.tail) {
		f.dropTail(k.session, prev)
	}
	if !hasTail {
		return
	}
	if e, ok := f.tails[b.tail]; ok && e.expires.After(now) {
		if e.shared || e.session != k.session {
			e.shared = true
			if exp.After(e.expires) {
				e.expires = exp
			}
			f.tails[b.tail] = e
			return
		}
	} else if !ok && len(f.tails) >= maxBindings {
		for tk, te := range f.tails {
			if !te.expires.After(now) {
				delete(f.tails, tk)
			}
		}
		if len(f.tails) >= maxBindings {
			return
		}
	}
	f.tails[b.tail] = tailEntry{session: k.session, expires: exp}
}

func (f *affinity) continued(tenant, model string, sys uint64, pairs []uint64, now time.Time) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := tailKey{tenant: tenant, model: model, sys: sys}
	for _, p := range pairs {
		k.pair = p
		e, ok := f.tails[k]
		if ok && !e.shared && e.expires.After(now) {
			return e.session, true
		}
	}
	return "", false
}

func (f *affinity) recordOpening(k openingKey, a *Account, model string, now time.Time, ttl time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if a.gen < f.since[a.ID] || a.rev < f.revs[a.ID] {
		return
	}
	if _, ok := f.openings[k]; !ok && len(f.openings) >= maxOpenings {
		for okKey, e := range f.openings {
			if !e.expires.After(now) {
				delete(f.openings, okKey)
			}
		}
		if len(f.openings) >= maxOpenings {
			for okKey := range f.openings {
				delete(f.openings, okKey)
				break
			}
		}
	}
	f.openings[k] = openingEntry{account: a.ID, model: model, expires: now.Add(ttl)}
}

func (f *affinity) lookupOpening(k openingKey, now time.Time) (binding, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.openings[k]
	if !ok || !e.expires.After(now) {
		return binding{}, false
	}
	return binding{account: e.account, model: e.model, expires: e.expires}, true
}

func (f *affinity) retain(keep, changed map[string]bool, gen uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id := range changed {
		f.since[id] = gen
	}
	for k, b := range f.bindings {
		if !keep[b.account] {
			f.dropTail(k.session, b)
			delete(f.bindings, k)
		}
	}
	for k, e := range f.openings {
		if !keep[e.account] {
			delete(f.openings, k)
		}
	}
}

func (f *affinity) unbind(revs map[string]uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, rev := range revs {
		f.revs[id] = rev
	}
	for k, b := range f.bindings {
		if _, ok := revs[b.account]; ok {
			f.dropTail(k.session, b)
			delete(f.bindings, k)
		}
	}
	for k, e := range f.openings {
		if _, ok := revs[e.account]; ok {
			delete(f.openings, k)
		}
	}
}
