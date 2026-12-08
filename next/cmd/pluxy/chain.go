package main

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/management"
)

func runChainList(x *invocation) error {
	var r management.ChainsReply
	return x.call(http.MethodGet, "/chains", nil, nil, &r, func() {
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
	provider := ""
	if i >= 0 {
		provider, _, _ = strings.Cut(s[i+1:], ":")
	}
	if i >= 0 && (provider == "" || host.ValidID(provider)) {
		step.Model = s[:i]
		step.Provider, accounts, hasAccounts = strings.Cut(s[i+1:], ":")
	} else if i := strings.LastIndexByte(s, ':'); i >= 0 {
		step.Model, accounts, hasAccounts = s[:i], s[i+1:], true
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
