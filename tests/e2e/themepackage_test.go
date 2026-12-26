package e2e

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	mgmt "github.com/stdotwork/pluxy/management"
)

const duskTheme = `{"theme_version": 0, "name": "Dusk", "tokens": {}}`

func writeThemePackage(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	pkg := filepath.Join(dir, "acme-themes")
	if err := os.MkdirAll(filepath.Join(pkg, "themes"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"pluxy-extension.json": `{"manifest_version": 2, "id": "acme/themes", "version": "1.0.0",
			"title": "Acme themes", "summary": "Two themes for the panel.", "contributes": {"themes": ["themes/*.json"]}}`,
		"themes/dusk.json":  duskTheme,
		"themes/paper.json": `{"name": "Paper"}`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(pkg, filepath.FromSlash(name)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func cliThemes(t *testing.T, env []string) mgmt.ThemesReply {
	t.Helper()
	r := runCLI(t, env, "theme", "list", "--json")
	var themes mgmt.ThemesReply
	if r.code != 0 || json.Unmarshal([]byte(r.stdout), &themes) != nil {
		t.Fatalf("theme list --json: %s", r)
	}
	return themes
}

func themeIDs(r mgmt.ThemesReply) []string {
	var ids []string
	for _, th := range r.Themes {
		ids = append(ids, th.ID+"="+th.Source)
	}
	return ids
}

func nonBuiltInThemes(r mgmt.ThemesReply) []mgmt.ThemeSummary {
	var found []mgmt.ThemeSummary
	for _, th := range r.Themes {
		if th.Source != "built-in" {
			found = append(found, th)
		}
	}
	return found
}

func themePackageConfig(t *testing.T) (map[string]any, string) {
	t.Helper()
	out := t.TempDir()
	runPack(t, buildPackTool(t), out, "-dir", writeThemePackage(t))
	index := filepath.Join(out, "bundled", "index.json")
	pkgDir := filepath.Join(t.TempDir(), "packages")
	return map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(filepath.Dir(pkgDir), "credentials"),
		"packages":        map[string]any{"dir": pkgDir, "registries": []any{map[string]any{"name": "test", "url": index}}},
	}, pkgDir
}

func TestThemePackageInstallsAndGoesWithCoreRunning(t *testing.T) {
	t.Parallel()
	cfg, pkgDir := themePackageConfig(t)
	base, _, _ := runCoreArgs(t, cfg)
	env := []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}

	var regs mgmt.RegistriesReply
	if code := manage(t, base, "GET", "/registries", nil, &regs); code != http.StatusOK || len(regs.Registries) != 1 || len(regs.Registries[0].Packages) != 1 {
		t.Fatalf("GET /registries: %d %+v", code, regs)
	}
	if p := regs.Registries[0].Packages[0]; p.ID != "acme/themes" || p.Kind != "theme" || !slices.Equal(p.Kinds, []string{"theme"}) || p.Title != "Acme themes" {
		t.Fatalf("registry entry: %+v", p)
	}

	if r := runCLIAgreeing(t, env, "ext", "install", "acme/themes"); r.code != 0 || !strings.Contains(r.stdout, "acme/themes 1.0.0 installed from registry test: active, Unverified") {
		t.Fatalf("ext install: %s", r)
	}
	var pkgs mgmt.PackagesReply
	if code := manage(t, base, "GET", "/packages", nil, &pkgs); code != http.StatusOK || len(pkgs.Packages) != 1 {
		t.Fatalf("GET /packages: %d %+v", code, pkgs)
	}
	if p := pkgs.Packages[0]; p.State != "active" || !p.Enabled || p.Title != "Acme themes" || p.Summary != "Two themes for the panel." ||
		!slices.Equal(p.Kinds, []string{"theme"}) || p.Contributions["theme"] != 2 || p.Fingerprint == "" {
		t.Fatalf("installed package: %+v", p)
	}
	if r := runCLI(t, env, "ext", "list"); r.code != 0 || !strings.Contains(r.stdout, "Acme themes") || !strings.Contains(r.stdout, "theme (2)") {
		t.Fatalf("ext list: %s", r)
	}
	if s := status(t, base); slices.ContainsFunc(s.Extensions, func(e extensionStatus) bool { return e.ID == "acme/themes" }) {
		t.Fatalf("a package with no programs started a program: %+v", s.Extensions)
	}

	themes := cliThemes(t, env)
	if want := []string{"acme/themes/dusk=package", "acme/themes/paper=package", "pluxy/atelier=built-in", "pluxy/default=built-in", "pluxy/midnight=built-in", "pluxy/paper=built-in", "pluxy/terminal=built-in"}; !slices.Equal(themeIDs(themes), want) {
		t.Fatalf("themes after install: %v, want %v", themeIDs(themes), want)
	}
	if th := themes.Themes[0]; th.Name != "Dusk" || th.Package != "acme/themes" || th.Bytes != len(duskTheme) {
		t.Fatalf("package theme: %+v", th)
	}
	if r := runCLI(t, env, "theme", "show", "acme/themes/dusk"); r.code != 0 || strings.TrimSpace(r.stdout) != duskTheme {
		t.Fatalf("theme show: %s", r)
	}
	if r := runCLI(t, env, "theme", "remove", "acme/themes/dusk"); r.code == 0 || !strings.Contains(r.stderr, "read only") || !strings.Contains(r.stderr, "acme/themes") {
		t.Fatalf("theme remove of a package theme: %s", r)
	}
	var refused struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if code := manage(t, base, "PUT", "/themes/acme/themes/dusk", map[string]any{"name": "Mine"}, &refused); code != http.StatusUnprocessableEntity || !strings.Contains(refused.Error.Message, "read only") {
		t.Fatalf("PUT of a package theme: %d %+v", code, refused)
	}

	var stored mgmt.ThemeSummary
	if code := manage(t, base, "PUT", "/themes/my/copy", map[string]any{"name": "Copy"}, &stored); code != http.StatusOK || stored.Source != "stored" || stored.ID != "my/copy" {
		t.Fatalf("PUT of a stored theme: %d %+v", code, stored)
	}
	if code := manage(t, base, "DELETE", "/themes/my/copy", nil, nil); code != http.StatusNoContent {
		t.Fatalf("DELETE of the stored copy: %d", code)
	}

	if r := runCLI(t, env, "theme", "set", "acme/themes/dusk"); r.code != 0 {
		t.Fatalf("theme set: %s", r)
	}
	if cur := cliThemes(t, env).Current; cur != "acme/themes/dusk" {
		t.Fatalf("current after set: %q", cur)
	}

	if r := runCLI(t, env, "ext", "disable", "acme/themes"); r.code != 0 {
		t.Fatalf("ext disable: %s", r)
	}
	themes = cliThemes(t, env)
	if len(nonBuiltInThemes(themes)) != 0 || themes.Current != "" {
		t.Fatalf("themes after disable: %v, current %q", themeIDs(themes), themes.Current)
	}
	if r := runCLI(t, env, "theme", "set", "acme/themes/dusk"); r.code != 5 {
		t.Fatalf("theme set of a disabled package's theme: %s", r)
	}

	if r := runCLI(t, env, "ext", "enable", "acme/themes"); r.code != 0 {
		t.Fatalf("ext enable: %s", r)
	}
	if r := runCLI(t, env, "theme", "set", "acme/themes/paper"); r.code != 0 {
		t.Fatalf("theme set after enable: %s", r)
	}
	if r := runCLI(t, env, "ext", "remove", "acme/themes"); r.code != 0 {
		t.Fatalf("ext remove: %s", r)
	}
	themes = cliThemes(t, env)
	if len(nonBuiltInThemes(themes)) != 0 || themes.Current != "" {
		t.Fatalf("themes after remove: %v, current %q", themeIDs(themes), themes.Current)
	}
	if code := manage(t, base, "GET", "/themes/acme/themes/paper", nil, nil); code != http.StatusNotFound {
		t.Fatalf("GET of a removed package's theme: %d", code)
	}
	if _, err := os.Stat(filepath.Join(pkgDir, "acme")); !os.IsNotExist(err) {
		t.Fatalf("package files after remove: %v", err)
	}
	if code, _ := management(t, http.MethodGet, base, "/v0/management/status"); code != http.StatusOK {
		t.Fatalf("core after remove: status %d", code)
	}
}

func TestSelectedPackageThemeIsClearedWhenItsPackageFailsAtStart(t *testing.T) {
	t.Parallel()
	cfg, pkgDir := themePackageConfig(t)
	b, _ := json.Marshal(cfg)
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Run("first start", func(t *testing.T) {
		base, _ := runCoreFile(t, path)
		env := []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}
		if r := runCLIAgreeing(t, env, "ext", "install", "acme/themes"); r.code != 0 {
			t.Fatalf("ext install: %s", r)
		}
		if r := runCLI(t, env, "theme", "set", "acme/themes/dusk"); r.code != 0 {
			t.Fatalf("theme set: %s", r)
		}
	})
	theme := filepath.Join(pkgDir, "acme", "themes", "1.0.0", "themes", "dusk.json")
	if err := os.WriteFile(theme, []byte(`{"name": "Changed"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Run("second start", func(t *testing.T) {
		base, _ := runCoreFile(t, path)
		env := []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}
		if ps := listPackages(t, base); len(ps) != 1 || ps[0].State != "failed" || !strings.Contains(ps[0].Error, "files changed") {
			t.Fatalf("packages: %+v", ps)
		}
		themes := cliThemes(t, env)
		if len(nonBuiltInThemes(themes)) != 0 || themes.Current != "" {
			t.Fatalf("themes after a start whose theme package failed: %v, current %q", themeIDs(themes), themes.Current)
		}
	})
}
