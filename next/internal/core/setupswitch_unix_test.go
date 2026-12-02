//go:build !windows

package core

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func needProgram(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Skipf("%s is missing", path)
	}
}

func holdAddress(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()
	return ln.Addr().String()
}

func TestStartProcessReportsAProgramThatStopsAgain(t *testing.T) {
	needProgram(t, "/bin/false")
	addr := holdAddress(t)
	err := systemCPA{}.start(context.Background(), cpaStart{Exe: "/bin/false", Cwd: t.TempDir()}, t.TempDir(), addr)
	if err == nil || !strings.Contains(err.Error(), "stopped again") {
		t.Errorf("error %v, want one saying it stopped again", err)
	}
}

func TestStartProcessAcceptsAProgramThatStaysUp(t *testing.T) {
	needProgram(t, "/bin/sleep")
	addr := holdAddress(t)
	began := time.Now()
	pid, err := startProcess(context.Background(), cpaStart{Exe: "/bin/sleep", Args: []string{"5"}, Cwd: t.TempDir()}, t.TempDir(), addr)
	stopWhenDone(t, pid)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if took := time.Since(began); took < cpaStartSettle/2 || took > 5*time.Second {
		t.Errorf("start took %s, want about %s", took, cpaStartSettle)
	}
}

func TestStartProcessGivesUpWhenTheContextEndsBeforeAnythingAnswers(t *testing.T) {
	needProgram(t, "/bin/sleep")
	addr := freeLoopbackAddr(t)
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	pid, err := startProcess(ctx, cpaStart{Exe: "/bin/sleep", Args: []string{"5"}, Cwd: t.TempDir()}, t.TempDir(), addr)
	stopWhenDone(t, pid)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error %v, want the context's", err)
	}
}

func stopWhenDone(t *testing.T, pid int) {
	t.Helper()
	t.Cleanup(func() {
		if pid > 0 {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
}

func TestStartProcessGivesCLIProxyAPIItsOwnEnvironment(t *testing.T) {
	needProgram(t, "/bin/sh")
	t.Setenv("ONLY_IN_CORE", "1")
	addr := holdAddress(t)
	dir := t.TempDir()
	out := filepath.Join(dir, "env")
	st := cpaStart{Exe: "/bin/sh", Args: []string{"-c", "env > " + out + "; exec sleep 30"}, Cwd: dir,
		Env: []string{"PATH=/usr/bin:/bin", "CPA_ONLY=kept"}}
	pid, err := startProcess(context.Background(), st, t.TempDir(), addr)
	stopWhenDone(t, pid)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimSpace(string(b)), "\n")
	if kept, leaked := slices.Contains(got, "CPA_ONLY=kept"), slices.Contains(got, "ONLY_IN_CORE=1"); !kept || leaked {
		t.Errorf("CLIProxyAPI's environment has its own CPA_ONLY: %v, core's ONLY_IN_CORE: %v", kept, leaked)
	}
}

func cgroupOf(t *testing.T, pid string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("/proc", pid, "cgroup"))
	if err != nil {
		t.Skipf("no cgroup to read: %v", err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		if path, ok := strings.CutPrefix(line, "0::"); ok {
			return path
		}
	}
	t.Skipf("no unified cgroup in %q", b)
	return ""
}

func TestStartProcessLeavesCLIProxyAPIOutsideCoresService(t *testing.T) {
	needProgram(t, "/bin/sleep")
	needUserScope(t)
	addr := holdAddress(t)
	pid, err := startProcess(context.Background(), cpaStart{Exe: "/bin/sleep", Args: []string{"30"}, Cwd: t.TempDir()}, t.TempDir(), addr)
	stopWhenDone(t, pid)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	mine, theirs := cgroupOf(t, "self"), cgroupOf(t, strconv.Itoa(pid))
	if theirs == mine || !strings.HasSuffix(theirs, ".scope") {
		t.Errorf("CLIProxyAPI runs in %s, core in %s: want a scope of its own, so stopping core's service leaves it running", theirs, mine)
	}
}

func needUserScope(t *testing.T) {
	t.Helper()
	if userScope(context.Background()) == nil {
		t.Skip("no systemd user manager with systemd-run to start a scope")
	}
}

func startAndRead(t *testing.T, st cpaStart, out string) []string {
	t.Helper()
	pid, err := startProcess(context.Background(), st, t.TempDir(), holdAddress(t))
	stopWhenDone(t, pid)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func TestStartProcessPassesArgumentsAsTheyAre(t *testing.T) {
	needProgram(t, "/bin/sh")
	needUserScope(t)
	dir := t.TempDir()
	out := filepath.Join(dir, "args")
	st := cpaStart{Exe: "/bin/sh", Args: []string{"-c", `printf '%s\n' "$1" > "$2"; exec sleep 30`, "sh", "${VALUE}", out}, Cwd: dir,
		Env: []string{"PATH=/usr/bin:/bin", "VALUE=expanded"}}
	if got := startAndRead(t, st, out); !slices.Equal(got, []string{"${VALUE}"}) {
		t.Errorf("CLIProxyAPI got the argument %q, want ${VALUE} as recorded", got)
	}
}

func TestStartProcessReachesTheUserManagerWithAStaleRuntimeFolder(t *testing.T) {
	needProgram(t, "/bin/sh")
	needUserScope(t)
	dir := t.TempDir()
	out := filepath.Join(dir, "env")
	st := cpaStart{Exe: "/bin/sh", Args: []string{"-c", "env > " + out + "; exec sleep 30"}, Cwd: dir,
		Env: []string{"PATH=/usr/bin:/bin", "XDG_RUNTIME_DIR=" + filepath.Join(dir, "gone"), "DBUS_SESSION_BUS_ADDRESS=unix:path=" + filepath.Join(dir, "gone", "bus")}}
	got := startAndRead(t, st, out)
	if slices.ContainsFunc(got, func(kv string) bool { return strings.Contains(kv, filepath.Join(dir, "gone")) }) {
		t.Errorf("CLIProxyAPI kept the stale session folder")
	}
}

func TestStartProcessGivesAProgramWithNoRecordedEnvironmentOnlyTheSession(t *testing.T) {
	needProgram(t, "/bin/sh")
	t.Setenv("PLUXY_ONLY_IN_CORE", "1")
	dir := t.TempDir()
	out := filepath.Join(dir, "env")
	got := startAndRead(t, cpaStart{Exe: "/bin/sh", Args: []string{"-c", "env > " + out + "; exec sleep 30"}, Cwd: dir}, out)
	if slices.Contains(got, "PLUXY_ONLY_IN_CORE=1") || !slices.ContainsFunc(got, func(kv string) bool { return strings.HasPrefix(kv, "HOME=") }) {
		t.Errorf("a CLIProxyAPI with no recorded environment got core's PLUXY_ONLY_IN_CORE, or no HOME")
	}
}

func TestWithCurrentSessionDropsABusAddressFromAnotherSession(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	runtime := t.TempDir()
	got := withCurrentSession([]string{"A=1", "XDG_RUNTIME_DIR=/run/user/old", "DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/old/bus"}, runtime)
	if want := []string{"A=1", "XDG_RUNTIME_DIR=" + runtime}; !slices.Equal(got, want) {
		t.Errorf("environment %q, want %q", got, want)
	}
	got = withCurrentSession([]string{"DBUS_SESSION_BUS_ADDRESS=unix:path=/x"}, "")
	if want := []string{"DBUS_SESSION_BUS_ADDRESS=unix:path=/x"}; !slices.Equal(got, want) {
		t.Errorf("without a session of its own, core changed the environment to %q", got)
	}
}
