package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/packages"
)

func fakeModule(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	platform := runtime.GOOS + "/" + runtime.GOARCH
	write := func(name, body string) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	manifestOf := func(id, program string) string {
		b, err := json.Marshal(map[string]any{
			"manifest_version": 0, "id": id, "version": "0.1.0", "title": "Fake", "summary": "A fake extension.",
			"protocol": []int{0}, "programs": map[string]string{platform: program},
		})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	const program = "package main\n\nfunc main() {}\n"
	write("go.mod", "module example.com/fake\n\ngo 1.24\n")
	write("extensions/current/pluxy-extension.json", manifestOf("fake/current", "current"))
	write("extensions/current/main.go", program)
	return root
}

func packed(t *testing.T, root string, args ...string) (registryIndex, string, error) {
	t.Helper()
	t.Chdir(root)
	out := t.TempDir()
	var stdout, stderr bytes.Buffer
	err := run(append([]string{"-out", out}, args...), &stdout, &stderr)
	if err != nil {
		return registryIndex{}, out, err
	}
	b, err := os.ReadFile(filepath.Join(out, "bundled", "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	var ix registryIndex
	if err := json.Unmarshal(b, &ix); err != nil {
		t.Fatal(err)
	}
	return ix, out, nil
}

func TestPackKinds(t *testing.T) {
	ix, _, err := packed(t, fakeModule(t))
	if err != nil {
		t.Fatal(err)
	}
	if p := ix.Packages["fake/current"]; p.Kind != "provider" || len(p.Kinds) != 1 || p.Kinds[0] != "provider" {
		t.Errorf("a provider's kinds: %+v", p)
	}
	if ix.RegistryVersion != 1 || ix.KeyID != "" {
		t.Errorf("index version %d, key_id %q; want 1 and none", ix.RegistryVersion, ix.KeyID)
	}
	if p := ix.Packages["fake/current"]; p.Tier != "verified" || len(p.Suggest) != 0 || p.Permissions == nil || len(p.Permissions) != 0 || p.Releases[0].Requires != nil {
		t.Errorf("a first-party provider with a version 0 manifest: %+v", p)
	}
}

func TestPackRecordsWhetherAModelReadsPrompts(t *testing.T) {
	root := fakeModule(t)
	platform := runtime.GOOS + "/" + runtime.GOARCH
	writeModel := func(dir, id string, needs []string) {
		model := map[string]any{"id": "auto", "title": "Auto", "summary": "Picks."}
		if len(needs) > 0 {
			model["needs"] = needs
		}
		b, err := json.Marshal(map[string]any{
			"manifest_version": 2, "id": id, "version": "0.1.0", "title": "Router", "summary": "Routes.",
			"protocol": []int{0}, "programs": map[string]string{platform: dir},
			"contributes": map[string]any{"routing": map[string]any{"models": []any{model}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(root, "extensions", dir)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, manifestFile), b, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeModel("reader", "fake/reader", []string{"prompt"})
	writeModel("blind", "fake/blind", nil)

	ix, out, err := packed(t, root)
	if err != nil {
		t.Fatal(err)
	}
	if !ix.Packages["fake/reader"].ReadsPrompt {
		t.Errorf("fake/reader ReadsPrompt = false, want true")
	}
	if ix.Packages["fake/blind"].ReadsPrompt {
		t.Errorf("fake/blind ReadsPrompt = true, want false")
	}
	raw, err := os.ReadFile(filepath.Join(out, "bundled", "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Packages map[string]map[string]any `json:"packages"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc.Packages["fake/blind"]["reads_prompt"]; ok {
		t.Errorf("fake/blind has reads_prompt in JSON, want omitted")
	}
}

func TestPackSuggestsSetupForPicks(t *testing.T) {
	root := fakeModule(t)
	body, err := os.ReadFile(filepath.Join(root, "extensions", "current", manifestFile))
	if err != nil {
		t.Fatal(err)
	}
	picked := strings.ReplaceAll(string(body), "fake/current", "pluxy/codex")
	if err := os.MkdirAll(filepath.Join(root, "extensions", "codex"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "extensions", "codex", manifestFile), []byte(strings.ReplaceAll(picked, `"current"`, `"codex"`)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "extensions", "codex", "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ix, _, err := packed(t, root)
	if err != nil {
		t.Fatal(err)
	}
	if p := ix.Packages["pluxy/codex"]; p.Tier != "verified" || len(p.Suggest) != 1 || p.Suggest[0] != "setup" {
		t.Errorf("a pick: %+v", p)
	}
	if p := ix.Packages["fake/current"]; p.Tier != "verified" || len(p.Suggest) != 0 {
		t.Errorf("a package that is not a pick: %+v", p)
	}
}

func TestPackSuggestsAPackageWhereItsPiecesGo(t *testing.T) {
	root := fakeModule(t)
	piece := func(slot, id string) map[string]any {
		return map[string]any{"slot": slot, "id": id, "title": "A piece", "shape": "stat", "source": "counter", "counter": "rule_matches"}
	}
	for dir, id := range map[string]string{"guard": "fake/guard", "codex": "pluxy/codex"} {
		m, err := json.Marshal(map[string]any{"manifest_version": 2, "id": id, "version": "0.1.0", "title": "Guard", "summary": "Hides keys.",
			"contributes": map[string]any{
				"rules":  []any{map[string]any{"id": "mask", "phase": "request", "match": "sk-[a-z]{20}", "replace": "[x]", "on_error": "pass"}},
				"pieces": []any{piece("usage.chart", "a"), piece("home.card", "b"), piece("extension.detail", "c"), piece("home.card", "d")},
			}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(root, "extensions", dir), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "extensions", dir, manifestFile), m, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_, out, err := packed(t, root)
	if err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(out, "bundled", "index.json")
	b, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Packages map[string]struct {
			Suggest []string `json:"suggest"`
			Slots   []string `json:"slots"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]struct{ suggest, slots []string }{
		"fake/guard":  {nil, []string{"home.card", "usage.chart"}},
		"pluxy/codex": {[]string{"setup"}, []string{"home.card", "usage.chart"}},
	} {
		if got := raw.Packages[id]; !slices.Equal(got.Suggest, want.suggest) || !slices.Equal(got.Slots, want.slots) {
			t.Errorf("%s: suggest %q and slots %q, want %q and %q", id, got.Suggest, got.Slots, want.suggest, want.slots)
		}
	}
	olderCoreWord := regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	for id, p := range raw.Packages {
		for _, w := range p.Suggest {
			if !olderCoreWord.MatchString(w) {
				t.Errorf("%s: suggest holds %q, which a core before slots refuses, and with it the whole index", id, w)
			}
		}
	}
	ix, err := packages.ReadIndex(context.Background(), nil, packages.Registry{Name: "bundled", URL: indexPath}, packages.Verifier{})
	if err != nil {
		t.Fatal(err)
	}
	if p := ix.Packages["fake/guard"]; !p.Suggests("home.card") || !p.Suggests("usage.chart") || p.Suggests("extension.detail") || p.Suggests(packages.SuggestSetup) {
		t.Errorf("core reads the packed fake/guard as %+v", p)
	}
	if p := ix.Packages["pluxy/codex"]; !p.Suggests("home.card") || !p.Suggests(packages.SuggestSetup) {
		t.Errorf("core reads the packed pluxy/codex as %+v", p)
	}
}

func TestPackThemeOnlyPackageFromDir(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("acme-themes/pluxy-extension.json", `{"manifest_version": 2, "id": "acme/themes", "version": "1.0.0",
		"title": "Acme themes", "summary": "A dark theme.", "contributes": {"themes": ["themes/*.json"]}}`)
	write("acme-themes/themes/dusk.json", `{"name": "Dusk"}`)
	write("acme-themes/notes.txt", "left out")
	write("broken/pluxy-extension.json", `{"manifest_version": 2, "id": "acme/broken", "version": "1.0.0",
		"title": "Broken", "summary": "No themes.", "contributes": {"themes": ["themes/*.json"]}}`)

	_, _, err := packed(t, t.TempDir(), "-dir", dir)
	if err == nil || !strings.Contains(err.Error(), "matches no file") {
		t.Fatalf("a package whose pattern matches nothing: %v", err)
	}
	if err := os.RemoveAll(filepath.Join(dir, "broken")); err != nil {
		t.Fatal(err)
	}
	ix, out, err := packed(t, t.TempDir(), "-dir", dir, "-platforms", "linux/amd64,darwin/arm64")
	if err != nil {
		t.Fatal(err)
	}
	p := ix.Packages["acme/themes"]
	if p.Kind != "theme" || len(p.Kinds) != 1 || p.Kinds[0] != "theme" || p.Tier != "unverified" || len(p.Releases) != 1 {
		t.Fatalf("index entry: %+v", p)
	}
	rel := p.Releases[0]
	art, ok := rel.Artifacts["any"]
	if len(rel.Protocol) != 0 || !ok || len(rel.Artifacts) != 1 || art.URL != "acme-themes-1.0.0.tar.gz" {
		t.Fatalf("release: %+v", rel)
	}
	b, err := os.ReadFile(filepath.Join(out, "bundled", art.URL))
	if err != nil {
		t.Fatal(err)
	}
	gz, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	var names []string
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}
		names = append(names, h.Name)
	}
	if strings.Join(names, ",") != "pluxy-extension.json,themes/dusk.json" {
		t.Errorf("archive holds %v", names)
	}
}

func TestManifestIDAndVersionValidation(t *testing.T) {
	long := strings.Repeat("a", 64)
	for _, tc := range []struct {
		value   string
		validID bool
		validV  bool
	}{
		{"pluxy/codex", true, false},
		{"a1.b-c/d2.e-f", true, false},
		{"0/0", true, false},
		{"pluxy", false, true},
		{"Pluxy/codex", false, false},
		{"pluxy/Codex", false, false},
		{"-pluxy/codex", false, false},
		{"pluxy/-codex", false, false},
		{"pluxy/co/dex", false, false},
		{"pluxy/co_dex", false, false},
		{"", false, false},
		{"1.2.3", false, true},
		{"1.0.0-rc.1+build_5", false, true},
		{"v1", false, true},
		{"0", false, true},
		{long, false, true},
		{long + "a", false, false},
		{"-1", false, false},
		{".1", false, false},
		{"1 2", false, false},
		{"1/2", true, false},
	} {
		idErr := (&manifest{ID: tc.value, Version: "1.0.0", Protocol: []int{0}}).validate()
		if gotID := idErr == nil || !strings.Contains(idErr.Error(), "is not of the form publisher/name"); gotID != tc.validID {
			t.Errorf("manifest id %q: valid = %v, want %v (%v)", tc.value, gotID, tc.validID, idErr)
		}
		versionErr := (&manifest{ID: "pluxy/x", Version: tc.value, Protocol: []int{0}}).validate()
		if gotV := versionErr == nil || !strings.Contains(versionErr.Error(), "starting with a letter or digit"); gotV != tc.validV {
			t.Errorf("manifest version %q: valid = %v, want %v (%v)", tc.value, gotV, tc.validV, versionErr)
		}
		appIDErr := (&appManifest{ManifestVersion: 1, ID: tc.value, Version: "1.0.0"}).validate()
		if gotID := appIDErr == nil || !strings.Contains(appIDErr.Error(), "is not of the form publisher/name"); gotID != tc.validID {
			t.Errorf("app manifest id %q: valid = %v, want %v (%v)", tc.value, gotID, tc.validID, appIDErr)
		}
		appVersionErr := (&appManifest{ManifestVersion: 1, ID: "pluxy/x", Version: tc.value}).validate()
		if gotV := appVersionErr == nil || !strings.Contains(appVersionErr.Error(), "starting with a letter or digit"); gotV != tc.validV {
			t.Errorf("app manifest version %q: valid = %v, want %v (%v)", tc.value, gotV, tc.validV, appVersionErr)
		}
	}
}

func TestTierPicks(t *testing.T) {
	picks := []string{
		"pluxy/codex", "pluxy/claude", "pluxy/openai-compatible", "pluxy/gemini", "pluxy/xai", "pluxy/antigravity", "pluxy/kimi",
		"pluxy/secret-guard", "pluxy/claude-code", "pluxy/codex-setup", "pluxy/opencode", "pluxy/pi-setup", "pluxy/omp-setup", "pluxy/cache-keeper",
	}
	for _, id := range picks {
		if got := tier(id); got != "pick" {
			t.Errorf("tier(%q) = %q, want pick", id, got)
		}
	}
	for _, id := range []string{"pluxy/themes", "fake/guard", "pluxy/codexx", ""} {
		if got := tier(id); got != "verified" {
			t.Errorf("tier(%q) = %q, want verified", id, got)
		}
	}
}

func TestBadFlagIsReportedOnce(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := execute([]string{"-bogus"}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if n := strings.Count(stderr.String(), "flag provided but not defined: -bogus"); n != 1 {
		t.Fatalf("the error is printed %d times, want once:\n%s", n, stderr.String())
	}
	if !strings.Contains(stderr.String(), "usage: pluxy-pack -out <folder>") {
		t.Fatalf("usage text missing:\n%s", stderr.String())
	}
}

func TestHelpSaysCoreInstallsNothingUntilAsked(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := execute([]string{"-h"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	help := strings.Join(strings.Fields(stderr.String()), " ")
	if strings.Contains(help, "on its first start") {
		t.Fatalf("help still claims core installs them on its first start:\n%s", help)
	}
	want := "Core installs none of them until asked, and setup offers the ones marked so."
	if !strings.Contains(help, want) {
		t.Fatalf("help lacks %q:\n%s", want, help)
	}
}
