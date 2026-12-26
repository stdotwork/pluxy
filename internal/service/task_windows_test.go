//go:build windows

package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeScheduler struct {
	t        *testing.T
	task     *Task
	mu       sync.Mutex
	calls    []string
	running  []chan error
	cancels  []context.CancelFunc
	failNext string
}

func newFakeScheduler(t *testing.T) *fakeScheduler {
	f := &fakeScheduler{t: t}
	f.task = &Task{Run: f.run, Name: "pluxy-S-1-5-21-test", SID: "S-1-5-21-test", TasksDir: t.TempDir(), Conhost: os.Args[0]}
	t.Cleanup(func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, c := range f.cancels {
			c()
		}
		for _, r := range f.running {
			<-r
		}
	})
	return f
}

func (f *fakeScheduler) run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, strings.Join(args[:1], " "))
	if name != "schtasks.exe" || len(args) < 3 || args[1] != "/TN" || args[2] != f.task.Name {
		return nil, fmt.Errorf("unexpected %s %v", name, args)
	}
	if f.failNext == args[0] {
		f.failNext = ""
		return nil, errors.New("schtasks.exe: ERROR: Access is denied.")
	}
	stored := filepath.Join(f.task.TasksDir, f.task.Name)
	switch args[0] {
	case "/Create":
		data, err := os.ReadFile(args[4])
		if err != nil {
			return nil, err
		}
		text, err := decodeTaskText(data)
		if err != nil {
			return nil, err
		}
		settings, rest, _ := strings.Cut(text, "<Settings>")
		return nil, os.WriteFile(stored, utf16File(settings+"<Settings>"+strings.Replace(rest, "<Enabled>true</Enabled>", "", 1)), 0o600)
	case "/Change":
		data, err := os.ReadFile(stored)
		if err != nil {
			return nil, err
		}
		text, err := decodeTaskText(data)
		if err != nil {
			return nil, err
		}
		if args[3] != "/DISABLE" {
			return nil, fmt.Errorf("unexpected schtasks %v", args)
		}
		return nil, os.WriteFile(stored, utf16File(strings.Replace(text, "<Settings>", "<Settings><Enabled>false</Enabled>", 1)), 0o600)
	case "/Delete":
		return nil, os.Remove(stored)
	case "/Run":
		data, err := os.ReadFile(stored)
		if err != nil {
			return nil, err
		}
		info, err := ParseTask(data)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		sup := Supervisor{Program: info.Unit.Program, Config: info.Unit.Config, RestartWait: 50 * time.Millisecond, StopWait: 10 * time.Second}
		go func() { done <- sup.Run(ctx) }()
		f.running, f.cancels = append(f.running, done), append(f.cancels, cancel)
		return nil, nil
	}
	return nil, fmt.Errorf("unexpected schtasks %v", args)
}

func (f *fakeScheduler) callCount(verb string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == verb {
			n++
		}
	}
	return n
}

func waitState(t *testing.T, task *Task, what string, ok func(State) bool) State {
	t.Helper()
	var st State
	waitFor(t, what, func() bool {
		s, err := task.State(context.Background())
		st = s
		return err == nil && ok(s)
	})
	return st
}

func TestTaskInstallStatusStopRemove(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(fakeCoreEnv, dir)
	f := newFakeScheduler(t)
	task, ctx := f.task, context.Background()
	want := Unit{Program: os.Args[0], Config: filepath.Join(dir, "config.json")}

	if st, err := task.State(ctx); err != nil || st.Loaded() {
		t.Fatalf("before install: %+v, %v", st, err)
	}
	res, err := task.Install(ctx, want)
	if err != nil || !res.Written || !res.Started || res.StartsAtBoot {
		t.Fatalf("install: %+v, %v", res, err)
	}
	st := waitState(t, task, "core running after its first exit", func(s State) bool { return s.Running() && s.PID != 0 && s.Restarts == 1 })
	if st.Enabled != "enabled" || st.Sub != "running" || st.Since.IsZero() {
		t.Errorf("state %+v", st)
	}
	if u, found, err := task.ReadUnit(); err != nil || !found || u.Program != want.Program || u.Config != want.Config {
		t.Errorf("ReadUnit: %+v %v %v", u, found, err)
	}

	res, err = task.Install(ctx, want)
	if err != nil || res.Written || res.Started || res.Restarted {
		t.Errorf("a second install of the same task: %+v, %v", res, err)
	}
	if err := task.Control(ctx, "start"); err != nil || f.callCount("/Run") != 1 {
		t.Errorf("start while running: %v, schtasks /Run ran %d times", err, f.callCount("/Run"))
	}
	if res, err := task.Install(ctx, Unit{Program: strings.ToUpper(want.Program), Config: strings.ToUpper(want.Config)}); err != nil || res.Written || res.Started || res.Restarted {
		t.Errorf("an install naming the same files in other letter case: %+v, %v", res, err)
	}
	if res, err = task.Install(ctx, want); err != nil {
		t.Fatal(err)
	}
	st = waitState(t, task, "core running after install", func(s State) bool { return s.Running() && s.PID != 0 })
	var other *OtherConfigError
	if _, err := task.Install(ctx, Unit{Program: want.Program, Config: filepath.Join(dir, "other", "config.json")}); !errors.As(err, &other) || other.Config != want.Config {
		t.Errorf("install for another config: %v", err)
	}

	if err := task.Control(ctx, "restart"); err != nil {
		t.Fatal(err)
	}
	waitState(t, task, "core running after restart", func(s State) bool { return s.Running() && s.PID != 0 && s.PID != st.PID })

	if err := task.Control(ctx, "stop"); err != nil {
		t.Fatal(err)
	}
	if st, err := task.State(ctx); err != nil || st.Running() || !st.Loaded() {
		t.Errorf("after stop: %+v, %v", st, err)
	}
	if err := task.Control(ctx, "start"); err != nil {
		t.Fatal(err)
	}
	waitState(t, task, "core running after start", func(s State) bool { return s.Running() && s.PID != 0 })

	removed, err := task.Remove(ctx, want.Config)
	if err != nil || !removed.Found || removed.Unit.Config != want.Config {
		t.Fatalf("remove: %+v, %v", removed, err)
	}
	if st, err := task.State(ctx); err != nil || st.Loaded() || st.Running() {
		t.Errorf("after remove: %+v, %v", st, err)
	}
	if _, err := os.Stat(filepath.Join(task.TasksDir, task.Name)); !os.IsNotExist(err) {
		t.Errorf("the task is still there: %v", err)
	}
	if n := f.callCount("/Delete"); n != 1 {
		t.Errorf("schtasks /Delete ran %d times", n)
	}
	if err := task.Control(ctx, "start"); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("start after remove: %v", err)
	}
	if removed, err := task.Remove(ctx, ""); err != nil || removed.Found {
		t.Errorf("a second remove: %+v, %v", removed, err)
	}
}

func TestTaskStartsWithTheComputerWithoutTouchingWhatRuns(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(fakeCoreEnv, dir)
	f := newFakeScheduler(t)
	task, ctx := f.task, context.Background()
	want := Unit{Program: os.Args[0], Config: filepath.Join(dir, "config.json")}
	if err := task.SetStarts(ctx, want, true); err != nil {
		t.Fatal(err)
	}
	if st, err := task.State(ctx); err != nil || st.Enabled != "enabled" || st.Running() {
		t.Fatalf("turned on beside a pluxy started by hand: %+v, %v", st, err)
	}
	if err := task.SetStarts(ctx, want, false); err != nil {
		t.Fatal(err)
	}
	if _, found, err := task.ReadUnit(); found || err != nil {
		t.Fatalf("turned off with nothing running: found %v, %v", found, err)
	}
	if _, err := task.Install(ctx, want); err != nil {
		t.Fatal(err)
	}
	before := waitState(t, task, "core running", func(s State) bool { return s.PID != 0 && s.Restarts == 1 })
	for _, on := range []bool{false, true} {
		if err := task.SetStarts(ctx, want, on); err != nil {
			t.Fatal(err)
		}
		if st, err := task.State(ctx); err != nil || (st.Enabled == "enabled") != on || st.PID != before.PID {
			t.Fatalf("set to %v while the service runs: %+v, %v", on, st, err)
		}
	}
	if err := task.Control(ctx, "stop"); err != nil {
		t.Fatal(err)
	}
}

func TestDisabledTaskKeepsRunningUntilStopped(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(fakeCoreEnv, dir)
	f := newFakeScheduler(t)
	task, ctx := f.task, context.Background()
	want := Unit{Program: os.Args[0], Config: filepath.Join(dir, "config.json")}
	if _, err := task.Install(ctx, want); err != nil {
		t.Fatal(err)
	}
	before := waitState(t, task, "core running", func(s State) bool { return s.PID != 0 && s.Restarts == 1 })
	path := filepath.Join(task.TasksDir, task.Name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text, err := decodeTaskText(data)
	if err != nil {
		t.Fatal(err)
	}
	disabled := strings.Replace(text, "<Settings>", "<Settings><Enabled>false</Enabled>", 1)
	if err := os.WriteFile(path, utf16File(disabled), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := task.Control(ctx, "restart"); err == nil || !strings.Contains(err.Error(), "pluxy service install") {
		t.Fatalf("restart of disabled task: %v", err)
	}
	if st, err := task.State(ctx); err != nil || st.PID != before.PID || st.Enabled != "disabled" {
		t.Fatalf("after refused restart: %+v, %v", st, err)
	}
	if err := task.Control(ctx, "stop"); err != nil {
		t.Fatal(err)
	}
	if err := task.Control(ctx, "start"); err == nil || !strings.Contains(err.Error(), task.Name) {
		t.Errorf("start of disabled task: %v", err)
	}
	if f.callCount("/Run") != 1 || f.callCount("/Create") != 1 {
		t.Errorf("unexpected calls after installation: %v", f.calls)
	}
}

func TestTaskInstallSaysWhatSchedulerRefused(t *testing.T) {
	dir := t.TempDir()
	f := newFakeScheduler(t)
	f.failNext = "/Create"
	_, err := f.task.Install(context.Background(), Unit{Program: os.Args[0], Config: filepath.Join(dir, "config.json")})
	if err == nil || !strings.Contains(err.Error(), "Access is denied") {
		t.Fatalf("install: %v", err)
	}
	if slices.Contains(f.calls, "/Run") {
		t.Errorf("ran a task that was not registered: %v", f.calls)
	}
}

var procGetOEMCP = kernel32.NewProc("GetOEMCP")

func TestFromOEM(t *testing.T) {
	cp, _, _ := procGetOEMCP.Call()
	in, want := []byte(`C:\Users\Zo`), `C:\Users\Zo`
	if cp == 437 || cp == 850 {
		in, want = append(in, 0x89), want+"ë"
	}
	got, err := fromOEM(in)
	if err != nil || string(got) != want {
		t.Errorf("fromOEM in code page %d = %q, %v; want %q", cp, got, err, want)
	}
}
