package route

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/sdk/protocol"
)

var stepKind = regexp.MustCompile(`^[a-z0-9_]+$`)

func ValidStepKind(kind string) bool {
	return kind == "" || stepKind.MatchString(kind)
}

type Step struct {
	Model    string   `json:"model"`
	Provider string   `json:"provider,omitempty"`
	Kind     string   `json:"kind,omitempty"`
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
	if s.Kind != "" {
		out += "+" + s.Kind
	}
	if len(s.Accounts) > 0 {
		out += ":" + strings.Join(s.Accounts, ",")
	}
	return out
}

func needsEscape(s Step) bool {
	text := s.Model
	if s.Kind != "" {
		text += "+" + s.Kind
	}
	if len(s.Accounts) > 0 {
		text += ":" + strings.Join(s.Accounts, ",")
	}
	if i := strings.LastIndexByte(text, '@'); i >= 0 {
		rest := text[i+1:]
		beforeColon, _, _ := strings.Cut(rest, ":")
		provider, kind, hasKind := strings.Cut(beforeColon, "+")
		if (provider == "" || protocol.ValidPackageID(provider)) && (!hasKind || kind != "") {
			return true
		}
	}
	if s.Kind == "" {
		if i := strings.LastIndexByte(s.Model, '+'); i >= 0 {
			if k := s.Model[i+1:]; k != "" && ValidStepKind(k) {
				return true
			}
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
		if _, ok := findChain(chains, s.Model); ok && !SameModel(s.Model, name) {
			return fmt.Errorf("routing.chains.%s: step %d names the chain %q; a step names a model, never another chain", name, i+1, s.Model)
		}
		if !ValidStepKind(s.Kind) {
			return fmt.Errorf("routing.chains.%s: step %d names the kind %q; a kind is lowercase letters, digits and underscores, such as oauth or api_key", name, i+1, s.Kind)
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
	return SameModel(a.Model, b.Model) && a.Provider == b.Provider && a.Kind == b.Kind &&
		slices.Equal(slices.Sorted(slices.Values(a.Accounts)), slices.Sorted(slices.Values(b.Accounts)))
}

func ValidateChains(chains map[string][]Step) error {
	sorted := slices.Sorted(maps.Keys(chains))
	for i, n := range sorted {
		if j := slices.IndexFunc(sorted[:i], func(o string) bool { return SameModel(o, n) }); j >= 0 {
			return fmt.Errorf("routing.chains: %q and %q are one name: model names are compared without regard to case", sorted[j], n)
		}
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
	if steps, ok := findChain(r.cfg.Chains, model); ok {
		return steps, true, false
	}
	return []Step{{Model: model, thinking: thinking}}, false, false
}

func findChain(chains map[string][]Step, model string) ([]Step, bool) {
	if steps, ok := chains[model]; ok {
		return steps, true
	}
	for name, steps := range chains {
		if SameModel(name, model) {
			return steps, true
		}
	}
	return nil, false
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

func (r *Router) targetsAside(steps []Step, accounts []*Account, served map[string][]string) (out, aside []target) {
	for i, s := range steps {
		kept, others := onePool(s, r.stepMembers(s, i, accounts, served, nil), served)
		out = append(out, kept...)
		for _, t := range others {
			if t.a.Extension == kept[0].a.Extension {
				aside = append(aside, t)
			}
		}
	}
	return out, aside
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
	kept, others := onePool(s, r.stepMembers(s, i, accounts, served, drop), served)
	if drop != nil {
		for _, t := range others {
			drop(dropped{t, Miss{Reason: DropOtherPool, Rule: strings.TrimSpace(kept[0].a.Extension + " " + kept[0].a.kind())}})
		}
	}
	return kept
}

func (r *Router) stepMembers(s Step, i int, accounts []*Account, served map[string][]string, drop func(dropped)) []target {
	var out []target
	for _, a := range accounts {
		outside := s.Provider != "" && a.Extension != s.Provider || s.Kind != "" && a.kind() != s.Kind || len(s.Accounts) > 0 && !slices.Contains(s.Accounts, a.ID)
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
	return out
}

func onePool(s Step, out []target, served map[string][]string) (kept, others []target) {
	if len(s.Accounts) > 0 || len(out) < 2 {
		return out, nil
	}
	listed := func(t target) bool { return len(t.a.Models) > 0 || served[t.a.ID] != nil }
	extension, kind := pool(out, listed)
	other := func(t target) bool { return t.a.Extension != extension || t.a.kind() != kind }
	for _, t := range out {
		if other(t) {
			others = append(others, t)
		}
	}
	return slices.DeleteFunc(out, other), others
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

func onePoolEach(targets []target) (kept, aside []target) {
	byExtension := map[string][]target{}
	for _, t := range targets {
		byExtension[t.a.Extension] = append(byExtension[t.a.Extension], t)
	}
	kinds := map[string]string{}
	for extension, ts := range byExtension {
		_, kinds[extension] = pool(ts, nil)
	}
	other := func(t target) bool { return t.a.kind() != kinds[t.a.Extension] }
	for _, t := range targets {
		if other(t) {
			aside = append(aside, t)
		}
	}
	return slices.DeleteFunc(targets, other), aside
}

func rotationKey(model string, chain bool, step int) string {
	if !chain {
		return modelKey(model)
	}
	return modelKey(model) + "\x00" + strconv.Itoa(step)
}

var ErrUnserved = errors.New("unserved")

var ErrNotFailing = errors.New("not failing")

type unservedError struct {
	msg string
}

func (e unservedError) Error() string { return e.msg }

func (e unservedError) Is(target error) bool { return target == ErrUnserved }

func (r *Router) CheckSteps(ctx context.Context, steps []Step) error {
	known, creds := r.knownSnapshot()
	accounts := r.routed(known)
	served := r.served(ctx, accounts, creds, r.catalogFunc())
	for i, s := range steps {
		targets := r.stepTargets(s, i, accounts, served)
		for _, id := range s.Accounts {
			switch {
			case !slices.ContainsFunc(known, func(a *Account) bool { return a.ID == id }):
				return unservedError{fmt.Sprintf("step %d, %s: no account %q", i+1, s, id)}
			case slices.ContainsFunc(known, func(a *Account) bool { return a.ID == id && a.QuotaOnly }):
				return unservedError{fmt.Sprintf("step %d, %s: account %q only shows its quota, so pluxy sends it no requests", i+1, s, id)}
			case s.Kind != "" && slices.ContainsFunc(known, func(a *Account) bool { return a.ID == id && a.kind() != s.Kind }):
				return unservedError{fmt.Sprintf("step %d, %s: account %q is not %s", i+1, s, id, kindAccount(s.Kind))}
			case !slices.ContainsFunc(targets, func(t target) bool { return t.a.ID == id }):
				return unservedError{fmt.Sprintf("step %d, %s: account %q does not serve it", i+1, s, id)}
			}
		}
		if serving, _ := split(targets); len(serving) == 0 {
			if s.Kind != "" {
				return unservedError{fmt.Sprintf("step %d, %s: no %s account serves it", i+1, s, kindLabel(s.Kind))}
			}
			return unservedError{fmt.Sprintf("step %d, %s: no account serves it", i+1, s)}
		}
	}
	return nil
}

func (r *Router) StandIn(ctx context.Context, provider, model string) error {
	step := Step{Model: model}
	if err := r.CheckSteps(ctx, []Step{step}); err != nil {
		return err
	}
	known, creds := r.knownSnapshot()
	accounts := r.routed(known)
	serving, _ := split(r.stepTargets(step, 0, accounts, r.served(ctx, accounts, creds, r.catalogFunc())))
	other := slices.IndexFunc(serving, func(t target) bool { return t.a.Extension != provider })
	if other < 0 {
		return fmt.Errorf("only %s serves %s: choose a model of another provider", provider, model)
	}
	step.Kind = serving[other].a.kind()
	if !r.state.standInWith(provider, step) {
		return ErrNotFailing
	}
	return nil
}

func kindAccount(kind string) string {
	switch kind {
	case protocol.CredentialOAuth:
		return "a subscription account"
	case protocol.CredentialAPIKey:
		return "an API key account"
	}
	return "a " + kind + " account"
}

func kindLabel(kind string) string {
	switch kind {
	case protocol.CredentialOAuth:
		return "subscription (oauth)"
	case protocol.CredentialAPIKey:
		return "API key (api_key)"
	}
	return kind
}
