package e2e

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

var clientAddOnPackages = map[string]string{
	"aider-setup": "aider-setup", "claude-code": "claude-code", "claude-desktop": "claude-desktop", "codex": "codex-setup",
	"crush-setup": "crush-setup", "gemini-setup": "gemini-setup", "grok-setup": "grok-setup", "hermes-setup": "hermes-setup",
	"kilo-setup": "kilo-setup", "omp-setup": "omp-setup", "opencode": "opencode", "pi-setup": "pi-setup",
}

var (
	addOnsMu    sync.Mutex
	builtAddOns = make(map[string]bool)
)

func clientAddOnPrograms(t *testing.T, crates ...string) string {
	t.Helper()
	if _, err := exec.LookPath("cargo"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("cargo is not on PATH, so the coding-tool add-ons cannot be built")
		}
		t.Skip("cargo is not on PATH, so the coding-tool add-ons cannot be built")
	}
	workspace, err := filepath.Abs(filepath.Join("..", "..", "coding-tools"))
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(workspace, "target")
	addOnsMu.Lock()
	defer addOnsMu.Unlock()
	var packages []string
	for _, crate := range crates {
		pkg, ok := clientAddOnPackages[crate]
		if !ok {
			t.Fatalf("unknown coding-tool add-on %q", crate)
		}
		if !builtAddOns[crate] {
			packages = append(packages, "-p", pkg)
		}
	}
	if len(packages) > 0 {
		cmd := exec.Command("cargo", append([]string{"build", "--release", "--locked"}, packages...)...)
		cmd.Dir = workspace
		cmd.Env = append(os.Environ(), "CARGO_TARGET_DIR="+target)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("building the coding-tool add-ons: %v\n%s", err, out)
		}
		for _, crate := range crates {
			builtAddOns[crate] = true
		}
	}
	return filepath.Join(target, "release")
}

func installClientAddOns(t *testing.T, base string, crates ...string) {
	t.Helper()
	if len(crates) == 0 {
		crates = []string{"claude-code", "codex"}
	}
	built := clientAddOnPrograms(t, crates...)
	for _, crate := range crates {
		manifest, err := os.ReadFile(filepath.Join("..", "..", "coding-tools", crate, "pluxy-extension.json"))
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
