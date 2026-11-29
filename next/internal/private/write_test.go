package private

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func leftovers(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func mode(t *testing.T, path string) fs.FileMode {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Mode().Perm()
}

func TestWritePathMakesAPrivateFolderAndFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state", "deeper")
	path := filepath.Join(dir, "routing.json")
	for _, content := range []string{"first", "second, longer than the first"} {
		if err := WritePath(path, []byte(content), WriteOptions{}); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(path); err != nil || string(b) != content {
			t.Fatalf("read %q, %v; want %q", b, err, content)
		}
		if got := leftovers(t, dir); len(got) != 1 {
			t.Errorf("folder holds %q, want only routing.json", got)
		}
	}
	if runtime.GOOS != "windows" {
		if got := mode(t, dir); got != DirMode {
			t.Errorf("folder mode %v, want %v", got, DirMode)
		}
		if got := mode(t, path); got != FileMode {
			t.Errorf("file mode %v, want %v", got, FileMode)
		}
	}
}

func TestWriteKeepsTheModeAsked(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows file modes set only the read-only attribute")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := WritePath(path, []byte("a: 1\n"), WriteOptions{Mode: 0o644, AccessFrom: path}); err != nil {
		t.Fatal(err)
	}
	if got := mode(t, path); got != 0o644 {
		t.Errorf("mode %v, want 0644", got)
	}
}

func TestWriteNoReplaceNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := Write(root, dir, ".key.tmp-", "key", []byte("one"), WriteOptions{NoReplace: true}); err != nil {
		t.Fatal(err)
	}
	err = Write(root, dir, ".key.tmp-", "key", []byte("two"), WriteOptions{NoReplace: true})
	if !errors.Is(err, fs.ErrExist) {
		t.Errorf("second write: %v, want fs.ErrExist", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "key")); string(b) != "one" {
		t.Errorf("key holds %q, want one", b)
	}
	if got := leftovers(t, dir); len(got) != 1 {
		t.Errorf("folder holds %q, want only key", got)
	}
}

func TestWriteLeavesNoTemporaryFileOnFailure(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "taken"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "taken", "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := Write(root, dir, ".taken.tmp-", "taken", []byte("data"), WriteOptions{}); err == nil {
		t.Fatal("replacing a folder that holds a file succeeded")
	}
	if err := Write(root, dir, ".tmp-", "../outside", []byte("data"), WriteOptions{}); err == nil {
		t.Fatal("a name outside the folder was written")
	}
	if got := leftovers(t, dir); len(got) != 1 || got[0] != "taken" {
		t.Errorf("folder holds %q, want only taken", got)
	}
}
