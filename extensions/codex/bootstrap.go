package main

import (
	"sync"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
)

var (
	bootstrapFor    = 5 * time.Second
	bootstrapEvents = 48
	bootstrapBytes  = 1 << 20
)

type bootstrap struct {
	out eventSender

	mu       sync.Mutex
	held     []llm.Event
	size     int
	released bool
	sent     bool
	err      error
	timer    *time.Timer
}

func holdBootstrap(out eventSender) *bootstrap {
	b := &bootstrap{out: out}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.timer = time.AfterFunc(bootstrapFor, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.release()
	})
	return b
}

func (b *bootstrap) Send(ev llm.Event) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.released {
		if b.err != nil {
			return b.err
		}
		if err := b.out.Send(ev); err != nil {
			return err
		}
		b.sent = true
		return nil
	}
	b.held = append(b.held, ev)
	b.size += len(ev.Raw)
	if isContent(ev) || len(b.held) >= bootstrapEvents || b.size >= bootstrapBytes {
		return b.release()
	}
	return nil
}

func (b *bootstrap) release() error {
	if b.released {
		return b.err
	}
	b.released = true
	b.timer.Stop()
	held := b.held
	b.held = nil
	for _, ev := range held {
		if b.err = b.out.Send(ev); b.err != nil {
			return b.err
		}
		b.sent = true
	}
	return nil
}

func (b *bootstrap) end(err error) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.sent && (refusedBeforeContent(err) || readsForeignReasoning(err)) {
		b.released = true
		b.timer.Stop()
		b.held = nil
		return err
	}
	if ferr := b.release(); ferr != nil {
		return ferr
	}
	if b.sent {
		return afterOutput(err)
	}
	return err
}
