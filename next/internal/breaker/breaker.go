package breaker

import (
	"sync"
	"sync/atomic"
	"time"
)

const (
	Failures  = 5
	Window    = time.Minute
	OpenFor   = 30 * time.Second
	trialWait = time.Second
)

type Breaker struct {
	mu       sync.Mutex
	failures []time.Time
	until    atomic.Int64
	trial    bool
	opened   atomic.Int64
}

func (b *Breaker) Open(now time.Time) (time.Time, bool) {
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

func (b *Breaker) Fail(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.trial {
		b.trial = false
		b.until.Store(now.Add(OpenFor).UnixNano())
		b.opened.Add(1)
		return
	}
	keep := b.failures[:0]
	for _, t := range b.failures {
		if now.Sub(t) < Window {
			keep = append(keep, t)
		}
	}
	b.failures = append(keep, now)
	if len(b.failures) >= Failures {
		b.failures = b.failures[:0]
		b.until.Store(now.Add(OpenFor).UnixNano())
		b.opened.Add(1)
	}
}

func (b *Breaker) Succeed() {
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

func (b *Breaker) IsOpen(now time.Time) bool {
	u := b.until.Load()
	return u != 0 && now.Before(time.Unix(0, u))
}

func (b *Breaker) Opened() int64 { return b.opened.Load() }

func (b *Breaker) Abandon() {
	if b.until.Load() == 0 {
		return
	}
	b.mu.Lock()
	b.trial = false
	b.mu.Unlock()
}
