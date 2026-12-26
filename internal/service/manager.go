package service

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
)

type Manager interface {
	Check(ctx context.Context) error
	Where() (kind, place string)
	ReadUnit() (Unit, bool, error)
	State(ctx context.Context) (State, error)
	Install(ctx context.Context, want Unit) (Installed, error)
	SetStarts(ctx context.Context, want Unit, on bool) error
	Remove(ctx context.Context, config string) (Removed, error)
	Control(ctx context.Context, verb string) error
	Journal(ctx context.Context, lines int) string
	Logs(config string) string
	StartsAtBoot() bool
	Starts() string
	BootTip() string
}

var ErrUnsupported = errors.New("pluxy's background service runs on Linux with systemd, on macOS with launchd and on Windows; on this system run pluxy serve under your own service manager")

func New(getenv func(string) string) (Manager, error) { return newManager(getenv) }

func LogsDir(config string) string { return filepath.Join(filepath.Dir(config), "logs") }

func SameConfig(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
