//go:build windows

package service

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/stdotwork/pluxy/internal/private"
)

type Task struct {
	Run      Runner
	Name     string
	SID      string
	TasksDir string
	Conhost  string
}

func newManager(getenv func(string) string) (Manager, error) { return NewTask(getenv) }

func NewTask(getenv func(string) string) (*Task, error) {
	u, err := user.Current()
	if err != nil {
		return nil, fmt.Errorf("finding who is signed in: %w", err)
	}
	root := getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	return &Task{
		Run:      commandRunner(os.Environ()),
		Name:     taskPrefix + u.Uid,
		SID:      u.Uid,
		TasksDir: filepath.Join(root, "System32", "Tasks"),
		Conhost:  filepath.Join(root, "System32", "conhost.exe"),
	}, nil
}

func (t *Task) schtasks(ctx context.Context, args ...string) ([]byte, error) {
	return t.Run(ctx, "schtasks.exe", args...)
}

func (t *Task) Check(context.Context) error {
	if _, err := exec.LookPath("schtasks.exe"); err != nil {
		return fmt.Errorf("%w (schtasks.exe was not found)", ErrUnsupported)
	}
	if _, err := os.Stat(t.Conhost); err != nil {
		return fmt.Errorf("%w (%s was not found)", ErrUnsupported, t.Conhost)
	}
	return nil
}

func (t *Task) Where() (kind, place string) { return "task", t.Name }

func (t *Task) Logs(config string) string { return filepath.Join(LogsDir(config), OutputFile) }

func (t *Task) StartsAtBoot() bool { return false }

func (t *Task) Starts() string { return "when you sign in" }

func (t *Task) BootTip() string { return "" }

func (t *Task) read() (TaskInfo, bool, error) {
	data, err := private.ReadFile(filepath.Join(t.TasksDir, t.Name))
	if errors.Is(err, fs.ErrNotExist) {
		return TaskInfo{}, false, nil
	}
	if errors.Is(err, fs.ErrPermission) {
		data, err = t.schtasks(context.Background(), "/Query", "/TN", t.Name, "/XML")
		if err == nil {
			data, err = fromOEM(data)
		}
	}
	if err != nil {
		return TaskInfo{}, false, fmt.Errorf("reading pluxy's sign-in task: %w", err)
	}
	info, err := ParseTask(data)
	if err != nil {
		return TaskInfo{}, true, fmt.Errorf("the sign-in task %s: %w; delete it in Task Scheduler to install pluxy's service", t.Name, err)
	}
	return info, true, nil
}

func (t *Task) ReadUnit() (Unit, bool, error) {
	info, found, err := t.read()
	return info.Unit, found, err
}

func (t *Task) State(context.Context) (State, error) {
	info, found, err := t.read()
	if err != nil {
		return State{}, err
	}
	if !found {
		return State{Load: "not-found", Active: "inactive", Sub: "dead"}, nil
	}
	st := State{Load: "loaded", Fragment: t.Name, Enabled: "disabled", Active: "inactive", Sub: "dead"}
	if info.Enabled {
		st.Enabled = "enabled"
	}
	run, running, err := ReadRunState(LogsDir(info.Unit.Config))
	if err != nil {
		return st, err
	}
	if !running {
		return st, nil
	}
	st.Active, st.Sub, st.Restarts = "active", "running", run.Restarts
	switch {
	case run.Waiting:
		st.Active, st.Sub = "activating", "auto-restart"
	case run.CorePID == 0:
		st.Active, st.Sub = "activating", "start"
	default:
		st.PID, st.Since = run.CorePID, run.Since
	}
	return st, nil
}

func (t *Task) Install(ctx context.Context, want Unit) (Installed, error) {
	have, found, err := t.read()
	if err != nil {
		return Installed{}, err
	}
	if found && !SameConfig(have.Unit.Config, want.Config) {
		return Installed{}, &OtherConfigError{Config: have.Unit.Config}
	}
	res := Installed{Unit: want}
	if !found || !strings.EqualFold(have.Unit.Program, want.Program) || !SameConfig(have.Unit.Config, want.Config) || !have.Enabled {
		if err := t.register(ctx, want); err != nil {
			return res, err
		}
		res.Written = true
	}
	_, running, err := ReadRunState(LogsDir(want.Config))
	if err != nil {
		return res, err
	}
	switch {
	case running && res.Written:
		if err := t.stop(ctx, want); err != nil {
			return res, err
		}
		_, err = t.schtasks(ctx, "/Run", "/TN", t.Name)
		res.Restarted = err == nil
	case !running:
		_, err = t.schtasks(ctx, "/Run", "/TN", t.Name)
		res.Started = err == nil
	}
	return res, err
}

func (t *Task) SetStarts(ctx context.Context, want Unit, on bool) error {
	have, found, err := t.read()
	if err != nil {
		return err
	}
	if found && !SameConfig(have.Unit.Config, want.Config) {
		return &OtherConfigError{Config: have.Unit.Config}
	}
	if on {
		if found && have.Enabled {
			return nil
		}
		return t.register(ctx, want)
	}
	if !found {
		return nil
	}
	_, running, err := ReadRunState(LogsDir(want.Config))
	if err != nil {
		return err
	}
	if !running {
		_, err := t.Remove(ctx, want.Config)
		return err
	}
	_, err = t.schtasks(ctx, "/Change", "/TN", t.Name, "/DISABLE")
	return err
}

func (t *Task) register(ctx context.Context, u Unit) error {
	data, err := RenderTask(u, t.SID)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "pluxy-task-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "task.xml")
	if err := private.WritePath(file, data, private.WriteOptions{Mode: 0o600}); err != nil {
		return err
	}
	_, err = t.schtasks(ctx, "/Create", "/TN", t.Name, "/XML", file, "/F")
	return err
}

func (t *Task) stop(ctx context.Context, u Unit) error {
	dir := LogsDir(u.Config)
	run, running, err := ReadRunState(dir)
	if err != nil || !running {
		return err
	}
	asked := askToStop(run.PID)
	deadline := time.Now().Add(stopWait + 5*time.Second)
	if !asked {
		deadline = time.Now()
	}
	for {
		if _, running, err := ReadRunState(dir); err == nil && !running {
			return nil
		}
		if time.Now().After(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	endProcess(run.PID)
	if run.CorePID != 0 {
		endProcess(run.CorePID)
	}
	for range 25 {
		if _, running, err := ReadRunState(dir); err == nil && !running {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("pluxy's background service (PID %d) did not stop", run.PID)
}

func (t *Task) Remove(ctx context.Context, config string) (Removed, error) {
	have, found, err := t.read()
	if err != nil {
		return Removed{}, err
	}
	if found && config != "" && !SameConfig(have.Unit.Config, config) {
		return Removed{}, &OtherConfigError{Config: have.Unit.Config}
	}
	res := Removed{Unit: have.Unit, Found: found}
	if !found {
		return res, nil
	}
	if err := t.stop(ctx, have.Unit); err != nil {
		return res, err
	}
	if _, err := t.schtasks(ctx, "/Delete", "/TN", t.Name, "/F"); err != nil {
		return res, err
	}
	_ = os.Remove(filepath.Join(LogsDir(have.Unit.Config), RunStateFile))
	return res, nil
}

func (t *Task) Control(ctx context.Context, verb string) error {
	info, found, err := t.read()
	if err != nil {
		return err
	}
	if !found {
		return ErrNotInstalled
	}
	if verb == "stop" {
		return t.stop(ctx, info.Unit)
	}
	if verb != "restart" {
		if _, running, err := ReadRunState(LogsDir(info.Unit.Config)); err != nil || running {
			return err
		}
	}
	if !info.Enabled {
		return fmt.Errorf("pluxy's sign-in task %s is turned off. To turn it on again, run: pluxy service install", t.Name)
	}
	if verb == "restart" {
		if err := t.stop(ctx, info.Unit); err != nil {
			return err
		}
	}
	_, err = t.schtasks(ctx, "/Run", "/TN", t.Name)
	return err
}

func (t *Task) Journal(_ context.Context, lines int) string {
	u, found, err := t.ReadUnit()
	if err != nil || !found {
		return ""
	}
	return LastLines(t.Logs(u.Config), lines)
}

const cpOEM = 1

var procMultiByteToWideChar = kernel32.NewProc("MultiByteToWideChar")

func fromOEM(b []byte) ([]byte, error) {
	if len(b) == 0 {
		return b, nil
	}
	n, _, err := procMultiByteToWideChar.Call(cpOEM, 0, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), 0, 0)
	if n == 0 {
		return nil, fmt.Errorf("MultiByteToWideChar: %w", err)
	}
	wide := make([]uint16, n)
	n, _, err = procMultiByteToWideChar.Call(cpOEM, 0, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), uintptr(unsafe.Pointer(&wide[0])), n)
	if n == 0 {
		return nil, fmt.Errorf("MultiByteToWideChar: %w", err)
	}
	return []byte(string(utf16.Decode(wide[:n]))), nil
}
