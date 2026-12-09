package core

import (
	"path/filepath"
	"syscall"
	"testing"
)

func homeByAnotherPath(t *testing.T) (home, real string) {
	t.Helper()
	real = filepath.Join(t.TempDir(), "a-home-folder-with-a-long-name")
	writeTestFile(t, filepath.Join(real, "keep"), "")
	long, err := syscall.UTF16FromString(real)
	if err != nil {
		t.Fatal(err)
	}
	short := make([]uint16, syscall.MAX_PATH)
	n, err := syscall.GetShortPathName(&long[0], &short[0], uint32(len(short)))
	if err != nil || n == 0 || int(n) > len(short) {
		t.Skipf("no short name for %s: %v", real, err)
	}
	home = syscall.UTF16ToString(short[:n])
	if filepath.Base(home) == filepath.Base(real) {
		t.Skipf("this volume gives %s no short name", real)
	}
	return home, real
}
