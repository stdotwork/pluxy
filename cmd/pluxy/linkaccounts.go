package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/management"
)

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
	unconfirmed outcome = iota
	onItsWay
	staysHere
	atHome
)

const onItsWayWhy = "it is on its way to your home"

type ownAccounts struct {
	here     []management.AccountHere
	older    bool
	inStatus bool
	retries  bool
	disabled map[string]bool
}

func (o ownAccounts) howToGive() string {
	if o.older {
		return "pluxy account move-to-home <id>"
	}
	return "pluxy account set <id> only_here=false"
}

func (o ownAccounts) howToRetry() string {
	if o.older || o.retries {
		return o.howToGive()
	}
	return "pluxy link <home> --move-accounts <id>"
}

func (o ownAccounts) whereListed() string {
	if o.inStatus {
		return "pluxy link status"
	}
	return "pluxy account list"
}

type accountsSeen struct {
	link   management.LinkStatus
	body   []byte
	own    []management.AccountHere
	broken map[string]string
	lent   map[string]bool
	took   map[string]bool
}

type givenAccount struct {
	name    string
	outcome outcome
	why     string
	settled bool
}

func (x *invocation) showLink(body []byte) error {
	if !x.json {
		return nil
	}
	return x.writeBody(body)
}

func (x *invocation) settleAccounts(s management.LinkStatus, body []byte) error {
	if x.opts.moveAccounts == "none" {
		return x.showLink(body)
	}
	own, err := x.ownAccounts(s)
	if err != nil && x.opts.moveAccounts == "" && x.ctx.Err() == nil {
		x.eprintf("warning: which accounts are only on this computer is not known: %s\n", x.errCell(err.Error()))
		return x.showLink(body)
	}
	if err != nil {
		return afterLinkError{fmt.Errorf("this pluxy is linked, but its accounts cannot be read: %w", err)}
	}
	give, err := x.accountsToGive(own)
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
	send := x.sendHome
	if own.older {
		send = x.moveOnOlderCore
	}
	given, body, err := send(give, own)
	if x.ctx.Err() != nil {
		return afterLinkError{errors.New("stopped waiting: this pluxy is linked, and " + own.whereListed() + " shows the accounts that are still here")}
	}
	if err != nil {
		return afterLinkError{fmt.Errorf("this pluxy is linked, but which accounts went to your home is not known: %w", err)}
	}
	if err := x.showLink(body); err != nil {
		return err
	}
	if err := x.sayGiven(given, own); err != nil {
		return afterLinkError{err}
	}
	return nil
}

func (x *invocation) ownAccounts(s management.LinkStatus) (ownAccounts, error) {
	accounts, err := x.client.Accounts(x.ctx)
	if err != nil {
		return ownAccounts{}, err
	}
	own := ownAccounts{here: seenAccounts(s, accounts).own, inStatus: len(s.AccountsHere) > 0, retries: saysGoing(s), disabled: map[string]bool{}}
	for _, a := range accounts {
		own.disabled[a.ID] = a.Disabled
		if !own.inStatus && ownSignIn(a) && a.OnlyHere == nil && a.Moving == nil {
			own.older = true
		}
	}
	return own, nil
}

func (x *invocation) lookAtAccounts() (accountsSeen, error) {
	accounts, err := x.client.Accounts(x.ctx)
	if err != nil {
		return accountsSeen{}, err
	}
	var s management.LinkStatus
	body, err := x.client.Call(x.ctx, http.MethodGet, "/link", nil, nil, &s)
	if err != nil {
		return accountsSeen{}, err
	}
	seen := seenAccounts(s, accounts)
	seen.body = body
	return seen, nil
}

func seenAccounts(s management.LinkStatus, accounts []management.Account) accountsSeen {
	seen := accountsSeen{link: s, own: s.AccountsHere, broken: map[string]string{}, lent: map[string]bool{}, took: map[string]bool{}}
	if !saysGoing(s) {
		seen.own = nil
	}
	for _, a := range accounts {
		switch {
		case a.Source == "home":
			seen.lent[a.ID] = true
		case a.Health.State == management.HealthBroken:
			seen.broken[a.ID] = a.Health.Why
		case ownSignIn(a) && !saysGoing(s):
			seen.own = append(seen.own, heldHere(a))
		}
	}
	for _, id := range s.AccountsMoved {
		seen.took[id] = true
		seen.own = slices.DeleteFunc(slices.Clone(seen.own), func(a management.AccountHere) bool { return a.ID == id })
	}
	return seen
}

func saysGoing(s management.LinkStatus) bool {
	return len(s.AccountsHere) > 0 && s.AccountsHere[0].Going != nil
}

func ownSignIn(a management.Account) bool {
	return a.Source == "login" && a.Health.State != management.HealthBroken
}

func heldHere(a management.Account) management.AccountHere {
	going := a.Moving != nil || strings.HasPrefix(a.NotMoved, onItsWayWhy)
	h := management.AccountHere{ID: a.ID, Name: a.Name, OnlyHere: a.Moving == nil && (a.OnlyHere == nil || *a.OnlyHere), Going: &going, NotMoved: a.NotMoved}
	if a.Moving != nil {
		h.NotMoved = "it was sent to your home, which has not confirmed it yet; this pluxy does not renew it until then"
	}
	if strings.HasSuffix(h.NotMoved, "…") {
		h.NotMoved += " (this pluxy cuts the reason short: update it to read all of it)"
	}
	return h
}

func (x *invocation) olderCoreLinked(err error) error {
	var refused *management.APIError
	if x.opts.moveAccounts == "" || x.opts.moveAccounts == "none" || !errors.As(err, &refused) || refused.Status != http.StatusConflict {
		return err
	}
	var s management.LinkStatus
	if _, failed := x.client.Call(x.ctx, http.MethodGet, "/link", nil, nil, &s); failed != nil || s.State != management.LinkLinked {
		return err
	}
	own, failed := x.ownAccounts(s)
	if failed != nil || !own.older {
		return err
	}
	return withNextStep{err, "or keep the link and run " + own.howToGive() + " for each account to give to the home this pluxy is linked to"}
}

func (x *invocation) moveOnOlderCore(give []management.AccountHere, own ownAccounts) ([]givenAccount, []byte, error) {
	if err := x.untilOnline(); err != nil {
		return nil, nil, err
	}
	answered, lost, noRoute := map[string]givenAccount{}, map[string]error{}, map[string]string{}
	for _, a := range give {
		if now, held := accountHere(own.here, a.ID); !held || *now.Going {
			continue
		}
		g := givenAccount{name: accountShown(a.ID, a.Name)}
		if own.disabled[a.ID] {
			g.outcome, g.why = staysHere, fmt.Sprintf("it is turned off here: turn it on (pluxy account enable %s), then run pluxy account move-to-home %s", a.ID, a.ID)
			answered[a.ID] = g
			continue
		}
		_, err := x.client.Call(x.ctx, http.MethodPost, accountPath(a.ID)+"/move-to-home", nil, nil, nil)
		var refused *management.APIError
		switch {
		case err == nil:
			g.outcome = atHome
		case !errors.As(err, &refused):
			lost[a.ID] = err
			continue
		case refused.Code == "move_pending":
			g.outcome, g.why = onItsWay, refused.Message
		case refused.Status == http.StatusNotFound || refused.Status == http.StatusMethodNotAllowed:
			lost[a.ID], noRoute[a.ID] = err, fmt.Sprintf("the pluxy at %s is older than giving accounts to a home: update it (it says: %s)", x.target.url, refused.Message)
			continue
		default:
			g.outcome, g.why = staysHere, refused.Message
		}
		answered[a.ID] = g
	}
	seen, err := x.lookAtAccounts()
	if err != nil {
		return nil, nil, err
	}
	given := make([]givenAccount, 0, len(give))
	for _, a := range give {
		g, ok := answered[a.ID]
		if !ok {
			g = outcomeOf(a, seen, lost[a.ID])
		}
		if why := noRoute[a.ID]; why != "" && g.outcome == staysHere {
			g.why = why
		}
		given = append(given, g)
	}
	return given, seen.body, nil
}

func (x *invocation) untilOnline() error {
	for deadline := time.Now().Add(giveWait); ; {
		var s management.LinkStatus
		if _, err := x.client.Call(x.ctx, http.MethodGet, "/link", nil, nil, &s); err != nil {
			return err
		}
		if s.Connection == management.ConnectionOnline || s.State != management.LinkLinked || time.Now().After(deadline) {
			return nil
		}
		select {
		case <-x.ctx.Done():
			return x.ctx.Err()
		case <-time.After(givePoll):
		}
	}
}

func (x *invocation) sendHome(give []management.AccountHere, own ownAccounts) ([]givenAccount, []byte, error) {
	failed := map[string]error{}
	for _, a := range give {
		if now, held := accountHere(own.here, a.ID); held {
			failed[a.ID] = x.askToSend(now, own)
		}
	}
	confirmed := map[string]bool{}
	for deadline := time.Now().Add(giveWait); ; {
		seen, err := x.lookAtAccounts()
		if err != nil {
			return nil, nil, err
		}
		given := make([]givenAccount, 0, len(give))
		for _, a := range give {
			if confirmed[a.ID] {
				given = append(given, givenAccount{name: accountShown(a.ID, a.Name), outcome: atHome, settled: true})
				continue
			}
			if _, held := accountHere(own.here, a.ID); !held {
				delete(seen.took, a.ID)
			}
			g := outcomeOf(a, seen, failed[a.ID])
			confirmed[a.ID] = g.outcome == atHome
			given = append(given, g)
		}
		if time.Now().After(deadline) || !slices.ContainsFunc(given, func(g givenAccount) bool { return !g.settled }) {
			return given, seen.body, nil
		}
		select {
		case <-x.ctx.Done():
			return nil, nil, x.ctx.Err()
		case <-time.After(givePoll):
		}
	}
}

func (x *invocation) askToSend(a management.AccountHere, own ownAccounts) error {
	set := func(ctx context.Context, only bool) error {
		_, err := x.client.Call(ctx, http.MethodPatch, accountPath(a.ID), nil, management.AccountPatch{OnlyHere: &only}, nil)
		return err
	}
	ctx := x.ctx
	if ignoresARepeat := !own.retries && !a.OnlyHere && !*a.Going; ignoresARepeat {
		_ = set(ctx, true)
		ctx = context.WithoutCancel(ctx)
	}
	return set(ctx, false)
}

func outcomeOf(a management.AccountHere, seen accountsSeen, failed error) givenAccount {
	g := givenAccount{name: accountShown(a.ID, a.Name), settled: true}
	var refused *management.APIError
	errors.As(failed, &refused)
	now, held := accountHere(seen.own, a.ID)
	broken, unread := seen.broken[a.ID]
	linked := seen.link.State == management.LinkLinked
	switch {
	case !held && (seen.lent[a.ID] || seen.took[a.ID]):
		g.outcome = atHome
	case unread:
		g.outcome, g.why = staysHere, "it cannot be read here: "+broken
	case !held:
		g.outcome, g.why = unconfirmed, "it is no longer on this computer, and your home has not confirmed that it has it"
		g.settled = !linked || refused != nil && refused.Status == http.StatusNotFound
	case !linked && *now.Going:
		g.outcome, g.why = unconfirmed, "the link ended before your home confirmed that it has it"
	case !linked:
		g.outcome, g.why = staysHere, "the link to your home ended meanwhile"
	case *now.Going:
		g.outcome, g.why, g.settled = onItsWay, now.NotMoved, false
	case refused != nil:
		g.outcome, g.why = staysHere, refused.Error()
	case now.OnlyHere && failed != nil:
		g.outcome, g.why = staysHere, "asking this pluxy to give it failed: "+failed.Error()
	case now.OnlyHere:
		g.outcome, g.why = staysHere, "it was set to stay here meanwhile"
	case seen.link.Connection != management.ConnectionOnline:
		g.outcome, g.why, g.settled = onItsWay, now.NotMoved, false
	default:
		g.outcome, g.why = staysHere, now.NotMoved
	}
	return g
}

func (x *invocation) sayGiven(given []givenAccount, own ownAccounts) error {
	var home, stay, waiting, details []string
	elsewhere := ""
	for _, g := range given {
		detail := ""
		switch g.outcome {
		case atHome:
			home = append(home, x.cell(g.name))
			continue
		case onItsWay:
			waiting = append(waiting, g.name)
			detail = "account " + g.name + " is still on its way: " + g.why
		case staysHere:
			stay = append(stay, g.name)
			detail = "account " + g.name + " stays on this computer: " + g.why
		case unconfirmed:
			waiting = append(waiting, g.name)
			detail = "whether your home has account " + g.name + " is not known: " + g.why
			elsewhere = ", and the same command on the home shows what it has"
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
	where := own.whereListed()
	if elsewhere != "" {
		where = "pluxy account list"
	}
	switch {
	case len(stay) > 0:
		summary := fmt.Sprintf("this pluxy is linked, but %s did not go to your home: once the cause is fixed, %s tries again at once, and %s shows what is still here", countOf(len(stay), "account", "accounts"), own.howToRetry(), where)
		return accountsStayed{changeRefused{summary + ": " + strings.Join(details, "; ")}, summary}
	case len(waiting) > 0:
		return waitingError{fmt.Sprintf("this pluxy is linked, and your home has not confirmed %s yet: %s shows what is still here%s", joinNames(waiting), where, elsewhere)}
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

func (x *invocation) accountsToGive(own ownAccounts) ([]management.AccountHere, error) {
	here := slices.DeleteFunc(slices.Clone(own.here), func(a management.AccountHere) bool { return !a.OnlyHere })
	want := x.opts.moveAccounts
	switch {
	case want == "all":
		return own.here, nil
	case want != "":
		return accountsWithIDs(own.here, strings.Split(want, ",")), nil
	case len(here) == 0:
		return nil, nil
	case !x.prompts():
		x.sayAccountsStay(here, own.howToGive())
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
			return nil, errors.New("stopped: this pluxy is linked, and its accounts stay on this computer: " + own.howToGive() + " gives one to your home")
		}
		if err != nil {
			x.sayAccountsStay(here, own.howToGive())
			return nil, nil
		}
		if picked, ok := pickAccounts(a, here); ok {
			return picked, nil
		}
		x.eprintf("Answer all, none, or numbers from 1 to %d.\n", len(here))
	}
}

func (x *invocation) sayAccountsStay(here []management.AccountHere, how string) {
	x.eprintf("%s only: %s. To give one to your home, which lends it to your other computers, run: %s\n",
		countOf(len(here), "account stays on this computer", "accounts stay on this computer"), joinNames(accountsNamed(x.errCell, here)), how)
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
