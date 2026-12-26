package main

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/management"
)

func runChainList(x *invocation) error {
	var r management.ChainsReply
	return x.call(http.MethodGet, "/chains", nil, nil, &r, func() {
		if r.Home != "" {
			x.eprintf("managed on your home %s: change them there\n", r.Home)
		}
		if x.draw(func(width int) []line { return x.around(true, false).chainLines(r.Chains, width) }) {
			return
		}
		if len(r.Chains) == 0 {
			x.printf("no chains: each model is served by the accounts of one provider\n")
			return
		}
		rows := [][]string{{"NAME", "STEPS"}}
		for _, c := range r.Chains {
			rows = append(rows, []string{c.Name, chainText(c.Steps)})
		}
		x.table(rows)
	})
}

func runChainSet(x *invocation) error {
	var steps []management.ChainStep
	for _, a := range x.args[1:] {
		s, err := parseStep(a)
		if err != nil {
			return err
		}
		steps = append(steps, s)
	}
	var r management.Chain
	return x.call(http.MethodPut, management.ChainPath(x.args[0]), nil, management.ChainRequest{Steps: steps}, &r, func() {
		x.printf("chain %s: %s\n", r.Name, chainText(r.Steps))
	})
}

func runChainRemove(x *invocation) error {
	return x.call(http.MethodDelete, management.ChainPath(x.args[0]), nil, nil, nil, func() {
		x.printf("chain %s removed\n", x.args[0])
	})
}

func chainText(steps []management.ChainStep) string {
	parts := make([]string, len(steps))
	for i, s := range steps {
		parts[i] = s.String()
	}
	return strings.Join(parts, " -> ")
}

func parseStep(s string) (management.ChainStep, error) {
	step := management.ChainStep{Model: s}
	accounts, hasAccounts := "", false
	i := strings.LastIndexByte(s, '@')
	provider, kind, hasKind := "", "", false
	if i >= 0 {
		beforeColon, _, _ := strings.Cut(s[i+1:], ":")
		provider, kind, hasKind = strings.Cut(beforeColon, "+")
	}
	if i >= 0 && (provider == "" || host.ValidID(provider)) && (!hasKind || kind != "") {
		step.Model = s[:i]
		var beforeColon string
		beforeColon, accounts, hasAccounts = strings.Cut(s[i+1:], ":")
		step.Provider, step.Kind, _ = strings.Cut(beforeColon, "+")
	} else {
		head := s
		if j := strings.LastIndexByte(head, ':'); j >= 0 {
			head, accounts, hasAccounts = head[:j], head[j+1:], true
		}
		if k := strings.LastIndexByte(head, '+'); k >= 0 && head[k+1:] != "" && route.ValidStepKind(head[k+1:]) {
			step.Model, step.Kind = head[:k], head[k+1:]
		} else {
			step.Model = head
		}
	}
	if !route.ValidStepKind(step.Kind) {
		return step, usageError{fmt.Sprintf("step %q names the kind %q; a kind is lowercase letters, digits and underscores, such as oauth or api_key", s, step.Kind)}
	}
	if hasAccounts {
		for _, a := range strings.Split(accounts, ",") {
			if a == "" {
				return step, usageError{fmt.Sprintf("step %q: an account ID is empty", s)}
			}
			step.Accounts = append(step.Accounts, a)
		}
	}
	if step.Model == "" {
		return step, usageError{fmt.Sprintf("step %q names no model", s)}
	}
	return step, nil
}
