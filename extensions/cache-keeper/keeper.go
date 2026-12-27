package main

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	maxWaiting     = 64
	waitFor        = 10 * time.Minute
	warmupsPerTick = 5
	pauseAfter     = 2
	resultOK       = "ok"
)

type pending struct {
	at       time.Time
	attempts map[string]attempt
}

type finished struct {
	at  time.Time
	rec protocol.UsageRecord
}

type chat struct {
	attempt
	account     string
	lastMessage time.Time
	lastWarmup  time.Time
	misses      int
	failures    int
	paused      bool
	seq         uint64
}

func (c *chat) nextWarmup(interval time.Duration) time.Time {
	return later(c.lastMessage, c.lastWarmup).Add(interval)
}

func (c *chat) due(now time.Time, s settings) bool {
	return !c.paused && now.Sub(c.lastMessage) < s.keepFor && !now.Before(c.nextWarmup(s.interval))
}

type warmup struct {
	key  string
	seq  uint64
	at   time.Time
	call protocol.GenerateCall
}

type keeper struct {
	now      func() time.Time
	mu       sync.Mutex
	set      settings
	pending  map[string]*pending
	finished map[string]finished
	chats    map[string]*chat
	seq      uint64
	starts   *starter
}

func newKeeper(now func() time.Time) *keeper {
	return &keeper{now: now, set: defaultSettings, pending: map[string]*pending{}, finished: map[string]finished{}, chats: map[string]*chat{}, starts: newStarter(now)}
}

func (k *keeper) apply(s settings) {
	k.mu.Lock()
	defer k.mu.Unlock()
	s.interval /= time.Duration(protocol.TimeScale())
	k.set = s
	k.starts.configure(s.windows)
	if !s.keepWarm {
		clear(k.pending)
		clear(k.finished)
		clear(k.chats)
	}
	k.trim()
}

func (k *keeper) on() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.set.keepWarm
}

func (k *keeper) capture(requestID, account string, a attempt) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.set.keepWarm || requestID == "" {
		return
	}
	now := k.now()
	k.sweep(now)
	p := k.pending[requestID]
	if p == nil {
		if len(k.pending) >= maxWaiting {
			delete(k.pending, oldest(k.pending, func(p *pending) time.Time { return p.at }))
		}
		p = &pending{at: now, attempts: map[string]attempt{}}
		k.pending[requestID] = p
	}
	p.attempts[account] = a
	k.settle(requestID, now)
}

func (k *keeper) finish(rec protocol.UsageRecord) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.set.keepWarm || rec.ID == "" || rec.Package != "" {
		return
	}
	now := k.now()
	k.sweep(now)
	if rec.Failed || rec.Account == "" {
		delete(k.pending, rec.ID)
		return
	}
	if len(k.finished) >= maxWaiting {
		delete(k.finished, oldest(k.finished, func(f finished) time.Time { return f.at }))
	}
	k.finished[rec.ID] = finished{at: now, rec: rec}
	k.settle(rec.ID, now)
}

func (k *keeper) settle(requestID string, now time.Time) {
	f, ok := k.finished[requestID]
	p := k.pending[requestID]
	if !ok || p == nil {
		return
	}
	served, known := servedBy(f.rec, p)
	if !known {
		delete(k.finished, requestID)
		delete(k.pending, requestID)
		return
	}
	a, ok := p.attempts[served]
	if !ok {
		return
	}
	delete(k.finished, requestID)
	delete(k.pending, requestID)
	if written := f.rec.Tokens.CacheWrite1h; a.hour || written != nil && *written > 0 {
		k.keep(a, f.rec.Account, now)
	}
}

func servedBy(rec protocol.UsageRecord, p *pending) (string, bool) {
	if len(rec.Tried) == 0 {
		if len(p.attempts) != 1 {
			return "", false
		}
		for account := range p.attempts {
			return account, true
		}
	}
	for _, t := range slices.Backward(rec.Tried) {
		if t.Result == resultOK {
			return t.Account, true
		}
	}
	return "", false
}

func (k *keeper) keep(a attempt, account string, now time.Time) {
	c := k.chats[a.key]
	if c == nil {
		c = &chat{}
		k.chats[a.key] = c
	}
	k.seq++
	c.attempt, c.account, c.lastMessage = a, account, now
	c.misses, c.failures, c.paused, c.seq = 0, 0, false, k.seq
	k.trim()
}

func (k *keeper) trim() {
	for len(k.chats) > k.set.maxChats {
		delete(k.chats, oldest(k.chats, func(c *chat) time.Time { return c.lastMessage }))
	}
}

func (k *keeper) sweep(now time.Time) {
	for id, p := range k.pending {
		if now.Sub(p.at) >= waitFor {
			delete(k.pending, id)
		}
	}
	for id, f := range k.finished {
		if now.Sub(f.at) >= waitFor {
			delete(k.finished, id)
		}
	}
	for key, c := range k.chats {
		if now.Sub(c.lastMessage) >= k.set.keepFor {
			delete(k.chats, key)
		}
	}
}

func (k *keeper) due() []warmup {
	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.set.keepWarm {
		return nil
	}
	now := k.now()
	k.sweep(now)
	var ready []*chat
	for _, c := range k.chats {
		if c.due(now, k.set) {
			ready = append(ready, c)
		}
	}
	slices.SortFunc(ready, func(a, b *chat) int { return a.nextWarmup(k.set.interval).Compare(b.nextWarmup(k.set.interval)) })
	out := make([]warmup, 0, min(len(ready), warmupsPerTick))
	for _, c := range ready[:min(len(ready), warmupsPerTick)] {
		req := llm.Request{Model: c.model, Native: &llm.Native{Format: llm.FormatAnthropicMessages, Body: c.body, Headers: maps.Clone(c.headers)}}
		out = append(out, warmup{key: c.key, seq: c.seq, at: now, call: protocol.GenerateCall{Account: c.account, Request: req}})
	}
	return out
}

func (k *keeper) stillDue(w warmup) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	c := k.chats[w.key]
	return k.set.keepWarm && c != nil && c.seq == w.seq && c.due(k.now(), k.set)
}

func (k *keeper) warm(ctx context.Context, generate func(context.Context, protocol.GenerateCall) (protocol.Generated, error)) {
	for _, w := range k.due() {
		if !k.stillDue(w) {
			continue
		}
		g, err := generate(ctx, w.call)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			logf("warming a chat on account %s: %v", w.call.Account, err)
		}
		k.warmed(w, g.Usage, err)
	}
}

func (k *keeper) warmed(w warmup, u *llm.Usage, err error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	c := k.chats[w.key]
	if c == nil || c.seq != w.seq {
		return
	}
	c.lastWarmup = w.at
	switch {
	case err != nil:
		c.failures++
		c.paused = c.failures >= pauseAfter
	case missed(u):
		c.failures = 0
		c.misses++
		c.paused = c.misses >= pauseAfter
	default:
		c.failures, c.misses = 0, 0
	}
}

func missed(u *llm.Usage) bool {
	return u != nil && count(u.CacheWriteInputTokens) > count(u.CachedInputTokens)
}

func count(n *int64) int64 {
	if n == nil {
		return 0
	}
	return *n
}

func (k *keeper) card(accounts []protocol.HostAccount) protocol.List {
	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.set.keepWarm {
		return protocol.List{Items: []protocol.ListItem{{Title: "Keeping chats warm is off",
			Detail: "Turn on \"Keep Claude chats' prompt cache warm\" in this package's settings to keep them warm."}}}
	}
	now := k.now()
	k.sweep(now)
	if len(k.chats) == 0 {
		return protocol.List{Items: []protocol.ListItem{{Title: "No chat to keep warm yet",
			Detail: "Only Claude chats that ask for the 1-hour prompt cache are kept warm."}}}
	}
	chats := slices.SortedFunc(maps.Values(k.chats), func(a, b *chat) int { return b.lastMessage.Compare(a.lastMessage) })
	items := make([]protocol.ListItem, 0, len(chats))
	for _, c := range chats {
		it := protocol.ListItem{Title: clip(c.model, protocol.MaxPieceLabel), Badge: "Kept", Tone: protocol.ToneGood,
			Detail: clip(k.detail(c, accountName(accounts, c.account), now), protocol.MaxPieceDetail), Href: "#/accounts/" + url.PathEscape(c.account)}
		if c.paused {
			it.Badge, it.Tone = "Paused", protocol.ToneWarn
		}
		if len(it.Href) > protocol.MaxPieceHref {
			it.Href = ""
		}
		items = append(items, it)
	}
	return protocol.List{Items: items}
}

func accountName(accounts []protocol.HostAccount, id string) string {
	for _, a := range accounts {
		if (a.ID == id || a.PublicID == id) && a.Label != "" {
			return a.Label
		}
	}
	return id
}

func (k *keeper) detail(c *chat, name string, now time.Time) string {
	head := fmt.Sprintf("Account %s · last message %s", name, clock(c.lastMessage, now))
	switch {
	case c.paused && c.failures >= pauseAfter:
		return head + " · paused: the last two warm-ups failed; your next message starts it again"
	case c.paused:
		return head + " · paused: the cache was rebuilt instead of kept; your next message starts it again"
	}
	next, until := c.nextWarmup(k.set.interval), c.lastMessage.Add(k.set.keepFor)
	if next.Before(until) {
		return head + " · next warm-up " + clock(next, now)
	}
	return head + " · kept until " + clock(until, now)
}

func clock(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	if y, m, d := t.Date(); y == now.Year() && m == now.Month() && d == now.Day() {
		return t.Format("15:04")
	}
	return t.Format("2 Jan 15:04")
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func oldest[V any](m map[string]V, at func(V) time.Time) string {
	var key string
	var first time.Time
	for k, v := range m {
		if t := at(v); key == "" || t.Before(first) || (t.Equal(first) && cmp.Less(k, key)) {
			key, first = k, t
		}
	}
	return key
}
