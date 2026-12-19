//go:build !windows

package testenv

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func LockFolder(t testing.TB, dir string) (unlock func()) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root writes into a folder it has no write permission on")
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	unlock = func() { _ = os.Chmod(dir, 0o700) }
	t.Cleanup(unlock)
	return unlock
}

func UnlockTree(t testing.TB, root string) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			err = os.Chmod(path, 0o700)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
