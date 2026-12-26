package main

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/management"
)

func (x *invocation) choose(kind string, providers bool) (string, error) {
	t := things[kind]
	what := t.one
	var all []named
	var rows [][]line
	number := func() span { return span{text: strconv.Itoa(len(all)), tone: accent} }
	switch {
	case kind == "account":
		o := x.around(true, false)
		for _, a := range o.accounts {
			all = append(all, namedAccounts([]management.Account{a})...)
			state, words := accountState(a, o.at)
			rows = append(rows, []line{{number()}, {swatch(slotOf("provider", a.Extension), "● "), {text: shownName(a)}}, toned(quiet, providerTitle(a.Extension)), toned(state, words)})
		}
	case providers:
		what = "provider"
		var r management.PackagesReply
		if _, err := x.client.Call(x.ctx, http.MethodGet, "/packages", nil, nil, &r); err != nil {
			return "", err
		}
		for _, p := range r.Packages {
			if p.Enabled && slices.Contains(p.Kinds, "provider") {
				all = append(all, named{id: p.ID, name: packageTitle(p), alias: []string{shortID(p.ID)}})
				rows = append(rows, []line{{number()}, {swatch(slotOf("provider", p.ID), "● "), {text: packageTitle(p)}}, toned(quiet, firstSentence(p.Summary)), toned(good, "installed")})
			}
		}
		var s management.Setup
		if _, err := x.client.Call(x.ctx, http.MethodGet, "/setup", nil, nil, &s); err == nil {
			for _, p := range installable(s.Picks) {
				if p.Kind == "provider" && !p.Installed {
					all = append(all, named{id: p.ID, name: pickTitle(p), alias: []string{shortID(p.ID)}})
					rows = append(rows, []line{{number()}, {swatch(slotOf("provider", p.ID), "● "), {text: pickTitle(p)}}, toned(quiet, firstSentence(p.Summary))})
				}
			}
		}
	case kind == "tool":
		var r management.Setup
		if _, err := x.client.Call(x.ctx, http.MethodGet, "/setup", nil, nil, &r); err != nil {
			return "", err
		}
		for _, c := range r.Found.Clients {
			if !c.Installed {
				continue
			}
			state := ""
			if c.State == management.ClientStateConfigured {
				state = "connected"
			}
			all = append(all, named{id: c.ID, name: cmpOr(c.Name, c.ID)})
			rows = append(rows, []line{{number()}, {swatch(slotOf("tool", c.ID), "● "), {text: cmpOr(c.Name, c.ID)}}, toned(good, state)})
		}
		what = "coding tool on this computer"
	default:
		found, err := t.read(x)
		if err != nil {
			return "", err
		}
		for _, n := range found {
			all = append(all, n)
			detail := ""
			if n.name != "" && n.name != n.id && kind != "key" {
				detail = n.id
			}
			rows = append(rows, []line{{number()}, text(cmpOr(n.name, n.id)), toned(quiet, detail)})
		}
	}
	if len(all) == 0 {
		return "", notFoundError{"there is no " + what + " to choose from"}
	}
	if len(all) == 1 && x.onlyLooks {
		return all[0].id, nil
	}
	x.grid([]column{{right: true}, {min: 14}, {min: 20, wraps: true}, {}}, rows)
	for {
		said, err := x.asker()("Which " + what + "? Its number or name: ")
		if err != nil {
			return "", errors.New("stopped, so nothing was done")
		}
		said = strings.TrimSpace(said)
		if said == "" {
			return "", usageError{"nothing chosen, so nothing was done"}
		}
		if n, err := strconv.Atoi(said); err == nil && n >= 1 && n <= len(all) {
			said = all[n-1].id
		}
		switch found := matching(all, said); len(found) {
		case 1:
			x.calledAs = handle(all, found[0].id)
			return found[0].id, nil
		case 0:
			x.printf("There is no %s %s here.\n", what, x.cell(said))
		default:
			x.printf("%d are named %s: give the number.\n", len(found), x.cell(said))
		}
	}
}
