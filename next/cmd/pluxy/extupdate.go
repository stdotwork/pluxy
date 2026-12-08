package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/management"
)

func updateCommands() []command {
	return []command{
		{words: "ext update", args: []string{"id"}, optional: true, more: true, routes: []string{"POST /packages/updates/check", "POST /packages/{publisher}/{name}/update"},
			summary: "check the registries for updates and install them: every package with an update, or the ones named",
			flags: func(fs *flag.FlagSet, o *opts) {
				fs.BoolVar(&o.check, "check", false, "only check for updates and list them; install nothing")
				consentFlags(fs, o, "install an update even when no key core trusts vouches for it, without asking on a terminal")
			},
			run: runExtUpdate},
		{words: "ext rollback", args: []string{"id"}, routes: []string{"POST /packages/{publisher}/{name}/rollback"},
			summary: "switch a package back to the version installed before its last update",
			run: func(x *invocation) error {
				var r management.PackageReply
				return x.call(http.MethodPost, management.PackagePath(x.args[0])+"/rollback", nil, nil, &r, func() {
					from := "-"
					if r.Package.RolledBack != nil {
						from = r.Package.RolledBack.From
					}
					x.printf("%s rolled back from %s to %s: %s\n", x.cell(r.Package.ID), x.cell(from), x.cell(r.Package.Version), x.cell(r.Package.State))
					if r.Notice != "" {
						x.eprintf("%s\n", x.errCell(r.Notice))
					}
				})
			}},
		{words: "ext pin", args: []string{"id"}, routes: []string{"POST /packages/{publisher}/{name}/pin"},
			summary: "keep a package at its version: core never offers or installs an update for it; with id@version, core first installs that version from the package's own source",
			flags: func(fs *flag.FlagSet, o *opts) {
				consentFlags(fs, o, "install the version even when no key core trusts vouches for it, without asking on a terminal")
			},
			run: runExtPin},
		{words: "ext unpin", args: []string{"id"}, routes: []string{"POST /packages/{publisher}/{name}/unpin"},
			summary: "let a pinned package be offered updates again",
			run: func(x *invocation) error {
				var r management.PackageReply
				return x.call(http.MethodPost, management.PackagePath(x.args[0])+"/unpin", nil, nil, &r, func() {
					x.printf("%s unpinned at %s\n", x.cell(r.Package.ID), x.cell(r.Package.Version))
				})
			}},
	}
}

func (x *invocation) withConsent(send func(allow bool, expectSHA256 string) error) error {
	err := send(false, "")
	gate, ok := gateOf(err)
	if !ok {
		return err
	}
	if err := x.agree(gate, false); err != nil {
		return err
	}
	return send(true, gate.SHA256)
}

func checkedText(at *time.Time) string {
	if at == nil {
		return "never"
	}
	return at.Local().Format("2006-01-02 15:04:05")
}

func printUpdates(x *invocation, r management.UpdatesReply) {
	for _, e := range r.Errors {
		x.eprintf("could not check: %s\n", x.errCell(e))
	}
	if len(r.Updates) == 0 {
		x.printf("No updates (checked %s).\n", checkedText(r.CheckedAt))
		return
	}
	rows := [][]string{{"ID", "INSTALLED", "UPDATE", "TRUST"}}
	for _, u := range r.Updates {
		rows = append(rows, []string{u.ID, u.Installed, u.Version, tierText(u.Tier, u.Signer)})
	}
	x.table(rows)
	x.printf("Checked %s. pluxy ext update installs them.\n", checkedText(r.CheckedAt))
}

func runExtUpdate(x *invocation) error {
	x.client = withInstallTimeout(x.client)
	var r management.UpdatesReply
	if x.opts.check {
		return x.call(http.MethodPost, "/packages/updates/check", nil, nil, &r, func() { printUpdates(x, r) })
	}
	if _, err := x.client.Call(x.ctx, http.MethodPost, "/packages/updates/check", nil, nil, &r); err != nil {
		return err
	}
	todo := r.Updates
	if len(x.args) > 0 {
		todo = nil
		for _, id := range x.args {
			i := slices.IndexFunc(r.Updates, func(u management.PackageUpdate) bool { return u.ID == id })
			if i < 0 {
				return notFoundError{fmt.Sprintf("no update is offered for %s", id)}
			}
			todo = append(todo, r.Updates[i])
		}
	}
	if !x.json {
		for _, e := range r.Errors {
			x.eprintf("could not check: %s\n", x.errCell(e))
		}
	}
	done := []management.Package{}
	var failed []error
	for _, u := range todo {
		var pr management.PackageReply
		err := x.withConsent(func(allow bool, expect string) error {
			_, err := x.client.Call(x.ctx, http.MethodPost, management.PackagePath(u.ID)+"/update", nil, management.UpdateRequest{AllowUnverified: allow, ExpectSHA256: expect}, &pr)
			return err
		})
		if err != nil {
			failed = append(failed, err)
			switch {
			case len(todo) <= 1:
			case x.json:
				printError(x.stderr, true, fmt.Errorf("%s %s: %w", u.ID, u.Version, err))
			case strings.HasPrefix(err.Error(), u.ID+" "):
				x.eprintf("%s\n", x.errCell(err.Error()))
			default:
				x.eprintf("%s %s: %s\n", x.errCell(u.ID), x.errCell(u.Version), x.errCell(err.Error()))
			}
			continue
		}
		done = append(done, pr.Package)
		if !x.json {
			printInstalled(x, pr)
		}
	}
	if x.json {
		b, err := json.Marshal(management.PackagesReply{Packages: done})
		if err != nil {
			return err
		}
		if err := x.writeBody(b); err != nil {
			return err
		}
	} else if len(todo) == 0 {
		x.printf("No updates (checked %s).\n", checkedText(r.CheckedAt))
	}
	switch {
	case len(failed) == 1 && len(todo) == 1:
		return failed[0]
	case len(failed) > 0:
		return updatesFailed{failed: len(failed), of: len(todo), last: failed[len(failed)-1]}
	}
	return nil
}

type updatesFailed struct {
	failed, of int
	last       error
}

func (e updatesFailed) Error() string {
	return fmt.Sprintf("%d of %d updates were not installed", e.failed, e.of)
}

func (e updatesFailed) Unwrap() error { return e.last }

func runExtPin(x *invocation) error {
	x.client = withInstallTimeout(x.client)
	id, version, _ := strings.Cut(x.args[0], "@")
	var r management.PackageReply
	err := x.withConsent(func(allow bool, expect string) error {
		body, err := x.client.Call(x.ctx, http.MethodPost, management.PackagePath(id)+"/pin", nil, management.PinRequest{Version: version, AllowUnverified: allow, ExpectSHA256: expect}, &r)
		if err == nil && x.json {
			return x.writeBody(body)
		}
		return err
	})
	if err != nil || x.json {
		return err
	}
	x.printf("%s pinned at %s: %s\n", x.cell(r.Package.ID), x.cell(r.Package.Version), x.cell(trustText(r.Package.Installed)))
	return nil
}

func (x *invocation) printLastCheck() {
	var r management.UpdatesReply
	if _, err := x.client.Call(x.ctx, http.MethodGet, "/packages/updates", nil, nil, &r); err != nil {
		return
	}
	if r.CheckedAt == nil {
		x.printf("Updates: never checked; pluxy ext update --check checks now.\n")
		return
	}
	x.printf("Updates: checked %s.\n", checkedText(r.CheckedAt))
}

func versionCell(p management.Package) string {
	v := p.Version
	if p.Pinned {
		v += " (pinned)"
	}
	if p.Update != "" {
		v += " (update: " + p.Update + ")"
	}
	return v
}

func rolledBackText(r *packages.RolledBack) string {
	return fmt.Sprintf("rolled back from %s on %s, %s", r.From, r.At.Local().Format("2006-01-02 15:04:05"), r.Reason)
}
