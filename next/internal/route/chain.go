package route

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type Step struct {
	Model    string   `json:"model"`
	Provider string   `json:"provider,omitempty"`
	Accounts []string `json:"accounts,omitempty"`
	thinking string
}

func (s Step) String() string {
	out := s.Model
	if s.Provider == "" && needsEscape(s) {
		out += "@"
	} else if s.Provider != "" {
		out += "@" + s.Provider
	}
	if len(s.Accounts) > 0 {
		out += ":" + strings.Join(s.Accounts, ",")
	}
	return out
}

var providerID = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*/[a-z0-9][a-z0-9.-]*$`)

func needsEscape(s Step) bool {
	text := s.Model
	if len(s.Accounts) > 0 {
		text += ":" + strings.Join(s.Accounts, ",")
	}
	if i := strings.LastIndexByte(text, '@'); i >= 0 {
		if p, _, _ := strings.Cut(text[i+1:], ":"); p == "" || providerID.MatchString(p) {
			return true
		}
	}
	return len(s.Accounts) == 0 && strings.Contains(s.Model, ":")
}

const MaxChainSteps = 8

func ValidateChain(name string, steps []Step, chains map[string][]Step) error {
	switch {
	case strings.TrimSpace(name) == "" || strings.TrimSpace(name) != name:
		return fmt.Errorf("routing.chains: a chain's name must be a model name, not empty and without spaces around it (%q)", name)
	case len(steps) == 0:
		return fmt.Errorf("routing.chains.%s: a chain needs at least one step", name)
	case len(steps) > MaxChainSteps:
		return fmt.Errorf("routing.chains.%s has %d steps; a chain has at most %d", name, len(steps), MaxChainSteps)
	}
	for i, s := range steps {
		if strings.TrimSpace(s.Model) == "" {
			return fmt.Errorf("routing.chains.%s: step %d names no model", name, i+1)
		}
		if _, ok := chains[s.Model]; ok && s.Model != name {
			return fmt.Errorf("routing.chains.%s: step %d names the chain %q; a step names a model, never another chain", name, i+1, s.Model)
		}
		if slices.Contains(s.Accounts, "") {
			return fmt.Errorf("routing.chains.%s: step %d names an empty account ID", name, i+1)
		}
		if j := slices.IndexFunc(steps[:i], func(o Step) bool { return sameStep(o, s) }); j >= 0 {
			return fmt.Errorf("routing.chains.%s: step %d repeats step %d", name, i+1, j+1)
		}
	}
	return nil
}

func sameStep(a, b Step) bool {
	return a.Model == b.Model && a.Provider == b.Provider && slices.Equal(slices.Sorted(slices.Values(a.Accounts)), slices.Sorted(slices.Values(b.Accounts)))
}

func ValidateChains(chains map[string][]Step) error {
	names := make([]string, 0, len(chains))
	for n := range chains {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		if err := ValidateChain(n, chains[n], chains); err != nil {
			return err
		}
	}
	return nil
}

type target struct {
	a        *Account
	model    string
	upstream string
	reply    string
	step     int
	spelled  bool
	via      Via
}

type targetKey struct {
	id, upstream string
}

func (t target) key() targetKey { return targetKey{t.a.ID, t.upstream} }

func (c *call) stepNumber(t target) int {
	if !c.chain {
		return 0
	}
	return t.step + 1
}

func (r *Router) stepsFor(model, thinking string) (steps []Step, chain, spelled bool) {
	if thinking != "" {
		for _, name := range slices.Sorted(maps.Keys(r.cfg.Chains)) {
			if nameIs(name, model, thinking) {
				return r.cfg.Chains[name], true, true
			}
		}
	}
	if steps, ok := r.cfg.Chains[model]; ok {
		return steps, true, false
	}
	return []Step{{Model: model, thinking: thinking}}, false, false
}

func anySpelled(targets ...[]target) bool {
	for _, ts := range targets {
		if slices.ContainsFunc(ts, func(t target) bool { return t.spelled }) {
			return true
		}
	}
	return false
}

func (r *Router) targets(steps []Step, accounts []*Account, served map[string][]string) []target {
	return r.targetsWhy(steps, accounts, served, nil)
}

func (r *Router) targetsWhy(steps []Step, accounts []*Account, served map[string][]string, drop func(dropped)) []target {
	var out []target
	for i, s := range steps {
		out = append(out, r.stepTargetsWhy(s, i, accounts, served, drop)...)
	}
	return out
}

type dropped struct {
	target
	Miss
}

const (
	DropNotInStep = "not_in_step"
	DropOtherPool = "other_pool"
)

func (r *Router) stepTargets(s Step, i int, accounts []*Account, served map[string][]string) []target {
	return r.stepTargetsWhy(s, i, accounts, served, nil)
}

func (r *Router) stepTargetsWhy(s Step, i int, accounts []*Account, served map[string][]string, drop func(dropped)) []target {
	var out []target
	listed := func(t target) bool { return len(t.a.Models) > 0 || served[t.a.ID] != nil }
	for _, a := range accounts {
		outside := s.Provider != "" && a.Extension != s.Provider || len(s.Accounts) > 0 && !slices.Contains(s.Accounts, a.ID)
		if outside && drop == nil {
			continue
		}
		n, via, miss := a.lookup(s.Model, s.thinking, r.cfg.ForceModelPrefix, served[a.ID], drop != nil)
		t := newTarget(a, n, i)
		t.via = via
		switch {
		case outside:
			drop(dropped{t, Miss{Reason: DropNotInStep, Rule: s.String()}})
			if miss.Reason != "" {
				drop(dropped{t, miss})
			}
		case miss.Reason != "":
			if drop != nil {
				drop(dropped{t, miss})
			}
		default:
			out = append(out, a.poolTargets(t, s, r.cfg.ForceModelPrefix)...)
		}
	}
	if len(s.Accounts) == 0 && len(out) > 1 {
		extension, kind := pool(out, listed)
		other := func(t target) bool { return t.a.Extension != extension || t.a.kind() != kind }
		if drop != nil {
			for _, t := range out {
				if other(t) {
					drop(dropped{t, Miss{Reason: DropOtherPool, Rule: strings.TrimSpace(extension + " " + kind)}})
				}
			}
		}
		out = slices.DeleteFunc(out, other)
	}
	return out
}

func pool(targets []target, listed func(target) bool) (extension, kind string) {
	cands := targets
	if listed != nil && slices.ContainsFunc(cands, listed) {
		cands = slices.DeleteFunc(slices.Clone(cands), func(t target) bool { return !listed(t) })
	}
	first := cands[0]
	for _, t := range cands[1:] {
		if t.a.Priority > first.a.Priority {
			first = t
		}
	}
	chosen := first
	for _, t := range cands {
		if t.a.Extension == first.a.Extension && t.a.Priority == first.a.Priority && t.a.kindRank() > chosen.a.kindRank() {
			chosen = t
		}
	}
	return first.a.Extension, chosen.a.kind()
}

type Pool struct {
	Extension string
	Kind      string
	Accounts  []string
}

func Pools(accounts []Account) []Pool {
	byPriority := slices.Clone(accounts)
	slices.SortStableFunc(byPriority, func(a, b Account) int { return b.Priority - a.Priority })
	var pools []Pool
	for i := range byPriority {
		a := &byPriority[i]
		j := slices.IndexFunc(pools, func(p Pool) bool { return p.Extension == a.Extension && p.Kind == a.kind() })
		if j < 0 {
			pools = append(pools, Pool{Extension: a.Extension, Kind: a.kind()})
			j = len(pools) - 1
		}
		pools[j].Accounts = append(pools[j].Accounts, a.ID)
	}
	slices.SortFunc(pools, func(a, b Pool) int {
		return cmp.Or(strings.Compare(a.Extension, b.Extension), strings.Compare(a.Kind, b.Kind))
	})
	return pools
}

func onePoolEach(targets []target) []target {
	byExtension := map[string][]target{}
	for _, t := range targets {
		byExtension[t.a.Extension] = append(byExtension[t.a.Extension], t)
	}
	kinds := map[string]string{}
	for extension, ts := range byExtension {
		_, kinds[extension] = pool(ts, nil)
	}
	return slices.DeleteFunc(targets, func(t target) bool { return t.a.kind() != kinds[t.a.Extension] })
}

func rotationKey(model string, chain bool, step int) string {
	if !chain {
		return model
	}
	return model + "\x00" + strconv.Itoa(step)
}

func (r *Router) CheckSteps(ctx context.Context, steps []Step) error {
	known, creds := r.knownSnapshot()
	accounts := r.routed(known)
	served := r.served(ctx, accounts, creds, r.catalogFunc())
	for i, s := range steps {
		targets := r.stepTargets(s, i, accounts, served)
		for _, id := range s.Accounts {
			switch {
			case !slices.ContainsFunc(known, func(a *Account) bool { return a.ID == id }):
				return fmt.Errorf("step %d, %s: no account %q", i+1, s, id)
			case slices.ContainsFunc(known, func(a *Account) bool { return a.ID == id && a.QuotaOnly }):
				return fmt.Errorf("step %d, %s: account %q only shows its quota, so pluxy sends it no requests", i+1, s, id)
			case !slices.ContainsFunc(targets, func(t target) bool { return t.a.ID == id }):
				return fmt.Errorf("step %d, %s: account %q does not serve it", i+1, s, id)
			}
		}
		if serving, _ := split(targets); len(serving) == 0 {
			return fmt.Errorf("step %d, %s: no account serves it", i+1, s)
		}
	}
	return nil
}
