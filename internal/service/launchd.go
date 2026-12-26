//go:build unix

package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/stdotwork/pluxy/internal/private"
)

type Launchd struct {
	Run    Runner
	Dir    string
	UID    int
	Signal func(pid int, sig syscall.Signal) error
	domain string
}

func NewLaunchd(getenv func(string) string) (*Launchd, error) {
	h := getenv("HOME")
	if h == "" || !filepath.IsAbs(h) {
		if u, err := user.Current(); err == nil {
			h = u.HomeDir
		}
	}
	if h == "" || !filepath.IsAbs(h) {
		return nil, errors.New("$HOME is not set to an absolute path, so there is no folder for launch agents")
	}
	return &Launchd{
		Run:    commandRunner(os.Environ()),
		Dir:    filepath.Join(h, "Library", "LaunchAgents"),
		UID:    os.Getuid(),
		Signal: syscall.Kill,
	}, nil
}

func (l *Launchd) PlistPath() string { return filepath.Join(l.Dir, AgentLabel+".plist") }

func (l *Launchd) Where() (kind, place string) { return "launch agent", l.PlistPath() }

func (l *Launchd) Logs(config string) string { return filepath.Join(LogsDir(config), OutputFile) }

func (l *Launchd) StartsAtBoot() bool { return false }

func (l *Launchd) Starts() string { return "when you sign in" }

func (l *Launchd) BootTip() string { return "" }

func (l *Launchd) launchctl(ctx context.Context, args ...string) ([]byte, error) {
	return l.Run(ctx, "launchctl", args...)
}

func (l *Launchd) guiDomain() string  { return "gui/" + strconv.Itoa(l.UID) }
func (l *Launchd) userDomain() string { return "user/" + strconv.Itoa(l.UID) }

func (l *Launchd) Check(ctx context.Context) error {
	_, err := l.target(ctx)
	return err
}

func (l *Launchd) target(ctx context.Context) (string, error) {
	if l.domain != "" {
		return l.domain, nil
	}
	_, err := l.launchctl(ctx, "print", l.guiDomain())
	var missing *exec.Error
	switch {
	case errors.As(err, &missing):
		return "", fmt.Errorf("%w (launchctl was not found)", ErrUnsupported)
	case err != nil:
		l.domain = l.userDomain()
	default:
		l.domain = l.guiDomain()
	}
	return l.domain, nil
}

func (l *Launchd) loaded(ctx context.Context) []string {
	var in []string
	for _, d := range []string{l.guiDomain(), l.userDomain()} {
		if l.loadedIn(ctx, d) {
			in = append(in, d)
		}
	}
	return in
}

func (l *Launchd) loadedIn(ctx context.Context, domain string) bool {
	_, err := l.launchctl(ctx, "print", domain+"/"+AgentLabel)
	return err == nil
}

func (l *Launchd) ReadUnit() (Unit, bool, error) {
	data, err := private.ReadFile(l.PlistPath())
	if errors.Is(err, fs.ErrNotExist) {
		return Unit{}, false, nil
	}
	if err != nil {
		return Unit{}, false, err
	}
	u, err := ParseAgent(data)
	if err != nil {
		return Unit{}, true, fmt.Errorf("%s: %w; move it away to install pluxy's service", l.PlistPath(), err)
	}
	return u, true, nil
}

func (l *Launchd) write(u Unit) (bool, error) {
	data, err := u.RenderAgent()
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(LogsDir(u.Config), 0o700); err != nil {
		return false, err
	}
	if old, err := private.ReadFile(l.PlistPath()); err == nil && bytes.Equal(old, data) {
		return false, nil
	}
	if err := os.MkdirAll(l.Dir, 0o755); err != nil {
		return false, err
	}
	return true, private.WritePath(l.PlistPath(), data, private.WriteOptions{Mode: 0o644})
}

func (l *Launchd) State(ctx context.Context) (State, error) {
	u, found, err := l.ReadUnit()
	if err != nil {
		return State{}, err
	}
	if !found {
		return State{Load: "not-found", Active: "inactive", Sub: "dead"}, nil
	}
	st := State{Load: "loaded", Fragment: l.PlistPath(), Enabled: "enabled", Active: "inactive", Sub: "dead"}
	if l.disabled(ctx) {
		st.Enabled = "disabled"
	}
	run, running, err := ReadRunState(LogsDir(u.Config))
	if err != nil || !running {
		return st, err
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

func (l *Launchd) Install(ctx context.Context, want Unit) (Installed, error) {
	have, found, err := l.ReadUnit()
	if err != nil {
		return Installed{}, err
	}
	if found && !SameConfig(have.Config, want.Config) {
		return Installed{}, &OtherConfigError{Config: have.Config}
	}
	if _, err := l.target(ctx); err != nil {
		return Installed{}, err
	}
	res := Installed{Unit: want}
	if res.Written, err = l.write(want); err != nil {
		return res, err
	}
	if l.disabled(ctx) {
		if err := l.enable(ctx, true); err != nil {
			return res, err
		}
	}
	loaded := len(l.loaded(ctx)) > 0
	_, running, err := ReadRunState(LogsDir(want.Config))
	if err != nil {
		return res, err
	}
	switch {
	case (loaded && res.Written) || (!loaded && running):
		if err := l.stop(ctx, want); err != nil {
			return res, err
		}
		err = l.bootstrap(ctx)
		res.Restarted = err == nil
	case !loaded:
		err = l.bootstrap(ctx)
		res.Started = err == nil
	case !running:
		err = l.kickstart(ctx)
		res.Started = err == nil
	}
	return res, err
}

func (l *Launchd) disabled(ctx context.Context) bool {
	d, err := l.target(ctx)
	if err != nil {
		return false
	}
	out, err := l.launchctl(ctx, "print-disabled", d)
	if err != nil {
		return false
	}
	for line := range strings.Lines(string(out)) {
		name, state, ok := strings.Cut(strings.TrimSpace(line), " => ")
		if ok && name == strconv.Quote(AgentLabel) {
			return state == "disabled" || state == "true"
		}
	}
	return false
}

func (l *Launchd) enable(ctx context.Context, on bool) error {
	d, err := l.target(ctx)
	if err != nil {
		return err
	}
	verb := "disable"
	if on {
		verb = "enable"
	}
	_, err = l.launchctl(ctx, verb, d+"/"+AgentLabel)
	return err
}

func (l *Launchd) SetStarts(ctx context.Context, want Unit, on bool) error {
	have, found, err := l.ReadUnit()
	if err != nil {
		return err
	}
	if found && !SameConfig(have.Config, want.Config) {
		return &OtherConfigError{Config: have.Config}
	}
	if on {
		if !found {
			if _, err := l.write(want); err != nil {
				return err
			}
		}
		return l.enable(ctx, true)
	}
	_, running, err := ReadRunState(LogsDir(want.Config))
	if err != nil {
		return err
	}
	if !running {
		_, err := l.Remove(ctx, want.Config)
		return err
	}
	return l.enable(ctx, false)
}

func (l *Launchd) bootstrap(ctx context.Context) error {
	d, err := l.target(ctx)
	if err != nil {
		return err
	}
	if _, err := l.launchctl(ctx, "enable", d+"/"+AgentLabel); err != nil {
		return err
	}
	_, err = l.launchctl(ctx, "bootstrap", d, l.PlistPath())
	return err
}

func (l *Launchd) kickstart(ctx context.Context) error {
	d, err := l.target(ctx)
	if err != nil {
		return err
	}
	_, err = l.launchctl(ctx, "kickstart", d+"/"+AgentLabel)
	return err
}

func (l *Launchd) stop(ctx context.Context, u Unit) error {
	dir := LogsDir(u.Config)
	run, running, err := ReadRunState(dir)
	if err != nil {
		return err
	}
	bootedOut := false
	for _, d := range l.loaded(ctx) {
		if _, err := l.launchctl(ctx, "bootout", d+"/"+AgentLabel); err != nil && l.loadedIn(ctx, d) {
			return err
		}
		bootedOut = true
	}
	if !running {
		return nil
	}
	deadline := time.Now().Add(stopWait + 5*time.Second)
	if !bootedOut && l.Signal(run.PID, syscall.SIGTERM) != nil {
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
	_ = l.Signal(run.PID, syscall.SIGKILL)
	if run.CorePID != 0 {
		_ = l.Signal(-run.CorePID, syscall.SIGKILL)
	}
	for range 25 {
		if _, running, err := ReadRunState(dir); err == nil && !running {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("pluxy's background service (PID %d) did not stop", run.PID)
}

func (l *Launchd) Remove(ctx context.Context, config string) (Removed, error) {
	have, found, err := l.ReadUnit()
	if err != nil {
		return Removed{}, err
	}
	if found && config != "" && !SameConfig(have.Config, config) {
		return Removed{}, &OtherConfigError{Config: have.Config}
	}
	res := Removed{Unit: have, Found: found}
	if !found {
		return res, nil
	}
	if err := l.stop(ctx, have); err != nil {
		return res, err
	}
	if err := os.Remove(l.PlistPath()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return res, err
	}
	_ = os.Remove(filepath.Join(LogsDir(have.Config), RunStateFile))
	return res, nil
}

func (l *Launchd) Control(ctx context.Context, verb string) error {
	u, found, err := l.ReadUnit()
	if err != nil {
		return err
	}
	if !found {
		return ErrNotInstalled
	}
	switch verb {
	case "stop":
		return l.stop(ctx, u)
	case "restart":
		if err := l.stop(ctx, u); err != nil {
			return err
		}
	}
	if len(l.loaded(ctx)) == 0 {
		if err := os.MkdirAll(LogsDir(u.Config), 0o700); err != nil {
			return err
		}
		return l.bootstrap(ctx)
	}
	if _, running, err := ReadRunState(LogsDir(u.Config)); err != nil || running {
		return err
	}
	return l.kickstart(ctx)
}

func (l *Launchd) Journal(_ context.Context, lines int) string {
	u, found, err := l.ReadUnit()
	if err != nil || !found {
		return ""
	}
	return LastLines(l.Logs(u.Config), lines)
}
