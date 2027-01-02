package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func init() {
	commands = append(commands, command{words: "why", args: []string{"request"}, optional: true, readOnly: true,
		routes:  []string{"GET /usage/events", "GET /requests", "GET /accounts", "GET /models", "GET /link"},
		summary: "what happened to a request, why that account answered or none did, and what to do; name it by its number or trace ID, or name a model for its last request (default: the last request that failed)",
		run:     runWhy})
}

func runWhy(x *invocation) error {
	e, about, err := x.findRequest()
	if err != nil {
		return err
	}
	if x.json {
		b, err := json.Marshal(map[string]any{"request": e})
		if err != nil {
			return err
		}
		return x.writeBody(b)
	}
	local := !fromDevice(e)
	o := x.around(local, false)
	var models []string
	if local && e.ErrorCode == "not_found" && e.PinnedAccount == "" {
		var r management.ModelsReply
		if _, err := x.client.Call(x.ctx, http.MethodGet, "/models", nil, nil, &r); err == nil {
			models = make([]string, len(r.Models))
			for i, m := range r.Models {
				models[i] = m.ID
			}
			if len(models) == 0 {
				x.checkModelLink(o)
			}
		}
	}
	s := x.screen()
	width := cmp.Or(s.width, 100)
	lines := o.whyLines(e, models, width)
	if about != "" {
		lines = append(append(toned(quiet, about).wrap(width), nil), lines...)
	}
	for _, l := range lines {
		x.put(s, l)
	}
	return nil
}

const (
	whyPage  = 1000
	whyPages = 20
)

func (x *invocation) pastRequest(q url.Values, fits func(usage.Event) bool) (*usage.Event, error) {
	q.Set("before", "0")
	for range whyPages {
		var r management.UsageEventsReply
		if _, err := x.client.Call(x.ctx, http.MethodGet, "/usage/events", q, nil, &r); err != nil {
			return nil, err
		}
		if !r.Enabled && len(r.Events) == 0 {
			return nil, withNextStep{notFoundError{"requests are not recorded"}, "turn it on with: pluxy settings set usage.enabled=true"}
		}
		if i := slices.IndexFunc(r.Events, fits); i >= 0 {
			return &r.Events[i], nil
		}
		if !r.More || len(r.Events) == 0 {
			break
		}
		q.Set("before", strconv.FormatUint(r.Next, 10))
	}
	return nil, nil
}

func (x *invocation) findRequest() (usage.Event, string, error) {
	anyOne := func(usage.Event) bool { return true }
	found := func(e *usage.Event, about string, err error) (usage.Event, string, error) {
		if err != nil || e == nil {
			return usage.Event{}, "", err
		}
		return *e, about, nil
	}
	if len(x.args) == 0 {
		if e, err := x.pastRequest(url.Values{"failed": {"true"}, "limit": {"1"}}, anyOne); err != nil || e != nil {
			return found(e, "The last request that failed:", err)
		}
		e, err := x.pastRequest(url.Values{"limit": {"1"}}, anyOne)
		if err == nil && e == nil {
			err = notFoundError{"no request has been recorded yet"}
		}
		return found(e, "No recorded request failed. The last one:", err)
	}
	said := x.args[0]
	if seq, err := strconv.ParseUint(strings.TrimPrefix(said, "#"), 10, 64); err == nil && len(said) < 14 {
		var r management.UsageEventsReply
		q := url.Values{"before": {strconv.FormatUint(seq+1, 10)}, "limit": {"1"}}
		if _, err := x.client.Call(x.ctx, http.MethodGet, "/usage/events", q, nil, &r); err != nil {
			return usage.Event{}, "", err
		}
		if len(r.Events) == 1 && r.Events[0].Seq == seq {
			return r.Events[0], "", nil
		}
		return usage.Event{}, "", withNextStep{notFoundError{"no recorded request has the number " + said}, "pluxy history shows the last ones"}
	}
	q := url.Values{"limit": {strconv.Itoa(whyPage)}}
	exact := server.IsTraceID(said)
	if exact {
		q.Set("trace", said)
	}
	e, err := x.pastRequest(q, func(e usage.Event) bool {
		return e.ID == said || !exact && len(said) >= 8 && strings.HasSuffix(e.ID, said)
	})
	if err != nil || e != nil {
		return found(e, "", err)
	}
	if e, err := x.pastRequest(url.Values{"model": {said}, "limit": {"1"}}, anyOne); err != nil || e != nil {
		return found(e, "The last request for "+said+":", err)
	}
	var running management.RequestsReply
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/requests", nil, nil, &running); err == nil {
		for _, r := range running.Requests {
			if r.ID == said {
				return usage.Event{}, "", withNextStep{notFoundError{"that request still runs: " + requestState(r, time.Now())}, "pluxy requests shows it, and pluxy request cancel " + r.ID + " stops it"}
			}
		}
	}
	return usage.Event{}, "", withNextStep{notFoundError{fmt.Sprintf("no recorded request has the number, trace ID or model %q", said)}, "pluxy history shows the last ones, and pluxy route " + quoteArg(said) + " what a request for a model would do now"}
}

func (o *overview) whyLines(e usage.Event, models []string, width int) []line {
	model := cmpOr(e.Model, e.Endpoint)
	from := cmpOr(e.Label, o.keys[e.KeyID])
	if e.Package != "" {
		from = providerTitle(e.Package)
	}
	if device := cmp.Or(e.DeviceName, e.Device); device != "" {
		from = strings.TrimPrefix(from+" on "+device, " on ")
	}
	head := toned(good, "✓ ").say(strong, model+" was answered")
	noAnswer := e.ReplyNote == usage.ReplyEmpty || e.ReplyNote == usage.ReplyReasoningOnly
	switch {
	case e.ErrorCode == "cancelled":
		head = toned(quiet, "○ ").say(strong, model+" was cancelled")
	case e.Failed:
		head = toned(bad, "✗ ").say(strong, model+" failed: "+lowerFirst(failureWords(e)))
	case noAnswer:
		head = toned(good, "✓ ").say(strong, model+" completed")
	}
	out := head.wrap(width)
	facts := []string{clock(e.Timestamp, o.at), "after " + tookWords(e.LatencyMS)}
	if from != "" {
		facts = append(facts, "from "+from)
	}
	if e.Seq > 0 {
		facts = append(facts, "number "+strconv.FormatUint(e.Seq, 10))
	}
	if e.ID != "" {
		facts = append(facts, "trace "+e.ID)
	}
	for _, l := range toned(quiet, strings.Join(facts, " · ")).wrap(width - 2) {
		out = append(out, append(text("  "), l...))
	}
	section := func(title string) {
		out = append(append(out, nil), toned(strong, title).wrap(width)...)
	}
	indented := func(l line) {
		for _, p := range l.wrap(width - 2) {
			out = append(out, append(text("  "), p...))
		}
	}
	section("What happened")
	if !e.Failed {
		switch e.ReplyNote {
		case usage.ReplyEmpty:
			indented(text("The assistant reply was empty."))
		case usage.ReplyReasoningOnly:
			indented(text("The reply contained reasoning only, with no final answer."))
		}
	}
	account := cmpOr(e.AccountName, e.Account)
	if e.ChainStep > 1 || e.ChainStep == 1 && e.ChainModel != "" {
		step := fmt.Sprintf("Fallback step %d", e.ChainStep)
		if e.ChainStep == 1 {
			step = "First step"
		}
		if e.ChainModel != "" {
			step += " · " + e.ChainModel
		}
		indented(text(step))
	}
	if e.PinnedAccount != "" {
		name := cmp.Or(e.AccountName, o.accountNames([]string{e.PinnedAccount}))
		indented(text("The request was pinned to " + name + ". No other account was eligible."))
	}
	if len(e.Tried) > 0 {
		var rows [][]line
		for i, t := range e.Tried {
			ended := toned(bad, lowerFirst(failureWord(t.Result, e.Status, true)))
			if t.Result == "ok" {
				ended = toned(good, "answered")
				if noAnswer {
					ended = toned(good, "responded")
				}
			}
			took, sent := "", ""
			if t.TookMS > 0 {
				took = tookWords(t.TookMS)
			}
			if t.Model != "" && t.Model != e.Model {
				sent = "as " + t.Model
			}
			name := o.accountNames([]string{t.Account})
			if e.AccountName != "" && (t.Account == e.Account || t.Account == e.Tried[len(e.Tried)-1].Account) {
				name = e.AccountName
			}
			rows = append(rows, []line{toned(quiet, "  "+itoa(i+1)), routeAccount(name, t.Account, t.Provider), ended, toned(quiet, took), toned(quiet, sent)})
		}
		out = append(out, fitGrid([]column{{}, {min: 12}, {min: 12}, {drop: 1}, {min: 10, drop: 2}}, rows, width)...)
	} else if e.PinnedAccount == "" && (e.Failed || account == "" || fromDevice(e) && e.Attempts > 0) {
		indented(text(notTriedWords(e, models)))
	}
	if account != "" && (!e.Failed || e.Attempts > 0 || len(e.Tried) > 0) {
		parts := []string{account}
		if e.Provider != "" {
			parts = append(parts, e.Provider)
		}
		if e.UpstreamModel != "" && e.UpstreamModel != e.Model {
			parts = append(parts, "upstream model "+e.UpstreamModel)
		}
		if e.ServedModel != "" && e.ServedModel != cmp.Or(e.UpstreamModel, e.Model) {
			parts = append(parts, "provider reported "+e.ServedModel)
		}
		indented(text(strings.Join(parts, " · ")))
	}
	if said := chosenBecause(e, account); said != "" && account != "" && e.PinnedAccount == "" {
		section("Why " + account)
		indented(text(said))
	}
	if len(e.LeftOut) > 0 {
		section("Not tried")
		var rows [][]line
		for _, l := range e.LeftOut {
			t, why := leftOutThen(l, o.at)
			rows = append(rows, []line{append(text("  "), routeAccount(o.accountNames([]string{l.Account}), l.Account, l.Provider)...), toned(t, why)})
		}
		out = append(out, fitGrid([]column{{min: 14}, {min: 20, wraps: true}}, rows, width)...)
	}
	if e.Error != "" {
		section("What the tool was told")
		indented(text(e.Error))
	}
	if next := o.whyNext(e, models); len(next) > 0 {
		section("What to do")
		for _, p := range next {
			out = append(out, commandOrWords(p, width)...)
		}
	}
	var metrics []string
	if n := e.Tokens.Total; n != nil {
		metrics = append(metrics, shortCount(*n)+" tokens")
	}
	if e.TTFTMS != nil {
		metrics = append(metrics, "first token after "+tookWords(*e.TTFTMS))
	}
	if len(metrics) > 0 || e.CostUSD != nil {
		out = append(out, nil)
	}
	if len(metrics) > 0 {
		indented(toned(quiet, strings.Join(metrics, " · ")))
	}
	if e.CostUSD != nil {
		indented(toned(quiet, costShown(e)))
	}
	return out
}

func commandOrWords(p problem, width int) []line {
	var out []line
	if p.title != "" {
		for _, l := range text(p.title).wrap(width - 2) {
			out = append(out, append(text("  "), l...))
		}
	}
	for _, l := range problemLines([]problem{{fix: p.fix, about: p.about}}, width) {
		if strings.TrimSpace(strings.TrimPrefix(l.plain(), "✗")) != "" && strings.TrimSpace(l.plain()) != "!" {
			out = append(out, l)
		}
	}
	return out
}

func fromDevice(e usage.Event) bool {
	return e.Device != "" || e.DeviceName != ""
}

func notTriedWords(e usage.Event, models []string) string {
	switch {
	case fromDevice(e) && e.Attempts > 0:
		return "The linked computer reported " + plural(int64(e.Attempts), "attempt") + "."
	case fromDevice(e) && e.ErrorCode == "not_found":
		return "No account on the linked computer served " + e.Model + "."
	case e.Attempts > 0:
		return "pluxy recorded " + plural(int64(e.Attempts), "attempt") + "."
	case e.ErrorCode == "not_found" && (models == nil || slices.Contains(models, e.Model)):
		return "No account here served " + e.Model + " then."
	case e.ErrorCode == "not_found":
		return "No account here serves " + e.Model + "."
	case e.ErrorCode == "auth" || e.ErrorCode == "permission":
		return "pluxy refused the key the tool sent, so no account was asked."
	case e.ErrorCode == "provider_paused":
		return "pluxy pauses a provider that keeps failing, and it was paused then."
	case len(e.LeftOut) > 0:
		return "No account could take it."
	case !e.Failed:
		return "pluxy did not record which accounts it tried."
	}
	return "pluxy could not send it to an account."
}

func chosenBecause(e usage.Event, account string) string {
	switch e.Why {
	case route.WhyPinned:
		return "The request asked for it by name."
	case route.WhySession:
		return "It answered this conversation's last request, so pluxy kept the conversation there."
	case route.WhyOnly:
		if e.ChainStep > 0 {
			return fmt.Sprintf("It was the only account for step %d.", e.ChainStep)
		}
		return "It is the only account that serves " + e.Model + "."
	case route.WhyFirst:
		return "It comes first in its provider's order."
	case route.WhyBackup:
		return "No account above it in its provider's order could take the request then."
	case route.WhyOnlyFree:
		return "No other account that goes first could take it then."
	case route.StrategyRoundRobin:
		return "The accounts that go first take turns, and it was next."
	case route.StrategyWeighted:
		return "The accounts that go first share requests by weight, and it was next."
	case route.StrategyFillFirst:
		return "pluxy uses one account until it runs out, then the next, and it was the first that could take it."
	case route.StrategyLeastActive:
		return "Of the accounts that go first, it had the fewest requests running."
	case route.StrategySoonestReset:
		return "Of the accounts that go first, it had the most to spare before its limit resets."
	}
	return ""
}

func leftOutThen(l llm.LeftOut, now time.Time) (tone, string) {
	back := ""
	if l.Until != nil && l.Until.After(now) {
		back = ", back " + clock(*l.Until, now)
	}
	switch l.State {
	case route.HealthOK:
		return quiet, "could have taken it, but was not reached"
	case "skipped":
		return quiet, "not reached before pluxy gave up"
	case route.DropOtherPool:
		return quiet, "another kind of access: pluxy moves between a subscription and an API key only in a fallback"
	case route.HealthExhausted:
		return warn, "limit used up" + back
	case route.LeftPaidUsage:
		return warn, "plan limit used up and paid extra usage is off" + back
	case route.HealthCooling:
		return warn, "resting after an error" + back
	case route.HealthNeedsLogin:
		return bad, "needs sign-in"
	case route.HealthBanned:
		return bad, "closed by the provider"
	case route.HealthDisabled:
		return quiet, "off"
	}
	return quiet, cmp.Or(leftOutWords[l.State], strings.ReplaceAll(l.State, "_", " ")) + back
}

func sizeAdvice(e usage.Event) problem {
	reason := "The request was too large."
	if e.Attempts > 0 {
		reason = "The request was too large for this provider or its extension."
	}
	return problem{title: reason + " Start a new chat or send fewer attachments."}
}

func deviceAccessCommand(id string) []string {
	if link.ValidCoreID(id) {
		return []string{"device", "show", id}
	}
	return []string{"device", "list"}
}

func deviceNext(e usage.Event) []problem {
	if e.Status == http.StatusRequestEntityTooLarge {
		return []problem{sizeAdvice(e)}
	}
	out := []problem{
		{title: "On your home, check what you share with that computer:", fix: deviceAccessCommand(e.Device)},
		{title: "On the linked computer, check what it can use:", fix: []string{"link", "status"}},
	}
	if e.PinnedAccount != "" && e.Model != "" {
		out = append(out, routeAdvice(e))
	} else if e.ErrorCode == "not_found" {
		out = append(out, problem{fix: []string{"models"}, about: "lists the models available there"})
	}
	if server.IsTraceID(e.ID) {
		out = append(out, problem{fix: []string{"history", "--trace", e.ID}, about: "finds the request there"})
	}
	return out
}

func (o *overview) whyNext(e usage.Event, models []string) []problem {
	if !e.Failed || e.ErrorCode == "cancelled" {
		return nil
	}
	if fromDevice(e) {
		return deviceNext(e)
	}
	var out []problem
	for _, a := range o.accounts {
		left := slices.IndexFunc(e.LeftOut, func(l llm.LeftOut) bool { return l.Account == a.ID || l.Account == a.PublicID }) >= 0
		tried := slices.IndexFunc(e.Tried, func(t llm.Tried) bool { return t.Account == a.ID || t.Account == a.PublicID }) >= 0
		if (left || tried) && !a.Disabled && a.Health.Action != "" && a.Health.State != management.HealthOK && a.Health.State != management.HealthCooling && a.Health.State != management.HealthExhausted {
			p := accountProblem(a, handle(o.handles, a.ID))
			if p.command() != "" {
				out = append(out, problem{title: sentence(p.title), fix: p.fix, about: p.about})
			}
		}
	}
	switch {
	case e.ErrorCode == "not_found" && e.PinnedAccount == "":
		if models == nil {
			out = append(out, problem{title: "Could not check which models are available now. Try again.", fix: []string{"models"}})
			break
		}
		if len(models) == 0 {
			out = append(out, o.noModels())
			break
		}
		var all []named
		for _, m := range models {
			all = append(all, named{id: m})
		}
		title := "Set the tool's model to one of these:"
		if slices.Contains(models, e.Model) {
			title = "This model is listed now. Check which accounts serve it:"
		} else if near := closest(all, e.Model); near != "" {
			title = "Did the tool mean " + near + "? The ones you can use:"
		}
		out = append(out, problem{title: title, fix: []string{"models"}})
	case len(e.Tried) == 0 && (e.ErrorCode == "auth" || e.ErrorCode == "permission"):
		out = append(out, problem{title: "Give the tool one of pluxy's client keys:", fix: []string{"keys"}, about: "lists them"}, problem{title: "Or let pluxy set the tool up:", fix: []string{"connect"}})
	case e.ErrorCode == "quota" || e.ErrorCode == "rate_limit":
		who := "The first account"
		if e.PinnedAccount != "" {
			who = "The pinned account"
		}
		if e.RetryAt != nil && e.RetryAt.After(o.at) {
			out = append(out, problem{title: who + " is back " + clock(*e.RetryAt, o.at) + ", in " + shortSpan(e.RetryAt.Sub(o.at)) + "."})
		}
		out = append(out, routeAdvice(e))
	case e.Status == http.StatusRequestEntityTooLarge:
		out = append(out, sizeAdvice(e))
	case len(out) == 0 && e.Model != "" && e.PinnedAccount != "":
		out = append(out, routeAdvice(e))
	case len(out) == 0 && e.Model != "":
		out = append(out, problem{title: "The provider failed, not your setup. Send it again; if it keeps failing:", fix: []string{"route", e.Model}, about: "shows which account would take it now"})
	}
	if e.ID != "" && len(e.Tried) > 0 {
		out = append(out, problem{fix: []string{"log", "request", e.ID}, about: "shows what was sent and answered"})
	}
	return out
}

func routeAdvice(e usage.Event) problem {
	if e.PinnedAccount != "" {
		return problem{title: "To allow another account, change the pin in your tool or session.", fix: []string{"route", e.Model, "--account", e.PinnedAccount}, about: "checks the pinned route now"}
	}
	return problem{fix: []string{"route", e.Model}, about: "shows which account would take it now"}
}

func closest(all []named, said string) string {
	if near := nearest(all, said); near != "" {
		return near
	}
	best, at := "", 4
	for _, n := range all {
		shared := 0
		for shared < min(len(n.id), len(said)) && n.id[shared] == said[shared] {
			shared++
		}
		if shared > at {
			best, at = n.id, shared
		}
	}
	return best
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	first := []rune(s)
	return strings.ToLower(string(first[0])) + string(first[1:])
}
