package main

import (
	"cmp"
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
)

var pickWords = map[string]string{
	route.WhyPinned:            "pinned",
	route.WhySession:           "session",
	route.WhyOnly:              "only account",
	route.WhyFirst:             "first choice",
	route.WhyOnlyFree:          "last free in its group",
	route.WhyBackup:            "backup",
	route.StrategyRoundRobin:   "takes turns",
	route.StrategyFillFirst:    "fills first",
	route.StrategyWeighted:     "by weight",
	route.StrategyLeastActive:  "least busy",
	route.StrategySoonestReset: "soonest reset",
}

var leftOutWords = map[string]string{
	route.HealthCooling:        "cooling down",
	route.HealthExhausted:      "usage used up",
	route.LeftPaused:           "provider paused",
	route.LeftBusy:             "busy",
	route.HealthBanned:         "banned",
	route.HealthNeedsLogin:     "needs sign-in",
	route.HealthDisabled:       "turned off",
	route.HealthWaitingForHome: "waiting for home",
	route.LeftQuotaOnly:        "quota only",
	route.LeftPaidUsage:        "paid usage",
	route.MissExcluded:         "excluded",
	route.MissAlias:            "renamed",
	route.MissPrefix:           "needs prefix",
	route.DropOtherPool:        "other kind of access",
	route.DropNotInStep:        "not in step",
	route.LeftWeightZero:       "weight 0",
	route.LeftNotPinned:        "not the named account",
	route.HeldForOthers:        "kept for others",
}

var providerOffWords = map[string]string{
	"turned_off":    "turned off",
	"not_installed": "not installed",
	"not_running":   "not running",
}

func leftOutWord(l route.PlanLeftOut) string {
	reason := cmp.Or(l.Reason, l.State)
	if pool, _, _ := strings.Cut(l.Rule, " "); reason == route.DropOtherPool && pool != l.Provider {
		return "other provider"
	}
	return cmp.Or(leftOutWords[reason], reason)
}

func routeCommand() command {
	return command{words: "route", args: []string{"model"}, routes: []string{"GET /route"},
		summary: "the accounts a request for a model would try now, in order, and why the others are left out",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.StringVar(&o.account, "account", "", "answer for a request that names this account, as the X-Pluxy-Account header does: its ID or public ID")
			fs.StringVar(&o.session, "session", "", "answer for a request of this session, as its session header or body field names it: show the account the session is pinned or bound to and try it first")
			fs.StringVar(&o.forKey, "for", "", "answer for the requests of this tool or client key: a tool such as codex, or a key's ID")
		},
		run: runRoute}
}

func runRoute(x *invocation) error {
	q := url.Values{"model": {x.args[0]}}
	if x.opts.account != "" {
		q.Set("account", x.opts.account)
	}
	if x.opts.session != "" {
		q.Set("session", x.opts.session)
	}
	if x.opts.forKey != "" {
		q.Set("key", x.opts.forKey)
	}
	var r struct {
		management.RouteReply
		management.ReplyInfo
	}
	noAccount := func() bool {
		return len(r.Order) == 0 && len(r.Chain) == 0 && r.Virtual == "" &&
			!slices.ContainsFunc(r.LeftOut, func(l route.PlanLeftOut) bool { return l.Reason != route.MissNotOffered })
	}
	err := x.call(http.MethodGet, "/route", q, nil, &r, func() {
		if r.SafeMode {
			x.printf("%s\n", safeModeNotice)
			r.ProvidersOff = nil
		}
		if noAccount() {
			printProvidersOff(x, r.ProvidersOff)
			return
		}
		if r.SafeMode {
			x.printf("This preview shows the configured route only.\n\n")
		}
		printRoute(x, r.RouteReply)
	})
	if err != nil {
		return err
	}
	if noAccount() {
		return notFoundError{fmt.Sprintf("no account serves %s. See pluxy model list.", r.Model)}
	}
	return nil
}

func printRoute(x *invocation, r management.RouteReply) {
	if k := r.Key; k != nil && k.Ended {
		when := ""
		if k.EndsAt != nil && !k.EndsAt.Equal(time.Unix(0, 0)) {
			when = " on " + k.EndsAt.Local().Format(time.DateTime)
		}
		x.printf("the key %s ended%s, so pluxy refuses its requests\n\n", x.cell(cmp.Or(k.Label, k.ID)), when)
	}
	if r.Virtual != "" && len(r.Chain) == 0 {
		x.printf("%s is a virtual model: %s chooses the real model for each request when it arrives\n", x.cell(r.Model), x.cell(r.Virtual))
		printSession(x, r, routeNames(r))
		return
	}
	names := routeNames(r)
	chain := len(r.Chain) > 0
	switch {
	case r.Virtual != "" && r.Fallback:
		x.printf("%s is a virtual model: %s gave no model an account serves, or could not be asked now, so a request goes to its fallback model %s\n", x.cell(r.Model), x.cell(r.Virtual), x.cell(chainText(r.Chain)))
	case r.Virtual != "":
		x.printf("%s is a virtual model: asked now, %s would try %s\n", x.cell(r.Model), x.cell(r.Virtual), x.cell(chainText(r.Chain)))
	case chain:
		x.printf("chain %s: %s\n", x.cell(r.Model), x.cell(chainText(r.Chain)))
	}
	decided := r.DecidedBy != "" && len(r.Order) > 0
	switch {
	case decided && slices.ContainsFunc(r.Order, func(s route.PlanStep) bool { return s.Pick == r.DecidedBy }):
		x.printf("%s ordered the first group when asked now; it is asked again when the request arrives\n", x.cell(r.DecidedBy))
	case decided:
		x.printf("%s picks among the first group when the request arrives; without it pluxy uses this order\n", x.cell(r.DecidedBy))
	}
	if r.Pin != "" {
		x.printf("the request names account %s, so no other account is tried\n", x.cell(x.said(names, r.Pin)))
	}
	printSession(x, r, names)
	if chain || decided || r.Pin != "" || r.Session != "" {
		x.printf("\n")
	}
	if len(r.Order) == 0 {
		x.printf("no account would be tried for %s\n", x.cell(r.Model))
	} else {
		printRouteOrder(x, r.Order, r.Strategy, chain)
		if n := r.TriesAtMost; n > 0 {
			tries := "tries"
			if n == 1 {
				tries = "try"
			}
			x.printf("a request stops after %d %s (routing.max_attempts)\n", n, tries)
		}
		if r.Affinity && r.Session == "" {
			x.printf("a conversation already under way stays on its account\n")
		}
	}
	printRouteLeftOut(x, r, chain, names)
	printProvidersOff(x, r.ProvidersOff)
}

func routeNames(r management.RouteReply) map[string]string {
	var accounts []namedAccount
	for _, s := range r.Order {
		accounts = append(accounts, namedAccount{s.ID, s.Name, s.Provider})
	}
	for _, l := range r.LeftOut {
		accounts = append(accounts, namedAccount{l.ID, l.Name, l.Provider})
	}
	if p := r.SessionPin; p != nil {
		accounts = append(accounts, namedAccount{id: p.ID, name: p.Name})
	}
	if b := r.Bound; b != nil {
		accounts = append(accounts, namedAccount{id: b.ID, name: b.Name})
	}
	return distinctNames(accounts)
}

func printSession(x *invocation, r management.RouteReply, names map[string]string) {
	switch p := r.SessionPin; {
	case p == nil:
	case p.Applies:
		x.printf("session %s is pinned to %s until %s, so no other account is tried\n", x.cell(r.Session), x.cell(names[p.ID]), p.Expires.Local().Format(time.DateTime))
	default:
		why := "which does not serve " + x.cell(r.Model)
		if i := slices.IndexFunc(r.ProvidersOff, func(o route.ProviderOff) bool { return slices.Contains(o.Accounts, p.ID) }); i >= 0 {
			why = "whose provider is " + x.cell(cmp.Or(providerOffWords[r.ProvidersOff[i].State], r.ProvidersOff[i].State))
		}
		x.printf("session %s is pinned to %s, %s, so the pin does not apply to it\n", x.cell(r.Session), x.cell(names[p.ID]), why)
	}
	switch b := r.Bound; {
	case r.Session == "":
	case !r.Affinity:
		x.printf("session affinity is off, so session %s does not choose the account\n", x.cell(r.Session))
	case b == nil:
		x.printf("session %s is bound to no account for %s\n", x.cell(r.Session), x.cell(r.Model))
	case len(r.Chain) == 0 && r.Virtual != "":
		x.printf("session %s is bound to %s (%s) until %s\n", x.cell(r.Session), x.cell(names[b.ID]), x.cell(b.Model), b.Expires.Local().Format(time.DateTime))
	case len(r.Order) > 0 && r.Order[0].ID == b.ID:
		x.printf("session %s is bound to %s (%s) until %s, so it is tried first\n", x.cell(r.Session), x.cell(names[b.ID]), x.cell(b.Model), b.Expires.Local().Format(time.DateTime))
	default:
		x.printf("session %s is bound to %s (%s) until %s, which cannot take the request now\n", x.cell(r.Session), x.cell(names[b.ID]), x.cell(b.Model), b.Expires.Local().Format(time.DateTime))
	}
}

func stepRow(chain bool, step int, cells ...string) []string {
	if !chain {
		return cells
	}
	return append([]string{strconv.Itoa(step)}, cells...)
}

func routeHead(chain bool, cells ...string) []string {
	if !chain {
		return cells
	}
	return append([]string{"STEP"}, cells...)
}

func printRouteOrder(x *invocation, order []route.PlanStep, strategy string, chain bool) {
	if x.screen().drawn() {
		drawRouteOrder(x, order, strategy, chain)
		return
	}
	ranked := slices.ContainsFunc(order, func(s route.PlanStep) bool { return s.Rank != nil })
	noted := slices.ContainsFunc(order, func(s route.PlanStep) bool { return s.Check || s.Extension != nil })
	head := routeHead(chain, "TRY", "NAME", "PROVIDER", "MODEL", "WHY", "QUOTA")
	if ranked {
		head = append(head, "RESET")
	}
	if noted {
		head = append(head, "NOTE")
	}
	rows := [][]string{head}
	for i, s := range order {
		cells := stepRow(chain, s.Step, strconv.Itoa(i+1), cmp.Or(s.Name, s.ID), s.Provider, routeModel(s),
			dash(pickText(order, s, strategy)), routeQuota(s.Quota))
		if ranked {
			cells = append(cells, routeReset(s))
		}
		if noted {
			cells = append(cells, routeNote(s))
		}
		rows = append(rows, cells)
	}
	x.table(rows)
}

func pickText(order []route.PlanStep, s route.PlanStep, strategy string) string {
	group := 0
	for _, o := range order {
		if o.Step == s.Step && o.Priority == s.Priority {
			group++
		}
	}
	if s.Pick == route.WhyOnlyFree && group > 1 && pickWords[strategy] != "" {
		return pickWords[strategy]
	}
	return cmp.Or(pickWords[s.Pick], s.Pick)
}

func routeModel(s route.PlanStep) string {
	if s.Via == nil {
		return s.Model
	}
	var how []string
	switch s.Via.Alias {
	case "":
	case s.Model:
		how = append(how, "alias")
	default:
		how = append(how, "alias of "+s.Via.Alias)
	}
	if s.Via.Prefix != "" {
		how = append(how, "via prefix "+s.Via.Prefix+"/")
	}
	if len(how) == 0 {
		return s.Model
	}
	return s.Model + " (" + strings.Join(how, ", ") + ")"
}

func routeQuota(q *route.PlanQuota) string {
	if q == nil {
		return "-"
	}
	left := strconv.Itoa(accountview.WholeLeft(q.LeftPercent)) + "%"
	if q.Label == "" {
		return left + " left"
	}
	return left + " of " + q.Label + " left"
}

func routeReset(s route.PlanStep) string {
	switch {
	case s.Rank != nil && s.Rank.FullUntil != nil:
		return "used up until " + s.Rank.FullUntil.Local().Format(time.DateTime)
	case s.Quota != nil && s.Quota.ResetsAt != nil:
		return s.Quota.ResetsAt.Local().Format("2006-01-02 15:04")
	}
	return "none known"
}

func routeNote(s route.PlanStep) string {
	var notes []string
	if s.Check {
		notes = append(notes, "on trial")
	}
	if e := s.Extension; e != nil {
		note := "provider " + e.State
		if e.Until != nil {
			note += " until " + e.Until.Local().Format(time.DateTime)
		}
		notes = append(notes, note+": tries it and moves on")
	}
	return dash(strings.Join(notes, "; "))
}

func printRouteLeftOut(x *invocation, r management.RouteReply, chain bool, names map[string]string) {
	if len(r.LeftOut) == 0 {
		return
	}
	drawn := x.screen().drawn()
	if !drawn {
		x.printf("\nleft out:\n")
	}
	rows := [][]string{routeHead(chain, "NAME", "PROVIDER", "REASON", "UNTIL", "DETAIL")}
	var notOffering []string
	for _, l := range r.LeftOut {
		if l.Reason == route.MissNotOffered {
			notOffering = append(notOffering, names[l.ID])
			continue
		}
		until := "-"
		if l.Until != nil {
			until = l.Until.Local().Format(time.DateTime)
		}
		rows = append(rows, stepRow(chain, l.Step, cmp.Or(l.Name, l.ID), dash(l.Provider), leftOutWord(l), until, dash(l.Why)))
	}
	if drawn {
		drawRouteLeftOut(x, r.LeftOut, chain)
	} else if len(rows) > 1 {
		x.table(rows)
	}
	if len(notOffering) == 0 {
		return
	}
	model := x.cell(r.Model)
	if chain {
		model = "a model of chain " + model
	}
	for i := range notOffering {
		notOffering[i] = x.cell(notOffering[i])
	}
	switch n := len(notOffering); {
	case n == 1:
		x.printf("%s does not offer %s\n", notOffering[0], model)
	case n <= 3:
		x.printf("%s and %s do not offer %s\n", strings.Join(notOffering[:n-1], ", "), notOffering[n-1], model)
	default:
		x.printf("%d accounts do not offer %s\n", n, model)
	}
}

func printProvidersOff(x *invocation, off []route.ProviderOff) {
	if len(off) > 0 {
		x.printf("\n")
	}
	for _, p := range off {
		accounts := "accounts of %s are"
		if len(p.Accounts) == 1 {
			accounts = "account of %s is"
		}
		x.printf("%d "+accounts+" not considered: the provider is %s\n", len(p.Accounts), x.cell(p.Provider), x.cell(cmp.Or(providerOffWords[p.State], p.State)))
	}
}
