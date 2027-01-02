package route

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func (s *search) start() llm.Event {
	c := s.c
	accounts, creds := c.r.knownTo(c.req.Caller)
	c.creds = creds
	if ev := c.findTargets(accounts); ev != nil {
		return *ev
	}
	c.wantLeases()
	if len(c.capable) == 0 {
		return errorEvent(c.noTarget(accounts))
	}
	s.rounded = c.r.cfg.RequestRetry != nil || slices.ContainsFunc(c.capable, func(t target) bool { return t.a.RequestRetry != nil })
	ev := s.run()
	if ev.Type == llm.EventError && credentialRefused(ev.Error) && len(c.tried) > 0 {
		return errorEvent(c.keyRefused(ev.Error))
	}
	return ev
}

func (c *call) findTargets(accounts []*Account) *llm.Event {
	failed := func(e *llm.Error) *llm.Event {
		if c.pinAcct == nil {
			e.PinnedAccount, _, _ = c.pinForError(accounts)
		}
		ev := errorEvent(e)
		return &ev
	}
	missed := func() *llm.Event { ev := c.missPin(); return &ev }
	r, model := c.r, c.req.LLM.Model
	if c.pinnedTo != "" {
		i := slices.IndexFunc(accounts, func(a *Account) bool { return a.ID == c.pinnedTo })
		if i < 0 {
			c.pinnedTo = ""
		} else {
			c.pinAcct, c.req.Pin = accounts[i], r.state.PublicID(c.pinnedTo)
		}
	}
	if c.pinAcct != nil && !c.req.takes(c.pinAcct) {
		return missed()
	}
	var eligible, unpinned []*Account
	for _, a := range r.routed(accounts) {
		if !c.req.takes(a) {
			continue
		}
		unpinned = append(unpinned, a)
		if c.req.Pin == "" || c.pinned(a) {
			eligible = append(eligible, a)
		}
	}
	if c.anyModel() {
		c.steps = []Step{{}}
		for _, a := range eligible {
			c.capable = append(c.capable, target{a: a})
		}
		if !c.req.EveryKind {
			c.capable, c.aside = onePoolEach(c.capable)
		}
		c.capable, c.held = split(c.capable)
		return nil
	}
	served := r.servedNow(eligible, c.creds, r.catalogFunc())
	thinking := c.req.LLM.Options.ThinkingSuffix
	var spelled bool
	c.steps, c.chain, spelled = r.stepsFor(model, thinking)
	if first, _ := split(r.stepTargets(c.steps[0], 0, eligible, served)); len(first) == 0 && unread(served) {
		if served = r.servedAfter(c.ctx, useView, eligible, c.creds, r.catalogFunc()); c.ctx.Err() != nil {
			return failed(&llm.Error{Code: llm.CodeCancelled, Message: "the request was cancelled"})
		}
	}
	if !c.chain {
		if vm := c.virtualModel(model, eligible, served); vm != nil {
			steps, e := c.virtualSteps(vm, eligible, unpinned, served)
			if c.pinMissed {
				return missed()
			}
			if e != nil {
				return failed(e)
			}
			c.steps, c.chain, c.vm = steps, true, vm
		}
	}
	if c.pinAcct != nil && !c.pinServes(c.steps, eligible, served) {
		return missed()
	}
	if c.pinAcct == nil {
		if steps, added := r.withStandIn(c.steps, eligible, served); added {
			c.steps, c.chain, c.standIn = steps, true, true
		}
	}
	c.setTargets(eligible, served)
	if len(c.capable) == 0 && len(c.held) == 0 {
		if served = r.servedAfter(c.ctx, useWake, eligible, c.creds, r.catalogFunc()); c.ctx.Err() != nil {
			return failed(&llm.Error{Code: llm.CodeCancelled, Message: "the request was cancelled"})
		}
		c.setTargets(eligible, served)
	}
	if len(c.capable) == 0 && len(c.held) == 0 && r.cfg.ExplainOn() {
		c.leftOut = r.namedOut(c.steps, eligible, served)
	}
	c.name = modelKey(routedName(model, thinking, spelled || anySpelled(c.capable, c.held)))
	c.quotaOnly = r.quotaOnlyTargets(c.steps, quotaOnly(accounts), nil, true)
	return nil
}

func (c *call) pinForError(accounts []*Account) (string, *Account, *WaitingAccount) {
	if c.req.Pin != "" {
		if i := slices.IndexFunc(accounts, c.pinned); i >= 0 {
			return c.r.state.PublicID(accounts[i].ID), accounts[i], nil
		}
		for _, w := range c.r.waitingFor(c.req.Caller) {
			if w.ID == c.req.Pin || c.r.state.PublicID(w.ID) == c.req.Pin {
				return c.r.state.PublicID(w.ID), nil, &w
			}
		}
	}
	return "", nil, nil
}

func (c *call) noTarget(accounts []*Account) *llm.Error {
	r, model := c.r, c.req.LLM.Model
	var msg string
	pin, pinned, waiting := c.pinForError(accounts)
	switch {
	case len(c.held) != 0:
		msg = heldMessage(c.held, model, pin)
		if c.req.Only != "" {
			msg += "; " + c.req.Only
		}
		if slices.ContainsFunc(c.held, func(t target) bool { return t.a.Held == HealthWaitingForHome }) {
			return WaitingForHomeError(msg)
		}
	case pinned != nil && pinned.QuotaOnly:
		return &llm.Error{Code: llm.CodeNotFound, ProviderCode: "account_quota_only", PinnedAccount: pin,
			Message: fmt.Sprintf("account %q only shows its quota: pluxy sends it no requests", pin)}
	case pinned != nil:
		msg = fmt.Sprintf("pinned account %q does not serve model %q", pin, model)
		if c.req.Only != "" && !c.req.takes(pinned) {
			msg = fmt.Sprintf("pinned account %q cannot take this request: %s", pin, c.req.Only)
		}
		return &llm.Error{Code: llm.CodeNotFound, ProviderCode: "model_not_found", Message: msg, PinnedAccount: pin}
	case waiting != nil:
		return &llm.Error{Code: llm.CodeNotFound, ProviderCode: "model_not_found", PinnedAccount: pin,
			Message: fmt.Sprintf("account %q cannot serve model %q: %s", pin, model, waitingWhy(*waiting))}
	case c.req.Pin != "":
		return &llm.Error{Code: llm.CodeNotFound, ProviderCode: ProviderAccountNotFound,
			Message: fmt.Sprintf("the requested account does not exist or does not serve model %q", model)}
	case c.req.Only != "" && model != "":
		msg = fmt.Sprintf("no account that can take this request serves model %q: %s", model, c.req.Only)
	case c.req.Only != "":
		msg = "no account can take this request: " + c.req.Only
	default:
		msg = r.notServed(c.ctx, c.req.Caller, model, c.leftOut, r.waitingFor(c.req.Caller))
	}
	return &llm.Error{Code: llm.CodeNotFound, Message: msg, ProviderCode: "model_not_found"}
}

func serverFault(e *llm.Error) bool {
	if e == nil || e.ProviderCode == ProviderPaused {
		return false
	}
	return e.Code == llm.CodeUpstream || e.Code == llm.CodeUnavailable
}

type search struct {
	refused     map[targetKey]string
	c           *call
	rounded     bool
	rounds      int
	attempts    int
	timeouts    int
	tried       map[targetKey]bool
	used        map[string]bool
	counted     map[string]bool
	limited     map[string]time.Time
	perProvider map[string]int
	timedOut    map[string]int
	last        *llm.Error
	awaiting    map[string]targetKey
	paidTimeout *llm.Error
}

func newSearch(c *call) *search {
	return &search{c: c,
		tried: map[targetKey]bool{}, used: map[string]bool{}, counted: map[string]bool{}, limited: map[string]time.Time{}, perProvider: map[string]int{}, timedOut: map[string]int{}}
}

func (s *search) roundsOf(a *Account) int {
	if n := cmp.Or(a.RequestRetry, s.c.r.cfg.RequestRetry); n != nil {
		return *n
	}
	return 0
}

func (s *search) attemptsSpent() bool {
	most := s.c.r.cfg.MaxAttempts
	return most > 0 && s.attempts >= most
}

type place int

const (
	placeOut place = iota
	placeBusy
	placeWaiting
	placeSpent
	placeFree
)

type placed struct {
	place
	until  time.Time
	reason *llm.Error
	prefer bool
}

func (s *search) placeOf(t target, now time.Time, failing *Account) placed {
	c, r, a := s.c, s.c.r, t.a
	if _, waiting := s.awaiting[a.ID]; waiting || s.paidTimeout != nil && c.costs(t) {
		return placed{}
	}
	key, failures := a.upstreamKey(), 0
	if failing != nil && key == failing.upstreamKey() {
		failures = 1
	}
	st := r.standing(t, now, true)
	if st.banned || s.timedOut[key]+failures >= maxTimeoutsPerUpstream || s.rounded && s.roundsOf(a) < s.rounds {
		return placed{}
	}
	p := placed{until: st.until, reason: st.reason}
	if at, ok := s.limited[a.ID]; ok && r.cooling(a) {
		if floor := at.Add(roundRateLimitFloor); floor.After(now) && p.until.Before(floor) {
			p.until = floor
		}
	}
	p.prefer = c.req.Prefer != "" && c.prefers(a) && !s.used[a.ID] && !r.state.yields(a, t.model, now)
	providerCap := r.cfg.ProviderAttempts()
	beyondAccounts := r.cfg.MaxAccounts > 0 && len(s.counted) >= r.cfg.MaxAccounts && !s.counted[a.ID]
	switch {
	case beyondAccounts && !s.rounded && (st.busy || !p.until.IsZero()):
		return placed{}
	case st.busy:
		p.place = placeBusy
	case !p.until.IsZero():
		p.place = placeWaiting
	case s.tried[t.key()] || beyondAccounts ||
		providerCap > 0 && s.perProvider[key]+failures >= providerCap:
		p.place, p.until = placeSpent, now
	default:
		p.place = placeFree
	}
	return p
}

func (s *search) movesOnFrom(t target) bool {
	c, r := s.c, s.c.r
	if c.req.Once || s.attemptsSpent() || s.timeouts+1 >= maxTimeoutsPerRequest {
		return false
	}
	now := r.now()
	pauses := r.state.pausesOnNextFailure(t.a, r.cfg.PauseAfter())
	cools, member := r.cooling(t.a) && r.cfg.TransientErrorCooldown() >= 0, c.inPool(t)
	stops := func(u target) bool {
		switch {
		case pauses && u.a.upstreamKey() == t.a.upstreamKey():
			return true
		case member:
			return cools && u.a == t.a && u.model == t.model
		}
		return cools && u.a.endpoint() == t.a.endpoint()
	}
	other, preferred, preferBusy := false, false, false
	costs := c.costs(t)
	for _, u := range c.capable {
		if costs && c.costs(u) {
			continue
		}
		switch p := s.placeOf(u, now, t.a); {
		case p.place == placeBusy:
			preferBusy = preferBusy || p.prefer && p.until.IsZero()
		case p.place == placeFree && !stops(u):
			other, preferred = true, preferred || p.prefer
		}
	}
	return preferred || other && !preferBusy
}

func (s *search) run() llm.Event {
	c, r := s.c, s.c.r
	budget, waitedOut := r.cfg.MaxWait(), r.cfg.MaxWaitMS > 0 || s.rounded
	var then next
	var missing *llm.Error
	for {
		now := r.now()
		var cands, preferred []target
		var soonest, nextRound time.Time
		var nextReason *llm.Error
		busy, preferBusy, more := false, false, false
		stopped := ""
		for _, t := range c.capable {
			if why := s.refused[t.key()]; why != "" {
				stopped = why
				continue
			}
			if r.SpendBlocked != nil && r.SpendBlocked(t.a, c.req.Caller.Keys, now) {
				stopped = "A spend limit has stopped paid requests. Check Usage in pluxy."
				continue
			}
			p := s.placeOf(t, now, nil)
			switch p.place {
			case placeOut:
				continue
			case placeBusy:
				busy = true
				preferBusy = preferBusy || p.prefer && p.until.IsZero()
				continue
			case placeWaiting:
				r.state.want(t.a.ID, now)
				if soonest.IsZero() || p.until.Before(soonest) {
					soonest, nextReason = p.until, p.reason
				}
			case placeSpent:
				soonest, nextReason = now, nil
			case placeFree:
				cands = append(cands, t)
				if p.prefer {
					preferred = append(preferred, t)
				}
				continue
			}
			if s.rounded && s.roundsOf(t.a) > s.rounds {
				if !more || p.until.Before(nextRound) {
					nextRound = p.until
				}
				more = true
			}
		}
		if awake := r.state.awake(cands, now); len(awake) > 0 {
			cands, preferred = awake, r.state.awake(preferred, now)
		}
		narrowed := false
		switch {
		case len(preferred) > 0:
			cands, narrowed = preferred, true
		case preferBusy:
			cands, soonest, nextReason = nil, time.Time{}, nil
		}
		cands = r.state.yieldingLast(cands, now)
		if s.attemptsSpent() {
			return errorEvent(s.last)
		}
		if then.unlessPool != nil && c.stayed(cands, then.stay) < 0 {
			return *then.unlessPool
		}
		if len(cands) > 0 {
			t, why := s.pick(cands, now, narrowed, then)
			if then = s.attempt(t, why); then.end != nil {
				return *then.end
			}
			if s.last != nil && missingHere(s.last) {
				missing = s.last
			}
			continue
		}
		if soonest.IsZero() {
			if s.last != nil {
				return c.noAccountEvent(s.last, missing)
			}
			model := c.req.LLM.Model
			if busy {
				return errorEvent(&llm.Error{Code: llm.CodeRateLimit, Status: 429, ProviderCode: "accounts_busy",
					Message: fmt.Sprintf("%s for model %q is at its concurrency limit", accountScope(c.req.Pin != ""), model)})
			}
			if stopped != "" {
				return errorEvent(&llm.Error{Code: llm.CodeRateLimit, Status: 429, ProviderCode: "spend_limit", Message: stopped})
			}
			if e := c.banned(); e != nil {
				return errorEvent(e)
			}
			return errorEvent(&llm.Error{Code: llm.CodeUnavailable, Message: fmt.Sprintf("no account can serve model %q", model)})
		}
		wait := max(soonest.Sub(now), 0)
		over := false
		switch last := s.last; {
		case s.rounded && (!more || last != nil && (last.Code == llm.CodeAuth || last.Code == llm.CodeNotFound || last.Code == llm.CodeUnsupported && !nextRound.After(now))):
			over = true
		case s.rounded:
			wait, budget = max(nextRound.Sub(now), 0), r.cfg.MaxWait()
		case wait <= 0 && last != nil:
			return c.noAccountEvent(last, missing)
		}
		if !waitedOut && s.last == nil && serverFault(nextReason) && wait <= r.cfg.FaultWait {
			waitedOut, budget = true, wait+wait/4
		}
		if over || wait > budget {
			if s.last != nil {
				return errorEvent(s.last)
			}
			return errorEvent(cmp.Or(c.modelRefused(soonest, now), coolingError(c.req.LLM.Model, wait, nextReason, c.req.Pin != "")))
		}
		wait += min(time.Duration(r.rand()*float64(wait/4)), 2*time.Second, budget-wait)
		if wait > 0 {
			if c.req.Waiting != nil {
				c.req.Waiting()
			}
			if err := r.sleep(c.ctx, wait); err != nil {
				return errorEvent(&llm.Error{Code: llm.CodeCancelled, Message: "the request was cancelled"})
			}
		}
		budget -= wait
		s.rounds++
		clear(s.tried)
		clear(s.used)
		if s.rounded {
			clear(s.counted)
		}
		clear(s.perProvider)
	}
}

type next struct {
	end        *llm.Event
	unlessPool *llm.Event
	again      *target
	stay       target
	why        string
}

func (s *search) pick(cands []target, now time.Time, narrowed bool, then next) (target, string) {
	c := s.c
	if then.again != nil && slices.Contains(cands, *then.again) {
		return *then.again, then.why
	}
	if i := c.stayed(cands, then.stay); i >= 0 {
		return cands[i], then.why
	}
	t, why := c.choose(cands, now)
	if narrowed && c.req.Pin == "" {
		why = WhySession
	}
	return t, why
}

func (s *search) attempt(t target, why string) next {
	c, r, a := s.c, s.c.r, t.a
	if e := c.checkBorrowedLink(a); e != nil {
		ev := errorEvent(e)
		return next{end: &ev}
	}
	if r.beforeReserve != nil {
		r.beforeReserve(a.ID)
	}
	seq, ok := r.state.reserve(a, t.model, r.now())
	if !ok {
		return next{}
	}
	var spendID string
	var release func()
	if r.ReserveSpend != nil && !c.req.Count && !c.req.ReadOnly {
		var refusal string
		spendID, release, refusal = r.ReserveSpend(c.ctx, a, c.req.Caller.Keys, SentAs(c.req.LLM, t.upstream))
		if refusal != "" {
			r.state.end(a, seq)
			if s.refused == nil {
				s.refused = map[targetKey]string{}
			}
			s.refused[t.key()] = refusal
			return next{}
		}
	}
	usedBefore, countedBefore := s.used[a.ID], s.counted[a.ID]
	s.attempts++
	s.tried[t.key()], s.used[a.ID], s.counted[a.ID] = true, true, true
	out := c.try(t, seq, spendID, release, why, !s.movesOnFrom(t))
	if out.result == replied {
		return next{end: &out.ev}
	}
	r.state.end(a, seq)
	if release != nil {
		release()
	}
	last := out.ev.Error
	s.last = last
	if last.ProviderCode == providerWaitingForHome {
		if s.awaiting == nil {
			s.awaiting = map[string]targetKey{}
		}
		s.awaiting[a.ID] = t.key()
	}
	tried := llm.Tried{Account: r.state.PublicID(a.ID), Provider: a.Extension, Model: t.model, Result: ResultCode(last)}
	c.tried = append(c.tried, triedAttempt{t.key(), tried})
	if c.req.AttemptFailed != nil {
		c.req.AttemptFailed(tried)
	}
	switch out.result {
	case notSent:
		s.attempts--
		if !usedBefore {
			delete(s.used, a.ID)
		}
		if !countedBefore {
			delete(s.counted, a.ID)
		}
		return next{}
	case signInRenewed:
		delete(s.tried, t.key())
		return next{again: &t, why: why}
	}
	return s.afterFailure(t, why, out)
}

func (s *search) afterFailure(t target, why string, out outcome) next {
	c, a, last := s.c, t.a, out.ev.Error
	end := next{end: &out.ev}
	if out.result == failed || out.result == lostUnpaid {
		if last.IsTimeout() && c.costs(t) {
			s.paidTimeout = last
		}
		if c.req.Once && MayHaveRun(last) {
			return end
		}
	}
	if s.rounded && (last.Code == llm.CodeRateLimit || last.Code == llm.CodeQuota) {
		s.limited[a.ID] = c.r.now()
	}
	if endpointFailure(last) {
		s.perProvider[a.upstreamKey()]++
	}
	if last.ProviderCode == llm.ProviderConnectionLost && !c.req.ReadOnly {
		return end
	}
	if out.result != lostUnpaid && !retrySafe(last) && !c.searchGoesOn(last) && !(c.standIn && endpointFailure(last)) {
		if !c.memberMovesOn(t, last, s.tried) {
			return end
		}
		return next{stay: t, unlessPool: &out.ev, why: why}
	}
	if last.IsTimeout() {
		s.timedOut[a.upstreamKey()]++
		if s.timeouts++; s.timeouts >= maxTimeoutsPerRequest {
			return end
		}
	}
	if a.pooled {
		return next{stay: t, why: why}
	}
	return next{}
}
