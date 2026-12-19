package route

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"sync"
	"time"
)

const maxSessionKeyBytes = 256

func NormalizeSession(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return ""
		}
	}
	if len(s) > maxSessionKeyBytes {
		sum := sha256.Sum256([]byte(s))
		return "sha256:" + hex.EncodeToString(sum[:16])
	}
	return s
}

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

var (
	maxBindings = 100_000
	maxOpenings = 10_000
)

const evictSample = 64

func evictOne[K comparable, V any](m map[K]V, now time.Time, expires func(V) time.Time, onDelete func(K, V)) {
	var victimK K
	var victimV V
	var victimExp time.Time
	haveVictim := false
	seen := 0
	for k, v := range m {
		exp := expires(v)
		if !exp.After(now) {
			if onDelete != nil {
				onDelete(k, v)
			}
			delete(m, k)
			return
		}
		if !haveVictim || exp.Before(victimExp) {
			victimK, victimV, victimExp, haveVictim = k, v, exp, true
		}
		seen++
		if seen >= evictSample {
			break
		}
	}
	if haveVictim {
		if onDelete != nil {
			onDelete(victimK, victimV)
		}
		delete(m, victimK)
	}
}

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
	if !ok {
		return binding{}, false
	}
	if !b.expires.After(now) {
		f.dropTail(k.session, b)
		delete(f.bindings, k)
		return binding{}, false
	}
	return b, true
}

func (f *affinity) latestTenant(session string, models []string, now time.Time) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var tenant string
	var at time.Time
	found := false
	for k, b := range f.bindings {
		if k.session == session && slices.Contains(models, k.model) && b.expires.After(now) && (!found || b.expires.After(at)) {
			tenant, at, found = k.tenant, b.expires, true
		}
	}
	return tenant, found
}

func (f *affinity) peek(k affinityKey, now time.Time) (binding, bool) {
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
		evictOne(f.bindings, now, func(b binding) time.Time { return b.expires }, func(key affinityKey, b binding) {
			f.dropTail(key.session, b)
		})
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
		evictOne(f.tails, now, func(e tailEntry) time.Time { return e.expires }, nil)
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
		if !ok {
			continue
		}
		if !e.expires.After(now) {
			delete(f.tails, k)
			continue
		}
		if !e.shared {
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
		evictOne(f.openings, now, func(e openingEntry) time.Time { return e.expires }, nil)
	}
	f.openings[k] = openingEntry{account: a.ID, model: model, expires: now.Add(ttl)}
}

func (f *affinity) lookupOpening(k openingKey, now time.Time) (binding, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.openings[k]
	if !ok {
		return binding{}, false
	}
	if !e.expires.After(now) {
		delete(f.openings, k)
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
