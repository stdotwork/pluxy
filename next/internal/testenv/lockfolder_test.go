package testenv

import (
	"os"
	"path/filepath"
	"testing"
)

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
