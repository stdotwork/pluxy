//go:build unix

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/core"
)

func TestUnsafeLocalKeyFileIsRefused(t *testing.T) {
	for _, c := range []struct {
		name, why string
		make      func(t *testing.T, keyPath string)
	}{
		{"a symbolic link", "symbolic link", func(t *testing.T, keyPath string) {
			other := filepath.Join(t.TempDir(), "secret")
			if err := os.WriteFile(other, []byte("fake-secret-of-another-file\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(other, keyPath); err != nil {
				t.Fatal(err)
			}
		}},
		{"readable by the group", "other users can read or write it", func(t *testing.T, keyPath string) {
			writeMode(t, keyPath, 0o640)
		}},
		{"writable by others", "other users can read or write it", func(t *testing.T, keyPath string) {
			writeMode(t, keyPath, 0o602)
		}},
		{"a folder", "not a regular file", func(t *testing.T, keyPath string) {
			if err := os.Mkdir(keyPath, 0o700); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := hashedConfig(t, "127.0.0.1:8499", "fake-management-key")
			keyPath := core.LocalKeyPath(path)
			if err := os.MkdirAll(filepath.Dir(keyPath), 0o700); err != nil {
				t.Fatal(err)
			}
			c.make(t, keyPath)
			got, err := findCore(where{configFlag: path, getenv: noEnv})
			if err != nil || got.key != "" || got.keyFrom == fromLocal {
				t.Fatalf("the key file was used: %+v %v", got, err)
			}
			mustContain(t, c.name, got.missingKey().Error(), keyPath, c.why, "--key")
		})
	}
}

func writeMode(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte("fake-local-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}
