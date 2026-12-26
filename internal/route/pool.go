package route

import (
	"slices"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func (a *Account) hasPool() bool {
	for i, m := range a.Models {
		for _, o := range a.Models[:i] {
			if SameModel(o.public(), m.public()) && !SameModel(o.Name, m.Name) {
				return true
			}
		}
	}
	return false
}

func servesUnder(names []Name, n Name) bool {
	for _, m := range names {
		if SameModel(m.Public, n.Public) && SameModel(m.Upstream, n.Upstream) {
			return true
		}
	}
	return false
}

func (a *Account) members(model, thinking string, forcePrefix bool) []Name {
	name, ok := a.unprefixedName(model, forcePrefix)
	if !ok {
		return nil
	}
	return a.nameIndex(nil).named(name, thinking)
}

func newTarget(a *Account, n Name, step int) target {
	model, _ := llm.SplitThinkingSuffix(n.Upstream)
	return target{a: a, model: model, upstream: n.Upstream, reply: n.reply(), step: step, spelled: n.spelledWithSuffix()}
}

func (a *Account) appendTargets(out []target, s Step, step int, forcePrefix bool, catalog []string) []target {
	n, via, miss := a.lookup(s.Model, s.thinking, forcePrefix, catalog, false)
	if miss.Reason != "" {
		return out
	}
	t := newTarget(a, n, step)
	t.via = via
	return append(out, a.poolTargets(t, s, forcePrefix)...)
}

func (a *Account) poolTargets(t target, s Step, forcePrefix bool) []target {
	if !a.pooled {
		return []target{t}
	}
	var out []target
	for _, n := range a.members(s.Model, s.thinking, forcePrefix) {
		m := newTarget(a, n, t.step)
		m.via = t.via
		m.via.Alias = ""
		if n.Base != n.Public {
			m.via.Alias = n.Base
		}
		out = append(out, m)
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

func poolKey(rotation, model string) string { return rotation + "\x00" + modelKey(model) }

func (s *State) poolTurn(id, key string, advance bool) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.account(id)
	turn := a.turns[key]
	if advance {
		if a.turns == nil {
			a.turns = map[string]uint64{}
		}
		a.turns[key] = turn + 1
	}
	return turn
}

type poolStart struct {
	a      *Account
	step   int
	start  int
	peeked bool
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

func (c *call) poolStart(a *Account, step, n int, claim bool) int {
	key := poolKey(c.rotationKey(step), c.name)
	for i := range c.starts {
		s := &c.starts[i]
		if s.a == a && s.step == step {
			if s.peeked {
				s.start, s.peeked = int(c.r.state.poolTurn(a.ID, key, claim)%uint64(n)), !claim
			}
			return s.start
		}
	}
	start := int(c.r.state.poolTurn(a.ID, key, claim) % uint64(n))
	c.starts = append(c.starts, poolStart{a: a, step: step, start: start, peeked: !claim})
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

func (c *call) stayed(cands []target, stay target) int {
	if stay.a == nil {
		return -1
	}
	return c.member(cands, stay.step, stay.a)
}

func (r *Router) planMembers(capable, free []target, step int, a *Account, model, key string) []target {
	members := membersOf(capable, step, a)
	start := 0
	if a.pooled {
		start = int(r.state.poolTurn(a.ID, poolKey(key, model), false) % uint64(len(members)))
	}
	var out []target
	for k := range members {
		if t := members[(start+k)%len(members)]; slices.Contains(free, t) {
			out = append(out, t)
		}
	}
	return out
}

func (c *call) inPool(t target) bool {
	return t.a.pooled && len(membersOf(c.capable, t.step, t.a)) > 1
}

func (c *call) memberFailure(t target, e *llm.Error) *llm.Error {
	if e != nil && requestsOwn404(e) && !c.anotherIsFree(t.a) {
		return nil
	}
	if e == nil || !c.inPool(t) || !endpointFailure(e) {
		return e
	}
	scoped := *e
	scoped.Scope = llm.ScopeModel
	return &scoped
}

func (c *call) anotherIsFree(a *Account) bool {
	now := c.r.now()
	return slices.ContainsFunc(c.capable, func(t target) bool { return t.a.ID != a.ID && c.r.standing(t, now, false).free() })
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
