package private

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestAFolderThatCannotBeWrittenIsNamedUntilItCanBe(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("the folder cannot be made read-only here")
	}
	top := t.TempDir()
	dir := filepath.Join(top, "state")
	path := filepath.Join(dir, "a.json")
	if err := WritePath(path, []byte("1"), WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	if f := Failing(top); len(f) != 0 {
		t.Fatalf("a folder that takes writes is named: %+v", f)
	}
	held := heldFolder(t, dir)
	if err := Write(held, dir, ".tmp-", "a.json", []byte("2"), WriteOptions{}); err == nil {
		t.Fatal("the write into the read-only folder worked")
	}
	if f := Failing(top); len(f) != 1 || f[0].Path != dir || f[0].Err == nil {
		t.Fatalf("Failing = %+v, want %s and why", f, dir)
	}
	if f := Failing(filepath.Join(top, "stat")); len(f) != 0 {
		t.Fatalf("a folder beside the one asked about is named: %+v", f)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if f := Failing(top); len(f) != 0 {
		t.Fatalf("the folder takes writes again and is still named: %+v", f)
	}
	if left := leftovers(t, dir); len(left) != 1 {
		t.Errorf("asking left %v behind", left)
	}
}

func heldFolder(t *testing.T, dir string) *os.Root {
	t.Helper()
	root, err := Dir{Path: dir}.OpenRoot(false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	return root
}
