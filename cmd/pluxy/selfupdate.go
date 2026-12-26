package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/stdotwork/pluxy/internal/buildinfo"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/selfupdate"
	"github.com/stdotwork/pluxy/management"
)

var selfUpdateRestartWait = restartQuietWait + restartDrain + time.Minute

func init() {
	commands = append(commands, command{words: "update", aliases: []string{"upgrade"}, startsCore: true,
		routes:  []string{"GET /update", "POST /update/check", "POST /update", "POST /update/rollback"},
		summary: "update pluxy itself to the newest release, checked against the release key, and restart it; --check only looks, --rollback goes back to the version the last update replaced",
		flags: func(fs *flag.FlagSet, o *opts) {
			fs.BoolVar(&o.check, "check", false, "only check whether a newer pluxy is out; install nothing")
			fs.BoolVar(&o.rollback, "rollback", false, "go back to the version the last update replaced, and restart")
		},
		run: runSelfUpdate})
}

func runSelfUpdate(x *invocation) error {
	if x.opts.check && x.opts.rollback {
		return usageError{"--check and --rollback do not go together"}
	}
	if x.notRunning != nil || (!x.urlGiven && !answers(x.ctx, x.target)) {
		return localSelfUpdate(x)
	}
	var v management.CoreUpdate
	switch {
	case x.opts.check:
		return x.call(http.MethodPost, "/update/check", nil, nil, &v, func() { printCoreUpdate(x, v) })
	case x.opts.rollback:
		if _, err := x.client.Call(x.ctx, http.MethodPost, "/update/rollback", nil, nil, &v); err != nil {
			return err
		}
	default:
		if _, err := x.client.Call(x.ctx, http.MethodPost, "/update", nil, nil, &v); err != nil {
			return err
		}
		if v.Task == nil {
			return printJSONOr(x, v, func() { printCoreUpdate(x, v) })
		}
	}
	if !x.json && v.Task != nil {
		x.eprintf("%s pluxy from %s to %s...\n", actionWord(v.Task.Action), x.cell(v.Task.From), x.cell(v.Task.To))
	}
	return followCoreUpdate(x, v.Task)
}

func actionWord(action string) string {
	if action == management.CoreUpdateActionRollback {
		return "Rolling back"
	}
	return "Updating"
}

func printJSONOr(x *invocation, v any, show func()) error {
	if !x.json {
		show()
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(x.stdout, "%s\n", b)
	return err
}

func printCoreUpdate(x *invocation, v management.CoreUpdate) {
	onDisk := "this is " + x.cell(v.Version)
	if v.Installed != "" {
		x.printf("pluxy %s is installed, but pluxy %s still runs. %s\n", x.cell(v.Installed), x.cell(v.Version), runInstalled(v.Restart, x.cell(v.Installed), x.cell(v.Version)))
		onDisk = x.cell(v.Installed) + " is installed"
	}
	switch {
	case v.CheckError != "":
		x.eprintf("could not check: %s\n", x.errCell(v.CheckError))
	case v.Newer:
		x.printf("pluxy %s is out; %s.\n", x.cell(v.Latest), onDisk)
	case v.Latest != "":
		x.printf("pluxy %s is up to date (checked %s).\n", x.cell(cmp.Or(v.Installed, v.Version)), checkedText(v.CheckedAt))
	}
	switch {
	case !v.Install.Updatable:
		x.printf("It does not update itself: %s\n", x.cell(v.Install.Why))
	case v.Newer:
		x.printf("pluxy update installs it.\n")
	}
	if v.Last != nil && v.Last.Reason != "" && v.Last.To == v.Version {
		x.printf("pluxy went back from %s to %s by itself on %s: %s.\n", x.cell(v.Last.From), x.cell(v.Last.To), v.Last.At.Local().Format("2006-01-02 15:04"), x.cell(v.Last.Reason))
	}
	if v.Previous != "" {
		x.printf("pluxy update --rollback goes back to %s.\n", x.cell(v.Previous))
	}
}

func followCoreUpdate(x *invocation, task *management.CoreUpdateTask) error {
	deadline := time.Now().Add(selfupdate.DownloadTimeout + selfUpdateRestartWait)
	restarting := false
	for {
		var v management.CoreUpdate
		_, err := x.client.Call(x.ctx, http.MethodGet, "/update", nil, nil, &v)
		switch {
		case err == nil && v.Task != nil:
			task = v.Task
			if !restarting && task.State == management.CoreUpdateRestarting {
				restarting, deadline = true, time.Now().Add(selfUpdateRestartWait)
			}
			switch task.State {
			case management.CoreUpdateFailed:
				return changeRefused{task.Error}
			case management.CoreUpdateInstalled:
				return printJSONOr(x, v, func() {
					x.printf("Installed pluxy %s. %s\n", x.cell(task.To), runInstalled(v.Restart, x.cell(task.To), x.cell(v.Version)))
				})
			}
		case err == nil && task != nil && v.Version != task.To:
			why := "the new version did not start"
			if v.Last != nil && v.Last.Reason != "" && v.Last.From == task.To {
				why = v.Last.Reason
			}
			return changeRefused{fmt.Sprintf("core came back as pluxy %s, not %s: %s, so the earlier one runs again", v.Version, task.To, why)}
		case err == nil && task != nil:
			return printJSONOr(x, v, func() {
				if task.Action == management.CoreUpdateActionRollback {
					x.printf("Rolled pluxy back from %s to %s, and it runs again.\n", x.cell(task.From), x.cell(task.To))
				} else {
					x.printf("Updated pluxy from %s to %s, and it runs again.\n", x.cell(task.From), x.cell(task.To))
				}
			})
		case err != nil && management.IsUnreachable(err) && task != nil && !restarting:
			restarting, deadline = true, time.Now().Add(selfUpdateRestartWait)
		case err != nil && !management.IsUnreachable(err) && task == nil:
			return err
		}
		if time.Now().After(deadline) {
			return waitingError{fmt.Sprintf("core has not come back as pluxy %s yet: pluxy update --check shows which version runs", taskTo(task))}
		}
		select {
		case <-x.ctx.Done():
			return x.ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func runInstalled(restart, installed, running string) string {
	if restart == management.CoreRestartService {
		return "pluxy service restart runs " + installed + "."
	}
	if running == "" {
		return "Stop pluxy and start it again to run " + installed + "."
	}
	return "Stop pluxy and start it again to run " + installed + " (pluxy restart keeps " + running + " running)."
}

func taskTo(t *management.CoreUpdateTask) string {
	if t == nil {
		return "-"
	}
	return t.To
}

func localSelfUpdate(x *invocation) error {
	program, err := os.Executable()
	if err != nil {
		return err
	}
	version, _, _ := buildinfo.Get()
	if !x.opts.check {
		if err := selfupdate.Recover(program, version); err != nil {
			return changeRefused{err.Error()}
		}
	}
	find := selfupdate.Find
	if x.opts.rollback {
		find = func(program, version string) (*selfupdate.Install, error) {
			return selfupdate.FindForRollback(x.ctx, program, version)
		}
	}
	in, err := find(program, version)
	var not *selfupdate.NotUpdatable
	if errors.As(err, &not) && !x.opts.check {
		return &management.APIError{Status: http.StatusConflict, Code: string(not.Reason), Message: not.Why}
	}
	if err != nil && !x.opts.check {
		return err
	}
	client := selfupdate.NewClient()
	if x.opts.rollback {
		to, err := selfupdate.Rollback(x.ctx, in)
		if err != nil {
			return changeRefused{err.Error()}
		}
		return localDone(x, management.CoreUpdateActionRollback, in.Version, to)
	}
	if !selfupdate.ReleaseVersion(version) {
		return &management.APIError{Status: http.StatusConflict, Code: string(selfupdate.ReasonSourceBuild), Message: "this pluxy is version " + version + ", built from source, not a release: there is no release to compare it with"}
	}
	latest, err := client.Latest(x.ctx)
	if err != nil {
		return err
	}
	n, _ := host.CompareVersions(latest, version)
	if x.opts.check || n <= 0 {
		now := time.Now()
		v := management.CoreUpdate{Version: version, Latest: latest, Newer: n > 0, CheckedAt: &now, Restart: management.CoreRestartManual}
		switch {
		case in != nil:
			v.Install = management.CoreInstall{Updatable: true, Kind: string(in.Kind), Dir: in.Dir, Program: in.Program}
			if in.HasPrevious() {
				v.Previous, _ = selfupdate.ProgramVersion(x.ctx, filepath.Join(in.Previous(), filepath.Base(in.Program)))
			}
		case not != nil:
			v.Install.Reason, v.Install.Why = string(not.Reason), not.Why
		}
		return printJSONOr(x, v, func() { printCoreUpdate(x, v) })
	}
	rel, err := client.Release(x.ctx, latest)
	var refused *selfupdate.RefusedError
	var noBuild *selfupdate.NoBuildError
	switch {
	case errors.As(err, &refused), errors.As(err, &noBuild):
		return changeRefused{err.Error()}
	case err != nil:
		return err
	}
	if !x.json {
		x.eprintf("Updating pluxy from %s to %s...\n", x.cell(version), x.cell(latest))
	}
	if err := client.Install(x.ctx, in, rel); err != nil {
		return changeRefused{err.Error()}
	}
	return localDone(x, management.CoreUpdateActionUpdate, version, latest)
}

func localDone(x *invocation, action, from, to string) error {
	done := management.CoreUpdateDone{Action: action, From: from, To: to, At: time.Now().UTC()}
	return printJSONOr(x, done, func() {
		verb := "Updated"
		if action == management.CoreUpdateActionRollback {
			verb = "Rolled back"
		}
		x.printf("%s pluxy from %s to %s. pluxy is not running here; its next start runs %s.\n", verb, x.cell(from), x.cell(to), x.cell(to))
	})
}
