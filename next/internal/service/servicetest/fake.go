package servicetest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/stdotwork/pluxy/next/internal/service"
)

type Fake struct {
	UnitDir   string
	LingerDir string
	User      string

	NoManager   bool
	LingerFails error
	Fragment    string
	OnStart     func() error
	OnStop      func()

	mu      sync.Mutex
	loaded  bool
	active  string
	enabled bool
	pid     int
	calls   []string
}

func New(dir string) *Fake {
	return &Fake{
		UnitDir:   filepath.Join(dir, "config", "systemd", "user"),
		LingerDir: filepath.Join(dir, "linger"),
		User:      "someone",
		active:    "inactive",
	}
}

func (f *Fake) Systemd() *service.Systemd {
	return &service.Systemd{Run: f.Run, UnitDir: f.UnitDir, LingerDir: f.LingerDir, User: f.User}
}

func (f *Fake) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func (f *Fake) Active() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.active
}

func (f *Fake) Fail() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stop()
	f.active = "failed"
}

func (f *Fake) Enabled() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.enabled
}

func (f *Fake) unitFile() string { return filepath.Join(f.UnitDir, service.Name) }

func (f *Fake) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	line := strings.Join(append([]string{name}, args...), " ")
	f.calls = append(f.calls, line)
	fail := func(msg string) ([]byte, error) { return nil, fmt.Errorf("%s: %s", line, msg) }
	switch name {
	case "loginctl":
		marker := filepath.Join(f.LingerDir, f.User)
		switch args[0] {
		case "enable-linger":
			if f.LingerFails != nil {
				return fail(f.LingerFails.Error())
			}
			if err := os.MkdirAll(f.LingerDir, 0o755); err != nil {
				return nil, err
			}
			return nil, os.WriteFile(marker, nil, 0o644)
		case "disable-linger":
			if err := os.Remove(marker); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
			return nil, nil
		}
	case "journalctl":
		return []byte("core said one thing\ncore said another\n"), nil
	case "systemctl":
		if f.NoManager {
			return fail("Failed to connect to bus: No medium found")
		}
		if len(args) < 2 || args[0] != "--user" {
			return fail("not a user call")
		}
		verb, rest := args[1], args[2:]
		switch verb {
		case "show-environment":
			return []byte("HOME=/home/someone\n"), nil
		case "daemon-reload":
			_, err := os.Stat(f.unitFile())
			f.loaded = err == nil
			if !f.loaded {
				f.enabled = false
			}
			return nil, nil
		case "show":
			return []byte(f.show()), nil
		case "reset-failed":
			if f.active == "failed" {
				f.active = "inactive"
			}
			return nil, nil
		}
		if !f.loaded {
			return fail("Unit " + service.Name + " not found.")
		}
		switch verb {
		case "enable":
			f.enabled = true
			return nil, nil
		case "disable":
			f.enabled = false
			if len(rest) > 0 && rest[0] == "--now" {
				f.stop()
			}
			return nil, nil
		case "start":
			if f.active == "active" {
				return nil, nil
			}
			return f.start(line)
		case "restart":
			f.stop()
			return f.start(line)
		case "stop":
			f.stop()
			return nil, nil
		}
	}
	return fail("the fake does not know this call")
}

func (f *Fake) start(line string) ([]byte, error) {
	if f.OnStart != nil {
		if err := f.OnStart(); err != nil {
			f.active = "failed"
			return nil, fmt.Errorf("%s: %v", line, err)
		}
	}
	f.active = "active"
	f.pid = 4242
	return nil, nil
}

func (f *Fake) stop() {
	if f.active == "active" && f.OnStop != nil {
		f.OnStop()
	}
	if f.active == "active" {
		f.active = "inactive"
	}
	f.pid = 0
}

func (f *Fake) show() string {
	if !f.loaded {
		return "LoadState=not-found\nActiveState=inactive\nSubState=dead\nResult=success\nUnitFileState=\nFragmentPath=\nMainPID=0\nNRestarts=0\nExecMainStartTimestamp=\n"
	}
	fragment := f.unitFile()
	if f.Fragment != "" {
		fragment = f.Fragment
	}
	enabled, sub := "disabled", "dead"
	if f.enabled {
		enabled = "enabled"
	}
	if f.active == "active" {
		sub = "running"
	}
	return fmt.Sprintf("LoadState=loaded\nActiveState=%s\nSubState=%s\nResult=success\nUnitFileState=%s\nFragmentPath=%s\nMainPID=%d\nNRestarts=0\nExecMainStartTimestamp=@1767225600\n",
		f.active, sub, enabled, fragment, f.pid)
}
