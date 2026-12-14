package e2e

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

var (
	addOnsOnce  sync.Once
	addOnsBuilt string
	addOnsErr   error
)

func clientAddOnPrograms(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("cargo"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("cargo is not on PATH, so the coding-tool add-ons cannot be built")
		}
		t.Skip("cargo is not on PATH, so the coding-tool add-ons cannot be built")
	}
	addOnsOnce.Do(func() {
		target := filepath.Join(os.TempDir(), "pluxy-apptools-target")
		if out, err := exec.Command("go", "env", "GOCACHE").Output(); err == nil && strings.TrimSpace(string(out)) != "" {
			target = filepath.Join(strings.TrimSpace(string(out)), "pluxy-apptools-target")
		}
		cmd := exec.Command("cargo", "build", "--release", "--locked", "-p", "codex-setup", "-p", "claude-code")
		cmd.Dir = filepath.Join("..", "app-tools")
		cmd.Env = append(os.Environ(), "CARGO_TARGET_DIR="+target)
		if out, err := cmd.CombinedOutput(); err != nil {
			addOnsErr, addOnsBuilt = err, string(out)
			return
		}
		addOnsBuilt = filepath.Join(target, "release")
	})
	if addOnsErr != nil {
		t.Fatalf("building the coding-tool add-ons: %v\n%s", addOnsErr, addOnsBuilt)
	}
	return addOnsBuilt
}

func installClientAddOns(t *testing.T, base string) {
	t.Helper()
	built := clientAddOnPrograms(t)
	for _, crate := range []string{"claude-code", "codex"} {
		manifest, err := os.ReadFile(filepath.Join("..", "app-tools", crate, "pluxy-extension.json"))
		if err != nil {
			t.Fatal(err)
		}
		var m struct {
			App struct {
				Programs map[string]string `json:"programs"`
			} `json:"app"`
		}
		if err := json.Unmarshal(manifest, &m); err != nil {
			t.Fatal(err)
		}
		prog := m.App.Programs[runtime.GOOS+"/"+runtime.GOARCH]
		if prog == "" {
			t.Skipf("%s has no program for %s/%s", crate, runtime.GOOS, runtime.GOARCH)
		}
		dir := t.TempDir()
		b, err := os.ReadFile(filepath.Join(built, filepath.Base(prog)))
		if err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(dir, filepath.FromSlash(prog))
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, b, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "pluxy-extension.json"), manifest, 0o600); err != nil {
			t.Fatal(err)
		}
		req := map[string]any{"source": map[string]string{"kind": "folder", "path": dir}, "allow_unverified": true, "enable": true}
		if code := manage(t, base, http.MethodPost, "/packages", req, nil); code != http.StatusOK && code != http.StatusCreated {
			t.Fatalf("installing the %s add-on: %d", crate, code)
		}
	}
}
