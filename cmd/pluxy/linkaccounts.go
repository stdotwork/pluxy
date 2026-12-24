package main

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/management"
)

const howToGive = "pluxy account set <id> only_here=false"

var (
	giveWait = 30 * time.Second
	givePoll = 200 * time.Millisecond
)

type afterLinkError struct{ err error }

func (e afterLinkError) Error() string { return e.err.Error() }

func (e afterLinkError) Unwrap() error { return e.err }

type accountsStayed struct {
	changeRefused
	summary string
}

func (e accountsStayed) Unwrap() error { return e.changeRefused }

func (e accountsStayed) humanText() string { return e.summary }

type outcome int

const (
	atHome outcome = iota
	onItsWay
	staysHere
)

type givenAccount struct {
	name    string
	outcome outcome
	why     string
}

func (x *invocation) showLink(body []byte) error {
	if !x.json {
		return nil
	}
	return x.writeBody(body)
}

func (x *invocation) settleAccounts(s management.LinkStatus, body []byte) error {
	give, err := x.accountsToGive(s.AccountsHere)
	if err != nil {
		return afterLinkError{err}
	}
	if len(give) == 0 {
		if x.opts.moveAccounts == "all" {
			x.eprintf("this computer has no account of its own to give\n")
		}
		return x.showLink(body)
	}
	if !x.json {
		x.eprintf("giving %s to your home…\n", joinNames(accountsNamed(x.errCell, give)))
	}
	given, body, err := x.sendHome(give, s.AccountsHere)
	if x.ctx.Err() != nil {
		return afterLinkError{errors.New("stopped waiting: this pluxy is linked, and pluxy link status shows the accounts that are still here")}
	}
	if err != nil {
		return afterLinkError{fmt.Errorf("this pluxy is linked, but which accounts went to your home is not known: %w", err)}
	}
	if err := x.showLink(body); err != nil {
		return err
	}
	if err := x.sayGiven(given); err != nil {
		return afterLinkError{err}
	}
	return nil
}

func (x *invocation) sendHome(give, held []management.AccountHere) ([]givenAccount, []byte, error) {
	refused := map[string]string{}
	for _, a := range give {
		if _, own := accountHere(held, a.ID); !own || a.Going {
			continue
		}
		only := false
		if _, err := x.client.Call(x.ctx, http.MethodPatch, accountPath(a.ID), nil, management.AccountPatch{OnlyHere: &only}, nil); err != nil {
			refused[a.ID] = err.Error()
		}
	}
	for deadline := time.Now().Add(giveWait); ; {
		var s management.LinkStatus
		body, err := x.client.Call(x.ctx, http.MethodGet, "/link", nil, nil, &s)
		if err != nil {
			return nil, nil, err
		}
		given := make([]givenAccount, 0, len(give))
		for _, a := range give {
			given = append(given, outcomeOf(a, s, refused[a.ID]))
		}
		if time.Now().After(deadline) || !slices.ContainsFunc(given, func(g givenAccount) bool { return g.outcome == onItsWay }) {
			return given, body, nil
		}
		select {
		case <-x.ctx.Done():
			return nil, nil, x.ctx.Err()
		case <-time.After(givePoll):
		}
	}
}

func outcomeOf(a management.AccountHere, s management.LinkStatus, refused string) givenAccount {
	g := givenAccount{name: accountShown(a.ID, a.Name)}
	now, held := accountHere(s.AccountsHere, a.ID)
	switch {
	case s.State != management.LinkLinked:
		g.outcome, g.why = staysHere, "the link to your home ended meanwhile"
	case !held:
		g.outcome = atHome
	case refused != "":
		g.outcome, g.why = staysHere, refused
	case now.OnlyHere:
		g.outcome, g.why = staysHere, "it was set to stay here meanwhile"
	case now.Going || s.Connection != management.ConnectionOnline:
		g.outcome, g.why = onItsWay, now.NotMoved
	default:
		g.outcome, g.why = staysHere, now.NotMoved
	}
	return g
}

func (x *invocation) sayGiven(given []givenAccount) error {
	var home, stay, going, details []string
	for _, g := range given {
		detail := ""
		switch g.outcome {
		case atHome:
			home = append(home, x.cell(g.name))
			continue
		case onItsWay:
			going = append(going, g.name)
			detail = "account " + g.name + " is still on its way: " + g.why
		case staysHere:
			stay = append(stay, g.name)
			detail = "account " + g.name + " stays on this computer: " + g.why
		}
		details = append(details, detail)
		if !x.json {
			x.eprintf("%s\n", x.errCell(detail))
		}
	}
	if len(home) > 0 && !x.json {
		what := "this account"
		if len(home) > 1 {
			what = "these accounts"
		}
		x.printf("your home has %s now: %s\n", what, joinNames(home))
	}
	switch {
	case len(stay) > 0:
		summary := fmt.Sprintf("this pluxy is linked, but %s did not go to your home: pluxy account move-to-home <id> tries one again now, and pluxy link status shows what is still here", countOf(len(stay), "account", "accounts"))
		return accountsStayed{changeRefused{summary + ": " + strings.Join(details, "; ")}, summary}
	case len(going) > 0:
		return waitingError{fmt.Sprintf("this pluxy is linked, and your home has not confirmed %s yet: pluxy link status shows what is still here", joinNames(going))}
	}
	return nil
}

func checkMoveAccounts(x *invocation) error {
	want := x.opts.moveAccounts
	if want == "" || want == "none" {
		return nil
	}
	if x.opts.noWait {
		return usageError{"--move-accounts needs the link to be answered, which --no-wait does not wait for: once linked, run pluxy account set <id> only_here=false for each account to give to the home"}
	}
	if want == "all" {
		return nil
	}
	var r management.AccountsReply
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/accounts", nil, nil, &r); err != nil {
		return err
	}
	for _, id := range strings.Split(want, ",") {
		if !slices.ContainsFunc(r.Accounts, func(a management.Account) bool { return a.ID == id && (a.Source == "login" || a.Source == "home") }) {
			return usageError{fmt.Sprintf("--move-accounts names %q, which is not an account signed in on this computer: give all, none or IDs pluxy account list shows, as in id,id", id)}
		}
	}
	return nil
}

func (x *invocation) accountsToGive(held []management.AccountHere) ([]management.AccountHere, error) {
	here := slices.DeleteFunc(slices.Clone(held), func(a management.AccountHere) bool { return !a.OnlyHere })
	want := x.opts.moveAccounts
	switch {
	case want == "none":
		return nil, nil
	case want == "all":
		return held, nil
	case want != "":
		return accountsWithIDs(held, strings.Split(want, ",")), nil
	case len(here) == 0:
		return nil, nil
	case !x.prompts():
		x.sayAccountsStay(here)
		return nil, nil
	}
	x.eprintf("this computer already has accounts of its own:\n")
	for i, name := range accountsNamed(x.errCell, here) {
		x.eprintf("  %d. %s\n", i+1, name)
	}
	x.eprintf("your home can take them: it then renews them and lends them to this computer and your others\n")
	for {
		a, err := x.asker()("Which ones? [all, none, or numbers such as 1,3] (none): ")
		if x.ctx.Err() != nil {
			return nil, errors.New("stopped: this pluxy is linked, and its accounts stay on this computer: " + howToGive + " gives one to your home")
		}
		if err != nil {
			x.sayAccountsStay(here)
			return nil, nil
		}
		if picked, ok := pickAccounts(a, here); ok {
			return picked, nil
		}
		x.eprintf("Answer all, none, or numbers from 1 to %d.\n", len(here))
	}
}

func (x *invocation) sayAccountsStay(here []management.AccountHere) {
	x.eprintf("%s only: %s. To give one to your home, which lends it to your other computers, run: %s\n",
		countOf(len(here), "account stays on this computer", "accounts stay on this computer"), joinNames(accountsNamed(x.errCell, here)), howToGive)
}

func accountsWithIDs(held []management.AccountHere, ids []string) []management.AccountHere {
	var out []management.AccountHere
	for _, id := range ids {
		if _, twice := accountHere(out, id); twice {
			continue
		}
		a, ok := accountHere(held, id)
		if !ok {
			a = management.AccountHere{ID: id}
		}
		out = append(out, a)
	}
	return out
}

func accountHere(list []management.AccountHere, id string) (management.AccountHere, bool) {
	i := slices.IndexFunc(list, func(a management.AccountHere) bool { return a.ID == id })
	if i < 0 {
		return management.AccountHere{}, false
	}
	return list[i], true
}

func pickAccounts(answer string, from []management.AccountHere) ([]management.AccountHere, bool) {
	switch strings.ToLower(answer) {
	case "", "none", "no", "n":
		return nil, true
	case "all", "yes", "y":
		return from, true
	}
	picked := map[int]bool{}
	for _, word := range strings.FieldsFunc(answer, func(r rune) bool { return r == ',' || r == ' ' }) {
		n, err := strconv.Atoi(word)
		if err != nil || n < 1 || n > len(from) {
			return nil, false
		}
		picked[n-1] = true
	}
	var out []management.AccountHere
	for i, a := range from {
		if picked[i] {
			out = append(out, a)
		}
	}
	return out, true
}

func accountsNamed(show func(string) string, list []management.AccountHere) []string {
	var out []string
	for _, a := range list {
		out = append(out, show(accountShown(a.ID, a.Name)))
	}
	return out
}
