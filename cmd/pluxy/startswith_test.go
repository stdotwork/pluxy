package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/internal/service"
	"github.com/stdotwork/pluxy/management"
)

type unitOnly struct {
	service.Manager
	unit  service.Unit
	found bool
	read  error
	check error

	enabled string
}

func (u unitOnly) ReadUnit() (service.Unit, bool, error) { return u.unit, u.found, u.read }
func (u unitOnly) State(context.Context) (service.State, error) {
	return service.State{Enabled: u.enabled}, nil
}
func (u unitOnly) Check(context.Context) error { return u.check }

func TestStartsWithComputer(t *testing.T) {
	dir := t.TempDir()
	config, other := filepath.Join(dir, "config.json"), filepath.Join(dir, "other.json")
	for _, c := range []struct {
		name          string
		sd            unitOnly
		elsewhere     bool
		starts, known bool
	}{
		{"nothing starts it", unitOnly{}, false, false, true},
		{"pluxy's service runs this config", unitOnly{unit: service.Unit{Config: config}, found: true}, true, true, true},
		{"pluxy's service is turned off", unitOnly{unit: service.Unit{Config: config}, found: true, enabled: "disabled"}, true, false, true},
		{"pluxy's service runs another config", unitOnly{unit: service.Unit{Config: other}, found: true}, false, false, false},
		{"a unit file pluxy cannot read", unitOnly{found: true, read: errors.New("not ours")}, false, false, false},
		{"another service manager runs it", unitOnly{}, true, false, false},
		{"no service manager pluxy can use, as in a container", unitOnly{check: errors.New("no bus")}, false, false, false},
	} {
		starts, known := startsWithComputer(context.Background(), c.sd, config, c.elsewhere)
		if starts != c.starts || known != c.known {
			t.Errorf("%s: starts %v known %v, want %v %v", c.name, starts, known, c.starts, c.known)
		}
	}
}

func TestServiceCommandRunsTheSameConfigInAnyTerminal(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{"HOME": dir, "USERPROFILE": dir, "LOCALAPPDATA": dir, "APPDATA": dir}
	getenv := func(name string) string { return env[name] }
	usual, _, err := defaultConfig(getenv)
	if err != nil {
		t.Fatal(err)
	}
	usual = absPath(usual)
	if got := serviceCommand("linux", getenv, usual); got != "pluxy stop && pluxy service install" {
		t.Errorf("the usual config: %q", got)
	}
	if got := serviceCommand("windows", getenv, usual); got != "pluxy stop; pluxy service install" {
		t.Errorf("on Windows: %q", got)
	}
	moved := filepath.Join(dir, "my pluxy", "config.json")
	want := `pluxy stop --config "` + moved + `" && pluxy service install --config "` + moved + `"`
	if got := serviceCommand("linux", getenv, moved); got != want {
		t.Errorf("another config: %q, want %q", got, want)
	}
	env["PLUXY_HOME"] = filepath.Dir(moved)
	if got := serviceCommand("linux", getenv, moved); got != want {
		t.Errorf("a config only this process's PLUXY_HOME names: %q, want %q", got, want)
	}
}

const fakeServiceCommand = "pluxy stop && pluxy service install"

func setUpWalk(t *testing.T, serviceCommand string) *fakeWalk {
	f := freshWalk(t)
	f.pick("pluxy/claude")["installed"] = true
	f.accounts = []map[string]any{{"id": "a1", "name": "Work", "extension": "pluxy/claude", "state": "active", "health": map[string]any{"state": "ok"}}}
	f.running = []string{"pluxy/claude"}
	f.serviceCommand = serviceCommand
	return f
}

func TestSetupEndsWithHowToStartPluxyWithTheComputer(t *testing.T) {
	const line = "pluxy will not start by itself after the computer it runs on restarts. To change that, run there: " + fakeServiceCommand + "\n"
	f := setUpWalk(t, fakeServiceCommand)
	out, errOut, code := f.walk("\n\n\n\n\n")
	if code != 0 || !strings.HasSuffix(out, line) || !strings.Contains(out, "Setup is finished.") {
		t.Errorf("first run: exit %d\n%s\n%s", code, out, errOut)
	}
	out, errOut, code = f.walk("\n\n\n\n\n")
	if code != 0 || !strings.HasSuffix(out, "Setup is finished already.\n"+line) {
		t.Errorf("run again: exit %d\n%s\n%s", code, out, errOut)
	}

	out, _, code = runWithTerminalsTTY(setUpWalk(t, fakeServiceCommand).srv, false, false, false, nil, "setup", "--yes")
	if code != exitOK || !strings.HasSuffix(out, line) {
		t.Errorf("--yes: exit %d\n%s", code, out)
	}
	rep, out, _, code := setUpWalk(t, fakeServiceCommand).yes()
	if code != exitOK || rep.Core.ServiceCommand != fakeServiceCommand || strings.Join(rep.Next, "|") != "pluxy tool test claude-code" {
		t.Errorf("--yes --json: exit %d\n%s", code, out)
	}
}

func TestSetupSaysNothingOfTheComputerWhenCoreReportsNothing(t *testing.T) {
	out, _, code := setUpWalk(t, "").walk("\n\n\n\n\n")
	if code != 0 || strings.Contains(out, "restarts") {
		t.Errorf("walk: exit %d\n%s", code, out)
	}
	out, _, code = runWithTerminalsTTY(setUpWalk(t, "").srv, false, false, false, nil, "setup", "--yes")
	if code != exitOK || strings.Contains(out, "restarts") {
		t.Errorf("--yes: exit %d\n%s", code, out)
	}
	if _, out, _, _ = setUpWalk(t, "").yes(); strings.Contains(out, "service_command") {
		t.Errorf("--yes --json: %s", out)
	}
	unfinished := freshWalk(t)
	unfinished.running, unfinished.serviceCommand = []string{}, fakeServiceCommand
	out, _, code = runWithTerminalsTTY(unfinished.srv, false, false, false, nil, "setup", "--yes")
	if code != exitWaiting || strings.Contains(out, "restarts") {
		t.Errorf("--yes with a step to do: exit %d\n%s", code, out)
	}
}

func TestStatusSaysWhenPluxyWillNotStartWithTheComputer(t *testing.T) {
	no, yes := false, true
	for _, c := range []struct {
		starts  *bool
		command string
		want    string
	}{
		{&no, fakeServiceCommand, "starts with the computer: no (" + fakeServiceCommand + " changes that)\n"},
		{&yes, "", "starts with the computer: yes\n"},
		{nil, "", ""},
	} {
		var out strings.Builder
		printStatus(&invocation{stdout: &out}, management.Status{Version: "1.2.3", StartsWithComputer: c.starts, ServiceCommand: c.command})
		if got := strings.Contains(out.String(), "starts with the computer"); got != (c.want != "") || !strings.Contains(out.String(), c.want) {
			t.Errorf("status %q, want %q", out.String(), c.want)
		}
	}
}
