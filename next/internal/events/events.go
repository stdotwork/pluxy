package events

import (
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/next/management"
)

const QueueSize = 1024

type Bus struct {
	mu        sync.Mutex
	seq       uint64
	subs      map[*Subscription]struct{}
	listening atomic.Int64
	closed    bool
	now       func() time.Time
}

type Subscription struct {
	bus   *Bus
	types []string
	about string
	c     chan management.Event
	lost  uint64
	kept  bool
}

func New() *Bus {
	return &Bus{subs: map[*Subscription]struct{}{}, now: time.Now}
}

func (b *Bus) Listening() bool { return b.listening.Load() > 0 }

func (b *Bus) Publish(typ string, data any) error { return b.PublishAbout(typ, "", data) }

func (b *Bus) PublishAbout(typ, about string, data any) error {
	if !b.Listening() {
		return nil
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("event %s: %w", typ, err)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil
	}
	b.seq++
	ev := management.Event{ID: b.seq, Type: typ, At: b.now().UTC(), Data: raw}
	for s := range b.subs {
		if !s.wants(typ, about) {
			continue
		}
		ev.Lost = s.lost
		select {
		case s.c <- ev:
			s.lost = 0
		default:
			s.lost++
		}
	}
	return nil
}

func (b *Bus) Subscribe(types []string, about string) *Subscription {
	return b.subscribe(types, about, false)
}

func (b *Bus) SubscribeKept(types []string) *Subscription {
	return b.subscribe(types, "", true)
}

func (b *Bus) subscribe(types []string, about string, kept bool) *Subscription {
	s := &Subscription{bus: b, types: slices.Clone(types), about: about, c: make(chan management.Event, QueueSize), kept: kept}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		close(s.c)
		return s
	}
	b.subs[s] = struct{}{}
	b.listening.Add(1)
	return s
}

func (b *Bus) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	b.end(true)
}

func (b *Bus) Disconnect() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.end(false)
}

func (b *Bus) end(kept bool) {
	for s := range b.subs {
		if s.kept && !kept {
			continue
		}
		close(s.c)
		delete(b.subs, s)
		b.listening.Add(-1)
	}
}

func (s *Subscription) Events() <-chan management.Event { return s.c }

func (s *Subscription) Close() {
	b := s.bus
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.subs[s]; !ok {
		return
	}
	delete(b.subs, s)
	b.listening.Add(-1)
	close(s.c)
}

func (s *Subscription) wants(typ, about string) bool {
	return (len(s.types) == 0 || slices.Contains(s.types, typ)) && (s.about == "" || s.about == about)
}
