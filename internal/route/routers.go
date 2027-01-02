package route

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type Strategy interface {
	Name() string
	Order(ctx context.Context, req protocol.RouteStrategyRequest) ([]string, time.Duration, error)
	Previews() bool
	PreviewOrder(ctx context.Context, req protocol.RouteStrategyRequest) ([]string, error)
	Fallback(why string)
}

type VirtualModel interface {
	Name() string
	Title() string
	Summary() string
	Package() string
	PackageTitle() string
	FallbackModel() string
	NeedsPrompt() bool
	Targets(ctx context.Context, req protocol.RouteModelRequest) ([]string, json.RawMessage, error)
	Previews() bool
	PreviewTargets(ctx context.Context, req protocol.RouteModelRequest) ([]string, error)
	Fallback(why string)
	Rejected(why string)
	Accepted()
}

type Routers struct {
	Strategy Strategy
	Models   map[string]VirtualModel
}

var extensionStrategy = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*/[a-z0-9][a-z0-9.-]*/[a-z0-9][a-z0-9_-]{0,63}$`)

func ExtensionStrategy(name string) bool { return extensionStrategy.MatchString(name) }

func (r *Router) UseRouters(x *Routers) { r.routers = x }

func (r *Router) routerSet() *Routers { return r.routers }

func (r *Router) strategy() Strategy {
	if x := r.routerSet(); x != nil {
		return x.Strategy
	}
	return nil
}

func (r *Router) virtual(model string) VirtualModel {
	x := r.routerSet()
	if x == nil {
		return nil
	}
	if vm, ok := x.Models[model]; ok {
		return vm
	}
	for name, vm := range x.Models {
		if SameModel(name, model) {
			return vm
		}
	}
	return nil
}

func (r *Router) isChain(model string) bool {
	_, ok := findChain(r.cfg.Chains, model)
	return ok
}

const maxOrders = 1024

type orders struct {
	mu sync.Mutex
	m  map[string]cachedOrder
}

type cachedOrder struct {
	set   string
	order []string
	until time.Time
}

func (o *orders) get(key, set string, now time.Time) ([]string, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	c, ok := o.m[key]
	if !ok || c.set != set || !now.Before(c.until) {
		return nil, false
	}
	return c.order, true
}

func (o *orders) put(key, set string, order []string, until time.Time) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.m == nil {
		o.m = map[string]cachedOrder{}
	}
	if _, ok := o.m[key]; !ok && len(o.m) >= maxOrders {
		for k, c := range o.m {
			if !until.Before(c.until) {
				delete(o.m, k)
			}
		}
		if len(o.m) >= maxOrders {
			clear(o.m)
		}
	}
	o.m[key] = cachedOrder{set: set, order: order, until: until}
}

func (r *Router) publicIDs(best []*Account) []string {
	public := make([]string, len(best))
	for i, a := range best {
		public[i] = r.state.PublicID(a.ID)
	}
	return public
}

func candidateSet(public []string) string {
	return strings.Join(slices.Sorted(slices.Values(public)), "\x00")
}

func inOrder(order, public []string, best []*Account) []*Account {
	var out []*Account
	for _, id := range order {
		if i := slices.Index(public, id); i >= 0 && !slices.Contains(out, best[i]) {
			out = append(out, best[i])
		}
	}
	return out
}

func (r *Router) candidates(step int, best []*Account, public []string, capable []target) []protocol.RouteCandidate {
	var out []protocol.RouteCandidate
	for i, a := range best {
		cand := protocol.RouteCandidate{ID: public[i], Provider: a.Extension, Kind: a.kind(), Priority: a.Priority, Weight: a.weight(),
			Active: r.state.activeCount(a.ID)}
		if t := slices.IndexFunc(capable, func(t target) bool { return t.a == a && t.step == step }); t >= 0 {
			cand.Model = capable[t].model
		}
		if q, ok := r.state.LastQuota(a.ID); ok {
			cand.Plan, cand.PlanTier, cand.Limits, cand.QuotaAt = q.Quota.Plan, q.Quota.PlanTier, q.Quota.Limits, q.At.Unix()
		}
		out = append(out, cand)
	}
	return out
}

func (c *call) strategyPick(s Strategy, key string, step int, best []*Account, now time.Time) *Account {
	r := c.r
	public := r.publicIDs(best)
	set := candidateSet(public)
	cacheKey := s.Name() + "\x00" + key
	if order, ok := r.orders.get(cacheKey, set, now); ok {
		if in := inOrder(order, public, best); len(in) > 0 {
			return in[0]
		}
	}
	req := protocol.RouteStrategyRequest{Model: c.steps[step].Model, Reason: protocol.RouteFirst, Candidates: r.candidates(step, best, public, c.capable)}
	if n := len(c.tried); n > 0 {
		t := c.tried[n-1].Tried
		req.Reason = protocol.RouteRetry
		req.Failed = &protocol.RouteFailure{Model: t.Model, Account: t.Account, Code: t.Result}
	}
	order, valid, err := s.Order(c.ctx, req)
	if err != nil {
		s.Fallback("")
		return nil
	}
	if valid > 0 {
		r.orders.put(cacheKey, set, order, now.Add(valid))
	}
	in := inOrder(order, public, best)
	if len(in) == 0 {
		s.Fallback("its order named none of the accounts it was given")
		return nil
	}
	return in[0]
}

func (r *Router) previewOrder(ctx context.Context, s Strategy, model, key string, step int, best []*Account, capable []target, now time.Time) []*Account {
	public := r.publicIDs(best)
	if order, ok := r.orders.get(s.Name()+"\x00"+key, candidateSet(public), now); ok {
		if in := inOrder(order, public, best); len(in) > 0 {
			return in
		}
	}
	if !s.Previews() {
		return nil
	}
	order, err := s.PreviewOrder(ctx, protocol.RouteStrategyRequest{Model: model, Reason: protocol.RouteFirst, Candidates: r.candidates(step, best, public, capable)})
	if err != nil {
		return nil
	}
	return inOrder(order, public, best)
}

const (
	sessionTTL  = time.Hour
	maxSessions = 10_000
)

type sessionKey struct {
	tenant, router, model string
	session               [sha256.Size]byte
}

type session struct {
	state    json.RawMessage
	previous string
	failed   *protocol.RouteFailure
	done     bool
	expires  time.Time
}

type sessions struct {
	mu sync.Mutex
	m  map[sessionKey]session
}

func (s *State) routerSessions() *sessions {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.vmSessions == nil {
		s.vmSessions = &sessions{m: map[sessionKey]session{}}
	}
	return s.vmSessions
}

func (s *sessions) get(k sessionKey, now time.Time) (session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[k]
	if !ok || !now.Before(v.expires) {
		return session{}, false
	}
	return v, true
}

func (s *sessions) latestTenant(router, model string, sum [sha256.Size]byte, now time.Time) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var tenant string
	var at time.Time
	found := false
	for k, v := range s.m {
		if k.router == router && k.model == model && k.session == sum && now.Before(v.expires) && (!found || v.expires.After(at)) {
			tenant, at, found = k.tenant, v.expires, true
		}
	}
	return tenant, found
}

type planSession struct {
	id, tenant string
	known      bool
}

func (r *Router) planSession(id, name, thinking string, vm VirtualModel, now time.Time) planSession {
	ps := planSession{id: id}
	if id == "" {
		return ps
	}
	if r.affinity != nil {
		models := []string{modelKey(routedName(name, thinking, false)), modelKey(routedName(name, thinking, true))}
		if ps.tenant, ps.known = r.affinity.latestTenant(id, models, now); ps.known {
			return ps
		}
	}
	if vm != nil {
		ps.tenant, ps.known = r.state.routerSessions().latestTenant(vm.Name(), name, sha256.Sum256([]byte(id)), now)
	}
	return ps
}

func (r *Router) planBinding(ps planSession, model string, now time.Time) (binding, bool) {
	if r.affinity == nil || !ps.known {
		return binding{}, false
	}
	return r.affinity.peek(affinityKey{tenant: ps.tenant, model: modelKey(model), session: ps.id}, now)
}

func (s *sessions) update(k sessionKey, now time.Time, f func(*session)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[k]
	if !ok && len(s.m) >= maxSessions {
		for key, e := range s.m {
			if !now.Before(e.expires) {
				delete(s.m, key)
			}
		}
		if len(s.m) >= maxSessions {
			var oldest sessionKey
			var at time.Time
			for key, e := range s.m {
				if at.IsZero() || e.expires.Before(at) {
					oldest, at = key, e.expires
				}
			}
			delete(s.m, oldest)
		}
	}
	f(&v)
	v.expires = now.Add(sessionTTL)
	s.m[k] = v
}

func (c *call) sessionKey() (sessionKey, bool) {
	if c.req.Session == "" || c.vmName == "" {
		return sessionKey{}, false
	}
	return sessionKey{tenant: c.req.Tenant, router: c.vmName, model: c.req.LLM.Model, session: sha256.Sum256([]byte(c.req.Session))}, true
}

func (c *call) virtualModel(model string, accounts []*Account, served map[string][]string) VirtualModel {
	vm := c.r.virtual(model)
	if vm == nil || len(c.r.targets(c.steps, accounts, served)) > 0 {
		return nil
	}
	return vm
}

func (s session) asked(req *protocol.RouteModelRequest) {
	req.State, req.Previous = s.state, s.previous
	switch {
	case s.failed != nil:
		req.Reason, req.Failed = protocol.RouteRetry, s.failed
	case s.done:
		req.Reason = protocol.RouteContinuation
	}
}

func (r *Router) servedTargets(targets []string, accounts []*Account, served map[string][]string, pinned bool) ([]string, string) {
	var kept []string
	why, unserved := "", ""
	for _, t := range targets {
		switch {
		case why != "":
		case slices.Contains(kept, t):
		case r.isChain(t):
			why = fmt.Sprintf("it named %q, which is a fallback chain, not a model", t)
		case r.virtual(t) != nil:
			why = fmt.Sprintf("it named %q, which is a virtual model; a virtual model routes only to real models", t)
		case len(r.targets([]Step{{Model: t}}, accounts, served)) == 0:
			unserved = cmp.Or(unserved, t)
		default:
			kept = append(kept, t)
		}
	}
	if why == "" && len(kept) == 0 {
		if pinned {
			why = fmt.Sprintf("it named %q, which the pinned account cannot serve", unserved)
		} else {
			why = fmt.Sprintf("it named %q, which no account serves", unserved)
		}
	}
	if why != "" {
		return nil, why
	}
	return kept, ""
}

type routerAnswer struct {
	asked   bool
	targets []string
	state   json.RawMessage
	err     error
}

func (c *call) askRouter(vm VirtualModel) routerAnswer {
	req := protocol.RouteModelRequest{Model: c.req.LLM.Model, Reason: protocol.RouteUser}
	if key, ok := c.sessionKey(); ok {
		if s, ok := c.r.state.routerSessions().get(key, c.r.now()); ok {
			s.asked(&req)
		}
	}
	if vm.NeedsPrompt() {
		req.Prompt = lastUserText(c.req.LLM)
	}
	targets, state, err := vm.Targets(c.ctx, req)
	return routerAnswer{asked: true, targets: targets, state: state, err: err}
}

func (c *call) virtualSteps(vm VirtualModel, accounts, unpinned []*Account, served map[string][]string) ([]Step, *llm.Error) {
	r, model := c.r, c.req.LLM.Model
	c.vmName = vm.Name()
	if !c.answer.asked {
		c.answer = c.askRouter(vm)
	}
	targets, state, err := c.answer.targets, c.answer.state, c.answer.err
	var why string
	if err != nil {
		why = err.Error()
	} else {
		targets, why = r.servedTargets(targets, accounts, served, c.req.Pin != "")
	}
	fb := vm.FallbackModel()
	if c.pinAcct != nil {
		steps := modelSteps(targets)
		if len(targets) == 0 {
			steps = c.unpinnedChoice(fb, unpinned)
		}
		if !c.pinServes(steps, accounts, served) {
			c.pinMissed = true
			return nil, nil
		}
	}
	switch {
	case err != nil:
	case why == "":
		vm.Accepted()
	default:
		vm.Rejected(why)
	}
	if len(targets) == 0 {
		if fb == "" {
			c.noteSession(func(s *session) {
				s.failed = &protocol.RouteFailure{Model: model, Code: routerFailed, Message: why}
			})
			return nil, &llm.Error{Code: llm.CodeUnavailable, Status: http.StatusServiceUnavailable, ProviderCode: routerFailed,
				Message: fmt.Sprintf("%s (%s) could not choose a model for %q: %s", vm.PackageTitle(), vm.Package(), model, why)}
		}
		vm.Fallback(why)
		targets = []string{fb}
	}
	if err == nil {
		c.noteSession(func(s *session) { s.state = state })
	}
	return modelSteps(targets), nil
}

func (c *call) unpinnedChoice(fb string, unpinned []*Account) []Step {
	if c.answer.err == nil {
		served := c.r.servedAfter(c.ctx, useView, unpinned, c.creds, c.r.catalogFunc())
		if kept, _ := c.r.servedTargets(c.answer.targets, unpinned, served, false); len(kept) > 0 {
			return modelSteps(kept)
		}
	}
	if fb == "" {
		return nil
	}
	return modelSteps([]string{fb})
}

func modelSteps(models []string) []Step {
	steps := make([]Step, len(models))
	for i, m := range models {
		steps[i] = Step{Model: m}
	}
	return steps
}

func (r *Router) previewVirtual(ctx context.Context, vm VirtualModel, model string, ps planSession, accounts, routed []*Account, served map[string][]string, now time.Time, sessionPinned bool) (steps []Step, fallback bool) {
	if !vm.Previews() {
		return nil, false
	}
	req := protocol.RouteModelRequest{Model: model, Reason: protocol.RouteUser}
	if ps.known {
		key := sessionKey{tenant: ps.tenant, router: vm.Name(), model: model, session: sha256.Sum256([]byte(ps.id))}
		if s, ok := r.state.routerSessions().get(key, now); ok {
			s.asked(&req)
		}
	}
	targets, err := vm.PreviewTargets(ctx, req)
	if err == nil {
		if kept, _ := r.servedTargets(targets, accounts, served, false); len(kept) > 0 {
			return modelSteps(kept), false
		}
		if sessionPinned {
			if kept, _ := r.servedTargets(targets, routed, served, false); len(kept) > 0 {
				return nil, false
			}
		}
	}
	if fb := vm.FallbackModel(); fb != "" {
		return modelSteps([]string{fb}), true
	}
	return nil, false
}

const routerFailed = "router_failed"

func (c *call) noteSession(f func(*session)) {
	key, ok := c.sessionKey()
	if !ok || c.req.Count {
		return
	}
	c.r.state.routerSessions().update(key, c.r.now(), f)
}

func (c *call) virtualEnded(e *llm.Error) {
	if c.vm == nil {
		return
	}
	served := ""
	if len(c.steps) > 0 && c.at.a != nil {
		served = c.steps[c.at.step].Model
	}
	c.noteSession(func(s *session) {
		s.done = true
		if e == nil {
			s.previous, s.failed = served, nil
			return
		}
		f := &protocol.RouteFailure{Model: served, Code: e.Code, Message: clipText(e.Message, 300)}
		if f.Model == "" && len(c.tried) > 0 {
			t := c.tried[len(c.tried)-1].Tried
			f.Model, f.Account = t.Model, t.Account
		} else if c.at.a != nil {
			f.Account = c.r.state.PublicID(c.at.a.ID)
		}
		s.failed = f
	})
}

func lastUserText(req llm.Request) string {
	for i := len(req.Items) - 1; i >= 0; i-- {
		it := req.Items[i]
		if it.Type != llm.ItemMessage || it.Role != llm.RoleUser {
			continue
		}
		var b strings.Builder
		for _, p := range it.Content {
			if p.Type != llm.PartText {
				continue
			}
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(p.Text)
			if b.Len() >= protocol.MaxRoutePrompt {
				break
			}
		}
		return clipBytes(b.String(), protocol.MaxRoutePrompt)
	}
	return ""
}

func clipBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

func clipText(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

func (r *Router) virtualServed(accounts []*Account, served map[string][]string) []ServedModel {
	x := r.routerSet()
	if x == nil {
		return nil
	}
	var out []ServedModel
	for _, name := range slices.Sorted(maps.Keys(x.Models)) {
		if r.isChain(name) || len(r.targets([]Step{{Model: name}}, accounts, served)) > 0 {
			continue
		}
		vm := x.Models[name]
		out = append(out, ServedModel{Model: protocol.Model{ID: name, DisplayName: vm.Title(), Description: vm.Summary(), OwnedBy: vm.Package()},
			From: "virtual", Extension: vm.Package(), Accounts: []string{}, Virtual: true})
	}
	return out
}
