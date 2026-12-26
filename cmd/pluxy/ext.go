package main

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/management"
)

func runExtList(x *invocation) error {
	var r management.PackagesReply
	return x.call(http.MethodGet, "/packages", nil, nil, &r, func() {
		defer x.printLastCheck()
		if x.draw(func(width int) []line { return append(packageLines(r.Packages, width), nil) }) {
			return
		}
		rows := [][]string{{"ID", "VERSION", "TITLE", "KINDS", "ENABLED", "STATE", "TRUST", "SOURCE"}}
		for _, p := range r.Packages {
			state := p.State
			if p.Error != "" {
				state += ": " + p.Error
			}
			if p.Revoked != "" {
				state += ": " + p.Revoked
			}
			if p.Trial {
				state += " (on trial until core stops)"
			}
			if p.RolledBack != nil {
				state += ": " + rolledBackText(p.RolledBack)
			}
			rows = append(rows, []string{p.ID, versionCell(p), dash(p.Title), dash(kindsText(p.Kinds, p.Contributions)), yesNo(p.Enabled), state, trustText(p.Installed), dash(p.From().String())})
		}
		x.table(rows)
	})
}

func kindsText(kinds []string, counts map[string]int) string {
	parts := make([]string, 0, len(kinds))
	for _, k := range kinds {
		if n := counts[k]; n > 0 {
			k += " (" + strconv.Itoa(n) + ")"
		}
		parts = append(parts, k)
	}
	return strings.Join(parts, ", ")
}

func packageVerb(verb, summary string) command {
	return command{words: "ext " + verb, args: []string{"id"}, routes: []string{"POST /packages/{publisher}/{name}/" + verb}, summary: summary,
		run: func(x *invocation) error {
			var r management.PackageReply
			return x.call(http.MethodPost, management.PackagePath(x.args[0])+"/"+verb, nil, nil, &r, func() {
				x.printf("%s %sd: %s\n", x.cell(r.Package.ID), verb, x.cell(r.Package.State))
				printNotice(x, r)
			})
		}}
}

func runExtRemove(x *invocation) error {
	return x.call(http.MethodDelete, management.PackagePath(x.args[0]), nil, nil, nil, func() {
		x.printf("%s removed\n", x.args[0])
	})
}
