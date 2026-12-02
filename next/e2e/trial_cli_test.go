package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	mgmt "github.com/stdotwork/pluxy/next/management"
)

func waitLine(t *testing.T, l *coreLog, s string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Minute)
	for !l.contains(s) {
		if time.Now().After(deadline) {
			l.mu.Lock()
			all := strings.Join(l.lines, "\n")
			l.mu.Unlock()
			t.Fatalf("no line containing %q; output:\n%s", s, all)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func trialPackages(t *testing.T, base string) []mgmt.Package {
	t.Helper()
	var r mgmt.PackagesReply
	manage(t, base, "GET", "/packages", nil, &r)
	return r.Packages
}

func TestTryKeepAndSearchFromTheCLI(t *testing.T) {
	registry := packThemes(t, buildPackTool(t), "acme/themes")
	work := t.TempDir()
	cfg := map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash,
		"credentials_dir": filepath.Join(work, "credentials"),
		"packages": map[string]any{"dir": filepath.Join(work, "packages"),
			"registries": []any{map[string]any{"name": "test", "url": filepath.Join(registry, "index.json")}}},
	}
	b, _ := json.Marshal(cfg)
	path := filepath.Join(work, "config.json")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	folder := themePackageFolder(t, t.TempDir(), "acme/folder-themes")
	base, logs, stop, err := startCoreStoppable(t, filepath.Join(binDir, "pluxy"), "-config", path, "-ext", folder, "-ext", "acme/missing")
	if err != nil {
		t.Fatal(err)
	}
	env := []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}

	waitLine(t, logs, "-ext "+folder+": acme/folder-themes 1.0.0 is on trial until core stops (active)")
	waitLine(t, logs, "error: -ext acme/missing:")
	if ps := trialPackages(t, base); len(ps) != 1 || ps[0].ID != "acme/folder-themes" || !ps[0].Trial || ps[0].Source.Path != folder {
		t.Fatalf("after serve -ext: %+v", ps)
	}

	r := runCLI(t, env, "ext", "search", "ACME", "one theme")
	if r.code != 0 || !strings.Contains(r.stdout, "REGISTRY") || !strings.Contains(r.stdout, "acme/themes") {
		t.Fatalf("ext search ACME 'one theme': %s", r)
	}
	if r := runCLI(t, env, "ext", "search", "acme", "nothing-like-it"); r.code != 5 || !strings.Contains(r.stderr, "no package in the configured registries matches") {
		t.Fatalf("ext search with no match: %s", r)
	}
	if r := runCLI(t, env, "ext", "search", "--kind", "provider", "acme"); r.code != 5 || !strings.Contains(r.stderr, "no provider package") {
		t.Fatalf("ext search --kind provider: %s", r)
	}

	r = runCLI(t, env, "ext", "try", "acme/themes")
	if r.code != 6 || !strings.Contains(r.stderr, "is unverified and was not tried: run again with --unverified to try it anyway") {
		t.Fatalf("ext try without consent: %s", r)
	}
	r = runCLI(t, env, "ext", "try", "--unverified", "acme/themes")
	if r.code != 0 || !strings.Contains(r.stdout, "acme/themes 1.0.0 is on trial from registry test: active, Unverified") || !strings.Contains(r.stdout, "pluxy ext keep acme/themes keeps it") {
		t.Fatalf("ext try --unverified: %s", r)
	}
	if r := runCLI(t, env, "ext", "list"); r.code != 0 || strings.Count(r.stdout, "(on trial until core stops)") != 2 {
		t.Fatalf("ext list: %s", r)
	}
	if r := runCLI(t, env, "ext", "keep", "acme/themes"); r.code != 0 || !strings.Contains(r.stdout, "acme/themes 1.0.0 is installed from registry test and stays when core stops") {
		t.Fatalf("ext keep: %s", r)
	}
	if r := runCLI(t, env, "ext", "try", "--unverified", "acme/themes"); r.code != 6 || !strings.Contains(r.stderr, "cannot be tried") {
		t.Fatalf("ext try over the kept package: %s", r)
	}

	stop()
	base, _, _, err = startCoreStoppable(t, filepath.Join(binDir, "pluxy"), "-config", path)
	if err != nil {
		t.Fatal(err)
	}
	ps := trialPackages(t, base)
	if len(ps) != 1 || ps[0].ID != "acme/themes" || ps[0].Trial || !slices.Contains(ps[0].Kinds, "theme") {
		t.Fatalf("after a restart: %+v", ps)
	}
}
