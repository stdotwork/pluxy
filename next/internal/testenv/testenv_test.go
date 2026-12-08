package testenv

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
	if os.Getenv("TESTENV_PROGRAM_WAITS") != "" {
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestProgramRunsTheTestBinaryWithItsEnv(t *testing.T) {
	dir := t.TempDir()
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
	if ok, err := PrivateFile(open); ok || err != nil {
		t.Errorf("a file anyone may read: PrivateFile = %v, %v", ok, err)
	}
}

func TestLockFolderStopsChangesToItsEntriesUntilUnlocked(t *testing.T) {
	dir := t.TempDir()
	locked := filepath.Join(dir, "locked")
	if err := os.MkdirAll(filepath.Join(locked, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"file", "other"} {
		if err := os.WriteFile(filepath.Join(locked, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	unlock := LockFolder(t, locked)
	changes := []struct {
		what string
		do   func() error
	}{
		{"adding a file", func() error { return os.WriteFile(filepath.Join(locked, "new"), nil, 0o600) }},
		{"adding a folder", func() error { return os.Mkdir(filepath.Join(locked, "newdir"), 0o700) }},
		{"deleting a file", func() error { return os.Remove(filepath.Join(locked, "file")) }},
		{"renaming a file", func() error { return os.Rename(filepath.Join(locked, "other"), filepath.Join(locked, "moved")) }},
		{"moving a folder out", func() error { return os.Rename(filepath.Join(locked, "sub"), filepath.Join(dir, "sub")) }},
	}
	for _, c := range changes {
		if err := c.do(); err == nil {
			t.Errorf("%s in a locked folder worked", c.what)
		}
	}
	if err := os.WriteFile(filepath.Join(locked, "sub", "inner"), []byte("y"), 0o600); err != nil {
		t.Errorf("writing inside a subfolder of a locked folder: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(locked, "file")); err != nil || string(got) != "x" {
		t.Errorf("reading a file in a locked folder = %q, %v", got, err)
	}
	unlock()
	for _, c := range changes {
		if err := c.do(); err != nil {
			t.Errorf("%s after unlocking: %v", c.what, err)
		}
	}
}

func TestUnlockTreeUnlocksAFolderMovedAfterItWasLocked(t *testing.T) {
	dir := t.TempDir()
	locked := filepath.Join(dir, "locked")
	if err := os.Mkdir(locked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(locked, "file"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	LockFolder(t, locked)
	moved := filepath.Join(dir, "moved")
	if err := os.Rename(locked, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(moved); err == nil {
		t.Fatal("removing a locked folder's files worked after the folder moved")
	}
	UnlockTree(t, dir)
	if err := os.RemoveAll(moved); err != nil {
		t.Errorf("removing the folder after UnlockTree: %v", err)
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
