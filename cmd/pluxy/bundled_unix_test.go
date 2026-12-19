//go:build unix

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBundledIsFoundBesideTheProgramALinkPointsTo(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	install := filepath.Join(root, "share", "pluxy-core")
	index := filepath.Join(install, "bundled", "index.json")
	if err := os.MkdirAll(filepath.Dir(index), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{index, filepath.Join(install, "pluxy")} {
		if err := os.WriteFile(f, []byte("{}"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(root, "bin", "pluxy")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(install, "pluxy"), link); err != nil {
		t.Fatal(err)
	}
	if got := bundledBeside(link); got != index {
		t.Fatalf("through the link: %q, want %q", got, index)
	}
	if got := bundledBeside(filepath.Join(install, "pluxy")); got != index {
		t.Fatalf("the program itself: %q, want %q", got, index)
	}
	if got := bundledBeside(filepath.Join(root, "bin", "other")); got != "" {
		t.Fatalf("a program with no bundled folder: %q", got)
	}
}
