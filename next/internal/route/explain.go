package route

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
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

func (s *State) PublicID(id string) string {
	if isPublicID(id) {
		return id
	}
	s.keyMu.RLock()
	m := hmac.New(sha256.New, s.pubKey)
	s.keyMu.RUnlock()
	m.Write([]byte(id))
	return "acc_" + hex.EncodeToString(m.Sum(nil)[:4])
}

func isPublicID(id string) bool {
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
		} else if state == HealthOK {
			blockedUntil, _, busy := r.state.availability(a, t.model, now)
			switch {
			case !blockedUntil.IsZero():
				state, until = HealthCooling, &blockedUntil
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
	x.Routed = c.explain()
	x.Routed.Model = c.req.LLM.Model
	if c.r.cfg.ExplainOn() {
		x.Explain = public(x.Routed)
	}
	return &x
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
	Model string
	Pin   string
}

type Plan struct {
	Model        string        `json:"model"`
	Pin          string        `json:"account,omitempty"`
	Virtual      string        `json:"virtual,omitempty"`
	Chain        []Step        `json:"chain,omitempty"`
	Strategy     string        `json:"strategy"`
	DecidedBy    string        `json:"decided_by,omitempty"`
	Affinity     bool          `json:"affinity"`
	TriesAtMost  int           `json:"tries_at_most,omitempty"`
	Order        []PlanStep    `json:"order"`
	LeftOut      []PlanLeftOut `json:"left_out"`
	ProvidersOff []ProviderOff `json:"providers_off,omitempty"`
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
	model := req.Model
	known, creds := r.knownSnapshot()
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
	if vm := r.virtual(name); !chain && vm != nil && len(r.targets(steps, eligible, served)) == 0 {
		return Plan{Model: model, Pin: req.Pin, Virtual: vm.Name(), Order: []PlanStep{}, LeftOut: []PlanLeftOut{}}
	}
	p := Plan{Model: model, Pin: req.Pin, Strategy: r.picker.strategy, Affinity: r.affinity != nil,
		TriesAtMost: r.cfg.MaxAttempts, Order: []PlanStep{}, LeftOut: []PlanLeftOut{}}
	if s := r.strategy(); s != nil {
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
	now := r.now()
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
	for i := range steps {
		var cands []target
		checks := map[targetKey]bool{}
		for _, t := range stepTargetsOf(capable, i) {
			if ordered[t.key()] {
				continue
			}
			if st := r.standing(t, now, false); st.free() {
				cands = append(cands, t)
				checks[t.key()] = st.probe
			}
		}
		key := rotationKey(routedAs, chain, i)
		preview := r.picker.preview(key)
		for len(cands) > 0 {
			best, models, top := topTier(cands, i)
			for _, a := range best {
				if a.pooled {
					models[a] = r.planMembers(capable, cands, i, a, routedAs, key)[0].model
				}
			}
			a := preview.pick(key, best, r.state.activeCount, r.state.ranker(models), now)
			pick := cmp.Or(pinPick(req.Pin), r.whyChosen(capable, i, top, len(best)))
			for _, t := range r.planMembers(capable, cands, i, a, routedAs, key) {
				ps := PlanStep{ID: a.ID, Name: cmp.Or(a.Name, a.ID), Step: number(t), Account: r.state.PublicID(a.ID), Provider: a.Extension,
					Model: t.model, Priority: a.Priority, Pick: pick, Check: checks[t.key()], Quota: r.state.quotaLeft(a.ID, t.model, now)}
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
	return p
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
		if l.Feature || l.Unlimited || len(l.Models) > 0 && !slices.Contains(l.Models, model) {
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
