package route

import (
	"container/heap"
	"container/list"
	"log"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
)

const (
	scopeCredential = llm.ScopeCredential
	scopeModel      = llm.ScopeModel
	scopeEndpoint   = llm.ScopeEndpoint
)

type scopeKey struct {
	kind  string
	id    string
	model string
}

const (
	blockRateLimit = "rate_limit"
	blockQuota     = "quota"
	blockCooldown  = "cooldown"
	numBlockKinds  = 3
)

func kindIndex(kind string) int {
	switch kind {
	case blockRateLimit:
		return 0
	case blockQuota:
		return 1
	default:
		return 2
	}
}

type block struct {
	kind   string
	until  time.Time
	level  int
	mark   uint64
	prior  uint64
	reason *llm.Error
	window int64
	source string
	check  time.Time
	pass   bool
	yields bool
	since  time.Time
	rest   rest
}

func (b *block) running(now time.Time) bool { return TimeLeft(b.until, now) > 0 }

func (b *block) told() bool { return b.kind == blockQuota && b.source == SourceProvider }

func (b *block) exhausted() bool {
	return b.kind == blockQuota && (b.source == SourceUnverified || b.until.Sub(b.since) >= exhaustedFrom)
}

func (b *block) live(now time.Time) bool { return b.running(now) && !b.pass && !b.yields }

type scopeState struct {
	blocks   [numBlockKinds]block
	won      uint64
	answered uint64
	born     *list.Element
}

func (st *scopeState) limitReset(now time.Time) time.Time {
	b := &st.blocks[kindIndex(blockRateLimit)]
	if b.reason == nil || b.reason.LimitResetsAt <= 0 {
		return time.Time{}
	}
	reset := time.Unix(b.reason.LimitResetsAt, 0).UTC()
	if !reset.After(now) || reset.Sub(now) > maxWindow {
		return time.Time{}
	}
	return reset
}

func (s *State) modelLimitReset(id, model string, now time.Time) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.scopes[scopeKey{kind: scopeModel, id: id, model: model}]
	if st == nil {
		return time.Time{}
	}
	return st.limitReset(now)
}

var (
	limitBackoffBase   = time.Second
	limitBackoffMax    = 30 * time.Minute
	failureBackoffBase = time.Second
	failureBackoffMax  = time.Minute
	authCooldown       = 30 * time.Minute
	notFoundCooldown   = 12 * time.Hour
)

var (
	maxModelKeys = 10_000
	stateIdle    = time.Hour
	sweepEvery   = time.Minute
)

type State struct {
	keyMu   sync.RWMutex
	pubKey  []byte
	lentPub map[string]string

	mu           sync.Mutex
	seq          uint64
	scopes       map[scopeKey]*scopeState
	modelOrder   *list.List
	accounts     map[string]*accountState
	affinity     *affinity
	pins         *sessionPins
	rotation     *rotation
	lastSweep    time.Time
	gens         uint64
	endpoints    map[string]uint64
	running      map[uint64]struct{}
	order        seqHeap
	rand         func() float64
	checkEvery   time.Duration
	changes      chan struct{}
	observer     atomic.Pointer[func()]
	wakes        chan struct{}
	vmSessions   *sessions
	takeOutAfter int
	pauses       map[string]*pause
	standIns     map[string]Step
}

type banState struct {
	class       string
	why         string
	mark        uint64
	at          time.Time
	reason      *llm.Error
	check       time.Time
	level       int
	pass        bool
	probe       uint64
	count       int
	first, last time.Time
}

type seqHeap []uint64

func (h seqHeap) Len() int           { return len(h) }
func (h seqHeap) Less(i, j int) bool { return h[i] < h[j] }
func (h seqHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *seqHeap) Push(x any)        { *h = append(*h, x.(uint64)) }
func (h *seqHeap) Pop() any {
	old := *h
	x := old[len(old)-1]
	*h = old[:len(old)-1]
	return x
}

func (s *State) oldest() uint64 {
	for len(s.order) > 0 {
		if _, ok := s.running[s.order[0]]; ok {
			return s.order[0]
		}
		heap.Pop(&s.order)
	}
	return 0
}

func (s *State) needed(st *scopeState, cutoff time.Time) bool {
	if st.lastEnd().After(cutoff) || !st.limitReset(cutoff).IsZero() {
		return true
	}
	return st.guards(s.oldest())
}

func (st *scopeState) guards(running uint64) bool {
	return running != 0 && running < max(st.won, st.answered)
}

type lastFailure struct {
	at   time.Time
	mark uint64
	err  *llm.Error
}

func (st *scopeState) lastEnd() time.Time {
	var t time.Time
	for _, b := range st.blocks {
		if b.until.After(t) {
			t = b.until
		}
	}
	return t
}

func (s *State) drop(k scopeKey) {
	st, ok := s.scopes[k]
	if !ok {
		return
	}
	if k.kind != scopeEndpoint && !st.lastEnd().IsZero() {
		s.notify()
	}
	delete(s.scopes, k)
	if st.born != nil {
		s.modelOrder.Remove(st.born)
	}
}

func (s *State) newScope(k scopeKey, now time.Time) *scopeState {
	st := &scopeState{}
	if k.kind == scopeModel {
		for s.modelOrder.Len() > 0 && s.modelOrder.Len() >= maxModelKeys {
			s.drop(s.evictable(now))
		}
		st.born = s.modelOrder.PushBack(k)
	}
	s.scopes[k] = st
	return st
}

func (s *State) modelsFull() bool { return s.modelOrder.Len() >= maxModelKeys }

func (s *State) evictable(now time.Time) scopeKey {
	oldest, running := s.modelOrder.Front(), s.oldest()
	e := oldest
	for range evictSample {
		if e == nil {
			break
		}
		if k := e.Value.(scopeKey); s.scopes[k].cheap(now, running) {
			return k
		}
		e = e.Next()
	}
	return oldest.Value.(scopeKey)
}

func (st *scopeState) cheap(now time.Time, running uint64) bool {
	if st.guards(running) {
		return false
	}
	for _, b := range st.blocks {
		if b.live(now) && (b.reason == nil || b.reason.Code != llm.CodeNotFound) {
			return false
		}
	}
	return true
}

func (s *State) sweep(cutoff time.Time) {
	for k, st := range s.scopes {
		if !s.needed(st, cutoff) {
			s.drop(k)
		}
	}
}

func (s *State) sweepCutoff(now time.Time) (time.Time, bool) {
	if now.Sub(s.lastSweep) < sweepEvery {
		return time.Time{}, false
	}
	return now.Add(-stateIdle), true
}

func (s *State) maybeSweep(now time.Time) {
	if cutoff, due := s.sweepCutoff(now); due {
		s.lastSweep = now
		s.sweep(cutoff)
		s.prunePauses(cutoff)
	}
}

func (s *State) reserve(a *Account, model string, now time.Time) (uint64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	acc := s.account(a.ID)
	if acc.ban != nil && !acc.ban.pass {
		return 0, false
	}
	s.maybeSweep(now)
	keys := keysFor(a, model)
	for _, k := range keys {
		if st := s.scopes[k]; st != nil {
			for i := range st.blocks {
				if st.blocks[i].live(now) {
					return 0, false
				}
			}
		}
	}
	if s.full(a) {
		return 0, false
	}
	pausedUntil, p := s.pausedUntil(a, now)
	if !pausedUntil.IsZero() {
		return 0, false
	}
	if _, _, held := s.paidUsageHold(a, model, now); held {
		return 0, false
	}
	for _, k := range keys {
		if st := s.scopes[k]; st != nil {
			for i := range st.blocks {
				if b := &st.blocks[i]; b.pass && b.running(now) {
					b.pass, b.check = false, s.nextCheck(b.until, now)
				}
			}
		}
	}
	s.seq++
	s.claimProbe(p, s.seq)
	s.claimRest(a, s.seq, now)
	if acc.ban != nil {
		acc.ban.pass, acc.ban.probe = false, s.seq
	}
	acc.active++
	s.running[s.seq] = struct{}{}
	heap.Push(&s.order, s.seq)
	return s.seq, true
}

func NewState() *State {
	return &State{scopes: map[scopeKey]*scopeState{}, modelOrder: list.New(), accounts: map[string]*accountState{}, affinity: newAffinity(), pins: newSessionPins(), rotation: newRotation(),
		endpoints: map[string]uint64{}, running: map[uint64]struct{}{}, rand: rand.Float64,
		pauses: map[string]*pause{}, takeOutAfter: defaultTakeOutAfter, checkEvery: defaultCheckEvery, changes: make(chan struct{}, 1), wakes: make(chan struct{}, 1), pubKey: NewPublicKey()}
}

func (s *State) RetainBans(known func(id string) bool) {
	if known == nil {
		return
	}
	s.mu.Lock()
	var banned []string
	for id, a := range s.accounts {
		if a.ban != nil {
			banned = append(banned, id)
		}
	}
	s.mu.Unlock()
	drop := slices.DeleteFunc(banned, known)
	if len(drop) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for _, id := range drop {
		if a := s.account(id); a.ban != nil && !known(id) {
			a.lift(s.seq)
			changed = true
		}
	}
	if changed {
		s.notify()
	}
}

func (s *State) IsBanned(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	ban := s.peek(id).ban
	return ban != nil && !ban.pass
}

func (s *State) banReason(id string) (*llm.Error, string, time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ban := s.peek(id).ban; ban != nil {
		return ban.reason, ban.class, ban.check
	}
	return nil, "", time.Time{}
}

func (s *State) Unban(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.peek(id)
	if a.ban == nil {
		if a.streak != nil && a.streak.count > 0 {
			a.streak = nil
			s.notify()
		}
		return false
	}
	a.lift(s.seq)
	a.last, a.streak = nil, nil
	s.dropAccountScopes(id)
	s.notify()
	log.Printf("routing: account %q unbanned", id)
	return true
}

func singleLine(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

func (s *State) nextGen() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gens++
	return s.gens
}

func (s *State) Retain(prevRouter, nextRouter *Router, same func(old, cur *Account) bool) {
	prev, next, gen := prevRouter.Tracked(), nextRouter.Tracked(), nextRouter.gen
	kept := map[string]bool{}
	endpoints := map[string]bool{}
	weights := map[string]int{}
	replaced := map[string]bool{}
	for i := range next {
		a := &next[i]
		weights[a.ID] = a.weight()
		for j := range prev {
			if prev[j].ID != a.ID {
				continue
			}
			if prev[j].Extension != a.Extension {
				replaced[a.ID] = true
			} else if same(&prev[j], a) {
				kept[a.ID] = true
				endpoints[a.endpoint()] = true
			}
		}
	}
	reweighted := len(prev) != len(next)
	for i := range prev {
		if w, ok := weights[prev[i].ID]; !ok || w != prev[i].weight() {
			reweighted = true
		}
	}

	changed := map[string]bool{}
	var lifted []string
	s.mu.Lock()
	for _, a := range prev {
		if replaced[a.ID] {
			s.account(a.ID).forgetQuota()
		}
		if !kept[a.ID] {
			changed[a.ID] = true
			s.account(a.ID).since = gen
			if _, stays := weights[a.ID]; stays && s.dropSignInBan(a.ID) {
				lifted = append(lifted, a.ID)
			}
		}
		if !endpoints[a.endpoint()] {
			s.endpoints[a.endpoint()] = gen
		}
	}
	for k := range s.scopes {
		if k.kind == scopeEndpoint && !endpoints[k.id] || k.kind != scopeEndpoint && !kept[k.id] {
			s.drop(k)
		}
	}
	for id, a := range s.accounts {
		if !kept[id] {
			a.forgetSettings()
		}
		if _, stays := weights[id]; !stays {
			a.servedAt = time.Time{}
		}
	}
	if len(lifted) > 0 {
		s.notify()
	}
	s.mu.Unlock()
	logSettingsLift(lifted)

	s.affinity.retain(kept, changed, gen)
	if reweighted {
		s.rotation.mu.Lock()
		clear(s.rotation.current)
		s.rotation.weightsSince = gen
		s.rotation.mu.Unlock()
	}
}

func (s *State) stale(kind string, a *Account) bool {
	acc := s.peek(a.ID)
	if a.rev < acc.rev {
		return true
	}
	if kind == scopeEndpoint {
		return a.gen < s.endpoints[a.endpoint()]
	}
	return a.gen < acc.since
}

func (s *State) revision(id string) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.peek(id).rev
}

func (s *State) dropSignInBan(id string) bool {
	a := s.peek(id)
	if a.ban == nil || a.ban.class != outSignIn {
		return false
	}
	a.lift(s.seq)
	return true
}

func logSettingsLift(ids []string) {
	for _, id := range ids {
		log.Printf("routing: account %q is back: its settings changed", id)
	}
}

func (s *State) restart(old, fresh []*Account, kept map[string]bool) {
	if len(old) == 0 {
		return
	}
	revs, endpoints := map[string]uint64{}, map[string]bool{}
	s.mu.Lock()
	for i, a := range old {
		acc := s.account(a.ID)
		if a.Extension != fresh[i].Extension {
			acc.forgetQuota()
		}
		acc.rev++
		revs[a.ID] = acc.rev
		if !kept[a.endpoint()] {
			endpoints[a.endpoint()] = true
		}
	}
	for k := range s.scopes {
		if _, ok := revs[k.id]; k.kind == scopeEndpoint && endpoints[k.id] || k.kind != scopeEndpoint && ok {
			s.drop(k)
		}
	}
	var lifted []string
	for id := range revs {
		s.account(id).forgetSettings()
		if s.dropSignInBan(id) {
			lifted = append(lifted, id)
		}
	}
	if len(lifted) > 0 {
		s.notify()
	}
	s.mu.Unlock()
	logSettingsLift(lifted)
	for _, a := range fresh {
		a.rev = revs[a.ID]
	}
	s.affinity.unbind(revs)
}

func (s *State) end(a *Account, seq uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.endProbe(a, seq)
	s.releaseRest(a, seq)
	delete(s.running, seq)
	if len(s.order) > 2*len(s.running)+64 {
		s.order = s.order[:0]
		for n := range s.running {
			s.order = append(s.order, n)
		}
		heap.Init(&s.order)
	}
	if acc := s.account(a.ID); acc.active > 0 {
		acc.active--
	}
}

func (s *State) forget(id string) {
	s.mu.Lock()
	s.dropAccountScopes(id)
	a := s.account(id)
	a.forgetSettings()
	a.servedAt, a.upstream, a.turns = time.Time{}, "", nil
	a.rev++
	rev := a.rev
	s.mu.Unlock()
	s.affinity.unbind(map[string]uint64{id: rev})
}

func (s *State) activeCount(id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.peek(id).active
}

func keysFor(a *Account, model string) [3]scopeKey {
	return [3]scopeKey{
		{kind: scopeCredential, id: a.ID},
		{kind: scopeModel, id: a.ID, model: model},
		{kind: scopeEndpoint, id: a.endpoint()},
	}
}

func (s *State) availability(a *Account, model string, now time.Time) (until time.Time, reason *llm.Error, busy bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.hold(a, model, now)
	until = h.until
	switch {
	case h.pause != nil:
		reason = h.pause.error(now)
		reason.Paused = a.Extension
	case h.block != nil:
		reason = h.block.reason
	case h.extra:
		reason = paidUsageError()
	}
	return until, reason, s.full(a)
}

type holdBack struct {
	until time.Time
	block *block
	key   scopeKey
	pause *pause
	extra bool
}

func (s *State) hold(a *Account, model string, now time.Time) holdBack {
	var h holdBack
	for _, k := range keysFor(a, model) {
		st := s.scopes[k]
		if st == nil {
			continue
		}
		for i := range st.blocks {
			if b := &st.blocks[i]; b.live(now) {
				if until := wallEnd(b.until, now); until.After(h.until) {
					h.until, h.block, h.key = until, b, k
				}
			}
		}
	}
	if paused, p := s.pausedUntil(a, now); paused.After(h.until) {
		h.until, h.pause = paused, p
	}
	if until, _, ok := s.paidUsageHold(a, model, now); ok && until.After(h.until) {
		h = holdBack{until: until, extra: true}
	}
	return h
}

func (s *State) passing(a *Account, model string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range keysFor(a, model) {
		if st := s.scopes[k]; st != nil {
			for i := range st.blocks {
				if b := &st.blocks[i]; b.pass && b.running(now) {
					return true
				}
			}
		}
	}
	return false
}

func (s *State) full(a *Account) bool {
	return a.MaxConcurrency > 0 && s.peek(a.ID).active >= a.MaxConcurrency
}

type HeldBack struct {
	Until     time.Time
	Why       string
	Exhausted bool
	Paused    bool
	PaidUsage bool
}

func (s *State) heldBack(a *Account, model string, now time.Time) HeldBack {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.hold(a, model, now)
	out := HeldBack{Until: h.until}
	switch {
	case h.pause != nil:
		out.Why, out.Paused = h.pause.why(), true
	case h.block != nil:
		out.Why, out.Exhausted = blockWhy(h.block, h.key), h.block.exhausted()
	case h.extra:
		out.Why, out.PaidUsage = paidUsageWhy, true
	}
	return out
}

func (s *State) failure(a *Account, model string, seq uint64, e *llm.Error, now time.Time, transient time.Duration) {
	if e == nil {
		return
	}
	if class := outClass(e); class != "" {
		s.accountFailure(a, class, seq, e, now)
		return
	}
	kind, scope, fixed, base, ceiling := classify(e)
	if kind == "" {
		return
	}
	if e.Code == llm.CodeUpstream || e.Code == llm.CodeUnavailable || e.Code == llm.CodeExtensionTimeout {
		switch {
		case transient < 0:
			return
		case transient > 0:
			fixed = transient
		}
	}
	var key scopeKey
	switch scope {
	case scopeCredential:
		key = scopeKey{kind: scopeCredential, id: a.ID}
	case scopeModel:
		key = scopeKey{kind: scopeModel, id: a.ID, model: model}
	case scopeEndpoint:
		key = scopeKey{kind: scopeEndpoint, id: a.endpoint()}
	default:
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	acc := s.account(a.ID)
	if s.stale(key.kind, a) || (seq > 0 && seq <= acc.liftedSeq) {
		return
	}
	if acc.ban != nil {
		switch {
		case seq == 0 || acc.ban.probe != seq:
			return
		case accepted(e):
			s.autoUnban(a.ID, "the provider answered a request it was let try with a usage or rate limit", now)
		default:
			s.rearmBan(acc.ban, acc.ban.level, now)
			return
		}
	}
	if accepted(e) {
		s.streakOK(acc, seq)
	}
	st, yields := s.scopes[key], requestsOwn404(e)
	if st != nil && (st.won > seq || yields && st.blocks[kindIndex(kind)].live(now)) {
		return
	}
	s.maybeSweep(now)
	st = s.scopes[key]
	if st == nil {
		st = s.newScope(key, now)
	}
	saved := key.kind != scopeEndpoint
	if cred := s.scopes[scopeKey{kind: scopeCredential, id: a.ID}]; cred == nil || cred.won <= seq {
		if acc.last == nil || acc.last.mark <= seq {
			acc.last = &lastFailure{at: now, mark: seq, err: e}
			saved = true
		}
	}
	b := &st.blocks[kindIndex(kind)]
	if b.yields && !yields {
		*b = block{}
	}
	var until time.Time
	source, word := SourceBackoff, false
	switch {
	case e.RetryAfterMS > 0:
		var d time.Duration
		d, source = s.resetFor(e.RetryAfterMS, e.QuotaWindowMinutes)
		until, word = now.Add(d), true
	case fixed > 0:
		until = now.Add(fixed)
	default:
		step := b.level
		if b.running(now) {
			step = max(step-1, 0)
		} else {
			b.prior = b.mark
		}
		d := base << step
		if d <= 0 || d >= ceiling {
			d = ceiling
			b.level = step
		} else {
			b.level = step + 1
		}
		d = d/2 + time.Duration(s.rand()*float64(d/2))
		until = now.Add(d)
		if unanswered(e) && key.kind == scopeEndpoint && seq >= st.answered {
			b.rest.begin(seq, now)
		}
	}
	if word && seq >= b.mark || TimeLeft(until, now) > TimeLeft(b.until, now) {
		s.set(b, key, kind, until, source, now)
		b.window, b.yields = e.QuotaWindowMinutes, yields
	}
	if seq >= b.mark {
		b.mark, b.reason = seq, e
	}
	if saved {
		s.notify()
	}
}

func (s *State) quotaOut(a *Account, model string, now time.Time) (until time.Time, window int64, reason *llm.Error, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys := keysFor(a, model)
	last, other := s.quotaLast(keys[:], now)
	if paid, w, held := s.paidUsageHold(a, model, now); held && paid.After(last.until) && paid.After(other) {
		return paid, w, paidUsageError(), true
	}
	if !last.until.IsZero() && last.until.After(other) {
		return last.until, last.window, last.reason, true
	}
	return time.Time{}, 0, nil, false
}

func (s *State) quotaLast(keys []scopeKey, now time.Time) (last block, other time.Time) {
	for _, k := range keys {
		st := s.scopes[k]
		if st == nil {
			continue
		}
		for _, b := range st.blocks {
			b.until = wallEnd(b.until, now)
			switch {
			case !b.live(now):
			case b.told():
				if b.until.After(last.until) {
					last = b
				}
			case b.until.After(other):
				other = b.until
			}
		}
	}
	return last, other
}

func (s *State) success(a *Account, model string, seq uint64, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	acc := s.account(a.ID)
	if acc.ban != nil {
		if seq == 0 || acc.ban.probe != seq || s.stale(scopeCredential, a) {
			return
		}
		s.autoUnban(a.ID, "a request it was let try succeeded", now)
	}
	s.streakOK(acc, seq)
	if acc.last != nil && acc.last.mark < seq && !s.stale(scopeCredential, a) {
		acc.last = nil
		s.notify()
	}
	o := s.oldest()
	older := o != 0 && o < seq
	for _, k := range keysFor(a, model) {
		if s.stale(k.kind, a) {
			continue
		}
		st := s.scopes[k]
		if st == nil {
			if !older || k.kind == scopeModel && s.modelsFull() {
				continue
			}
			st = s.newScope(k, now)
		}
		empty := true
		for i := range st.blocks {
			b := &st.blocks[i]
			if b.mark < seq {
				if k.kind != scopeEndpoint && !b.until.IsZero() {
					s.notify()
				}
				*b = block{}
			} else if b.prior < seq {
				b.level = 0
			}
			if !b.until.IsZero() || b.level > 0 {
				empty = false
			}
		}
		if older && seq > st.won {
			st.won = seq
		}
		if empty && !s.needed(st, time.Time{}) {
			s.drop(k)
		}
	}
}

func classify(e *llm.Error) (kind, scope string, fixed, base, ceiling time.Duration) {
	scope = e.Scope
	switch e.Code {
	case llm.CodeRateLimit:
		kind, base, ceiling = blockRateLimit, limitBackoffBase, limitBackoffMax
		if scope == "" {
			scope = scopeModel
		}
	case llm.CodeQuota:
		kind, base, ceiling = blockQuota, limitBackoffBase, limitBackoffMax
		if scope == "" {
			scope = scopeModel
		}
	case llm.CodeAuth, llm.CodePermission:
		kind, fixed = blockCooldown, authCooldown
		if scope == "" {
			scope = scopeCredential
		}
	case llm.CodeNotFound:
		kind, fixed = blockCooldown, notFoundCooldown
		if !e.Retryable {
			fixed, base, ceiling = 0, failureBackoffBase, failureBackoffMax
		}
		if scope == "" {
			scope = scopeModel
		}
	case llm.CodeUpstream, llm.CodeUnavailable, llm.CodeExtensionTimeout:
		kind, base, ceiling = blockCooldown, failureBackoffBase, failureBackoffMax
		if scope == "" {
			scope = scopeEndpoint
		}
	default:
		return "", "", 0, 0, 0
	}
	if scope == llm.ScopeRequest {
		return "", "", 0, 0, 0
	}
	return kind, scope, fixed, base, ceiling
}
