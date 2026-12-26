//go:build unix

package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type fakeLaunchctl struct {
	t           *testing.T
	l           *Launchd
	noGUI       bool
	vanishOnOut bool
	mu          sync.Mutex
	calls       []string
	loaded      map[string]bool
	off         bool
	cancel      context.CancelFunc
	done        chan error
	ending      bool
	signals     []string
}

func newFakeLaunchctl(t *testing.T) *fakeLaunchctl {
	f := &fakeLaunchctl{t: t, loaded: map[string]bool{}}
	f.l = &Launchd{Run: f.run, Dir: filepath.Join(t.TempDir(), "Library", "LaunchAgents"), UID: 501, Signal: f.signal}
	t.Cleanup(func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.endSupervisor()
	})
	return f
}

func (f *fakeLaunchctl) signal(pid int, sig syscall.Signal) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.signals = append(f.signals, fmt.Sprintf("%d %v", pid, sig))
	if pid != os.Getpid() || sig != syscall.SIGTERM || f.cancel == nil {
		return errors.New("the fake signals only the supervisor it runs")
	}
	f.askToEnd()
	return nil
}

func (f *fakeLaunchctl) startSupervisor(u Unit) {
	if f.cancel != nil {
		if !f.ending {
			return
		}
		<-f.done
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	sup := Supervisor{Program: u.Program, Config: u.Config, RestartWait: 50 * time.Millisecond, StopWait: 10 * time.Second}
	go func() { done <- sup.Run(ctx) }()
	f.cancel, f.done, f.ending = cancel, done, false
}

func (f *fakeLaunchctl) askToEnd() {
	if f.cancel != nil {
		f.cancel()
		f.ending = true
	}
}

func (f *fakeLaunchctl) endSupervisor() {
	if f.cancel == nil {
		return
	}
	f.cancel()
	<-f.done
	f.cancel, f.done = nil, nil
}

func (f *fakeLaunchctl) runOutside(u Unit) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.startSupervisor(u)
}

func (f *fakeLaunchctl) crash() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.endSupervisor()
}

func (f *fakeLaunchctl) run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if name == "launchctl" && len(args) == 2 && args[0] == "print-disabled" {
		state := "enabled"
		if f.off {
			state = "disabled"
		}
		return []byte("disabled services = {\n\t\"com.example.other\" => disabled\n\t\"" + AgentLabel + "\" => " + state + "\n}\n"), nil
	}
	f.calls = append(f.calls, strings.Join(args, " "))
	if name != "launchctl" || len(args) < 2 {
		return nil, fmt.Errorf("unexpected %s %v", name, args)
	}
	target := args[1]
	domain, label := target, ""
	if d, rest, ok := strings.Cut(target, "/501/"); ok {
		domain, label = d+"/501", rest
	}
	if domain != "gui/501" && domain != "user/501" || label != "" && label != AgentLabel {
		return nil, fmt.Errorf("launchctl %v: unexpected target", args)
	}
	if domain == "gui/501" && f.noGUI {
		return nil, errors.New("Could not find domain for port identifier: gui/501")
	}
	switch {
	case args[0] == "print" && label == "":
		return []byte("gui/501 = {\n}\n"), nil
	case args[0] == "print":
		if !f.loaded[domain] {
			return nil, fmt.Errorf("Could not find service %q in domain for port", label)
		}
		return []byte(target + " = {\n}\n"), nil
	case (args[0] == "enable" || args[0] == "disable") && label != "":
		f.off = args[0] == "disable"
		return nil, nil
	case args[0] == "bootstrap" && label == "" && len(args) == 3:
		if f.loaded[domain] {
			return nil, errors.New("Bootstrap failed: 5: Input/output error")
		}
		data, err := os.ReadFile(args[2])
		if err != nil {
			return nil, err
		}
		u, err := ParseAgent(data)
		if err != nil {
			return nil, err
		}
		f.loaded[domain] = true
		f.startSupervisor(u)
		return nil, nil
	case args[0] == "bootout" && label != "":
		if !f.loaded[domain] {
			return nil, errors.New("Boot-out failed: 3: No such process")
		}
		f.loaded[domain] = false
		f.askToEnd()
		if f.vanishOnOut {
			return nil, errors.New("Boot-out failed: 3: No such process")
		}
		return nil, nil
	case args[0] == "kickstart" && label != "":
		if !f.loaded[domain] {
			return nil, errors.New("Could not find service")
		}
		data, err := os.ReadFile(f.l.PlistPath())
		if err != nil {
			return nil, err
		}
		u, err := ParseAgent(data)
		if err != nil {
			return nil, err
		}
		f.startSupervisor(u)
		return nil, nil
	}
	return nil, fmt.Errorf("unexpected launchctl %v", args)
}

func (f *fakeLaunchctl) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.calls
	f.calls = nil
	return c
}

func waitAgentState(t *testing.T, l *Launchd, what string, ok func(State) bool) State {
	t.Helper()
	var st State
	waitFor(t, what, func() bool {
		s, err := l.State(context.Background())
		st = s
		return err == nil && ok(s)
	})
	return st
}

func checkCalls(t *testing.T, step string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s ran\n  launchctl %s\nwant\n  launchctl %s", step, strings.Join(got, "\n  launchctl "), strings.Join(want, "\n  launchctl "))
	}
}

func TestLaunchdInstallStatusStopRemove(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(fakeCoreEnv, dir)
	f := newFakeLaunchctl(t)
	l, ctx := f.l, context.Background()
	want := Unit{Program: os.Args[0], Config: filepath.Join(dir, "my pluxy", "config.json"), Path: []string{"/opt/homebrew/bin", "/usr/bin"}}
	plist, job := l.PlistPath(), "gui/501/"+AgentLabel
	loadedChecks := []string{"print " + job, "print user/501/" + AgentLabel}

	if err := l.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if st, err := l.State(ctx); err != nil || st.Loaded() {
		t.Fatalf("before install: %+v, %v", st, err)
	}
	f.take()
	res, err := l.Install(ctx, want)
	if err != nil || !res.Written || !res.Started || res.Restarted || res.StartsAtBoot {
		t.Fatalf("install: %+v, %v", res, err)
	}
	checkCalls(t, "the first install", f.take(), append(loadedChecks, "enable "+job, "bootstrap gui/501 "+plist)...)
	if info, err := os.Stat(plist); err != nil || info.Mode().Perm() != 0o644 {
		t.Errorf("the plist: %v, %v", info, err)
	}
	st := waitAgentState(t, l, "core running after its first exit", func(s State) bool { return s.Running() && s.PID != 0 && s.Restarts == 1 })
	if st.Enabled != "enabled" || st.Sub != "running" || st.Fragment != plist || st.Since.IsZero() {
		t.Errorf("state %+v", st)
	}
	if kind, place := l.Where(); kind != "launch agent" || place != plist {
		t.Errorf("Where = %q %q", kind, place)
	}
	if got := l.Logs(want.Config); got != filepath.Join(dir, "my pluxy", "logs", "service.log") {
		t.Errorf("Logs = %q", got)
	}
	waitFor(t, "the journal to show core's second start", func() bool { return strings.Contains(l.Journal(ctx, 5), "fake core start 2") })

	if res, err := l.Install(ctx, want); err != nil || res.Written || res.Started || res.Restarted {
		t.Errorf("a second install of the same agent: %+v, %v", res, err)
	}
	checkCalls(t, "the same install again", f.take(), loadedChecks...)
	if err := l.Control(ctx, "start"); err != nil {
		t.Fatal(err)
	}
	checkCalls(t, "start while running", f.take(), loadedChecks...)

	var other *OtherConfigError
	if _, err := l.Install(ctx, Unit{Program: want.Program, Config: filepath.Join(dir, "other", "config.json")}); !errors.As(err, &other) || other.Config != want.Config {
		t.Errorf("install for another config: %v", err)
	}
	if _, err := l.Remove(ctx, filepath.Join(dir, "other", "config.json")); !errors.As(err, &other) {
		t.Errorf("remove for another config: %v", err)
	}
	checkCalls(t, "refusing another config", f.take())

	want.Path = []string{"/usr/local/bin", "/usr/bin"}
	res, err = l.Install(ctx, want)
	if err != nil || !res.Written || !res.Restarted || res.Started {
		t.Fatalf("install with a new PATH: %+v, %v", res, err)
	}
	checkCalls(t, "an install that changed the plist", f.take(), slices.Concat(loadedChecks, loadedChecks, []string{"bootout " + job, "enable " + job, "bootstrap gui/501 " + plist})...)
	st = waitAgentState(t, l, "core running after the new install", func(s State) bool { return s.Running() && s.PID != 0 })

	f.crash()
	if res, err := l.Install(ctx, want); err != nil || res.Written || !res.Started {
		t.Errorf("install while launchd holds the agent but it is not running: %+v, %v", res, err)
	}
	checkCalls(t, "an install after a crash", f.take(), append(loadedChecks, "kickstart "+job)...)
	st = waitAgentState(t, l, "core running after kickstart", func(s State) bool { return s.Running() && s.PID != 0 })

	if err := l.Control(ctx, "restart"); err != nil {
		t.Fatal(err)
	}
	checkCalls(t, "restart", f.take(), slices.Concat(loadedChecks, []string{"bootout " + job}, loadedChecks, []string{"enable " + job, "bootstrap gui/501 " + plist})...)
	waitAgentState(t, l, "core running after restart", func(s State) bool { return s.Running() && s.PID != 0 && s.PID != st.PID })

	if err := l.Control(ctx, "stop"); err != nil {
		t.Fatal(err)
	}
	checkCalls(t, "stop", f.take(), append(loadedChecks, "bootout "+job)...)
	if st, err := l.State(ctx); err != nil || st.Running() || !st.Loaded() || st.Enabled != "enabled" {
		t.Errorf("after stop: %+v, %v", st, err)
	}
	if err := l.Control(ctx, "start"); err != nil {
		t.Fatal(err)
	}
	checkCalls(t, "start after stop", f.take(), append(loadedChecks, "enable "+job, "bootstrap gui/501 "+plist)...)
	waitAgentState(t, l, "core running after start", func(s State) bool { return s.Running() && s.PID != 0 })

	removed, err := l.Remove(ctx, want.Config)
	if err != nil || !removed.Found || removed.Unit.Config != want.Config {
		t.Fatalf("remove: %+v, %v", removed, err)
	}
	checkCalls(t, "remove", f.take(), append(loadedChecks, "bootout "+job)...)
	if st, err := l.State(ctx); err != nil || st.Loaded() || st.Running() {
		t.Errorf("after remove: %+v, %v", st, err)
	}
	for _, p := range []string{plist, filepath.Join(LogsDir(want.Config), RunStateFile)} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", p, err)
		}
	}
	if _, err := os.Stat(l.Logs(want.Config)); err != nil {
		t.Errorf("remove took the log: %v", err)
	}
	if err := l.Control(ctx, "start"); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("start after remove: %v", err)
	}
	if removed, err := l.Remove(ctx, ""); err != nil || removed.Found {
		t.Errorf("a second remove: %+v, %v", removed, err)
	}
	checkCalls(t, "after remove", f.take())
	if len(f.signals) != 0 {
		t.Errorf("signalled %v while launchd ran the supervisor", f.signals)
	}
}

func TestLaunchdStartsWithTheComputerWithoutTouchingWhatRuns(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(fakeCoreEnv, dir)
	f, ctx := newFakeLaunchctl(t), context.Background()
	want := Unit{Program: os.Args[0], Config: filepath.Join(dir, "config.json")}
	if err := f.l.SetStarts(ctx, want, true); err != nil {
		t.Fatal(err)
	}
	if st, err := f.l.State(ctx); err != nil || st.Enabled != "enabled" || st.Running() {
		t.Fatalf("turned on beside a pluxy started by hand: %+v, %v", st, err)
	}
	if err := f.l.SetStarts(ctx, want, false); err != nil {
		t.Fatal(err)
	}
	if _, found, err := f.l.ReadUnit(); found || err != nil {
		t.Fatalf("turned off with nothing running: found %v, %v", found, err)
	}
	if _, err := f.l.Install(ctx, want); err != nil {
		t.Fatal(err)
	}
	before := waitAgentState(t, f.l, "core running", func(s State) bool { return s.PID != 0 })
	if err := f.l.SetStarts(ctx, want, false); err != nil {
		t.Fatal(err)
	}
	if st, err := f.l.State(ctx); err != nil || st.Enabled != "disabled" || st.PID != before.PID {
		t.Fatalf("turned off while the service runs: %+v, %v", st, err)
	}
	if _, err := f.l.Install(ctx, want); err != nil {
		t.Fatal(err)
	}
	if st, err := f.l.State(ctx); err != nil || st.Enabled != "enabled" {
		t.Fatalf("installed again: %+v, %v", st, err)
	}
	var other *OtherConfigError
	if err := f.l.SetStarts(ctx, Unit{Program: os.Args[0], Config: filepath.Join(dir, "other.json")}, true); !errors.As(err, &other) {
		t.Fatalf("another config: %v", err)
	}
}

func TestLaunchdRemoveOfAStoppedAgentBootsNothingOut(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(fakeCoreEnv, dir)
	f := newFakeLaunchctl(t)
	l, ctx := f.l, context.Background()
	want := Unit{Program: os.Args[0], Config: filepath.Join(dir, "config.json")}
	if _, err := l.Install(ctx, want); err != nil {
		t.Fatal(err)
	}
	if err := l.Control(ctx, "stop"); err != nil {
		t.Fatal(err)
	}
	f.take()
	if removed, err := l.Remove(ctx, ""); err != nil || !removed.Found {
		t.Fatalf("remove: %+v, %v", removed, err)
	}
	checkCalls(t, "removing a stopped agent", f.take(), "print gui/501/"+AgentLabel, "print user/501/"+AgentLabel)
	if _, err := os.Stat(l.PlistPath()); !os.IsNotExist(err) {
		t.Errorf("the plist is still there: %v", err)
	}
}

func TestLaunchdStopToleratesAJobThatWentAwayDuringBootout(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(fakeCoreEnv, dir)
	f := newFakeLaunchctl(t)
	l, ctx := f.l, context.Background()
	want := Unit{Program: os.Args[0], Config: filepath.Join(dir, "config.json")}
	if _, err := l.Install(ctx, want); err != nil {
		t.Fatal(err)
	}
	waitAgentState(t, l, "core running", func(s State) bool { return s.Running() && s.PID != 0 })
	f.vanishOnOut = true
	if err := l.Control(ctx, "stop"); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if st, err := l.State(ctx); err != nil || st.Running() {
		t.Errorf("after stop: %+v, %v", st, err)
	}
}

func TestLaunchdUsesTheUserDomainWithoutAScreenSession(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(fakeCoreEnv, dir)
	f := newFakeLaunchctl(t)
	f.noGUI = true
	l, ctx := f.l, context.Background()
	if res, err := l.Install(ctx, Unit{Program: os.Args[0], Config: filepath.Join(dir, "config.json")}); err != nil || !res.Started {
		t.Fatalf("install: %+v, %v", res, err)
	}
	job := "user/501/" + AgentLabel
	checkCalls(t, "install over SSH", f.take(), "print gui/501", "print gui/501/"+AgentLabel, "print "+job, "enable "+job, "bootstrap user/501 "+l.PlistPath())
	waitAgentState(t, l, "core running", func(s State) bool { return s.Running() && s.PID != 0 })
}

func TestLaunchdInstallStopsASupervisorRunningOutsideLaunchd(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(fakeCoreEnv, dir)
	f := newFakeLaunchctl(t)
	l, ctx := f.l, context.Background()
	want := Unit{Program: os.Args[0], Config: filepath.Join(dir, "config.json")}
	f.runOutside(want)
	waitAgentState(t, l, "the outside supervisor running", func(State) bool {
		_, running, err := ReadRunState(LogsDir(want.Config))
		return err == nil && running
	})
	res, err := l.Install(ctx, want)
	if err != nil || !res.Restarted {
		t.Fatalf("install: %+v, %v", res, err)
	}
	if want := []string{fmt.Sprintf("%d terminated", os.Getpid())}; !slices.Equal(f.signals, want) {
		t.Errorf("signals %v, want %v", f.signals, want)
	}
	waitAgentState(t, l, "core running under launchd", func(s State) bool { return s.Running() && s.PID != 0 })
}

func TestLaunchdCheckWithoutLaunchctl(t *testing.T) {
	l := &Launchd{Run: func(context.Context, string, ...string) ([]byte, error) {
		return nil, &exec.Error{Name: "launchctl", Err: exec.ErrNotFound}
	}, Dir: t.TempDir(), UID: 501}
	if err := l.Check(context.Background()); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Check = %v", err)
	}
}

func TestLaunchdControlNeedsAnInstall(t *testing.T) {
	f := newFakeLaunchctl(t)
	if err := f.l.Control(context.Background(), "start"); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("start = %v", err)
	}
}

func TestLaunchdRefusesAPlistItDidNotWrite(t *testing.T) {
	f := newFakeLaunchctl(t)
	if err := os.MkdirAll(f.l.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	foreign := `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>Label</key><string>dev.pluxy.core</string></dict></plist>`
	if err := os.WriteFile(f.l.PlistPath(), []byte(foreign), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := f.l.Install(context.Background(), Unit{Program: "/p", Config: filepath.Join(t.TempDir(), "c.json")})
	if !errors.Is(err, ErrNotOurs) {
		t.Errorf("install over a foreign plist: %v", err)
	}
	if b, _ := os.ReadFile(f.l.PlistPath()); string(b) != foreign {
		t.Errorf("the foreign plist was changed: %s", b)
	}
	if len(f.take()) != 0 {
		t.Errorf("ran launchctl for a foreign plist")
	}
}
