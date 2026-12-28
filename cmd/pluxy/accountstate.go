package main

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/accountview"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func (o *opts) setAccountTag(value string) error {
	o.tag = strings.TrimSpace(value)
	if o.tag == "" {
		return errors.New("give a tag name")
	}
	return nil
}

type accountsResponse struct {
	management.AccountsReply
	management.ReplyInfo
}

func (r accountsResponse) overview() *overview {
	o := &overview{at: time.Now()}
	o.status.SafeMode = r.SafeMode
	o.keep(r.Accounts)
	return o
}

const safeModeNotice = "No provider can answer requests in safe mode. To leave safe mode, stop pluxy and start it again without -safe-mode."

func runAccountList(x *invocation) error {
	var r accountsResponse
	q := url.Values{}
	for k, v := range map[string]string{"extension": x.opts.provider, "health": x.opts.health, "kind": x.opts.kind, "tag": x.opts.tag} {
		if v != "" {
			q.Set(k, v)
		}
	}
	show := func() {
		if x.draw(func(width int) []line { return r.overview().accountListLines(len(q) > 0, width) }) {
			return
		}
		if r.SafeMode {
			x.printf("%s\n", safeModeNotice)
		}
		rows := [][]string{{"ID", "NAME", "PUBLIC ID", "EXTENSION", "ACCESS", "SOURCE", "HEALTH", "QUOTA", "UNTIL", "WHY", "FIX"}}
		tagged := slices.ContainsFunc(r.Accounts, func(a management.Account) bool { return len(a.Tags) > 0 })
		if tagged {
			rows[0] = append(rows[0], "TAGS")
		}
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
			rows = append(rows, []string{a.ID, cmp.Or(a.Name, a.Label, a.ID), a.PublicID, dash(a.Extension), accountview.Access(a.Kind), accountSource(a), health, quotaCell(a.Quota), until,
				accountWhy(a), accountview.HealthFix(a.ID, a.Extension, a.Health)})
			if tagged {
				rows[len(rows)-1] = append(rows[len(rows)-1], dash(strings.Join(a.Tags, ", ")))
			}
		}
		x.table(rows)
	}
	if x.opts.tag == "" {
		return x.call(http.MethodGet, "/accounts", q, nil, &r, show)
	}
	body, err := x.client.Call(x.ctx, http.MethodGet, "/accounts", q, nil, &r)
	if err != nil {
		return err
	}
	for _, a := range r.Accounts {
		if !slices.Contains(a.Tags, x.opts.tag) {
			return errors.New("core did not filter by tag: update core before using --tag")
		}
	}
	if x.json {
		_, err = x.stdout.Write(body)
		return err
	}
	show()
	return nil
}

const movingWords = "moving to home, refresh paused until your home confirms"

func accountWhy(a management.Account) string {
	if why := accountview.HealthWhy(a.Health); why != "-" || a.NotMoved == "" {
		return why
	}
	return a.NotMoved
}

func accountSource(a management.Account) string {
	switch {
	case a.Source == "home":
		return "from home"
	case a.OnlyHere != nil && *a.OnlyHere:
		return a.Source + ", only on this computer"
	case a.OnlyHere != nil:
		return a.Source + ", goes to your home"
	}
	return a.Source
}

func accountSwitch(verb string, disabled bool, summary string) command {
	c := command{words: "account " + verb, args: []string{"id"}, routes: []string{"PATCH /accounts/{id}"}, summary: summary,
		run: func(x *invocation) error {
			patch := management.AccountPatch{Disabled: &disabled}
			if x.opts.until != "" {
				until, err := x.offUntil(x.opts.until, time.Now())
				if err != nil {
					return err
				}
				patch.DisabledUntil = &until
			}
			var r management.AccountReply
			return x.call(http.MethodPatch, accountPath(x.args[0]), nil, patch, &r, func() {
				back := ""
				if t := r.Account.DisabledUntil; t != nil {
					back = " until " + t.Local().Format(time.DateTime)
				}
				x.printf("account %s %sd%s\n", x.cell(accountShown(r.Account.ID, r.Account.Name)), verb, back)
			})
		}}
	if disabled {
		c.routes = append(c.routes, "GET /accounts")
		c.flags = func(fs *flag.FlagSet, o *opts) {
			fs.StringVar(&o.until, "until", "", "turn it on again by itself then: tomorrow (midnight here), reset (when its fullest limit resets), a duration such as 8h, or a time such as 18:00 or 2026-12-27T09:00:00+11:00 (default: it stays off until you turn it on)")
		}
	}
	return c
}

func (x *invocation) offUntil(said string, now time.Time) (time.Time, error) {
	if said == "reset" {
		return x.limitReset(now)
	}
	until, ok := timeAhead(said, now)
	if !ok {
		return time.Time{}, usageError{fmt.Sprintf("--until %q: give tomorrow, reset, a duration such as 8h, or a time such as 18:00 or 2026-12-27T09:00:00+11:00", said)}
	}
	if !until.After(now) {
		return time.Time{}, usageError{fmt.Sprintf("--until %q has passed: give a time in the future", said)}
	}
	return until, nil
}

func timeAhead(said string, now time.Time) (time.Time, bool) {
	if said == "tomorrow" {
		return time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location()), true
	}
	if d, err := time.ParseDuration(said); err == nil {
		return now.Add(d), true
	}
	if t, err := time.Parse(time.RFC3339, said); err == nil {
		return t, true
	}
	if t, err := time.Parse("15:04", said); err == nil {
		at := time.Date(now.Year(), now.Month(), now.Day(), t.Hour(), t.Minute(), 0, 0, now.Location())
		if !at.After(now) {
			at = time.Date(now.Year(), now.Month(), now.Day()+1, t.Hour(), t.Minute(), 0, 0, now.Location())
		}
		return at, true
	}
	return time.Time{}, false
}

func (x *invocation) limitReset(now time.Time) (time.Time, error) {
	var r management.AccountsReply
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/accounts", nil, nil, &r); err != nil {
		return time.Time{}, err
	}
	found := matching(namedAccounts(r.Accounts), x.args[0])
	if len(found) > 1 {
		return time.Time{}, ambiguous(x.args[0], "accounts", found, quoteArg)
	}
	for _, a := range r.Accounts {
		if len(found) == 0 || a.ID != found[0].id {
			continue
		}
		if a.Quota != nil && a.Quota.Quota != nil {
			if t, ok := fullestReset(a.Quota.Quota.Limits, now); ok {
				return t, nil
			}
		}
		return time.Time{}, usageError{fmt.Sprintf("--until reset: pluxy knows no reset time for account %s; give a time instead", accountShown(a.ID, a.Name))}
	}
	return time.Time{}, usageError{fmt.Sprintf("no account %q: pluxy account list shows them", x.args[0])}
}

func fullestReset(limits []protocol.QuotaLimit, now time.Time) (time.Time, bool) {
	fullest, at := -1.0, time.Time{}
	for _, l := range limits {
		used, ok := accountview.UsedPercent(l)
		if resets := time.Unix(l.ResetsAt, 0); ok && used > fullest && resets.After(now) {
			fullest, at = used, resets
		}
	}
	return at, !at.IsZero()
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
		if res.OK && res.QuotaCheck {
			x.printf("ok: quota checked in %d ms. No model was tested.\n", res.LatencyMS)
			printQuota(x, management.QuotaReply{Quota: &protocol.Quota{Limits: res.Limits}})
		} else if res.OK {
			x.printf("ok: %s answered in %d ms: %q\n", x.cell(cmpOr(res.Served, res.Model)), res.LatencyMS, res.Reply)
		}
	})
	if err == nil && !r.Result.OK {
		msg := "the test request failed"
		if r.Result.QuotaCheck {
			msg = "the quota check failed"
		}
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
		if x.draw(func(width int) []line { return x.around(true, false).accountModelLines(x.args[0], r, width) }) {
			return
		}
		if r.From != "" {
			x.printf("from: %s\n", x.cell(r.From))
		}
		rows := [][]string{{"ID", "NAMES", "OWNED BY", "CONTEXT", "MAX OUTPUT", "EXCLUDED", "USD / 1M IN, OUT"}}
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
			rate := m.PriceMissing
			if m.Price != nil {
				rate = usd(m.Price.Input) + ", " + usd(m.Price.Output)
			}
			rows = append(rows, []string{m.ID, names, dash(m.OwnedBy), ctxStr, outStr, yesNo(m.Excluded), dash(rate)})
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
