package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtensionCommandsCallTheDesktopAppsCore(t *testing.T) {
	commandBuild.once.Do(func() { commandBuild.err = buildCommandPackages() })
	if commandBuild.err != nil {
		t.Fatal(commandBuild.err)
	}
	h := newPluxyHome(t)
	dir := t.TempDir()
	cfg := hookConfig(dir, map[string]any{})
	cfg["listen"] = fmt.Sprintf("127.0.0.1:%d", freePort(t))
	raw, _ := json.Marshal(cfg)
	if err := os.MkdirAll(filepath.Dir(h.appCfg), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.appCfg, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	base, _ := runCoreFile(t, h.appCfg, noWatch...)
	installEnv := []string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH"), "PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}
	if res := runCLIInAgreeing(t, binDir, installEnv, "ext", "install", "./example-count"); res.code != 0 {
		t.Fatalf("installing example-count: %s", res)
	}
	notice := "pluxy: using the desktop app's pluxy at " + base + " (" + h.appCfg + ")"

	r := h.run(t, t.TempDir(), nil, "example-count", "2")
	if r.code != 0 || r.stdout != "1\n2\n" || !strings.HasPrefix(r.stderr, notice) || strings.Count(r.stderr, "\n") != 1 {
		t.Errorf("example-count beside the app's own core: %s", r)
	}
	r = h.run(t, t.TempDir(), nil, "--verbose", "example-count", "1")
	if r.code != 0 || r.stdout != "1\n" || strings.Contains(r.stderr, "using the desktop app's pluxy") || !strings.Contains(r.stderr, h.appCfg+" (the desktop app's core)") {
		t.Errorf("--verbose example-count: %s", r)
	}
	r = h.run(t, t.TempDir(), nil, "ext", "run", "pluxy/example-count", "example-count", "1")
	if r.code != 0 || r.stdout != "1\n" || !strings.HasPrefix(r.stderr, notice) {
		t.Errorf("ext run: %s", r)
	}
	r = h.run(t, t.TempDir(), nil, "help")
	if r.code != 0 || !strings.Contains(r.stdout, "From extensions") || !strings.Contains(r.stdout, "example-count") || r.stderr != "" {
		t.Errorf("help: %s", r)
	}
	r = h.run(t, t.TempDir(), []string{"PLUXY_HOME=" + t.TempDir()}, "example-count", "1")
	if r.code == 0 || strings.Contains(r.stderr, "using the desktop app's pluxy") {
		t.Errorf("example-count with PLUXY_HOME: %s", r)
	}
}
