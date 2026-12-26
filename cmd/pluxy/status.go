package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/buildinfo"
	"github.com/stdotwork/pluxy/internal/hooks"
	"github.com/stdotwork/pluxy/internal/routers"
	"github.com/stdotwork/pluxy/internal/rules"
	"github.com/stdotwork/pluxy/management"
)

func runStatus(x *invocation) error {
	switch s := x.screen(); {
	case x.opts.watch && x.json:
		return usageError{"--watch draws on a terminal: leave out --json, or run pluxy events --json for a stream"}
	case x.opts.watch:
		return x.watch()
	case s.drawn() && !x.opts.details:
		return x.showOverview(s)
	}
	var s management.Status
	return x.call(http.MethodGet, "/status", nil, nil, &s, func() { printStatus(x, s) })
}

func runReload(x *invocation) error {
	var s management.Status
	err := x.call(http.MethodPost, "/reload", nil, nil, &s, func() { x.printf("config revision %d is active\n", s.Active.Revision) })
	var ae *management.APIError
	if errors.As(err, &ae) && ae.Status == http.StatusUnprocessableEntity && json.Unmarshal(ae.Body, &s) == nil && s.Desired.Error != "" {
		ae.Message = "core refused the config: " + s.Desired.Error
	}
	return err
}

func runRestart(x *invocation) error {
	var before management.Status
	_, _ = x.client.Call(x.ctx, http.MethodGet, "/status", nil, nil, &before)
	var update management.CoreUpdate
	_, _ = x.client.Call(x.ctx, http.MethodGet, "/update", nil, nil, &update)
	var set management.Settings
	_, _ = x.client.Call(x.ctx, http.MethodGet, "/settings", nil, nil, &set)
	var r management.RestartReply
	err := x.call(http.MethodPost, "/restart", nil, nil, &r, func() {
		if r.Listen == "" {
			x.printf("pluxy is restarting\n")
		} else {
			x.printf("pluxy is restarting and will answer at %s\n", x.cell(r.Listen))
		}
		if r.Listen != "" && before.ListenAfterRestart != "" {
			x.printf("pluxy tool connect --all points the tools connected with it at the new address\n")
		}
		if update.Installed != "" {
			x.printf("It restarts as pluxy %s, not as pluxy %s, which is installed. %s\n", x.cell(update.Version), x.cell(update.Installed), runInstalled(update.Restart, x.cell(update.Installed), ""))
		}
	})
	moves := set.TLSAfterRestart != nil || r.Listen != before.Listen && !strings.HasSuffix(r.Listen, ":0")
	if err != nil || before.StartedAt.IsZero() || x.urlGiven && moves {
		return err
	}
	return waitRestarted(x, before.StartedAt)
}

func waitRestarted(x *invocation, before time.Time) error {
	asked := time.Now()
	deadline := asked.Add(selfUpdateRestartWait)
	said, gone := x.json, false
	client := x.client
	for {
		var now management.Status
		_, err := client.Call(x.ctx, http.MethodGet, "/status", nil, nil, &now)
		switch {
		case err == nil && !now.StartedAt.Equal(before):
			if !x.json {
				x.printf("It answers again.\n")
			}
			return nil
		case err == nil && !said && time.Since(asked) > time.Second:
			said = true
			x.eprintf("It first lets the requests it is serving finish, for up to %s...\n", restartQuietWait+restartDrain)
		case err != nil:
			if !gone {
				gone, deadline = true, time.Now().Add(restartGoneWait)
			}
			client = restartedClient(x)
		}
		if time.Now().After(deadline) {
			return waitingError{"core has not answered again yet: pluxy status shows whether it runs"}
		}
		select {
		case <-x.ctx.Done():
			return x.ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func restartedClient(x *invocation) *management.Client {
	if x.urlGiven {
		return x.client
	}
	w := where{configFlag: x.target.config, getenv: x.getenv}
	if x.target.keyFrom == "--key" {
		w.keyFlag = x.target.key
	}
	t, err := findCore(w)
	if err != nil {
		return x.client
	}
	return &management.Client{URL: t.url, Key: t.key, HTTP: t.http}
}

func runRequests(x *invocation) error {
	var r management.RequestsReply
	return x.call(http.MethodGet, "/requests", nil, nil, &r, func() {
		if x.draw(func(width int) []line {
			o := x.around(false, true)
			o.recent = x.recentEvents(recentShown)
			return o.requestLines(r, width)
		}) {
			return
		}
		now := time.Now()
		rows := [][]string{{"AGE", "STATE", "MODEL", "ACCOUNT", "KEY", "ENDPOINT", "TRACE"}}
		for _, q := range r.Requests {
			rows = append(rows, []string{requestAge(now.Sub(q.StartedAt)), requestState(q, now), dash(q.Model), dash(accountShown(q.Account, q.AccountName)), dash(q.KeyID), q.Endpoint, q.ID})
		}
		x.table(rows)
		if r.UploadLink != nil {
			x.printf("%s\n", x.cell(r.UploadLink.Notice))
		}
	})
}

const quietAfter = 15 * time.Second

func requestState(q management.RunningRequest, now time.Time) string {
	state := management.RequestWaiting
	switch {
	case q.Replying:
		state = management.RequestReplying
	case q.Upload != nil && q.Upload.Size > 0:
		state = fmt.Sprintf("%s %d%%", management.RequestUploading, 100*q.Upload.Sent/q.Upload.Size)
	}
	if q.ProgressAt == nil {
		return state
	}
	if quiet := now.Sub(*q.ProgressAt); quiet >= quietAfter {
		return state + ", quiet " + requestAge(quiet)
	}
	return state
}

func requestAge(d time.Duration) string {
	return max(d, 0).Truncate(time.Second).String()
}

func runRequestCancel(x *invocation) error {
	var r management.RequestReply
	return x.call(http.MethodPost, management.RequestCancelPath(x.args[0]), nil, nil, &r, func() {
		x.printf("request %s cancelled\n", x.cell(r.Request.ID))
	})
}

func runConfigShow(x *invocation) error {
	var c management.Config
	return x.call(http.MethodGet, "/config", nil, nil, &c, func() {
		if stdoutIsTerminal(x.stdout) {
			_ = writeEscapedText(x.stdout, []byte(c.Content))
		} else {
			x.printf("%s", c.Content)
		}
		if !strings.HasSuffix(c.Content, "\n") {
			x.printf("\n")
		}
	})
}

func printStatus(x *invocation, s management.Status) {
	x.printf("%s\n", buildinfo.Format(s.Version, s.Commit, s.Built))
	if x.ownVersion != "" && x.ownVersion != s.Version {
		x.printf("this pluxy is %s\n", x.cell(x.ownVersion))
	}
	x.printf("config revision %d active", s.Active.Revision)
	switch {
	case s.Desired.Revision == s.Active.Revision:
	case s.Desired.Error != "":
		x.printf("; revision %d refused: %s", s.Desired.Revision, x.cell(s.Desired.Error))
	default:
		x.printf("; revision %d is being applied", s.Desired.Revision)
	}
	x.printf("\n")
	if s.Listen != "" {
		x.printf("answers at %s", x.cell(s.Listen))
		if s.ListenAfterRestart != "" {
			x.printf("; %s is saved for the next restart", x.cell(s.ListenAfterRestart))
			if s.CanRestart {
				x.printf(" (pluxy restart applies it)")
			}
		}
		x.printf("\n")
	}
	if s.StartsWithComputer != nil {
		x.printf("starts with the computer: %s", yesNo(*s.StartsWithComputer))
		if s.ServiceCommand != "" {
			x.printf(" (%s changes that)", x.cell(s.ServiceCommand))
		}
		x.printf("\n")
	}
	for _, n := range s.Notices {
		x.printf("warning: %s\n", x.cell(strings.TrimPrefix(n, "warning: ")))
	}
	printLinkRequests(x, s.LinkRequests)
	if s.FirstRun {
		x.printf("first run: setup is not finished (pluxy setup --yes finishes what it can and names what is left; pluxy setup done marks it finished)\n")
	}
	if s.SafeMode {
		x.printf("safe mode: no extension runs\n")
	}
	if len(s.Extensions) > 0 {
		rows := [][]string{{"EXTENSION", "VERSION", "STATE", "GENERATION", "CURRENT", "ACTIVE REQUESTS", "PID", "RESTARTS"}}
		for _, e := range s.Extensions {
			state := e.State
			if e.LastError != "" && e.Failing() {
				state += ": " + e.LastError
			}
			pid := "-"
			if e.PID > 0 {
				pid = strconv.Itoa(e.PID)
			}
			rows = append(rows, []string{e.ID, e.Version, state, strconv.FormatUint(e.Generation, 10), yesNo(e.Current), strconv.Itoa(e.ActiveRequests), pid, strconv.Itoa(e.Restarts)})
		}
		x.table(rows)
	}
	printRules(x, s.Rules)
	printHooks(x, s.Hooks)
	printRouters(x, s.Routers, s.Strategy)
}

func printRouters(x *invocation, pkgs []routers.PackageStatus, strategy *management.StrategyStatus) {
	if strategy != nil && !strategy.Installed {
		x.printf("\nrouting strategy %s: no package that is turned on offers it, so requests are routed with %s\n", strategy.Name, strategy.Default)
	}
	if len(pkgs) == 0 {
		return
	}
	x.printf("\n")
	rows := [][]string{{"PACKAGE", "ROUTER", "KIND", "IN USE", "CALLS", "DECIDED", "FELL BACK", "TIMEOUTS", "OVERLOADS", "ERRORS", "SKIPPED", "P50", "P99", "BREAKER"}}
	n := func(v int64) string { return strconv.FormatInt(v, 10) }
	ms := func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) + " ms" }
	var notes []string
	for _, p := range pkgs {
		for _, r := range p.Routers {
			inUse := yesNo(r.InUse)
			if r.Shadowed != "" {
				inUse = "no: " + x.cell(r.Shadowed)
			}
			rows = append(rows, []string{p.Package, r.Router, r.Kind, inUse, n(r.Calls), n(r.Decided), n(r.Fallbacks), n(r.Timeouts),
				n(r.Overloads), n(r.Errors), n(r.Skipped), ms(r.P50MS), ms(r.P99MS), r.Breaker})
			if r.LastError != "" {
				notes = append(notes, fmt.Sprintf("%s/%s last failed: %s", p.Package, r.Router, x.cell(r.LastError)))
			}
		}
	}
	x.table(rows)
	for _, line := range notes {
		x.printf("%s\n", line)
	}
}

func printRules(x *invocation, sets []rules.SetStatus) {
	if len(sets) == 0 {
		return
	}
	x.printf("\n")
	rows := [][]string{{"PACKAGE", "RULE", "PHASE", "RUNS", "MATCHES", "REFUSED", "OVER BUDGET", "TIME", "PAUSED"}}
	for _, set := range sets {
		paused := "no"
		if set.Breaker == rules.BreakerOpen {
			paused = "yes"
		}
		for _, r := range set.Rules {
			rows = append(rows, []string{set.Package, r.Rule, r.Phase, strconv.FormatInt(r.Runs, 10), strconv.FormatInt(r.Matches, 10),
				strconv.FormatInt(r.Refused, 10), strconv.FormatInt(r.Overruns, 10), strconv.FormatFloat(r.TimeMS, 'f', 1, 64) + " ms", paused})
		}
	}
	x.table(rows)
}

func printHooks(x *invocation, pkgs []hooks.PackageStatus) {
	if len(pkgs) == 0 {
		return
	}
	x.printf("\n")
	rows := [][]string{{"PACKAGE", "HOOK", "PHASE", "MODE", "CALLS", "REFUSED", "TIMEOUTS", "OVERLOADS", "ERRORS", "DROPPED", "P50", "P99", "BREAKER"}}
	n := func(v int64) string { return strconv.FormatInt(v, 10) }
	ms := func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) + " ms" }
	for _, p := range pkgs {
		for _, h := range p.Hooks {
			rows = append(rows, []string{p.Package, h.Hook, h.Phase, h.Mode, n(h.Calls), n(h.Refused), n(h.Timeouts), n(h.Overloads),
				n(h.Errors), n(h.Dropped), ms(h.P50MS), ms(h.P99MS), h.Breaker})
		}
	}
	x.table(rows)
}
