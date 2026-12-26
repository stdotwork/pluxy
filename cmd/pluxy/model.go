package main

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/management"
)

func runModelList(x *invocation) error {
	var r management.ModelsReply
	return x.call(http.MethodGet, "/models", nil, nil, &r, func() {
		if x.draw(func(width int) []line { return x.around(true, false).modelLines(r, width) }) {
			return
		}
		rows := [][]string{{"MODEL", "EXTENSION", "UPSTREAM", "CONTEXT", "MAX OUTPUT", "CAPABILITIES", "FROM", "ACCOUNTS"}}
		for _, m := range r.Models {
			ctxStr, outStr := "-", "-"
			if m.ContextLength > 0 {
				ctxStr = strconv.Itoa(m.ContextLength)
			}
			maxOut := m.MaxOutputTokens
			if maxOut == 0 {
				maxOut = m.MaxCompletionTokens
			}
			if maxOut > 0 {
				outStr = strconv.Itoa(maxOut)
			}
			rows = append(rows, []string{m.ID, dash(m.Extension), dash(m.Upstream), ctxStr, outStr, formatCapabilities(m.Capabilities), dash(m.From), dash(strings.Join(m.Accounts, ","))})
		}
		x.table(rows)
	})
}

func runStrategyList(x *invocation) error {
	var r management.StrategiesReply
	return x.call(http.MethodGet, "/routing/strategies", nil, nil, &r, func() {
		if x.draw(func(width int) []line { return strategyLines(r, width) }) {
			return
		}
		rows := [][]string{{"STRATEGY", "TITLE", "FROM", "SELECTED", "ABOUT"}}
		for _, st := range r.Strategies {
			from := "core"
			if !st.BuiltIn {
				from = st.Package
			}
			rows = append(rows, []string{st.ID, x.cell(st.Title), from, yesNo(st.Selected), x.cell(st.Summary)})
		}
		x.table(rows)
		if r.InUse != r.Selected {
			x.printf("\n%s is not installed or turned off: requests are routed with %s until it is back\n", r.Selected, r.InUse)
		}
		x.printf("\nchange it with: pluxy settings set routing.strategy=<strategy>\n")
	})
}

func runModelRefresh(x *invocation) error {
	var in any
	if x.opts.account != "" {
		in = management.RefreshModelsRequest{Account: x.opts.account}
	}
	var r management.RefreshModelsReply
	return x.call(http.MethodPost, "/models/refresh", nil, in, &r, func() {
		if len(r.Accounts) == 0 {
			x.printf("no accounts to refresh (%d models served)\n", len(r.Models))
			return
		}
		rows := [][]string{{"ACCOUNT", "MODELS", "STATUS"}}
		for _, a := range r.Accounts {
			status := "ok"
			if a.Error != "" {
				if a.Kept {
					status = "kept previous list: " + a.Error
				} else {
					status = "failed: " + a.Error
				}
			}
			rows = append(rows, []string{a.Account, strconv.Itoa(a.Models), status})
		}
		x.table(rows)
	})
}
