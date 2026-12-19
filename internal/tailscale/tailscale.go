package tailscale

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

const (
	Env       = "PLUXY_TAILSCALE"
	stderrCap = 64 << 10
)

const macAppActsAsCLI = "TAILSCALE_BE_CLI=1"

var stdoutCap = 16 << 20

type CLI struct {
	Program string
}

func knownPlaces(goos string, getenv func(string) string) []string {
	switch goos {
	case "darwin":
		return []string{
			"/usr/local/bin/tailscale",
			"/opt/homebrew/bin/tailscale",
			"/Applications/Tailscale.app/Contents/MacOS/Tailscale",
		}
	case "windows":
		var out []string
		if d := getenv("ProgramFiles"); d != "" {
			out = append(out, filepath.Join(d, "Tailscale", "tailscale.exe"))
		}
		return append(out, `C:\Program Files\Tailscale\tailscale.exe`)
	}
	return []string{"/usr/bin/tailscale", "/usr/local/bin/tailscale", "/usr/sbin/tailscale"}
}

func runnable(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	return runtime.GOOS == "windows" || info.Mode().Perm()&0o111 != 0
}

type finder struct {
	getenv   func(string) string
	lookPath func(string) (string, error)
	places   []string
}

var installPlaces = knownPlaces

func Find(getenv func(string) string) (CLI, error) {
	return finder{getenv: getenv, lookPath: exec.LookPath, places: installPlaces(runtime.GOOS, getenv)}.find()
}

func (f finder) find() (CLI, error) {
	if p := f.getenv(Env); p != "" {
		if !filepath.IsAbs(p) || !runnable(p) {
			return CLI{}, &notFoundError{named: p}
		}
		return CLI{Program: p}, nil
	}
	if p, err := f.lookPath("tailscale"); err == nil && filepath.IsAbs(p) {
		return CLI{Program: p}, nil
	}
	for _, p := range f.places {
		if runnable(p) {
			return CLI{Program: p}, nil
		}
	}
	return CLI{}, &notFoundError{}
}

type notFoundError struct{ named string }

func (e *notFoundError) Error() string {
	if e.named != "" {
		return Env + " names " + e.named + ", which is not a program pluxy can run"
	}
	return "tailscale is not installed"
}

type capped struct {
	buf   bytes.Buffer
	limit int
	over  bool
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.limit - c.buf.Len(); len(p) > room {
		c.over = true
		c.buf.Write(p[:max(room, 0)])
		return len(p), nil
	}
	return c.buf.Write(p)
}

type ran struct {
	stdout   []byte
	stderr   string
	timedOut bool
	tooLarge bool
	err      error
}

func (r ran) ok() bool { return r.err == nil && !r.timedOut && !r.tooLarge }

func (c CLI) run(ctx context.Context, args ...string) ran {
	cmd := exec.CommandContext(ctx, c.Program, args...)
	cmd.Env = append(os.Environ(), macAppActsAsCLI)
	cmd.WaitDelay = 500 * time.Millisecond
	cancelWholeGroup(cmd)
	var out, errOut = &capped{limit: stdoutCap}, &capped{limit: stderrCap}
	cmd.Stdout, cmd.Stderr = out, errOut
	err := cmd.Run()
	r := ran{stdout: out.buf.Bytes(), stderr: errOut.buf.String(), err: err, tooLarge: out.over}
	r.timedOut = errors.Is(ctx.Err(), context.DeadlineExceeded)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, exec.ErrNotFound) {
		r.err = &notFoundError{named: c.Program}
	}
	return r
}
