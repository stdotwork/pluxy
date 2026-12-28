package main

import (
	"cmp"
	"flag"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/management"
)

func init() {
	off := accountSwitch("disable", true, "")
	commands = append(commands,
		command{words: "on", args: []string{"account"}, routes: []string{"PATCH /accounts/{id}"}, summary: "turn an account on, so requests can use it",
			run: runOn},
		command{words: "off", args: []string{"account"}, routes: off.routes, flags: off.flags, summary: "turn an account off, so no request uses it; --until turns it on again by itself",
			run: runOff},
		command{words: "use", args: []string{"account"}, optional: true, routes: []string{"GET /accounts", "PATCH /accounts/{id}"},
			summary: "use an account before its provider's others; with no account, show the order they are used in",
			run:     runUse},
		command{words: "refresh", args: []string{"account"}, optional: true, routes: []string{"GET /accounts", "GET /accounts/{id}/quota"},
			summary: "ask the providers what is left on every account now, or on one",
			run:     runRefresh},
		command{words: "start", startsCore: true, summary: "start pluxy in the background",
			flags: func(fs *flag.FlagSet, o *opts) {
				fs.StringVar(&o.start, "as", "", "`service` starts it again after a crash or a restart of the computer, `process` runs it until the computer restarts (default: service where one can run)")
			},
			run: runStart},
	)
}

func runOn(x *invocation) error {
	off := false
	var r management.AccountReply
	return x.call(http.MethodPatch, accountPath(x.args[0]), nil, management.AccountPatch{Disabled: &off}, &r, func() {
		x.printf("%s is on. Requests can use it.\n", x.cell(shownName(r.Account)))
	})
}

func runOff(x *invocation) error {
	off := true
	patch := management.AccountPatch{Disabled: &off}
	if x.opts.until != "" {
		until, err := x.offUntil(x.opts.until, time.Now())
		if err != nil {
			return err
		}
		patch.DisabledUntil = &until
	}
	said := cmp.Or(x.calledAs, x.args[0])
	var r management.AccountReply
	return x.call(http.MethodPatch, accountPath(x.args[0]), nil, patch, &r, func() {
		if t := r.Account.DisabledUntil; t != nil {
			x.printf("%s is off until %s. It comes back by itself, or now with: pluxy on %s\n", x.cell(shownName(r.Account)), clock(*t, time.Now()), quoteArg(said))
			return
		}
		x.printf("%s is off. No request uses it until: pluxy on %s\n", x.cell(shownName(r.Account)), quoteArg(said))
	})
}

func runStart(x *invocation) error {
	if how := x.opts.start; how != "" && how != startService && how != startProcess {
		return usageError{fmt.Sprintf("--as %q must be %s or %s", how, startService, startProcess)}
	}
	cause := x.notRunning
	if cause == nil {
		_, err := x.client.Status(x.ctx)
		if !x.coreDown(err) {
			if err != nil {
				return err
			}
			if x.json {
				return x.emit("{\"url\":%s,\"already_running\":true}\n", strconv.Quote(x.client.URL))
			}
			x.printf("pluxy already runs at %s.\n", x.cell(x.client.URL))
			return nil
		}
		cause = err
	}
	p, err := x.planStart(cause)
	if err != nil {
		return err
	}
	st, err := x.startCore(p)
	if err != nil {
		return err
	}
	if x.json {
		return x.emit("{\"url\":%s,\"already_running\":false}\n", strconv.Quote(st.URL))
	}
	x.sayStarted(st)
	var r management.AccountsReply
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/accounts", nil, nil, &r); err == nil && len(r.Accounts) > 0 {
		x.printf("It has %s. pluxy shows what is going on.\n", countOf(len(r.Accounts), "account", "accounts"))
		return nil
	}
	x.printf("Next: pluxy setup adds accounts and connects your coding tools.\n")
	return nil
}

func (x *invocation) findAccount(said string) (management.Account, []management.Account, error) {
	var r management.AccountsReply
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/accounts", nil, nil, &r); err != nil {
		return management.Account{}, nil, err
	}
	all := namedAccounts(r.Accounts)
	switch found := matching(all, said); len(found) {
	case 0:
		missing := &management.APIError{Status: http.StatusNotFound, Code: "not_found", Message: fmt.Sprintf("no account %q", said)}
		if near := nearest(all, said); near != "" {
			return management.Account{}, r.Accounts, withNextStep{missing, "did you mean " + near + "? pluxy account list shows them all"}
		}
		return management.Account{}, r.Accounts, withNextStep{missing, "pluxy account list shows the accounts"}
	case 1:
		i := slices.IndexFunc(r.Accounts, func(a management.Account) bool { return a.ID == found[0].id })
		return r.Accounts[i], r.Accounts, nil
	default:
		return management.Account{}, r.Accounts, ambiguous(said, "accounts", found, quoteArg)
	}
}

const useAhead = 10

func runUse(x *invocation) error {
	if len(x.args) == 0 {
		var r accountsResponse
		return x.call(http.MethodGet, "/accounts", nil, nil, &r, func() { printUseOrder(x, r) })
	}
	a, all, err := x.findAccount(x.args[0])
	if err != nil {
		return err
	}
	name := handle(namedAccounts(all), a.ID)
	if a.Disabled {
		return changeRefused{fmt.Sprintf("%s is off: turn it on first with pluxy on %s", shownName(a), quoteArg(name))}
	}
	if a.QuotaOnly {
		return changeRefused{fmt.Sprintf("%s only shows its limits: pluxy account set %s quota_only=false lets requests use it", shownName(a), quoteArg(name))}
	}
	var others []management.Account
	top, tied := a.Priority, false
	for _, o := range all {
		if o.ID != a.ID && o.Extension == a.Extension && o.Kind == a.Kind && !o.QuotaOnly {
			others = append(others, o)
			if o.Priority >= top {
				top, tied = o.Priority, true
			}
		}
	}
	ahead := a.Priority
	if tied {
		if top == math.MaxInt {
			return changeRefused{"another account already has the maximum priority. Lower its priority first"}
		}
		ahead = min(top, math.MaxInt-useAhead) + useAhead
	}
	var changed management.AccountReply
	return x.call(http.MethodPatch, accountPath(a.ID), nil, map[string]int{"priority": ahead}, &changed, func() {
		provider := providerTitle(a.Extension)
		x.printf("%s now goes first for %s.\n", x.cell(shownName(a)), x.cell(provider))
		var next []string
		for _, o := range others {
			if !o.Disabled {
				next = append(next, x.cell(shownName(o)))
			}
		}
		if len(next) > 0 {
			slices.Sort(next)
			x.printf("%s take over when it is used up. Conversations under way stay where they are.\n", joinNames(next))
		}
		if _, state := accountState(a, time.Now()); a.Health.State != management.HealthOK && a.Health.State != "" {
			x.printf("It cannot take requests yet: %s.\n", x.cell(state))
		}
		if ahead != a.Priority {
			x.printf("To undo: pluxy account set %s priority=%d\n", quoteArg(name), a.Priority)
		}
	})
}

func printUseOrder(x *invocation, r accountsResponse) {
	accounts := r.Accounts
	if len(accounts) == 0 {
		x.printf("There are no accounts yet. Add one with: pluxy setup\n")
		return
	}
	o := overview{at: time.Now()}
	o.status.SafeMode = r.SafeMode
	slices.SortStableFunc(accounts, func(a, b management.Account) int {
		return cmp.Or(cmp.Compare(providerTitle(a.Extension), providerTitle(b.Extension)), cmp.Compare(b.Kind, a.Kind), cmp.Compare(b.Priority, a.Priority), cmp.Compare(shownName(a), shownName(b)))
	})
	names := namedAccounts(accounts)
	s := x.screen()
	rows := [][]line{}
	place, priority, group := 0, 0, ""
	for _, a := range accounts {
		if g := a.Extension + " " + a.Kind; g != group {
			group, place = g, 0
			rows = append(rows, []line{{swatch(slotOf("provider", a.Extension), "● "), {text: providerTitle(a.Extension), tone: strong}, {text: "  " + groupWords(a), tone: quiet}}})
		}
		var order line
		if !a.Disabled && !a.QuotaOnly {
			if place == 0 || priority != a.Priority {
				place++
				priority = a.Priority
			}
			order = toned(quiet, "  "+strconv.Itoa(place))
		}
		t, state := o.accountState(a)
		rows = append(rows, []line{order, text(shownName(a)), toned(t, state), toned(quiet, "pluxy use "+quoteArg(handle(names, a.ID)))})
	}
	x.grid([]column{{}, {min: 10, wraps: true}, {}, {drop: 1}}, rows)
	if r.SafeMode {
		x.printf("%s\n", safeModeNotice)
		return
	}
	x.printf("%s\n", s.render(toned(quiet, "Accounts with the same number share the requests.")))
}

func groupWords(a management.Account) string {
	switch a.Kind {
	case "api_key":
		return "API keys"
	case "oauth":
		return "subscriptions"
	case "service_account":
		return "service accounts"
	}
	return strings.ReplaceAll(cmp.Or(a.Kind, "accounts"), "_", " ")
}

func runRefresh(x *invocation) error {
	var accounts []management.Account
	if len(x.args) == 1 {
		a, _, err := x.findAccount(x.args[0])
		if err != nil {
			return err
		}
		accounts = []management.Account{a}
	} else {
		var r management.AccountsReply
		if _, err := x.client.Call(x.ctx, http.MethodGet, "/accounts", nil, nil, &r); err != nil {
			return err
		}
		accounts = r.Accounts
	}
	_, failed := x.readLimits(accounts)
	if x.json {
		return x.call(http.MethodGet, "/accounts", nil, nil, nil, nil)
	}
	o, err := x.loadOverview(time.Now())
	if err != nil {
		return err
	}
	if len(x.args) == 1 {
		o.accounts = slices.DeleteFunc(o.accounts, func(a management.Account) bool { return a.ID != accounts[0].ID })
	}
	s := x.screen()
	for _, l := range o.accountLines(s.width, "") {
		x.printf("%s\n", strings.TrimRight(s.render(l), " "))
	}
	if len(failed) > 0 {
		x.eprintf("No answer for %s, so what you see is the last reading.\n", x.errCell(joinNames(failed)))
	}
	return nil
}
