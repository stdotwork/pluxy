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
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/stdotwork/pluxy/internal/private"
)

type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

type Systemd struct {
	Run       Runner
	UnitDir   string
	LingerDir string
	User      string
}

func NewSystemd(getenv func(string) string) (*Systemd, error) {
	if runtime.GOOS != "linux" {
		return nil, ErrUnsupported
	}
	uid := strconv.Itoa(os.Getuid())
	name, homeDir := getenv("USER"), ""
	if u, err := user.Current(); err == nil {
		name, homeDir = u.Username, u.HomeDir
	}
	if name == "" {
		name = "user " + uid
	}
	config := getenv("XDG_CONFIG_HOME")
	if config == "" || !filepath.IsAbs(config) {
		h := getenv("HOME")
		if h == "" || !filepath.IsAbs(h) {
			h = homeDir
		}
		if h == "" || !filepath.IsAbs(h) {
			return nil, errors.New("$HOME is not set to an absolute path, so there is no folder for user services")
		}
		config = filepath.Join(h, ".config")
	}
	return &Systemd{
		Run:       commandRunner(userEnv(getenv, uid)),
		UnitDir:   filepath.Join(config, "systemd", "user"),
		LingerDir: "/var/lib/systemd/linger",
		User:      name,
	}, nil
}

func userEnv(getenv func(string) string, uid string) []string {
	env := os.Environ()
	if getenv("XDG_RUNTIME_DIR") == "" {
		if dir := "/run/user/" + uid; isDir(dir) {
			env = append(env, "XDG_RUNTIME_DIR="+dir)
		}
	}
	return env
}

func commandRunner(env []string) Runner {
	return func(ctx context.Context, name string, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Env = env
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			if msg := strings.TrimSpace(stderr.String()); msg != "" {
				err = errors.New(msg)
			}
			return stdout.Bytes(), fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
		}
		return stdout.Bytes(), nil
	}
}

func samePath(a, b string) bool {
	if a == b {
		return true
	}
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func (s *Systemd) UnitPath() string { return filepath.Join(s.UnitDir, Name) }

func (s *Systemd) Where() (kind, place string) { return "unit", s.UnitPath() }

func (s *Systemd) Logs(string) string { return "journalctl --user -u " + Name }

func (s *Systemd) StartsAtBoot() bool { return s.Linger() }

func (s *Systemd) Starts() string { return "at boot" }

func (s *Systemd) BootTip() string {
	if s.Linger() {
		return ""
	}
	return "sudo loginctl enable-linger " + s.User
}

func (s *Systemd) ctl(ctx context.Context, args ...string) ([]byte, error) {
	return s.Run(ctx, "systemctl", append([]string{"--user"}, args...)...)
}

func (s *Systemd) Check(ctx context.Context) error {
	if _, err := s.ctl(ctx, "show-environment"); err != nil {
		var missing *exec.Error
		if errors.As(err, &missing) {
			return fmt.Errorf("%w (systemctl was not found)", ErrUnsupported)
		}
		return fmt.Errorf("there is no systemd user manager for %s to run pluxy's service (%v). "+
			"In a container, run pluxy serve as its command; on a system without systemd, start pluxy serve from your own service manager", s.User, err)
	}
	return nil
}

type State struct {
	Load     string
	Active   string
	Sub      string
	Result   string
	Enabled  string
	Fragment string
	PID      int
	Restarts int
	Since    time.Time
}

func (st State) Loaded() bool { return st.Load != "" && st.Load != "not-found" }

func (st State) Running() bool {
	return st.Active == "active" || st.Active == "reloading" || st.Active == "activating"
}

func (s *Systemd) State(ctx context.Context) (State, error) {
	props := "--property=LoadState,ActiveState,SubState,Result,UnitFileState,FragmentPath,MainPID,NRestarts,ExecMainStartTimestamp"
	out, err := s.ctl(ctx, "show", Name, "--timestamp=unix", props)
	if err != nil {
		// systemctl took --timestamp in systemd 248; older ones print the start time in local words:
		// https://github.com/systemd/systemd/blob/v248/NEWS
		if out, err = s.ctl(ctx, "show", Name, props); err != nil {
			return State{}, err
		}
	}
	var st State
	for line := range strings.SplitSeq(string(out), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch k {
		case "LoadState":
			st.Load = v
		case "ActiveState":
			st.Active = v
		case "SubState":
			st.Sub = v
		case "Result":
			st.Result = v
		case "UnitFileState":
			st.Enabled = v
		case "FragmentPath":
			st.Fragment = v
		case "MainPID":
			st.PID, _ = strconv.Atoi(v)
		case "NRestarts":
			st.Restarts, _ = strconv.Atoi(v)
		case "ExecMainStartTimestamp":
			if secs, ok := strings.CutPrefix(v, "@"); ok {
				if n, err := strconv.ParseInt(secs, 10, 64); err == nil && n > 0 {
					st.Since = time.Unix(n, 0)
				}
			}
		}
	}
	return st, nil
}

func (s *Systemd) ReadUnit() (Unit, bool, error) {
	data, err := private.ReadFile(s.UnitPath())
	if errors.Is(err, fs.ErrNotExist) {
		return Unit{}, false, nil
	}
	if err != nil {
		return Unit{}, false, err
	}
	u, err := Parse(data)
	if err != nil {
		return Unit{}, true, fmt.Errorf("%s: %w; move it away to install pluxy's service", s.UnitPath(), err)
	}
	return u, true, nil
}

func (s *Systemd) writeUnit(u Unit) (bool, error) {
	data, err := u.Render()
	if err != nil {
		return false, err
	}
	if old, err := private.ReadFile(s.UnitPath()); err == nil && bytes.Equal(old, data) {
		return false, nil
	}
	if err := os.MkdirAll(s.UnitDir, 0o755); err != nil {
		return false, err
	}
	return true, private.WritePath(s.UnitPath(), data, private.WriteOptions{Mode: 0o644})
}

func (s *Systemd) Linger() bool {
	if s.User == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(s.LingerDir, s.User))
	return err == nil
}

func (s *Systemd) setLinger(ctx context.Context, on bool) error {
	verb := "disable-linger"
	if on {
		verb = "enable-linger"
	}
	_, err := s.Run(ctx, "loginctl", verb)
	return err
}

func (s *Systemd) Journal(ctx context.Context, lines int) string {
	out, err := s.Run(ctx, "journalctl", "--user", "--unit="+Name, "--lines="+strconv.Itoa(lines), "--no-pager", "--output=cat")
	if err != nil {
		return ""
	}
	return strings.TrimRight(string(out), "\n")
}

type OtherConfigError struct{ Config string }

func (e *OtherConfigError) Error() string {
	return "pluxy's service already runs the pluxy of " + e.Config
}

type Installed struct {
	Unit         Unit
	Written      bool
	Restarted    bool
	Started      bool
	StartsAtBoot bool
	LingerErr    error
}

func (s *Systemd) checkFragment(st State) error {
	if !samePath(st.Fragment, s.UnitPath()) {
		return fmt.Errorf("systemd did not load %s (it reads %q for %s): is XDG_CONFIG_HOME set differently for your user manager?", s.UnitPath(), st.Fragment, Name)
	}
	return nil
}

func (s *Systemd) enable(ctx context.Context, want Unit) (Installed, State, error) {
	have, found, err := s.ReadUnit()
	if err != nil {
		return Installed{}, State{}, err
	}
	if found && have.Config != want.Config {
		return Installed{}, State{}, &OtherConfigError{Config: have.Config}
	}
	var res Installed
	switch {
	case s.Linger() && found && have.Linger == LingerByPluxy:
		want.Linger = LingerByPluxy
	case s.Linger():
		want.Linger = LingerBefore
	default:
		if err := s.setLinger(ctx, true); err != nil {
			want.Linger, res.LingerErr = LingerOff, err
		} else {
			want.Linger = LingerByPluxy
		}
	}
	res.Unit, res.StartsAtBoot = want, want.Linger != LingerOff
	if res.Written, err = s.writeUnit(want); err != nil {
		return res, State{}, err
	}
	if _, err := s.ctl(ctx, "daemon-reload"); err != nil {
		return res, State{}, err
	}
	st, err := s.State(ctx)
	if err != nil {
		return res, State{}, err
	}
	if err := s.checkFragment(st); err != nil {
		return res, st, err
	}
	_, err = s.ctl(ctx, "enable", Name)
	return res, st, err
}

func (s *Systemd) Install(ctx context.Context, want Unit) (Installed, error) {
	res, st, err := s.enable(ctx, want)
	if err != nil {
		return res, err
	}
	switch {
	case st.Running() && res.Written:
		_, err = s.ctl(ctx, "restart", Name)
		res.Restarted = err == nil
	case !st.Running():
		_, _ = s.ctl(ctx, "reset-failed", Name)
		_, err = s.ctl(ctx, "start", Name)
		res.Started = err == nil
	}
	return res, err
}

func (s *Systemd) SetStarts(ctx context.Context, want Unit, on bool) error {
	if on {
		_, _, err := s.enable(ctx, want)
		return err
	}
	_, err := s.disable(ctx, want.Config, false)
	return err
}

type Removed struct {
	Unit      Unit
	Found     bool
	LingerOff bool
	LingerErr error
}

func (s *Systemd) Remove(ctx context.Context, config string) (Removed, error) {
	return s.disable(ctx, config, true)
}

func (s *Systemd) disable(ctx context.Context, config string, stop bool) (Removed, error) {
	have, found, err := s.ReadUnit()
	if err != nil {
		return Removed{}, err
	}
	if found && config != "" && have.Config != config {
		return Removed{}, &OtherConfigError{Config: have.Config}
	}
	var dir *os.Root
	if found {
		dir, err = os.OpenRoot(s.UnitDir)
		if err != nil {
			return Removed{}, err
		}
		defer dir.Close()
	}
	st, err := s.State(ctx)
	if err != nil {
		return Removed{}, err
	}
	res := Removed{Unit: have, Found: found}
	if !found {
		if st.Loaded() && st.Fragment != "" {
			return res, fmt.Errorf("systemd runs a %s that pluxy did not write, from %s: remove it with systemctl --user disable --now %s", Name, st.Fragment, Name)
		}
		return res, nil
	}
	if st.Loaded() || st.Running() {
		if err := s.checkFragment(st); err != nil {
			return res, err
		}
		if !stop && st.Running() {
			_, err := s.ctl(ctx, "disable", Name)
			return res, err
		}
		if _, err := s.ctl(ctx, "disable", "--now", Name); err != nil {
			return res, err
		}
	}
	if err := dir.Remove(Name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return res, err
	}
	s.removeEmptyUnitDirs()
	if _, err := s.ctl(ctx, "daemon-reload"); err != nil {
		return res, err
	}
	_, _ = s.ctl(ctx, "reset-failed", Name)
	if have.Linger == LingerByPluxy && s.Linger() {
		if err := s.setLinger(ctx, false); err != nil {
			res.LingerErr = err
		} else {
			res.LingerOff = true
		}
	}
	return res, nil
}

func (s *Systemd) removeEmptyUnitDirs() {
	if syscall.Rmdir(s.UnitDir) != nil {
		return
	}
	if parent := filepath.Dir(s.UnitDir); filepath.Base(parent) == "systemd" {
		_ = syscall.Rmdir(parent)
	}
}

func (s *Systemd) Control(ctx context.Context, verb string) error {
	if _, found, err := s.ReadUnit(); err != nil {
		return err
	} else if !found {
		return ErrNotInstalled
	}
	st, err := s.State(ctx)
	if err != nil {
		return err
	}
	if err := s.checkFragment(st); err != nil {
		return err
	}
	if verb == "start" || verb == "restart" {
		_, _ = s.ctl(ctx, "reset-failed", Name)
	}
	_, err = s.ctl(ctx, verb, Name)
	return err
}

var ErrNotInstalled = errors.New("pluxy's background service is not installed")
