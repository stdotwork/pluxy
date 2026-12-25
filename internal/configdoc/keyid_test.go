package configdoc

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestLoadKeyIDPersistsAcrossRestarts(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state", "key-id.key")

	first, err := LoadKeyID(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %o, want 0600", info.Mode().Perm())
	}

	second, err := LoadKeyID(path)
	if err != nil {
		t.Fatal(err)
	}
	if id1, id2 := first.ID("sk-client-1"), second.ID("sk-client-1"); id1 != id2 || id1 == "" {
		t.Errorf("IDs across reloads = %q vs %q, want identical non-empty IDs", id1, id2)
	}
}

func TestLoadKeyIDRefusesCorruptOrSymlink(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.key")
	if err := os.WriteFile(bad, []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKeyID(bad); err == nil {
		t.Error("LoadKeyID accepted short key file")
	}

	if runtime.GOOS != "windows" {
		target := filepath.Join(dir, "real.key")
		if err := os.WriteFile(target, bytes.Repeat([]byte{7}, KeyIDSize), 0o600); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(dir, "link.key")
		if err := os.Symlink(target, link); err == nil {
			if _, err := LoadKeyID(link); err == nil {
				t.Error("LoadKeyID accepted symlink")
			}
		}
	}
}

func TestADamagedKeyIDComesBackFromItsCopy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "key-id.key")
	first, err := LoadKeyID(path)
	if err != nil {
		t.Fatal(err)
	}
	for name, damaged := range map[string][]byte{"half": []byte("half of a key"), "zeros": make([]byte, KeyIDSize)} {
		if err := os.WriteFile(path, damaged, 0o600); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			again, err := LoadKeyID(path)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if first.ID("sk-client-1") != again.ID("sk-client-1") {
				t.Errorf("%s: the IDs changed", name)
			}
		}
	}
}

func TestAMissingKeyIDComesBackFromItsCopy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "key-id.key")
	first, err := LoadKeyID(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		again, err := LoadKeyID(path)
		if err != nil {
			t.Fatal(err)
		}
		if first.ID("sk-client-1") != again.ID("sk-client-1") {
			t.Error("the IDs changed, so the limits of every key fell off")
		}
	}
}
