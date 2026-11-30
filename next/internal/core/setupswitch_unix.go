//go:build !windows

package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/stdotwork/pluxy/next/internal/cpa"
	"github.com/stdotwork/pluxy/next/internal/service"
)

const cpaStopWait = 10 * time.Second

type systemCPA struct{}

func (systemCPA) userSystemctl(ctx context.Context, args ...string) (string, error) {
	sd, err := service.New(os.Getenv)
	if err != nil {
		return "", err
	}
	out, err := sd.Run(ctx, "systemctl", append([]string{"--user"}, args...)...)
	return strings.TrimSpace(string(out)), err
}

func (s systemCPA) stop(ctx context.Context, r *cpa.Runner) (cpaStart, error) {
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
	if err := endProcess(ctx, r.PID); err != nil {
		return cpaStart{}, err
	}
	return cpaStart{Exe: r.Exe, Args: r.Args, Cwd: r.Cwd, App: r.App}, nil
}

func endProcess(ctx context.Context, pid int) error {
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return fmt.Errorf("stopping PID %d: %w", pid, err)
	}
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		deadline := time.Now().Add(cpaStopWait)
		for time.Now().Before(deadline) {
			if syscall.Kill(pid, 0) != nil {
				return nil
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(100 * time.Millisecond):
			}
		}
		if sig == syscall.SIGTERM {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
	return fmt.Errorf("PID %d did not stop", pid)
}

func (s systemCPA) start(ctx context.Context, st cpaStart, logs string) error {
	switch {
	case st.App != "":
		return errAppStart
	case st.Unit != "":
		if st.WasEnabled {
			if _, err := s.userSystemctl(ctx, "enable", st.Unit); err != nil {
				return err
			}
		}
		_, err := s.userSystemctl(ctx, "start", st.Unit)
		return err
	}
	if err := os.MkdirAll(logs, 0o700); err != nil {
		return err
	}
	out, err := os.OpenFile(filepath.Join(logs, "cliproxyapi.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	cmd := exec.Command(st.Exe, st.Args...)
	cmd.Dir = st.Cwd
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func (c *Core) runsAsService() bool {
	sd, err := service.New(os.Getenv)
	if err != nil {
		return false
	}
	u, found, err := sd.ReadUnit()
	if err != nil || !found {
		return false
	}
	a, errA := filepath.Abs(u.Config)
	b, errB := filepath.Abs(c.opts.ConfigPath)
	return errA == nil && errB == nil && a == b
}
