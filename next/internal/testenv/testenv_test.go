package testenv

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/private"
)

func TestMain(m *testing.M) {
	ApplyProgramEnv()
	if v := os.Getenv("TESTENV_PROGRAM_SAYS"); v != "" {
		fmt.Print(v)
		os.Exit(0)
	}
	if os.Getenv("TESTENV_WAIT_FOR_INTERRUPT") != "" {
		interrupted := make(chan os.Signal, 1)
		signal.Notify(interrupted, os.Interrupt)
		fmt.Println("waiting")
		select {
		case <-interrupted:
			os.Exit(0)
		case <-time.After(30 * time.Second):
			os.Exit(3)
		}
	}
	if os.Getenv("TESTENV_PROGRAM_WAITS") != "" {
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	os.Exit(Run(m))
}

func TestProgramRunsTheTestBinaryWithItsEnv(t *testing.T) {
	dir := Dir(t)
	prog := Program(t, dir, "fake", "TESTENV_PROGRAM_SAYS=hello from the fake")
	if prog != Exe("fake") {
		t.Errorf("Program = %q, want %q", prog, Exe("fake"))
	}
	cmd := exec.Command(filepath.Join(dir, prog))
	cmd.Dir = t.TempDir()
	out, err := cmd.Output()
	if err != nil || string(out) != "hello from the fake" {
		t.Errorf("the program said %q, %v", out, err)
	}
}

type fatalRecorder struct {
	testing.TB
	msg string
}

func (r *fatalRecorder) Helper() {}

func (r *fatalRecorder) Fatalf(format string, args ...any) {
	r.msg = fmt.Sprintf(format, args...)
	runtime.Goexit()
}

func TestProgramRefusesAFolderNotFromDir(t *testing.T) {
	dir := t.TempDir()
	r := &fatalRecorder{TB: t}
	done := make(chan struct{})
	go func() {
		defer close(done)
		Program(r, dir, "fake")
	}()
	<-done
	if !strings.Contains(r.msg, dir) {
		t.Errorf("Program in t.TempDir failed with %q, want a refusal naming %s", r.msg, dir)
	}
	if _, err := os.Lstat(filepath.Join(dir, Exe("fake"))); !os.IsNotExist(err) {
		t.Errorf("Program left %s in t.TempDir: %v", Exe("fake"), err)
	}
}

func TestSymlinkMakesALinkOrSkips(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	Symlink(t, target, filepath.Join(dir, "link"))
	if info, err := os.Lstat(filepath.Join(dir, "link")); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("link: %v %v", info, err)
	}
}

func TestPrivateFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	root, err := private.Dir{Path: dir}.OpenRoot(true)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	f, err := private.Create(root, dir, "secret")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if ok, err := PrivateFile(filepath.Join(dir, "secret")); !ok || err != nil {
		t.Errorf("a file private.Create made: PrivateFile = %v, %v", ok, err)
	}
	open := filepath.Join(t.TempDir(), "open")
	if err := os.WriteFile(open, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(open, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if ok, err := PrivateFile(open); ok || err != nil {
		t.Errorf("a file anyone may read: PrivateFile = %v, %v", ok, err)
	}
}

func TestInterruptReachesTheProgramAsCtrlC(t *testing.T) {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "TESTENV_WAIT_FOR_INTERRUPT=1")
	Interruptible(cmd)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ready := make([]byte, len("waiting"))
	if _, err := io.ReadFull(out, ready); err != nil {
		t.Fatal(err)
	}
	if err := Interrupt(cmd.Process); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("the program after Interrupt: %v, want it to see os.Interrupt and exit 0", err)
	}
}

func TestProcessExistsUntilKillProcess(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self)
	cmd.Env = append(os.Environ(), "TESTENV_PROGRAM_WAITS=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	if !ProcessExists(pid) {
		t.Errorf("ProcessExists(%d) = false for a running child", pid)
	}
	if err := KillProcess(pid); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if ProcessExists(pid) {
		t.Errorf("ProcessExists(%d) = true after the child was killed and waited for", pid)
	}
	if ProcessExists(0) {
		t.Error("ProcessExists(0) = true")
	}
}

func TestAProgramHeldOpenThroughItsCleanupFailsNoTest(t *testing.T) {
	var held *os.File
	t.Run("held", func(t *testing.T) {
		dir := Dir(t)
		Program(t, dir, "ext")
		f, err := os.Open(filepath.Join(dir, Exe("ext")))
		if err != nil {
			t.Fatal(err)
		}
		held = f
	})
	if held != nil {
		held.Close()
	}
}
