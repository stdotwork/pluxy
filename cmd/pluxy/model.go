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
		if len(r.Models) == 0 {
			o := x.around(true, false)
			x.checkModelLink(o)
			p := o.noModels()
			if x.draw(func(width int) []line { return commandOrWords(p, width) }) {
				return
			}
			x.eprintf("%s\n  %s\n", p.title, p.command())
		} else if x.draw(func(width int) []line { return x.around(true, false).modelLines(r, width) }) {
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

func (x *invocation) checkModelLink(o *overview) {
	if o.accounts == nil || len(o.accounts) > 0 || o.status.SafeMode {
		return
	}
	var s management.LinkStatus
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/link", nil, nil, &s); err == nil {
		o.link = &s
	}
}

func (o *overview) noModels() problem {
	s := o.link
	switch {
	case o.status.SafeMode:
		return problem{title: "No models are available in safe mode. Check how pluxy started.", fix: []string{"status"}}
	case o.accounts == nil || len(o.accounts) > 0:
		return problem{title: "No models are listed right now. Check which accounts are on and whether they need attention.", fix: []string{"accounts"}}
	case s == nil:
		return problem{title: "There are no accounts here. Could not check the link to your home. You can set up your own account.", fix: []string{"setup"}}
	case s.State == management.LinkLinked && s.Connection == management.ConnectionOnline && len(s.Providers) == 0:
		return problem{title: "There are no accounts here. On your home, check which accounts you share with this computer.", fix: deviceAccessCommand(s.CoreID)}
	case s.State != management.LinkNone || s.Attempt != nil && s.Attempt.EndedAt == nil:
		return problem{title: "There are no accounts here. Check the link to your home.", fix: []string{"link", "status"}}
	case s.Ended != nil && s.Ended.Why == management.EndedUnlinkedByHome:
		return problem{title: "Your home ended the link. There are no accounts here. Check the last link and ask your home for a new one if you want shared accounts again.", fix: []string{"link", "status"}}
	default:
		return problem{title: "There are no accounts here. Set up an account to use models.", fix: []string{"setup"}}
	}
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
