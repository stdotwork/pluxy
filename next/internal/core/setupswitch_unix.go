//go:build !windows

package core

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/stdotwork/pluxy/next/internal/cpa"
	"github.com/stdotwork/pluxy/next/internal/service"
)

const (
	cpaStopWait    = 10 * time.Second
	cpaStartWait   = 15 * time.Second
	cpaStartSettle = time.Second
)

type systemCPA struct{}

func (systemCPA) userSystemctl(ctx context.Context, args ...string) (string, error) {
	sd, err := service.NewSystemd(os.Getenv)
	if err != nil {
		return "", err
	}
	out, err := sd.Run(ctx, "systemctl", append([]string{"--user"}, args...)...)
	return strings.TrimSpace(string(out)), err
}

func (s systemCPA) stop(ctx context.Context, env cpa.Env, r *cpa.Runner) (cpaStart, error) {
	if runtime.GOOS == "darwin" {
		return cpaStart{}, stopItYourself(r)
	}
	if r.Unit != "" {
		enabled, _ := s.userSystemctl(ctx, "is-enabled", r.Unit)
		if _, err := s.userSystemctl(ctx, "stop", r.Unit); err != nil {
			return cpaStart{}, err
		}
		st := cpaStart{Unit: r.Unit}
		if enabled == "enabled" {
			if _, err := s.userSystemctl(ctx, "disable", r.Unit); err != nil {
				_, _ = s.userSystemctl(ctx, "start", r.Unit)
				return cpaStart{}, err
			}
			st.WasEnabled = true
		}
		return st, nil
	}
	p, err := os.FindProcess(r.PID)
	if err != nil {
		return cpaStart{}, err
	}
	defer p.Release()
	if !cpa.Same(env, r) {
		return cpaStart{}, fmt.Errorf("PID %d is no longer the CLIProxyAPI pluxy found; look again, then switch", r.PID)
	}
	st := cpaStart{Exe: r.Exe, Args: r.Args, Cwd: r.Cwd, App: r.App}
	if err := p.Signal(syscall.SIGTERM); errors.Is(err, os.ErrProcessDone) {
		return st, nil
	} else if err != nil {
		return cpaStart{}, fmt.Errorf("stopping PID %d: %w", r.PID, err)
	}
	return st, waitForExit(ctx, p, r.PID)
}

func stopItYourself(r *cpa.Runner) error {
	if r.Unit != "" {
		return fmt.Errorf("pluxy stops and starts CLIProxyAPI on Linux only; CLIProxyAPI runs as the launch agent %s: run launchctl bootout gui/%d/%s, then switch again", r.Unit, os.Getuid(), r.Unit)
	}
	return fmt.Errorf("pluxy stops and starts CLIProxyAPI on Linux only; stop CLIProxyAPI (PID %d) yourself, then switch again", r.PID)
}

func waitForExit(ctx context.Context, p *os.Process, pid int) error {
	for _, next := range []os.Signal{syscall.SIGKILL, nil} {
		deadline := time.Now().Add(cpaStopWait)
		for time.Now().Before(deadline) {
			if errors.Is(p.Signal(syscall.Signal(0)), os.ErrProcessDone) {
				return nil
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(100 * time.Millisecond):
			}
		}
		if next != nil {
			_ = p.Signal(next)
		}
	}
	return fmt.Errorf("PID %d did not stop", pid)
}

func (s systemCPA) enabled(ctx context.Context, unit string) bool {
	state, _ := s.userSystemctl(ctx, "is-enabled", unit)
	return state == "enabled"
}

func (s systemCPA) start(ctx context.Context, st cpaStart, logs, addr string) error {
	if st.Unit != "" && st.WasEnabled {
		if _, err := s.userSystemctl(ctx, "enable", st.Unit); err != nil {
			return err
		}
	}
	switch {
	case st.Exe != "":
		_, err := startProcess(ctx, st, logs, addr)
		return err
	case st.Unit == "" || st.Idle:
		return nil
	}
	if _, err := s.userSystemctl(ctx, "start", st.Unit); err != nil {
		return err
	}
	return waitForAnswer(ctx, addr, func() error {
		if state, _ := s.userSystemctl(ctx, "is-active", st.Unit); state != "active" && state != "activating" && state != "reloading" {
			return fmt.Errorf("the user service %s is %s; see: journalctl --user -u %s", st.Unit, state, st.Unit)
		}
		return nil
	})
}

func startProcess(ctx context.Context, st cpaStart, logs, addr string) (int, error) {
	if err := os.MkdirAll(logs, 0o700); err != nil {
		return 0, err
	}
	logPath := filepath.Join(logs, "cliproxyapi.log")
	out, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return 0, err
	}
	defer out.Close()
	env := st.Env
	if env == nil {
		env = sessionEnv()
	}
	cmd := exec.Command(st.Exe, st.Args...)
	cmd.Env = withCurrentSession(env, os.Getenv("XDG_RUNTIME_DIR"))
	if scope := userScope(ctx); scope != nil {
		cmd = exec.Command(scope[0], append(scope[1:], append([]string{st.Exe}, st.Args...)...)...)
		cmd.Env = withCurrentSession(env, cmp.Or(os.Getenv("XDG_RUNTIME_DIR"), "/run/user/"+strconv.Itoa(os.Getuid())))
	}
	cmd.Dir = st.Cwd
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	return cmd.Process.Pid, waitForAnswer(ctx, addr, func() error {
		select {
		case err := <-exited:
			exited <- err
			return fmt.Errorf("CLIProxyAPI started and stopped again (%v); see %s", err, logPath)
		case <-time.After(cpaStartSettle):
			return nil
		}
	})
}

func userScope(ctx context.Context) []string {
	sd, err := service.NewSystemd(os.Getenv)
	if err != nil || sd.Check(ctx) != nil {
		return nil
	}
	run, err := exec.LookPath("systemd-run")
	if err != nil {
		return nil
	}
	scope := []string{run, "--user", "--scope", "--quiet", "--collect", "--description=CLIProxyAPI, started again by pluxy"}
	if help, _ := exec.CommandContext(ctx, run, "--help").Output(); strings.Contains(string(help), "--expand-environment") {
		scope = append(scope, "--expand-environment=no")
	}
	return append(scope, "--")
}

var sessionKeys = []string{"HOME", "USER", "LOGNAME", "SHELL", "PATH", "LANG", "LC_ALL", "TZ", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"}

func sessionEnv() []string {
	env := []string{}
	for _, k := range sessionKeys {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	return env
}

func withCurrentSession(env []string, runtime string) []string {
	bus := os.Getenv("DBUS_SESSION_BUS_ADDRESS")
	if bus == "" && runtime != "" {
		if fi, err := os.Stat(filepath.Join(runtime, "bus")); err == nil && fi.Mode().Type() == fs.ModeSocket {
			bus = "unix:path=" + filepath.Join(runtime, "bus")
		}
	}
	out := slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		return runtime != "" && (strings.HasPrefix(kv, "XDG_RUNTIME_DIR=") || strings.HasPrefix(kv, "DBUS_SESSION_BUS_ADDRESS=")) ||
			bus != "" && strings.HasPrefix(kv, "DBUS_SESSION_BUS_ADDRESS=")
	})
	if runtime != "" {
		out = append(out, "XDG_RUNTIME_DIR="+runtime)
	}
	if bus != "" {
		out = append(out, "DBUS_SESSION_BUS_ADDRESS="+bus)
	}
	return out
}

func waitForAnswer(ctx context.Context, addr string, alive func() error) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if everyHost(host) {
		host = "127.0.0.1"
	}
	target := net.JoinHostPort(host, port)
	deadline := time.Now().Add(cpaStartWait)
	for {
		if conn, err := net.DialTimeout("tcp", target, time.Second); err == nil {
			conn.Close()
			return alive()
		}
		if err := alive(); err != nil {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("CLIProxyAPI started, but nothing answers on %s after %s", target, cpaStartWait)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}
