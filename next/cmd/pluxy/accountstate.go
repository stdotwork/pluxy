package main

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/management"
	"github.com/stdotwork/pluxy/next/protocol"
)

func runAccountList(x *invocation) error {
	var r management.AccountsReply
	q := url.Values{}
	for k, v := range map[string]string{"extension": x.opts.provider, "health": x.opts.health, "kind": x.opts.kind} {
		if v != "" {
			q.Set(k, v)
		}
	}
	return x.call(http.MethodGet, "/accounts", q, nil, &r, func() {
		rows := [][]string{{"ID", "NAME", "PUBLIC ID", "EXTENSION", "ACCESS", "SOURCE", "HEALTH", "QUOTA", "UNTIL", "WHY", "FIX"}}
		for _, a := range r.Accounts {
			health := dash(a.Health.State)
			if a.Health.Source == management.SourceUnverified {
				health += " (unverified)"
			}
			if a.QuotaOnly {
				health += " (" + leftOutWords[route.LeftQuotaOnly] + ")"
			}
			if a.Moving != nil {
				health += " (" + movingWords + ")"
			}
			until := "-"
			switch {
			case a.Health.Until != nil:
				until = a.Health.Until.Local().Format(time.DateTime)
			case a.Health.NextCheck != nil:
				until = "tries again " + a.Health.NextCheck.Local().Format(time.DateTime)
			}
			rows = append(rows, []string{a.ID, cmp.Or(a.Name, a.Label, a.ID), a.PublicID, dash(a.Extension), accessOf(a.Kind), accountSource(a.Source), health, quotaCell(a.Quota), until,
				healthWhy(a.Health), healthFix(a.ID, a.Extension, a.Health.Action)})
		}
		x.table(rows)
	})
}

const movingWords = "moving to home, refresh paused until the home confirms"

func accessOf(kind string) string {
	switch kind {
	case protocol.CredentialOAuth:
		return protocol.AccessSubscription
	case protocol.CredentialAPIKey:
		return protocol.AccessKey
	}
	return dash(kind)
}

func accountSource(source string) string {
	if source == "home" {
		return "from home"
	}
	return source
}

func healthWhy(h management.Health) string {
	why := dash(h.Why)
	f := h.Failures
	if f == nil || f.Count == 0 {
		return why
	}
	if f.Said != "" && h.Why == "" {
		why = f.Said
	}
	times := "once"
	if f.Count > 1 {
		times = fmt.Sprintf("%d times in a row", f.Count)
	}
	return fmt.Sprintf("%s (failed %s, since %s)", why, times, f.Since.Local().Format(time.DateTime))
}

func healthFix(id, extension, action string) string {
	switch action {
	case management.ActionInstallExtension:
		return "pluxy ext install " + extension
	case management.ActionEnableExtension:
		return "pluxy ext enable " + extension
	case management.ActionCheckExtension:
		return "pluxy ext list shows why " + extension + " does not run"
	case management.ActionSignIn:
		return "sign in again: pluxy account login " + id
	case management.ActionNewKey:
		return "enter a new key: pluxy account login " + id
	case management.ActionEditConfig:
		return "change its key in the config file"
	case management.ActionCheckProvider:
		return "fix it with the provider, then: pluxy account enable " + id
	case management.ActionTurnOn:
		return "pluxy account enable " + id
	case management.ActionWait:
		return "wait, or: pluxy account clear " + id
	case management.ActionCheckHome:
		return "check that your home is online: pluxy link status"
	case management.ActionAllowPaid:
		return "wait for the plan to reset, or let it spend paid usage: pluxy account set " + id + " spend_paid_usage=true"
	}
	return "-"
}

func accountSwitch(verb string, disabled bool, summary string) command {
	return command{words: "account " + verb, args: []string{"id"}, routes: []string{"PATCH /accounts/{id}"}, summary: summary,
		run: func(x *invocation) error {
			var r management.AccountReply
			return x.call(http.MethodPatch, accountPath(x.args[0]), nil, management.AccountPatch{Disabled: &disabled}, &r, func() {
				x.printf("account %s %sd\n", x.cell(accountShown(r.Account.ID, r.Account.Name)), verb)
			})
		}}
}

func runAccountClear(x *invocation) error {
	var r management.CooldownResetReply
	return x.call(http.MethodPost, accountPath(x.args[0])+"/cooldown/reset", nil, nil, &r, func() {
		x.printf("account %s: %d cooldowns cleared\n", accountShown(x.args[0], r.Account.Name), r.Cleared)
	})
}

func runAccountTest(x *invocation) error {
	var r management.TestReply
	err := x.call(http.MethodPost, accountPath(x.args[0])+"/test", nil, management.TestRequest{Model: x.opts.model}, &r, func() {
		res := r.Result
		if res.OK {
			x.printf("ok: %s answered in %d ms: %q\n", x.cell(cmpOr(res.Served, res.Model)), res.LatencyMS, res.Reply)
		}
	})
	if err == nil && !r.Result.OK {
		msg := "the test request failed"
		if r.Result.Error != nil {
			msg += ": " + r.Result.Error.Message
		}
		return errors.New(msg)
	}
	return err
}

func runAccountModels(x *invocation) error {
	var r management.AccountModelsReply
	return x.call(http.MethodGet, accountPath(x.args[0])+"/models", nil, nil, &r, func() {
		if r.From != "" {
			x.printf("from: %s\n", x.cell(r.From))
		}
		rows := [][]string{{"ID", "NAMES", "OWNED BY", "CONTEXT", "MAX OUTPUT", "EXCLUDED"}}
		for _, m := range r.Models {
			names := strings.Join(m.Names, ",")
			if names == "" {
				names = "-"
			}
			ctxLen := m.ContextLength
			if ctxLen == 0 {
				ctxLen = m.InputTokenLimit
			}
			maxOut := m.MaxCompletionTokens
			if maxOut == 0 {
				maxOut = m.OutputTokenLimit
			}
			ctxStr, outStr := "-", "-"
			if ctxLen > 0 {
				ctxStr = strconv.Itoa(ctxLen)
			}
			if maxOut > 0 {
				outStr = strconv.Itoa(maxOut)
			}
			rows = append(rows, []string{m.ID, names, dash(m.OwnedBy), ctxStr, outStr, yesNo(m.Excluded)})
		}
		x.table(rows)
	})
}

func formatCapabilities(c *protocol.ModelCapabilities) string {
	if c == nil {
		return "-"
	}
	var parts []string
	if c.Tools {
		parts = append(parts, "tools")
	}
	if c.StructuredOutput {
		parts = append(parts, "structured_output")
	}
	if c.Vision {
		parts = append(parts, "vision")
	}
	if c.PDF {
		parts = append(parts, "pdf")
	}
	if c.Reasoning {
		parts = append(parts, "reasoning")
	}
	if c.DeprecatedAt > 0 {
		parts = append(parts, "deprecated")
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, ",")
}

func runAccountUseReset(x *invocation) error {
	id, reset := x.args[0], x.args[1]
	if !x.opts.yes && !x.prompts() {
		return usageError{"using a reset cannot be undone: add --yes, or run it on a terminal to be asked"}
	}
	if !x.opts.yes {
		label := reset
		var q management.QuotaReply
		if _, err := x.client.Call(x.ctx, http.MethodGet, accountPath(id)+"/quota", nil, nil, &q); err == nil && q.Quota != nil {
			for _, r := range q.Quota.Resets {
				if r.ID == reset {
					label = resetName(r)
				}
			}
		}
		if !confirm(x.stdin, x.stderr, fmt.Sprintf("Use reset %q on %s? It cannot be undone. [y/N]: ", x.errCell(label), x.errCell(id))) {
			x.eprintf("No reset was used.\n")
			return nil
		}
	}
	requestID := x.opts.requestID
	if requestID == "" {
		requestID = protocol.NewResetRequestID()
	}
	var r management.UseResetReply
	err := x.call(http.MethodPost, accountPath(id)+"/resets/use", nil, management.UseResetRequest{Reset: reset, RequestID: requestID}, &r, func() {
		printUseReset(x, r)
	})
	var ae *management.APIError
	if err != nil && (!errors.As(err, &ae) || ae.Status == http.StatusBadGateway) {
		x.eprintf("The outcome is unknown: the provider may or may not have used the reset. Retry with the same request id, which never spends a second one: pluxy account use-reset %s %s --request-id %s\n", id, reset, requestID)
	}
	return err
}

func printUseReset(x *invocation, r management.UseResetReply) {
	line := map[string]string{
		protocol.ResetUsed:        "reset used",
		protocol.ResetAlreadyUsed: "reset already used by this request",
		protocol.ResetNotNeeded:   "nothing needed a reset; none was used",
		protocol.ResetUnavailable: "the reset cannot be used; none was used",
	}[r.Outcome]
	if r.Message != "" {
		line += ": " + r.Message
	}
	x.printf("%s\n", x.cell(cmpOr(line, r.Outcome)))
	if r.Quota == nil || r.Quota.Quota == nil {
		return
	}
	if usable := countUsable(r.Quota.Quota.Resets); len(r.Quota.Quota.Resets) == 0 {
		x.printf("resets left: 0\n")
	} else {
		x.printf("resets left: %d usable of %d\n", usable, len(r.Quota.Quota.Resets))
	}
}

func countUsable(resets []protocol.QuotaReset) int {
	n := 0
	for _, r := range resets {
		if r.Usable {
			n++
		}
	}
	return n
}
