package core

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/management"
)

func askingFolder(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	manifest, err := json.Marshal(map[string]any{
		"manifest_version": 2, "id": "acme/router", "version": "1.0.0", "title": "Router", "summary": "Picks a model.",
		"protocol": []int{0}, "programs": map[string]string{runtime.GOOS + "/" + runtime.GOARCH: "bin/router"},
		"permissions": []string{"usage.read", "notify"},
		"contributes": map[string]any{"routing": map[string]any{"models": []any{map[string]any{"id": "auto", "title": "Auto", "summary": "Picks.", "needs": []string{"prompt"}}}}},
		"ui": map[string]any{"version": 0, "dir": "ui", "permissions": []string{"config.write", "config.read"},
			"pages": []any{map[string]any{"id": "main", "title": "Main", "short": "Main", "path": "index.html"}}},
		"config": map[string]any{"version": 0, "schema": map[string]any{"type": "object", "properties": map[string]any{"level": map[string]any{"type": "integer"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"pluxy-extension.json": string(manifest), "bin/router": "#!/bin/sh\n", "ui/index.html": "<p>hi</p>"} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func rawPackages(t *testing.T, h trustHarness) map[string]map[string]json.RawMessage {
	t.Helper()
	rec := h.call(t, http.MethodGet, "/packages", nil)
	var reply struct {
		Packages []map[string]json.RawMessage `json:"packages"`
	}
	decodeReply(t, rec, &reply)
	out := map[string]map[string]json.RawMessage{}
	for _, p := range reply.Packages {
		var id string
		if err := json.Unmarshal(p["id"], &id); err != nil {
			t.Fatal(err)
		}
		out[id] = p
	}
	return out
}

func TestPackagesSayWhatEachCanDoAndWhetherItHasSettings(t *testing.T) {
	h := startTrustCore(t, Options{})
	for _, folder := range []string{themeFolder(t), askingFolder(t)} {
		rec := h.call(t, http.MethodPost, "/packages", map[string]any{"source": map[string]any{"kind": "folder", "path": folder}, "allow_unverified": true})
		if rec.Code != http.StatusOK {
			t.Fatalf("install %s: %d %s", folder, rec.Code, rec.Body)
		}
	}
	got := map[string]management.Package{}
	for _, p := range h.packages(t) {
		got[p.ID] = p
	}
	router, themes := got["acme/router"], got["acme/themes"]
	if !slices.Equal(router.Permissions, []string{"config.read", "config.write", "notify", "usage.read"}) || !router.Settings || !router.ReadsPrompt {
		t.Errorf("acme/router: permissions %v, settings %v, reads_prompt %v; want its four permissions, true, true", router.Permissions, router.Settings, router.ReadsPrompt)
	}
	if themes.Permissions == nil || len(themes.Permissions) != 0 || themes.Settings || themes.ReadsPrompt {
		t.Errorf("acme/themes: permissions %v, settings %v, reads_prompt %v; want [], false, false", themes.Permissions, themes.Settings, themes.ReadsPrompt)
	}

	raw := rawPackages(t, h)
	if string(raw["acme/themes"]["permissions"]) != "[]" {
		t.Errorf("acme/themes permissions on the wire = %s, want []", raw["acme/themes"]["permissions"])
	}
	for _, key := range []string{"settings", "reads_prompt"} {
		if _, ok := raw["acme/themes"][key]; ok {
			t.Errorf("acme/themes has %q on the wire, want it left out", key)
		}
		if string(raw["acme/router"][key]) != "true" {
			t.Errorf("acme/router %q on the wire = %s, want true", key, raw["acme/router"][key])
		}
	}

	ghost := h.c.view(h.c.cur.Load(), packages.Installed{ID: "acme/ghost", Version: "1.0.0"})
	if ghost.Permissions == nil || len(ghost.Permissions) != 0 || ghost.Settings || ghost.ReadsPrompt || len(ghost.Kinds) != 0 {
		t.Errorf("a package whose manifest cannot be read: %+v, want [] permissions and nothing else said", ghost)
	}
}

func TestRegistriesSaySlotsAndWhetherEachReleaseRunsHere(t *testing.T) {
	dir := t.TempDir()
	archive := themeArchive(t)
	writeTestFile(t, filepath.Join(dir, "themes.tar.gz"), string(archive))
	artifact := func(platform string) map[string]any {
		return map[string]any{platform: map[string]any{"url": "themes.tar.gz", "sha256": sha256Of(archive), "size": len(archive)}}
	}
	index, err := json.Marshal(map[string]any{
		"registry_version": 1,
		"revoked":          []map[string]any{{"id": "acme/themes", "versions": []string{"2.0.0"}, "reason": "it was withdrawn"}},
		"packages": map[string]any{
			"acme/themes": map[string]any{"title": "Acme themes", "summary": "One theme.", "kinds": []string{"theme"}, "slots": []string{"home.card"},
				"releases": []any{
					map[string]any{"version": "3.0.0", "artifacts": artifact("plan9/arm")},
					map[string]any{"version": "2.0.0", "artifacts": artifact("any")},
					map[string]any{"version": "1.0.0", "artifacts": artifact("any")},
				}},
			"acme/tool": map[string]any{"title": "Acme tool", "summary": "A coding-tool add-on.", "kinds": []string{"client"},
				"releases": []any{
					map[string]any{"version": "2.0.0", "artifacts": artifact(runtime.GOOS + "/" + runtime.GOARCH)},
					map[string]any{"version": "1.0.0", "artifacts": artifact("any")},
				}},
			"acme/app-only": map[string]any{"title": "App only", "summary": "Desktop app tool.",
				"releases": []any{map[string]any{"version": "1.0.0", "artifacts": artifact("any")}}},
			"acme/future": map[string]any{"title": "Future", "summary": "From a newer pluxy.", "kinds": []string{"widget"},
				"releases": []any{map[string]any{"version": "1.0.0", "artifacts": artifact("any")}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "index.json")
	writeTestFile(t, path, string(index))
	h := startTrustCore(t, Options{}, trustRegistry{"mine", path})

	pkgs := map[string]management.RegistryPackage{}
	for _, p := range h.registries(t)[0].Packages {
		pkgs[p.ID] = p
	}
	themes := pkgs["acme/themes"]
	if !slices.Equal(themes.Slots, []string{"home.card"}) {
		t.Errorf("acme/themes slots = %v, want [home.card]", themes.Slots)
	}
	if tool := pkgs["acme/tool"]; tool.Slots == nil || len(tool.Slots) != 0 {
		t.Errorf("acme/tool slots = %v, want []", tool.Slots)
	}
	type outcome struct {
		runs bool
		why  []string
	}
	want := map[string]outcome{
		"acme/themes 3.0.0":   {false, []string{"acme/themes 3.0.0 has no archive for " + runtime.GOOS + "/" + runtime.GOARCH}},
		"acme/themes 2.0.0":   {false, []string{"acme/themes 2.0.0 is revoked: it was withdrawn"}},
		"acme/themes 1.0.0":   {true, nil},
		"acme/tool 2.0.0":     {true, nil},
		"acme/tool 1.0.0":     {false, []string{"acme/tool 1.0.0 has no archive for " + runtime.GOOS + "/" + runtime.GOARCH}},
		"acme/app-only 1.0.0": {false, []string{"app-only package: install it in the desktop app"}},
		"acme/future 1.0.0":   {false, []string{"adds widget, which this version of pluxy does not know", "may need a newer pluxy"}},
	}
	seen := 0
	for _, p := range pkgs {
		for _, r := range p.Releases {
			key := p.ID + " " + r.Version
			w, ok := want[key]
			if !ok {
				t.Errorf("unexpected release %s", key)
				continue
			}
			seen++
			if r.RunsHere != w.runs || (w.runs && r.WhyNot != "") {
				t.Errorf("%s: runs_here %v, why_not %q; want runs_here %v", key, r.RunsHere, r.WhyNot, w.runs)
			}
			for _, s := range w.why {
				if !strings.Contains(r.WhyNot, s) {
					t.Errorf("%s: why_not %q does not say %q", key, r.WhyNot, s)
				}
			}
			if strings.HasPrefix(r.WhyNot, "refused") {
				t.Errorf("%s: why_not %q starts with the error class", key, r.WhyNot)
			}
		}
	}
	if seen != len(want) {
		t.Errorf("saw %d releases, want %d", seen, len(want))
	}

	rec := h.call(t, http.MethodGet, "/registries", nil)
	var raw struct {
		Registries []struct {
			Packages []struct {
				ID       string `json:"id"`
				Releases []map[string]json.RawMessage
			}
		}
	}
	decodeReply(t, rec, &raw)
	for _, p := range raw.Registries[0].Packages {
		for _, r := range p.Releases {
			if _, ok := r["runs_here"]; !ok {
				t.Errorf("%s: no runs_here on the wire", p.ID)
			}
			if _, ok := r["why_not"]; ok != (string(r["runs_here"]) == "false") {
				t.Errorf("%s %s: why_not present %v with runs_here %s", p.ID, r["version"], ok, r["runs_here"])
			}
		}
	}
}

func clientToolFolder(t *testing.T, id, version, progBody string) string {
	t.Helper()
	dir := t.TempDir()
	platform := runtime.GOOS + "/" + runtime.GOARCH
	prog := "bin/tool"
	if runtime.GOOS == "windows" {
		prog += ".exe"
	}
	manifest, err := json.Marshal(map[string]any{
		"manifest_version": 1, "id": id, "version": version,
		"title": "Codex CLI", "summary": "Points Codex CLI at pluxy.", "kind": packages.KindClient,
		"app": map[string]any{
			"version": 0, "tier": "native", "host_versions": []int{0},
			"programs": map[string]string{platform: prog},
			"operations": []any{map[string]any{
				"id": "apply", "description": "Apply settings",
				"input_schema": map[string]any{"type": "object"}, "output_schema": map[string]any{"type": "object"},
			}},
			"state": map[string]any{"version": 0, "readable_versions": []int{0}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(dir, "pluxy-extension.json"), string(manifest))
	writeTestFile(t, filepath.Join(dir, filepath.FromSlash(prog)), progBody)
	return dir
}

func TestCoreInstallsClientPackageWithoutStartingIt(t *testing.T) {
	cfgPath, pkgDir := upkeepConfig(t, map[string]any{}, nil)
	c, err := Start(Options{ConfigPath: cfgPath})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	h := trustHarness{c: c, h: c.Management(), cfgPath: cfgPath, pkgDir: pkgDir}
	folder := clientToolFolder(t, "pluxy/codex-setup", "0.1.0", "not-a-runnable-program")
	rec := h.call(t, http.MethodPost, "/packages", map[string]any{
		"source": map[string]any{"kind": "folder", "path": folder}, "enable": true, "allow_unverified": true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("install client package: %d %s", rec.Code, rec.Body)
	}
	var installed management.PackageReply
	decodeReply(t, rec, &installed)
	p := installed.Package
	if p.ID != "pluxy/codex-setup" || !p.Enabled || p.State != "active" || p.Fingerprint == "" || !slices.Equal(p.Kinds, []string{"client"}) {
		t.Fatalf("installed package = %+v", p)
	}
	if st := h.c.Status(); len(st.Extensions) != 0 {
		t.Fatalf("status.Extensions = %+v, want none (core must never start a client package)", st.Extensions)
	}
	if ui := h.c.UI("127.0.0.1"); len(ui.Extensions) != 0 {
		t.Fatalf("ui.Extensions = %+v, want none", ui.Extensions)
	}
	if len(h.c.cur.Load().exts) != 0 {
		t.Fatalf("snapshot.exts = %v, want empty", h.c.cur.Load().exts)
	}

	prog := filepath.Join(h.pkgDir, "pluxy", "codex-setup", "0.1.0", "bin", "tool")
	if runtime.GOOS == "windows" {
		prog += ".exe"
	}
	writeTestFile(t, prog, "tampered")
	h.expect(t, http.MethodPost, "/packages/pluxy/codex-setup/disable", nil, http.StatusOK)
	rec = h.call(t, http.MethodPost, "/packages/pluxy/codex-setup/enable", nil)
	if rec.Code == http.StatusOK || !strings.Contains(rec.Body.String(), "its files changed since it was installed") {
		t.Fatalf("enable after tampering: %d %s", rec.Code, rec.Body)
	}
}
