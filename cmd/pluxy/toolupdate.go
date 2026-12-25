package main

import (
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/stdotwork/pluxy/management"
)

func runClientUpdate(x *invocation) error {
	chosen := 0
	for _, on := range []bool{x.opts.yes, x.opts.keep, x.opts.undo} {
		if on {
			chosen++
		}
	}
	if chosen > 1 {
		return usageError{"give one of --yes, --keep and --undo"}
	}
	path := "/setup/clients/" + url.PathEscape(x.args[0]) + "/update"
	switch {
	case x.opts.keep:
		var r management.ClientConnection
		return x.call(http.MethodPost, path+"/keep", nil, nil, &r, func() {
			x.printf("%s keeps its settings as they are.\n", x.cell(r.Client.Name))
		})
	case x.opts.undo:
		var r management.ClientConnection
		return x.call(http.MethodPost, path+"/undo", nil, nil, &r, func() {
			printFileChanges(x, r)
			x.printf("%s has the settings it had before the update.\n", x.cell(r.Client.Name))
		})
	}
	var now management.ClientUpdateReply
	if !x.opts.yes {
		return x.call(http.MethodGet, path, nil, nil, &now, func() { printClientUpdate(x, now) })
	}
	if _, err := x.client.Call(x.ctx, http.MethodGet, path, nil, nil, &now); err != nil {
		return err
	}
	if now.Update == nil || now.Update.State != management.ClientUpdateOffered {
		return fmt.Errorf("%s has no update waiting", cmpOr(now.Name, now.ID))
	}
	var r management.ClientConnection
	return x.call(http.MethodPost, path, nil, map[string]string{"plan": now.Update.Plan}, &r, func() {
		printChanges(x, now.Update)
		x.printf("%s is up to date. Start it again if it is open, so it reads the new settings. pluxy tool update %s --undo puts the earlier ones back.\n", x.cell(now.Name), x.cell(now.ID))
		if includesCodex(r.Client) {
			x.printf("%s\n", codexServerNote)
		}
	})
}

func printFileChanges(x *invocation, r management.ClientConnection) {
	for _, f := range r.Files {
		x.printf("%s: %s\n", x.cell(f.Path), x.cell(f.Change))
	}
}

func printClientUpdate(x *invocation, r management.ClientUpdateReply) {
	name, id := x.cell(r.Name), x.cell(r.ID)
	switch {
	case r.Update == nil:
		x.printf("%s has no update waiting.\n", name)
	case r.Update.State == management.ClientUpdateOffered:
		x.printf("An update of %s's settings would change:\n", name)
		printChanges(x, r.Update)
		x.printf("pluxy tool update %s --yes makes these changes; --keep leaves the settings as they are.\n", id)
	default:
		x.printf("pluxy updated %s's settings on %s:\n", name, r.Update.At.Local().Format(time.DateTime))
		printChanges(x, r.Update)
		x.printf("pluxy tool update %s --undo puts the earlier ones back.\n", id)
	}
}

func printChanges(x *invocation, u *management.ClientUpdate) {
	for _, l := range u.Summary {
		edited := ""
		if l.Edited {
			edited = " (you changed this)"
		}
		x.printf("  %s%s\n", x.cell(l.Text), edited)
	}
	table := [][]string{{"FILE", "SETTING", "CHANGE", "FROM", "TO", "YOU CHANGED IT"}}
	for _, c := range u.Changes {
		edited := ""
		if c.Edited {
			edited = "yes"
		}
		table = append(table, []string{x.cell(c.File), dash(x.cell(c.Setting)), x.cell(c.Change), dash(x.cell(c.From)), dash(x.cell(c.To)), dash(edited)})
	}
	x.table(table)
	if u.More > 0 {
		x.printf("and %d more\n", u.More)
	}
}
