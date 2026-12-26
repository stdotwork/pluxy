package route

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const PublicKeyLen = 32

func NewPublicKey() []byte {
	b := make([]byte, PublicKeyLen)
	_, _ = rand.Read(b)
	return b
}

func (s *State) SetPublicKey(key []byte) {
	s.keyMu.Lock()
	defer s.keyMu.Unlock()
	s.pubKey = slices.Clone(key)
}

func (s *State) SetLentPublicIDs(ids map[string]string) {
	s.keyMu.Lock()
	defer s.keyMu.Unlock()
	s.lentPub = maps.Clone(ids)
}

func (s *State) PublicID(id string) string {
	if IsPublicID(id) {
		return id
	}
	s.keyMu.RLock()
	lent, ok := s.lentPub[id]
	m := hmac.New(sha256.New, s.pubKey)
	s.keyMu.RUnlock()
	if ok {
		return lent
	}
	m.Write([]byte(id))
	return "acc_" + hex.EncodeToString(m.Sum(nil)[:4])
}

func IsPublicID(id string) bool {
	hexDigits, ok := strings.CutPrefix(id, "acc_")
	if !ok || len(hexDigits) != 8 {
		return false
	}
	for _, c := range hexDigits {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func (c *Config) ExplainOn() bool { return c.Explain == nil || *c.Explain }

var resultCodes = []string{llm.CodeInvalidRequest, llm.CodeAuth, llm.CodePermission, llm.CodeAccountClosed,
	llm.CodeNotFound, llm.CodeRateLimit, llm.CodeQuota, llm.CodeUnsupported, llm.CodeUpstream, llm.CodeUnavailable,
	llm.CodeCancelled, llm.CodeInternal, llm.CodeExtensionCrashed, llm.CodeExtensionProtocol, llm.CodeExtensionUnavailable, llm.CodeExtensionTimeout}

func ResultCode(e *llm.Error) string {
	if e != nil && slices.Contains(resultCodes, e.Code) {
		return e.Code
	}
	return "error"
}

func UsageCode(e *llm.Error) string {
	if e.ProviderCode == ProviderPaused {
		return ProviderPaused
	}
	return e.Code
}

const (
	LeftBusy      = "busy"
	LeftSkipped   = "skipped"
	LeftQuotaOnly = "quota_only"
)

type leftEntry struct {
	t target
	llm.LeftOut
}

func (r *Router) leftOut(targets []target, skip func(target) bool, named bool, now time.Time) []leftEntry {
	var out []leftEntry
	seen := map[targetKey]bool{}
	for _, t := range targets {
		if skip(t) || seen[t.key()] {
			continue
		}
		seen[t.key()] = true
		a := t.a
		h := r.state.Health(*a, now, Hold{})
		state, until := h.State, h.Until
		if hb := r.state.heldBack(a, t.model, now); hb.Paused && state != HealthBanned && state != HealthNeedsLogin {
			back := hb.Until.UTC()
			state, until = LeftPaused, &back
		} else if state == HealthOK || h.Action == ActionAllowPaid {
			blockedUntil, _, busy := r.state.availability(a, t.model, now)
			switch {
			case !blockedUntil.IsZero():
				state, until = HealthCooling, &blockedUntil
				if r.state.heldBack(a, t.model, now).PaidUsage {
					state = LeftPaidUsage
				}
			case busy:
				state = LeftBusy
			default:
				state = LeftSkipped
			}
		}
		l := llm.LeftOut{Account: r.state.PublicID(a.ID), State: state, Until: until}
		if named {
			l.Provider, l.Model = a.Extension, t.model
		}
		out = append(out, leftEntry{t, l})
	}
	return out
}

func stepTargetsOf(targets []target, i int) []target {
	var out []target
	for _, t := range targets {
		if t.step == i {
			out = append(out, t)
		}
	}
	return out
}

func (r *Router) heldLeftOut(t target, named bool) llm.LeftOut {
	l := llm.LeftOut{Account: r.state.PublicID(t.a.ID), State: t.a.Held}
	if t.a.QuotaOnly {
		l.State = LeftQuotaOnly
	}
	if named {
		l.Provider, l.Model = t.a.Extension, t.model
	}
	return l
}

func (r *Router) quotaOnlyTargets(steps []Step, accounts []*Account, served map[string][]string, namedOnly bool) []target {
	var out []target
	for i, s := range steps {
		if namedOnly && len(s.Accounts) == 0 {
			continue
		}
		for _, a := range accounts {
			if s.Provider != "" && a.Extension != s.Provider || s.Kind != "" && a.kind() != s.Kind || len(s.Accounts) > 0 && !slices.Contains(s.Accounts, a.ID) {
				continue
			}
			out = a.appendTargets(out, s, i, r.cfg.ForceModelPrefix, served[a.ID])
		}
	}
	return out
}

func (c *call) explain() *llm.Explain {
	r := c.r
	now := r.now()
	tried := map[targetKey]bool{}
	for _, t := range c.tried {
		tried[t.key] = true
	}
	e := &llm.Explain{Tried: []llm.Tried{}, LeftOut: []llm.LeftOut{}}
	for _, t := range c.tried {
		e.Tried = append(e.Tried, t.Tried)
		e.Tried[len(e.Tried)-1].ID = t.key.id
	}
	for _, l := range r.leftOut(c.capable, func(t target) bool { return tried[t.key()] }, c.chain, now) {
		l.LeftOut.ID = l.t.a.ID
		e.LeftOut = append(e.LeftOut, l.LeftOut)
	}
	for _, t := range slices.Concat(c.held, c.quotaOnly) {
		l := r.heldLeftOut(t, c.chain)
		l.ID = t.a.ID
		e.LeftOut = append(e.LeftOut, l)
	}
	e.LeftOut = append(e.LeftOut, c.asideLeftOut()...)
	return e
}

func (c *call) asideLeftOut() []llm.LeftOut {
	var out []llm.LeftOut
	listed := map[string]bool{}
	for _, t := range slices.Concat(c.capable, c.held) {
		listed[t.a.ID] = true
	}
	for _, t := range c.aside {
		if listed[t.a.ID] {
			continue
		}
		listed[t.a.ID] = true
		l := llm.LeftOut{ID: t.a.ID, Account: c.r.state.PublicID(t.a.ID), State: DropOtherPool}
		if c.chain {
			l.Provider, l.Model = t.a.Extension, t.model
		}
		out = append(out, l)
	}
	return out
}

type triedAttempt struct {
	key targetKey
	llm.Tried
}

func (c *call) explained(e *llm.Error) *llm.Error {
	if e == nil || e.Routed != nil {
		return e
	}
	x := *e
	if c.severalAccounts() {
		x.Headers = llm.WithoutRateLimitHeaders(x.Headers, llm.AnthropicUnifiedRateLimitHeaderName)
	}
	x.Routed = c.explain()
	x.Routed.Model = c.req.LLM.Model
	if c.r.cfg.ExplainOn() {
		x.Explain = public(x.Routed)
	}
	return &x
}

func (c *call) severalAccounts() bool {
	first := ""
	for _, t := range c.capable {
		if c.r.state.IsBanned(t.a.ID) {
			continue
		}
		if first == "" {
			first = t.a.ID
		} else if t.a.ID != first {
			return true
		}
	}
	return false
}

func public(x *llm.Explain) *llm.Explain {
	p := &llm.Explain{Trace: x.Trace, Tried: slices.Clone(x.Tried), LeftOut: slices.Clone(x.LeftOut)}
	for i := range p.Tried {
		p.Tried[i].ID = ""
	}
	for i := range p.LeftOut {
		p.LeftOut[i].ID = ""
	}
	return p
}

type PlanRequest struct {
	Model   string
	Pin     string
	Session string
	Caller  Caller
}

type Plan struct {
	Model        string        `json:"model"`
	Pin          string        `json:"account,omitempty"`
	Session      string        `json:"session,omitempty"`
	Virtual      string        `json:"virtual,omitempty"`
	Fallback     bool          `json:"fallback,omitempty"`
	Chain        []Step        `json:"chain,omitempty"`
	Strategy     string        `json:"strategy"`
	DecidedBy    string        `json:"decided_by,omitempty"`
	Affinity     bool          `json:"affinity"`
	Bound        *PlanBound    `json:"bound,omitempty"`
	TriesAtMost  int           `json:"tries_at_most,omitempty"`
	Order        []PlanStep    `json:"order"`
	LeftOut      []PlanLeftOut `json:"left_out"`
	ProvidersOff []ProviderOff `json:"providers_off,omitempty"`
	SessionPin   *PlanPin      `json:"session_pin,omitempty"`
	Key          *PlanKey      `json:"key,omitempty"`
}

type PlanKey struct {
	ID     string     `json:"id,omitempty"`
	Label  string     `json:"label,omitempty"`
	Tool   string     `json:"tool,omitempty"`
	EndsAt *time.Time `json:"ends_at,omitempty"`
	Ended  bool       `json:"ended,omitempty"`
}

type PlanPin struct {
	ID      string    `json:"id"`
	Name    string    `json:"name,omitempty"`
	Account string    `json:"account"`
	Expires time.Time `json:"expires"`
	Applies bool      `json:"applies"`
}

type PlanBound struct {
	ID      string    `json:"id"`
	Name    string    `json:"name,omitempty"`
	Account string    `json:"account"`
	Model   string    `json:"model"`
	Expires time.Time `json:"expires"`
}

type PlanStep struct {
	ID        string         `json:"id"`
	Name      string         `json:"name,omitempty"`
	Step      int            `json:"step,omitempty"`
	Account   string         `json:"account"`
	Provider  string         `json:"provider"`
	Model     string         `json:"model"`
	Priority  int            `json:"priority"`
	Pick      string         `json:"pick"`
	Via       *Via           `json:"via,omitempty"`
	Check     bool           `json:"check,omitempty"`
	Rank      *Rank          `json:"rank,omitempty"`
	Quota     *PlanQuota     `json:"quota,omitempty"`
	Extension *PlanExtension `json:"extension,omitempty"`
}

type PlanQuota struct {
	Label       string     `json:"label,omitempty"`
	LeftPercent float64    `json:"left_percent"`
	ResetsAt    *time.Time `json:"resets_at,omitempty"`
	ReadAt      time.Time  `json:"read_at"`
}

type PlanExtension struct {
	State string     `json:"state"`
	Until *time.Time `json:"until,omitempty"`
	Why   string     `json:"why,omitempty"`
}

type ProviderOff struct {
	Provider string   `json:"provider"`
	State    string   `json:"state"`
	Accounts []string `json:"accounts"`
}

type PlanLeftOut struct {
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
	Step   int    `json:"step,omitempty"`
	Reason string `json:"reason"`
	Why    string `json:"why,omitempty"`
	Rule   string `json:"rule,omitempty"`
	llm.LeftOut
}

const (
	LeftPaused     = "paused"
	LeftWeightZero = "weight_zero"
	LeftNotPinned  = "not_pinned"
)

func (r *Router) Plan(ctx context.Context, req PlanRequest) Plan {
	var pin SessionPin
	ok := req.Pin == "" && req.Session != ""
	if ok {
		pin, ok = r.state.pins.peek(req.Session, r.now())
	}
	if !ok {
		p, _ := r.plan(ctx, req, false)
		return p
	}
	known, _ := r.knownTo(req.Caller)
	sp := &PlanPin{ID: pin.Account, Name: pin.Account, Account: r.state.PublicID(pin.Account), Expires: pin.Expires.UTC()}
	var p Plan
	if i := slices.IndexFunc(known, func(a *Account) bool { return a.ID == pin.Account }); i >= 0 {
		sp.Name = cmp.Or(known[i].Name, pin.Account)
		pinnedReq := req
		pinnedReq.Pin = sp.Account
		p, sp.Applies = r.plan(ctx, pinnedReq, true)
	}
	if !sp.Applies {
		p, _ = r.plan(ctx, req, false)
	}
	for i := range p.LeftOut {
		if p.LeftOut[i].Reason == LeftNotPinned {
			p.LeftOut[i].Why = fmt.Sprintf("the session is pinned to account %s", sp.Account)
		}
	}
	p.Pin, p.SessionPin = "", sp
	return p
}

func (r *Router) plan(ctx context.Context, req PlanRequest, sessionPinned bool) (Plan, bool) {
	model := req.Model
	known, creds := r.knownTo(req.Caller)
	routed := r.routed(known)
	var eligible, aside []*Account
	for _, a := range routed {
		if req.Pin != "" && !pinnedTo(r.state, a, req.Pin) {
			aside = append(aside, a)
		} else {
			eligible = append(eligible, a)
		}
	}
	var zero []*Account
	if r.picker.strategy == StrategyWeighted {
		zero = slices.DeleteFunc(slices.Clone(known), func(a *Account) bool { return a.QuotaOnly || a.weight() != 0 })
	}
	served := r.served(ctx, slices.Concat(routed, zero), creds, r.catalogFunc())
	name, thinking := llm.SplitThinkingSuffix(model)
	steps, chain, spelled := r.stepsFor(name, thinking)
	p := Plan{Model: model, Pin: req.Pin, Session: req.Session, Strategy: r.picker.strategy, Affinity: r.affinity != nil,
		TriesAtMost: r.cfg.MaxAttempts, Order: []PlanStep{}, LeftOut: []PlanLeftOut{}}
	now := r.now()
	vm := r.virtual(name)
	virtual := !chain && vm != nil && len(r.targets(steps, eligible, served)) == 0
	if !virtual {
		vm = nil
	}
	session := r.planSession(req.Session, name, thinking, vm, now)
	if virtual {
		p.Virtual = vm.Name()
		vmSteps, fallback := r.previewVirtual(ctx, vm, name, session, eligible, routed, served, now, sessionPinned)
		if vmSteps == nil {
			if b, ok := r.planBinding(session, routedName(name, thinking, spelled), now); ok {
				p.Bound = r.planBound(known, b)
			}
			return p, false
		}
		steps, chain, p.Fallback = vmSteps, true, fallback
	}
	if with, added := r.withStandIn(steps, eligible, served); added && req.Pin == "" {
		steps, chain = with, true
	}
	applies := sessionPinned && r.planPinServes(ctx, req.Pin, known, steps, served, creds)
	s := r.strategy()
	if s != nil {
		p.DecidedBy = s.Name()
	}
	var drops []dropped
	record := func(d dropped) { drops = append(drops, d) }
	capable, held := split(r.targetsWhy(steps, eligible, served, record))
	routedAs := routedName(name, thinking, spelled || anySpelled(capable, held))
	for _, a := range aside {
		n, via, _ := a.lookup(steps[0].Model, steps[0].thinking, r.cfg.ForceModelPrefix, served[a.ID], false)
		t := newTarget(a, n, 0)
		t.via = via
		drops = append(drops, dropped{t, Miss{Reason: LeftNotPinned, Rule: req.Pin}})
	}
	for _, a := range zero {
		for i, s := range steps {
			for _, t := range r.stepTargetsWhy(s, i, []*Account{a}, served, record) {
				drops = append(drops, dropped{t, Miss{Reason: LeftWeightZero}})
			}
		}
	}
	quotaOnlyAccounts := quotaOnly(known)
	held = append(held, r.quotaOnlyTargets(steps, quotaOnlyAccounts, r.served(ctx, quotaOnlyAccounts, creds, r.catalogFunc()), false)...)
	if chain {
		p.Chain = slices.Clone(steps)
	}
	number := func(t target) int {
		if !chain {
			return 0
		}
		return t.step + 1
	}
	ordered := map[targetKey]bool{}
	emit := func(t target, pick string, check bool) {
		a := t.a
		ps := PlanStep{ID: a.ID, Name: cmp.Or(a.Name, a.ID), Step: number(t), Account: r.state.PublicID(a.ID), Provider: a.Extension,
			Model: t.model, Priority: a.Priority, Pick: pick, Check: check, Quota: r.state.quotaLeft(a.ID, t.model, now)}
		if t.via != (Via{}) {
			via := t.via
			ps.Via = &via
		}
		if r.picker.strategy == StrategySoonestReset {
			known := r.state.rank(a, t.model, now)
			ps.Rank = &known
		}
		p.Order = append(p.Order, ps)
		ordered[t.key()] = true
	}
	if b, ok := r.planBinding(session, routedAs, now); ok {
		p.Bound = r.planBound(known, b)
		for _, t := range r.boundMembers(capable, b, now) {
			emit(t, cmp.Or(pinPick(req.Pin), WhySession), r.standing(t, now, false).probe)
		}
	}
	for n := range 4 * len(steps) {
		i, pass := n%len(steps), n/len(steps)
		yielding, resting := pass%2 == 1, pass >= 2
		var cands []target
		checks := map[targetKey]bool{}
		for _, t := range stepTargetsOf(capable, i) {
			if ordered[t.key()] || !yielding && r.state.yields(t.a, t.model, now) {
				continue
			}
			if st := r.standing(t, now, false); st.free() {
				cands = append(cands, t)
				checks[t.key()] = st.probe
			}
		}
		if !resting {
			cands = r.state.awake(cands, now)
		}
		key := rotationKey(routedAs, chain, i)
		if virtual {
			key = steps[i].Model
		}
		preview := r.picker.preview(key)
		var decided []*Account
		asked := false
		for len(cands) > 0 {
			best, models, top := topTier(cands, i)
			for _, a := range best {
				if a.pooled {
					models[a] = r.planMembers(capable, cands, i, a, routedAs, key)[0].model
				}
			}
			if s != nil && i == 0 && !asked && len(best) > 1 {
				asked = true
				decided = r.previewOrder(ctx, s, steps[i].Model, key, i, best, capable, now)
			}
			decided = slices.DeleteFunc(decided, func(a *Account) bool { return !slices.Contains(best, a) })
			why := r.whyChosen(capable, i, top, len(best))
			var a *Account
			if len(decided) > 0 {
				a, decided = decided[0], decided[1:]
				if why == r.picker.strategy {
					why = s.Name()
				}
			} else {
				a = preview.pick(key, best, r.state.activeCount, r.state.ranker(models), now)
			}
			pick := cmp.Or(pinPick(req.Pin), why)
			for _, t := range r.planMembers(capable, cands, i, a, routedAs, key) {
				emit(t, pick, checks[t.key()])
			}
			cands = slices.DeleteFunc(cands, func(c target) bool { return c.a == a })
		}
	}
	listed := map[string]bool{}
	for _, t := range capable {
		listed[t.a.ID] = true
		if ordered[t.key()] {
			continue
		}
		ordered[t.key()] = true
		p.LeftOut = append(p.LeftOut, r.notFree(t, number(t), now))
	}
	for _, t := range held {
		p.LeftOut = append(p.LeftOut, r.heldOut(t, number(t), now))
		listed[t.a.ID] = true
	}
	p.LeftOut = append(p.LeftOut, r.droppedLeftOut(drops, listed, number)...)
	return p, applies
}

func (r *Router) planPinServes(ctx context.Context, pin string, known []*Account, steps []Step, served map[string][]string, creds Credentials) bool {
	i := slices.IndexFunc(known, func(a *Account) bool { return pinnedTo(r.state, a, pin) })
	if i < 0 {
		return false
	}
	a := known[i]
	list := served[a.ID]
	if a.QuotaOnly {
		list = r.served(ctx, []*Account{a}, creds, r.catalogFunc())[a.ID]
	}
	return r.pinServes(a, steps, list)
}

func (r *Router) planBound(known []*Account, b binding) *PlanBound {
	out := &PlanBound{ID: b.account, Name: b.account, Account: r.state.PublicID(b.account), Model: b.model, Expires: b.expires.UTC()}
	if i := slices.IndexFunc(known, func(a *Account) bool { return a.ID == b.account }); i >= 0 {
		out.Name = cmp.Or(known[i].Name, b.account)
	}
	return out
}

func (r *Router) boundMembers(capable []target, b binding, now time.Time) []target {
	free := slices.DeleteFunc(r.state.awake(capable, now), func(t target) bool { return !r.standing(t, now, false).free() })
	t, ok := matchCandidate(free, b)
	if !ok || !slices.Contains(r.state.yieldingLast(free, now), t) {
		return nil
	}
	members := membersOf(capable, t.step, t.a)
	start := max(slices.Index(members, t), 0)
	var out []target
	for k := range members {
		if m := members[(start+k)%len(members)]; slices.Contains(free, m) {
			out = append(out, m)
		}
	}
	return out
}

func pinPick(pin string) string {
	if pin == "" {
		return ""
	}
	return WhyPinned
}

func pinnedTo(s *State, a *Account, pin string) bool { return a.ID == pin || s.PublicID(a.ID) == pin }

func (r *Router) notFree(t target, step int, now time.Time) PlanLeftOut {
	a := t.a
	l := llm.LeftOut{Account: r.state.PublicID(a.ID), State: LeftSkipped, Provider: a.Extension, Model: t.model}
	out := PlanLeftOut{ID: a.ID, Name: cmp.Or(a.Name, a.ID), Step: step}
	st := r.standing(t, now, false)
	paused := false
	switch {
	case st.banned:
		h := r.state.Health(*a, now, Hold{})
		l.State, l.Until, out.Why = h.State, h.NextCheck, h.Why
	case st.busy:
		l.State, out.Why = LeftBusy, fmt.Sprintf("at its limit of %d requests at once", a.MaxConcurrency)
	case !st.until.IsZero():
		hb := r.state.heldBack(a, t.model, now)
		until := hb.Until.UTC()
		l.State, l.Until, out.Why, paused = HealthCooling, &until, hb.Why, hb.Paused
		if hb.Exhausted {
			l.State = HealthExhausted
		}
		if hb.PaidUsage {
			l.State = LeftPaidUsage
		}
	}
	out.Reason, out.LeftOut = l.State, l
	if paused {
		out.Reason = LeftPaused
	}
	return out
}

func (r *Router) heldOut(t target, step int, now time.Time) PlanLeftOut {
	a := t.a
	l := r.heldLeftOut(t, false)
	l.Provider, l.Model = a.Extension, t.model
	out := PlanLeftOut{ID: a.ID, Name: cmp.Or(a.Name, a.ID), Step: step, Reason: l.State, LeftOut: l}
	switch l.State {
	case HealthNeedsLogin:
		out.Why = r.state.Health(*a, now, Hold{NeedsLogin: true}).Why
	case HealthDisabled:
		out.Why = "turned off"
	case HeldForOthers:
		out.Why = keptWhy(a)
	case HealthWaitingForHome:
		out.Why = waitingForHomeWhy
	case LeftQuotaOnly:
		out.Why = "only shows its quota: pluxy sends it no requests"
	}
	return out
}

var dropRank = map[string]int{MissNotOffered: 0, DropNotInStep: 1, DropOtherPool: 2, MissPrefix: 3, MissAlias: 3, MissExcluded: 3, LeftWeightZero: 4, LeftNotPinned: 5}

func (r *Router) droppedLeftOut(drops []dropped, listed map[string]bool, number func(target) int) []PlanLeftOut {
	best := map[string]dropped{}
	var order []string
	for _, d := range drops {
		id := d.a.ID
		if listed[id] {
			continue
		}
		cur, ok := best[id]
		if !ok {
			order = append(order, id)
		}
		if !ok || dropRank[d.Reason] > dropRank[cur.Reason] {
			best[id] = d
		}
	}
	out := []PlanLeftOut{}
	for _, id := range order {
		d := best[id]
		a := d.a
		l := llm.LeftOut{Account: r.state.PublicID(a.ID), State: HealthOK, Provider: a.Extension, Model: d.model}
		out = append(out, PlanLeftOut{ID: a.ID, Name: cmp.Or(a.Name, a.ID), Step: number(d.target), Reason: d.Reason,
			Why: dropWhy(d), Rule: d.Rule, LeftOut: l})
	}
	return out
}

func dropWhy(d dropped) string {
	switch d.Reason {
	case MissNotOffered:
		return "does not offer this model"
	case MissExcluded:
		return fmt.Sprintf("excluded_models has %q", d.Rule)
	case MissAlias:
		return fmt.Sprintf("model_alias renames it to %q", d.Rule)
	case MissPrefix:
		return fmt.Sprintf("serves its models only as %s/<model>", d.Rule)
	case DropNotInStep:
		return fmt.Sprintf("the chain's step %s names other accounts, another provider, or another kind of access", d.Rule)
	case DropOtherPool:
		extension, kind, _ := strings.Cut(d.Rule, " ")
		access := map[string]string{protocol.CredentialOAuth: "subscription", protocol.CredentialAPIKey: "API key"}[kind]
		return fmt.Sprintf("this model goes to %s accounts: pluxy serves a model from one provider and one kind of access", strings.Join(strings.Fields(extension+" "+access), " "))
	case LeftWeightZero:
		return "its weight is 0, so it takes no share"
	case LeftNotPinned:
		return fmt.Sprintf("the request names account %s", d.Rule)
	}
	return ""
}

func (s *State) quotaLeft(id, model string, now time.Time) *PlanQuota {
	q, ok := s.LastQuota(id)
	if !ok || q.Quota == nil {
		return nil
	}
	limits, at := q.Quota.Limits, q.At
	var out *PlanQuota
	for i := range limits {
		l := &limits[i]
		if l.Paid || l.Feature || l.Unlimited || !limitCovers(*l, model) {
			continue
		}
		left, ok := percentLeft(l)
		var reset *time.Time
		if l.ResetsAt > 0 {
			t := time.Unix(l.ResetsAt, 0).UTC()
			if !t.After(now) {
				left = 100
			}
			reset = &t
		}
		if !ok || out != nil && left >= out.LeftPercent {
			continue
		}
		out = &PlanQuota{Label: cmp.Or(l.Label, l.ID), LeftPercent: left, ResetsAt: reset, ReadAt: at.UTC()}
	}
	return out
}

func percentLeft(l *protocol.QuotaLimit) (float64, bool) {
	switch {
	case l.UsedPercent != nil:
		return max(0, min(100, 100-*l.UsedPercent)), true
	case l.Remaining != nil && l.Limit != nil && *l.Limit > 0:
		return max(0, min(100, *l.Remaining / *l.Limit * 100)), true
	}
	return 0, false
}
