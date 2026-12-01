package core

import (
	"log"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/next/internal/uipiece"
	"github.com/stdotwork/pluxy/next/management"
	"github.com/stdotwork/pluxy/next/protocol"
)

const piecesEvery = 2 * time.Second

type piecesSeen struct {
	slots     map[string]string
	installed map[string]bool
}

type pieceViews struct {
	poke    chan struct{}
	counted chan struct{}
	quota   chan struct{}
	every   time.Duration
	last    piecesSeen

	mu      sync.Mutex
	pending map[string]bool
}

func newPieceViews() pieceViews {
	return pieceViews{poke: make(chan struct{}, 1), counted: make(chan struct{}, 1), quota: make(chan struct{}, 1), every: piecesEvery, pending: map[string]bool{}}
}

func nudge(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (c *Core) pokePieceEvents() { nudge(c.pieceViews.poke) }

func (c *Core) counterChanged(pkg string) {
	v := &c.pieceViews
	v.mu.Lock()
	v.pending[pkg] = true
	v.mu.Unlock()
	nudge(v.counted)
}

func (c *Core) pokeQuotaPieces() { nudge(c.pieceViews.quota) }

func (c *Core) startPieceEvents() {
	v := &c.pieceViews
	v.last = c.piecesSeen()
	c.bgWG.Add(1)
	go func() {
		defer c.bgWG.Done()
		var counterAt, quotaAt time.Time
		var counterTimer, quotaTimer *time.Timer
		fired := func(t *time.Timer) <-chan time.Time {
			if t == nil {
				return nil
			}
			return t.C
		}
		arm := func(t **time.Timer, last time.Time) {
			if *t == nil {
				*t = time.NewTimer(max(0, time.Until(last.Add(v.every))))
			}
		}
		for {
			select {
			case <-c.bgCtx.Done():
				return
			case <-v.poke:
				c.publishPieceChanges()
			case <-v.counted:
				arm(&counterTimer, counterAt)
			case <-v.quota:
				arm(&quotaTimer, quotaAt)
			case <-fired(counterTimer):
				counterTimer, counterAt = nil, time.Now()
				v.mu.Lock()
				pkgs := v.pending
				v.pending = map[string]bool{}
				v.mu.Unlock()
				c.publishPieceSlots(c.slotsWith(func(p packagePieces, d uipiece.Decl) bool { return pkgs[p.id] && d.From() == uipiece.SourceCounter }))
			case <-fired(quotaTimer):
				quotaTimer, quotaAt = nil, time.Now()
				c.publishPieceSlots(c.slotsWith(func(_ packagePieces, d uipiece.Decl) bool {
					return d.From() == uipiece.SourceQuotaAccount || d.From() == uipiece.SourceQuotaPool
				}))
			}
		}
	}()
}

func (c *Core) slotsWith(match func(packagePieces, uipiece.Decl) bool) map[string]bool {
	slots := map[string]bool{}
	s := c.cur.Load()
	if s == nil {
		return slots
	}
	for _, p := range s.pieces {
		for _, d := range p.decls {
			if match(p, d) {
				slots[d.Slot] = true
			}
		}
	}
	return slots
}

func (c *Core) piecesSeen() piecesSeen {
	seen := piecesSeen{slots: map[string]string{}, installed: map[string]bool{}}
	s := c.cur.Load()
	if s == nil {
		return seen
	}
	for id := range s.pkgs {
		seen.installed[id] = true
	}
	for _, p := range s.pieces {
		for _, d := range p.decls {
			seen.slots[d.Slot] += p.id + "\x00" + p.fingerprint + "\x00" + p.title + "\x00" + d.ID + "\n"
		}
	}
	return seen
}

func (c *Core) publishPieceChanges() {
	now := c.piecesSeen()
	last := c.pieceViews.last
	c.pieceViews.last = now
	slots := map[string]bool{}
	for _, slot := range uipiece.SuggestSlots {
		if last.slots[slot] != now.slots[slot] {
			slots[slot] = true
		}
	}
	var flipped []string
	for id := range now.installed {
		if !last.installed[id] {
			flipped = append(flipped, id)
		}
	}
	for id := range last.installed {
		if !now.installed[id] {
			flipped = append(flipped, id)
		}
	}
	slices.Sort(flipped)
	for _, slot := range c.suggestedSlots(flipped) {
		slots[slot] = true
	}
	c.publishPieceSlots(slots)
}

func (c *Core) publishPieceSlots(slots map[string]bool) {
	if len(slots) == 0 {
		return
	}
	var list []string
	for _, slot := range uipiece.SuggestSlots {
		if slots[slot] {
			list = append(list, slot)
		}
	}
	for _, slot := range slices.Sorted(maps.Keys(slots)) {
		if !slices.Contains(list, slot) {
			list = append(list, slot)
		}
	}
	if err := c.events.Publish(management.EventPiecesChanged, protocol.PiecesChanged{Slots: list}); err != nil {
		log.Printf("events: %v", err)
	}
}
