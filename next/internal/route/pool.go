package route

import (
	"slices"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
)

func (a *Account) hasPool() bool {
	for i, m := range a.Models {
		for _, o := range a.Models[:i] {
			if o.public() == m.public() && o.Name != m.Name {
				return true
			}
		}
	}
	return false
}

func servesUnder(names []Name, n Name) bool {
	for _, m := range names {
		if m.Public == n.Public && m.Upstream == n.Upstream {
			return true
		}
	}
	return false
}

func (a *Account) members(model, thinking string, forcePrefix bool) []Name {
	for _, name := range a.unprefixed(model, forcePrefix) {
		if out := named(a.baseNames(nil), name, thinking); len(out) > 0 {
			return out
		}
	}
	return nil
}

func newTarget(a *Account, upstream, reply string, step int) target {
	model, _ := llm.SplitThinkingSuffix(upstream)
	return target{a: a, model: model, upstream: upstream, reply: reply, step: step}
}

func (a *Account) appendTargets(out []target, s Step, step int, forcePrefix bool, catalog []string) []target {
	if a.pooled {
		for _, n := range a.members(s.Model, s.thinking, forcePrefix) {
			out = append(out, newTarget(a, n.Upstream, replyModel(n.Public, n.forceMapped), step))
		}
		return out
	}
	if up, reply, ok := a.resolve(s.Model, s.thinking, forcePrefix, catalog); ok {
		out = append(out, newTarget(a, up, reply, step))
	}
	return out
}

func repeatsAccount(targets []target, i int) bool {
	for _, t := range targets[:i] {
		if t.a == targets[i].a && t.step == targets[i].step {
			return true
		}
	}
	return false
}

func poolKey(a *Account, rotation, model string) string {
	return a.ID + "\x00" + rotation + "\x00" + model
}

func (s *State) poolTurn(key string, advance bool) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	turn := s.turns[key]
	if advance {
		s.turns[key] = turn + 1
	}
	return turn
}

type poolStart struct {
	a     *Account
	step  int
	start int
}

func membersOf(targets []target, step int, a *Account) []target {
	var out []target
	for _, t := range targets {
		if t.a == a && t.step == step {
			out = append(out, t)
		}
	}
	return out
}

func (c *call) member(cands []target, step int, a *Account) int {
	if !a.pooled {
		for i, t := range cands {
			if t.step == step && t.a == a {
				return i
			}
		}
		return -1
	}
	members := membersOf(c.capable, step, a)
	return memberFrom(cands, members, c.poolStart(a, step, len(members), true))
}

func (c *call) nextMember(cands []target, step int, a *Account) int {
	members := membersOf(c.capable, step, a)
	return memberFrom(cands, members, c.poolStart(a, step, len(members), false))
}

func memberFrom(cands, members []target, start int) int {
	for k := range members {
		m := members[(start+k)%len(members)]
		for i, t := range cands {
			if t == m {
				return i
			}
		}
	}
	return -1
}

func (c *call) poolStart(a *Account, step, n int, advance bool) int {
	for _, s := range c.starts {
		if s.a == a && s.step == step {
			return s.start
		}
	}
	turn := c.r.state.poolTurn(poolKey(a, c.rotationKey(step), c.req.LLM.Model), advance)
	start := int(turn % uint64(n))
	if advance {
		c.starts = append(c.starts, poolStart{a: a, step: step, start: start})
	}
	return start
}

func (c *call) startAt(t target) {
	if !t.a.pooled {
		return
	}
	for _, s := range c.starts {
		if s.a == t.a && s.step == t.step {
			return
		}
	}
	if i := slices.Index(membersOf(c.capable, t.step, t.a), t); i >= 0 {
		c.starts = append(c.starts, poolStart{a: t.a, step: t.step, start: i})
	}
}

func (c *call) stayed(cands []target) int {
	if c.stay.a == nil {
		return -1
	}
	return c.member(cands, c.stay.step, c.stay.a)
}

func (r *Router) planMembers(capable []target, step int, a *Account, model, key string, now time.Time) []target {
	members := membersOf(capable, step, a)
	start := 0
	if a.pooled {
		start = int(r.state.poolTurn(poolKey(a, key, model), false) % uint64(len(members)))
	}
	var out []target
	for k := range members {
		t := members[(start+k)%len(members)]
		if until, _, _ := r.state.availability(a, t.model, now); until.IsZero() {
			out = append(out, t)
		}
	}
	return out
}

func (c *call) inPool(t target) bool {
	return t.a.pooled && len(membersOf(c.capable, t.step, t.a)) > 1
}

func (c *call) memberFailure(t target, e *llm.Error) *llm.Error {
	if e == nil || !c.inPool(t) || !endpointFailure(e) {
		return e
	}
	scoped := *e
	scoped.Scope = llm.ScopeModel
	return &scoped
}

func (c *call) memberMovesOn(t target, e *llm.Error, tried map[targetKey]bool) bool {
	if !c.inPool(t) || !endpointFailure(e) {
		return false
	}
	for _, m := range membersOf(c.capable, t.step, t.a) {
		if !tried[m.key()] {
			return true
		}
	}
	return false
}
