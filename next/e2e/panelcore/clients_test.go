package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestClientAddOnsWarmCacheReadOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions do not prevent writes on Windows")
	}
	root := t.TempDir()
	programs := t.TempDir()
	cache := filepath.Join(t.TempDir(), "cache")
	t.Setenv("GOCACHE", cache)
	t.Setenv("PLUXY_CLIENT_PROGRAMS", programs)
	key, err := clientsKey(root, programs)
	if err != nil {
		t.Fatal(err)
	}
	bundled := filepath.Join(cache, "pluxy-panelcore-clients", key, "bundled")
	if err := os.MkdirAll(bundled, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundled, "index.json"), []byte(`{"packages":{"test/client":{"kind":"client"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(cache, "pluxy-panelcore-clients")
	if err := os.Chmod(cacheDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(cacheDir, 0o755) })
	if err := os.Mkdir(filepath.Join(cacheDir, "write-probe"), 0o700); err == nil {
		t.Fatal("cache directory is writable despite its permissions")
	}
	got, err := clientAddOns(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].id != "test/client" {
		t.Fatalf("cached clients = %#v", got)
	}
}
