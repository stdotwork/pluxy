package host

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/testenv"
)

func writePackage(t *testing.T, extra map[string]any, ui map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	m := map[string]any{
		"manifest_version": 0, "id": "pub/ext", "version": "1.0.0", "protocol": []int{0},
		"programs": map[string]string{runtime.GOOS + "/" + runtime.GOARCH: "prog"},
	}
	for k, v := range extra {
		m[k] = v
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ManifestFile), b, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "prog"), []byte("program"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range ui {
		p := filepath.Join(dir, "ui", filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, ManifestFile)
}

func pagesUI(extra map[string]any) map[string]any {
	ui := map[string]any{
		"version": 0, "dir": "ui", "permissions": []string{"config.read"},
		"pages": []any{map[string]any{"id": "main", "title": "Main", "short": "Main", "path": "index.html"}},
	}
	for k, v := range extra {
		ui[k] = v
	}
	return ui
}

func TestManifestReadsPagesAndSettings(t *testing.T) {
	path := writePackage(t, map[string]any{
		"ui": pagesUI(nil),
		"config": map[string]any{"version": 0, "schema": map[string]any{
			"type": "object", "properties": map[string]any{"a": map[string]any{"type": "boolean"}},
		}},
	}, map[string]string{"index.html": "<p>hi</p>"})
	m, err := LoadManifest(path)
	if err != nil {
		t.Fatal(err)
	}
	if m.UI == nil || m.UI.Pages[0].ID != "main" || m.UIDir() != filepath.Join(filepath.Dir(path), "ui") {
		t.Fatalf("ui %+v at %s", m.UI, m.UIDir())
	}
	if s := m.Settings(); s == nil || len(s.Fields) != 1 {
		t.Fatalf("settings %+v", s)
	}
}

func TestManifestRefusesBadPagesAndSettings(t *testing.T) {
	page := func(p map[string]any) map[string]any {
		return pagesUI(map[string]any{"pages": []any{p}})
	}
	for name, extra := range map[string]map[string]any{
		"ui version":         {"ui": pagesUI(map[string]any{"version": 1})},
		"ui dir escapes":     {"ui": pagesUI(map[string]any{"dir": "../x"})},
		"ui dir absolute":    {"ui": pagesUI(map[string]any{"dir": "/tmp"})},
		"unknown permission": {"ui": pagesUI(map[string]any{"permissions": []string{"management"}})},
		"no pages":           {"ui": pagesUI(map[string]any{"pages": []any{}})},
		"bad page id":        {"ui": page(map[string]any{"id": "A/b", "title": "T", "short": "S", "path": "index.html"})},
		"page not html":      {"ui": page(map[string]any{"id": "a", "title": "T", "short": "S", "path": "index.js"})},
		"page escapes":       {"ui": page(map[string]any{"id": "a", "title": "T", "short": "S", "path": "../index.html"})},
		"short too long":     {"ui": page(map[string]any{"id": "a", "title": "T", "short": "123456789", "path": "index.html"})},
		"duplicate page":     {"ui": pagesUI(map[string]any{"pages": []any{map[string]any{"id": "a", "title": "T", "short": "S", "path": "index.html"}, map[string]any{"id": "a", "title": "T", "short": "S", "path": "index.html"}}})},
		"config version":     {"config": map[string]any{"version": 1, "schema": map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"type": "boolean"}}}}},
		"config keyword":     {"config": map[string]any{"version": 0, "schema": map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"type": "boolean", "x-anything": 1}}}}},
	} {
		if _, err := LoadManifest(writePackage(t, extra, map[string]string{"index.html": "x"})); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestFingerprintCoversPageFiles(t *testing.T) {
	path := writePackage(t, map[string]any{"ui": pagesUI(nil)}, map[string]string{"index.html": "one", "js/app.js": "a"})
	before, err := Fingerprint(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), "ui", "js", "app.js"), []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}
	after, err := Fingerprint(path)
	if err != nil {
		t.Fatal(err)
	}
	if before == after {
		t.Fatal("changing a page file left the fingerprint as it was")
	}
	if err := os.Rename(filepath.Join(filepath.Dir(path), "ui", "js", "app.js"), filepath.Join(filepath.Dir(path), "ui", "js", "other.js")); err != nil {
		t.Fatal(err)
	}
	if renamed, _ := Fingerprint(path); renamed == after {
		t.Fatal("renaming a page file left the fingerprint as it was")
	}
}

func TestFingerprintRefusesLinksAndMissingPages(t *testing.T) {
	missing := writePackage(t, map[string]any{"ui": pagesUI(nil)}, map[string]string{"other.html": "x"})
	if _, err := Fingerprint(missing); err == nil || !strings.Contains(err.Error(), "not in the ui folder") {
		t.Fatalf("a page whose file is missing: %v", err)
	}

	t.Run("link", func(t *testing.T) {
		path := writePackage(t, map[string]any{"ui": pagesUI(nil)}, map[string]string{"index.html": "x"})
		secret := filepath.Join(t.TempDir(), "secret")
		if err := os.WriteFile(secret, []byte("outside"), 0o600); err != nil {
			t.Fatal(err)
		}
		testenv.Symlink(t, secret, filepath.Join(filepath.Dir(path), "ui", "link.js"))
		if _, err := Fingerprint(path); err == nil || !strings.Contains(err.Error(), "regular files") {
			t.Fatalf("a link in the ui folder: %v", err)
		}
	})
}

func TestManifestSaysWhatItAsksForAndWhetherItReadsRequests(t *testing.T) {
	routing := func(needs ...string) map[string]any {
		return map[string]any{"routing": map[string]any{"models": []any{map[string]any{"id": "auto", "title": "Auto", "summary": "Picks.", "needs": needs}}}}
	}
	v2 := func(extra map[string]any) map[string]any {
		m := map[string]any{"manifest_version": 2, "title": "Ext", "summary": "Does a thing."}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	ui := pagesUI(map[string]any{"permissions": []string{"config.write", "config.read", "config.write"}})
	for name, c := range map[string]struct {
		extra       map[string]any
		permissions []string
		reads       bool
	}{
		"none":                          {v2(nil), nil, false},
		"sorted and without duplicates": {v2(map[string]any{"permissions": []string{"usage.read", "notify"}, "ui": ui}), []string{"config.read", "config.write", "notify", "usage.read"}, false},
		"a model that reads":            {v2(map[string]any{"contributes": routing("prompt")}), nil, true},
		"a model that does not":         {v2(map[string]any{"contributes": routing()}), nil, false},
	} {
		path := writePackage(t, c.extra, map[string]string{"index.html": "<p>hi</p>"})
		m, err := LoadManifest(path)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := m.AllPermissions(); !slices.Equal(got, c.permissions) {
			t.Errorf("%s: AllPermissions = %v, want %v", name, got, c.permissions)
		}
		if m.ReadsPrompt() != c.reads {
			t.Errorf("%s: ReadsPrompt = %v, want %v", name, m.ReadsPrompt(), c.reads)
		}
	}
}

func TestParseManifestErrorsDoNotNameAFile(t *testing.T) {
	for _, body := range []string{"{nope", `{"manifest_version": 0, "id": "no", "version": "1"}`} {
		_, err := ParseManifest([]byte(body), "/somewhere")
		if err == nil || strings.Contains(err.Error(), "manifest /") || strings.Contains(err.Error(), "/somewhere") {
			t.Errorf("ParseManifest(%q) = %v, want an error that names no file", body, err)
		}
	}
	path := writePackage(t, map[string]any{"id": "no"}, nil)
	if _, err := LoadManifest(path); err == nil || !strings.Contains(err.Error(), "manifest "+path+": ") {
		t.Errorf("LoadManifest = %v, want an error that names the file", err)
	}
}

func nativeAppSection(programs map[string]string) map[string]any {
	return map[string]any{
		"version": 0, "tier": "native", "host_versions": []int{0}, "programs": programs,
		"operations": []any{map[string]any{
			"id": "apply", "description": "Apply settings",
			"input_schema": map[string]any{"type": "object"}, "output_schema": map[string]any{"type": "object"},
		}},
		"state": map[string]any{"version": 0, "readable_versions": []int{0}},
	}
}

func TestManifestAcceptsClientAppToolAndFingerprintsProgram(t *testing.T) {
	platform := runtime.GOOS + "/" + runtime.GOARCH
	dir := t.TempDir()
	b, err := json.Marshal(map[string]any{
		"manifest_version": 1, "id": "pluxy/codex-setup", "version": "0.1.0",
		"title": "Codex CLI", "summary": "Points Codex CLI at pluxy.", "kind": KindClient,
		"app": nativeAppSection(map[string]string{platform: "bin/codex-setup"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	mpath := filepath.Join(dir, ManifestFile)
	if err := os.WriteFile(mpath, b, 0o644); err != nil {
		t.Fatal(err)
	}
	progPath := filepath.Join(dir, "bin", "codex-setup")
	if err := os.MkdirAll(filepath.Dir(progPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(progPath, []byte("v1"), 0o755); err != nil {
		t.Fatal(err)
	}

	m, err := LoadManifest(mpath)
	if err != nil {
		t.Fatalf("LoadManifest: %v", err)
	}
	if m.Runs() {
		t.Error("Runs() = true, want false for a client add-on")
	}
	if m.Resident() {
		t.Error("Resident() = true, want false")
	}
	if got := m.Kinds(); !slices.Equal(got, []string{KindClient}) {
		t.Errorf("Kinds() = %v, want [%s]", got, KindClient)
	}
	app, ok := m.AppTool()
	if !ok || app == nil || app.Tier != "native" || len(app.Operations) != 1 {
		t.Fatalf("AppTool() = %+v, %v", app, ok)
	}
	gotProg, err := m.AppProgram()
	if err != nil || gotProg != progPath {
		t.Fatalf("AppProgram() = %q, %v; want %q", gotProg, err, progPath)
	}

	before, err := Fingerprint(mpath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(progPath, []byte("v2"), 0o755); err != nil {
		t.Fatal(err)
	}
	after, err := Fingerprint(mpath)
	if err != nil {
		t.Fatal(err)
	}
	if before == after {
		t.Fatal("changing the app program left the fingerprint unchanged")
	}
}

func TestManifestAppProgramErrors(t *testing.T) {
	path := writePackage(t, nil, nil)
	provider, err := LoadManifest(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := provider.AppTool(); ok {
		t.Error("provider AppTool() = true, want false")
	}
	if _, err := provider.AppProgram(); err == nil {
		t.Error("provider AppProgram() succeeded, want error")
	}

	b, err := json.Marshal(map[string]any{
		"manifest_version": 1, "id": "pluxy/codex-setup", "version": "0.1.0", "kind": KindClient,
		"app": nativeAppSection(map[string]string{"plan9/arm": "bin/codex-setup"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	m, err := ParseManifest(b, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.AppProgram(); err == nil || !strings.Contains(err.Error(), "has no app program for "+runtime.GOOS+"/"+runtime.GOARCH) {
		t.Errorf("AppProgram() = %v, want missing platform error", err)
	}
}

func TestManifestStillRefusesNonClientAppOnlyPackages(t *testing.T) {
	platform := runtime.GOOS + "/" + runtime.GOARCH
	webApp := map[string]any{"version": 0, "tier": "web", "host_versions": []int{0}}
	nativeApp := nativeAppSection(map[string]string{platform: "bin/tool"})
	withAppUI := nativeAppSection(map[string]string{platform: "bin/tool"})
	withAppUI["ui"] = pagesUI(nil)
	for name, tc := range map[string]struct {
		body map[string]any
		want string
	}{
		"native without kind": {
			map[string]any{"manifest_version": 1, "id": "pluxy/usage", "version": "0.1.0", "app": nativeApp},
			`app-only package: install it in the desktop app, in its "On this computer" add-ons`,
		},
		"native with provider kind": {
			map[string]any{"manifest_version": 1, "id": "pluxy/usage", "version": "0.1.0", "kind": KindProvider, "app": nativeApp},
			`app-only package: install it in the desktop app, in its "On this computer" add-ons`,
		},
		"web without kind": {
			map[string]any{"manifest_version": 1, "id": "pluxy/web", "version": "0.1.0", "app": webApp},
			`app-only package: install it in the desktop app, in its "On this computer" add-ons`,
		},
		"web with client kind": {
			map[string]any{"manifest_version": 1, "id": "pluxy/web", "version": "0.1.0", "kind": KindClient, "app": webApp},
			`app-only package: install it in the desktop app, in its "On this computer" add-ons`,
		},
		"client with top-level ui": {
			map[string]any{"manifest_version": 1, "id": "pluxy/c", "version": "0.1.0", "kind": KindClient, "app": nativeApp, "ui": pagesUI(nil)},
			"ui and config need a program",
		},
		"client with ui in its app section": {
			map[string]any{"manifest_version": 1, "id": "pluxy/c", "version": "0.1.0", "kind": KindClient, "app": withAppUI},
			"ui and config need a program",
		},
	} {
		b, err := json.Marshal(tc.body)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ParseManifest(b, t.TempDir()); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: ParseManifest = %v, want error containing %q", name, err, tc.want)
		}
	}

	mixed, err := json.Marshal(map[string]any{
		"manifest_version": 1, "id": "pluxy/mixed", "version": "0.1.0", "protocol": []int{0},
		"programs": map[string]string{platform: "bin/provider"}, "app": nativeApp,
	})
	if err != nil {
		t.Fatal(err)
	}
	m, err := ParseManifest(mixed, t.TempDir())
	if err != nil {
		t.Fatalf("mixed manifest: %v", err)
	}
	if !m.Runs() || !slices.Equal(m.Kinds(), []string{KindProvider}) {
		t.Errorf("mixed: Runs=%v, Kinds=%v", m.Runs(), m.Kinds())
	}
	if _, ok := m.AppTool(); ok {
		t.Error("mixed AppTool() = true, want false")
	}
}
