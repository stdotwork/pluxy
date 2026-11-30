package rules

import (
	"sync"
	"sync/atomic"
	"time"
)

type breaker struct {
	mu       sync.Mutex
	failures []time.Time
	until    atomic.Int64
	trial    bool
	opened   atomic.Int64
}

const trialWait = time.Second

func (b *breaker) open(now time.Time) (time.Time, bool) {
	if b.until.Load() == 0 {
		return time.Time{}, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	u := b.until.Load()
	if u == 0 {
		return time.Time{}, false
	}
	if until := time.Unix(0, u); now.Before(until) {
		return until, true
	}
	if !b.trial {
		b.trial = true
		return time.Time{}, false
	}
	return now.Add(trialWait), true
}

func (b *breaker) fail(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.trial {
		b.trial = false
		b.until.Store(now.Add(breakerOpenFor).UnixNano())
		b.opened.Add(1)
		return
	}
	keep := b.failures[:0]
	for _, t := range b.failures {
		if now.Sub(t) < breakerWindow {
			keep = append(keep, t)
		}
	}
	b.failures = append(keep, now)
	if len(b.failures) >= breakerFailures {
		b.failures = b.failures[:0]
		b.until.Store(now.Add(breakerOpenFor).UnixNano())
		b.opened.Add(1)
	}
}

func (b *breaker) succeed() {
	if b.until.Load() == 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.trial {
		b.trial = false
		b.until.Store(0)
	}
}

func (b *breaker) isOpen(now time.Time) bool {
	u := b.until.Load()
	return u != 0 && now.Before(time.Unix(0, u))
}
