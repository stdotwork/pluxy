package route

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const HeldForOthers = "kept_for_others"

const maxAccessNames = 64

type Caller struct {
	Keys     []string
	Tools    []string
	Accounts *[]string

	HomeAccounts *[]string

	everyone bool
}

var Everyone = Caller{everyone: true}

func (w Caller) named(names []string) bool {
	in := func(name string) bool { return slices.Contains(names, name) }
	return slices.ContainsFunc(w.Keys, in) || slices.ContainsFunc(w.Tools, in)
}

func (w Caller) limited() bool { return w.Accounts != nil || w.HomeAccounts != nil }

func keptForOthers(held []target) bool {
	return slices.ContainsFunc(held, func(t target) bool { return t.a.Held == HeldForOthers })
}

func (w Caller) listed(a *Account) bool {
	return (w.Accounts == nil || slices.Contains(*w.Accounts, a.ID)) &&
		(w.HomeAccounts == nil || a.Lent && slices.Contains(*w.HomeAccounts, cmp.Or(a.HomeID, a.ID)))
}

func (a *Account) OpenTo(w Caller) bool {
	return w.everyone || !(len(a.OnlyFor) > 0 && !w.named(a.OnlyFor)) && !w.named(a.NotFor)
}

func (w Caller) view(accounts []*Account) []*Account {
	if !w.limited() && !slices.ContainsFunc(accounts, func(a *Account) bool { return !a.OpenTo(w) }) {
		return accounts
	}
	out := make([]*Account, 0, len(accounts))
	for _, a := range accounts {
		if !w.listed(a) {
			continue
		}
		if !a.OpenTo(w) {
			kept := *a
			kept.Held = HeldForOthers
			a = &kept
		}
		out = append(out, a)
	}
	return out
}

func (r *Router) knownTo(w Caller) ([]*Account, Credentials) {
	accounts, creds := r.knownSnapshot()
	return w.view(accounts), creds
}

func (a *Account) checkAccess() error {
	if len(a.OnlyFor) > 0 && len(a.NotFor) > 0 {
		return errors.New("only_for and not_for cannot both be set: only_for already leaves everything else out")
	}
	for field, names := range map[string][]string{"only_for": a.OnlyFor, "not_for": a.NotFor} {
		if len(names) > maxAccessNames {
			return fmt.Errorf("%s names %d tools and keys, more than the %d it can hold", field, len(names), maxAccessNames)
		}
		if slices.Contains(names, "") {
			return fmt.Errorf("%s has an empty name", field)
		}
	}
	return nil
}

func keptWhy(a *Account) string {
	if len(a.OnlyFor) > 0 {
		return "kept for " + strings.Join(a.OnlyFor, ", ") + " (only_for)"
	}
	return "kept out of " + strings.Join(a.NotFor, ", ") + " (not_for)"
}
