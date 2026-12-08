package packages

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func themeManifest(edit func(map[string]any)) string {
	m := map[string]any{"manifest_version": 2, "id": "test/ext", "version": "1.0.0", "title": "Themes", "summary": "One theme.",
		"contributes": map[string]any{"themes": []string{"themes/*.json"}}}
	if edit != nil {
		edit(m)
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func themeRegistry(t *testing.T, arc []byte, pkg Package) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ext.tar.gz"), arc, 0o644); err != nil {
		t.Fatal(err)
	}
	if pkg.Releases == nil {
		pkg.Releases = []Release{{Version: "1.0.0", Artifacts: map[string]Artifact{AnyPlatform: {URL: "ext.tar.gz", SHA256: digest(arc), Size: int64(len(arc))}}}}
	}
	b, _ := json.Marshal(Index{Packages: map[string]Package{"test/ext": pkg}})
	path := filepath.Join(dir, "index.json")
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFetchThemeOnlyPackage(t *testing.T) {
	arc := archive(t, []entry{{name: "pluxy-extension.json", body: themeManifest(nil)}, {name: "themes/dusk.json", body: `{"name": "Dusk"}`}})
	in, root := installer(t, themeRegistry(t, arc, Package{Kinds: []string{KindTheme}}))
	s, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: Source{Kind: SourceRegistry, ID: "test/ext"}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Commit()
	if err != nil {
		t.Fatal(err)
	}
	if p.Version != "1.0.0" || p.Fingerprint == "" || p.SHA256 != digest(arc) {
		t.Fatalf("record = %+v", p)
	}
	if _, err := os.Stat(filepath.Join(root, "test", "ext", "1.0.0", "themes", "dusk.json")); err != nil {
		t.Fatal(err)
	}
}

func TestFetchRefusesProgramlessReleasesThatAreNotData(t *testing.T) {
	arc := archive(t, []entry{{name: "pluxy-extension.json", body: themeManifest(nil)}, {name: "themes/dusk.json", body: `{}`}})
	for name, c := range map[string]struct {
		pkg  Package
		want string
	}{
		"no kinds":      {Package{}, "app-only package"},
		"provider kind": {Package{Kinds: []string{KindProvider, KindTheme}}, "adds provider, which needs a program"},
		"hook kind":     {Package{Kinds: []string{"hook"}}, "adds hook, which needs a program"},
	} {
		in, _ := installer(t, themeRegistry(t, arc, c.pkg))
		if _, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: Source{Kind: SourceRegistry, ID: "test/ext"}}); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want a refusal saying %q", name, err, c.want)
		}
	}
}

func TestFetchRefusesThemePackageProblems(t *testing.T) {
	for name, tc := range map[string]struct {
		entries []entry
		core    string
		want    string
	}{
		"newer core": {[]entry{{name: "pluxy-extension.json", body: themeManifest(func(m map[string]any) { m["requires"] = map[string]any{"core": "0.50.0"} })}, {name: "themes/a.json", body: `{}`}},
			"0.40.0", "needs core 0.50.0 or later; this core is 0.40.0"},
		"no theme file": {[]entry{{name: "pluxy-extension.json", body: themeManifest(nil)}}, "", "matches no file"},
		"bad theme":     {[]entry{{name: "pluxy-extension.json", body: themeManifest(nil)}, {name: "themes/a.json", body: `nope`}}, "", "JSON object"},
		"unknown kind":  {[]entry{{name: "pluxy-extension.json", body: themeManifest(func(m map[string]any) { m["contributes"] = map[string]any{"widgets": []any{}} })}}, "", "contributes.widgets"},
	} {
		arc := archive(t, tc.entries)
		in, root := installer(t, themeRegistry(t, arc, Package{Kinds: []string{KindTheme}}))
		in.CoreVersion = tc.core
		if _, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: Source{Kind: SourceRegistry, ID: "test/ext"}}); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want an error containing %q", name, err, tc.want)
		}
		if entries, _ := os.ReadDir(filepath.Join(root, stagingDir)); len(entries) != 0 {
			t.Errorf("%s: staging left %v", name, entries)
		}
	}
}

func TestPlatformArchiveWinsOverAny(t *testing.T) {
	arc := archive(t, good())
	other := archive(t, []entry{{name: "pluxy-extension.json", body: themeManifest(nil)}, {name: "themes/a.json", body: `{}`}})
	dir := t.TempDir()
	for name, b := range map[string][]byte{"ext.tar.gz": arc, "any.tar.gz": other} {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ix, _ := json.Marshal(Index{Packages: map[string]Package{"test/ext": {Releases: []Release{{Version: "1.0.0", Protocol: []int{0}, Artifacts: map[string]Artifact{
		Platform:    {URL: "ext.tar.gz", SHA256: digest(arc), Size: int64(len(arc))},
		AnyPlatform: {URL: "any.tar.gz", SHA256: digest(other), Size: int64(len(other))},
	}}}}}})
	path := filepath.Join(dir, "index.json")
	if err := os.WriteFile(path, ix, 0o644); err != nil {
		t.Fatal(err)
	}
	in, _ := installer(t, path)
	s, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: Source{Kind: SourceRegistry, ID: "test/ext"}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Discard()
	if s.SHA256 != digest(arc) {
		t.Errorf("fetched the %s archive, not the platform's", s.SHA256)
	}
}

func TestIndexKindsMustBeWords(t *testing.T) {
	path := themeRegistry(t, []byte("x"), Package{Kinds: []string{"Theme"}})
	if _, err := ReadIndex(context.Background(), nil, Registry{Name: "test", URL: path}, Verifier{}); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), `kinds holds "Theme"`) {
		t.Fatalf("index with a kind that is not a word: %v", err)
	}
}

func TestIndexKindsTakeTheKindNamesCoreGives(t *testing.T) {
	for _, kind := range []string{"virtual_model", "quota_reader"} {
		path := themeRegistry(t, []byte("x"), Package{Kind: kind, Kinds: []string{kind}})
		if _, err := ReadIndex(context.Background(), nil, Registry{Name: "test", URL: path}, Verifier{}); err != nil {
			t.Errorf("index listing the kind %s: %v", kind, err)
		}
	}
}

func TestFetchRefusesProgramsInDataReleases(t *testing.T) {
	m := themeManifest(func(m map[string]any) {
		m["protocol"] = []int{0}
		m["programs"] = map[string]string{Platform: "bin/ext"}
	})
	arc := archive(t, []entry{{name: "pluxy-extension.json", body: m}, {name: "bin/ext", body: "#!/bin/sh\n"}, {name: "themes/a.json", body: `{}`}})
	for _, platform := range []string{AnyPlatform, Platform} {
		pkg := Package{Kinds: []string{KindTheme}, Releases: []Release{{Version: "1.0.0",
			Artifacts: map[string]Artifact{platform: {URL: "ext.tar.gz", SHA256: digest(arc), Size: int64(len(arc))}}}}}
		in, root := installer(t, themeRegistry(t, arc, pkg))
		_, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: Source{Kind: SourceRegistry, ID: "test/ext"}})
		if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "with no protocol, as a package with no program, but its manifest runs a program") {
			t.Errorf("under %s: %v", platform, err)
		}
		if entries, _ := os.ReadDir(filepath.Join(root, stagingDir)); len(entries) != 0 {
			t.Errorf("under %s: staging left %v", platform, entries)
		}
		if _, err := os.Stat(filepath.Join(root, "test")); !os.IsNotExist(err) {
			t.Errorf("under %s: installed files: %v", platform, err)
		}
	}
}

func TestFetchRefusesProviderFromAnyArchive(t *testing.T) {
	arc := archive(t, good())
	pkg := Package{Releases: []Release{{Version: "1.0.0", Protocol: []int{0},
		Artifacts: map[string]Artifact{AnyPlatform: {URL: "ext.tar.gz", SHA256: digest(arc), Size: int64(len(arc))}}}}}
	in, _ := installer(t, themeRegistry(t, arc, pkg))
	if _, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: Source{Kind: SourceRegistry, ID: "test/ext"}}); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "under the platform any, which is only for packages with no program") {
		t.Fatalf("a provider under any: %v", err)
	}
}

func clientManifest(programs map[string]string) string {
	b, _ := json.Marshal(map[string]any{
		"manifest_version": 1, "id": "test/ext", "version": "1.0.0",
		"title": "Codex CLI", "summary": "Points Codex CLI at pluxy.", "kind": KindClient,
		"app": map[string]any{
			"version": 0, "tier": "native", "host_versions": []int{0}, "programs": programs,
			"operations": []any{map[string]any{
				"id": "apply", "description": "Apply settings",
				"input_schema": map[string]any{"type": "object"}, "output_schema": map[string]any{"type": "object"},
			}},
			"state": map[string]any{"version": 0, "readable_versions": []int{0}},
		},
	})
	return string(b)
}

func TestFetchClientPackage(t *testing.T) {
	arc := archive(t, []entry{
		{name: "pluxy-extension.json", body: clientManifest(map[string]string{Platform: "bin/tool"})},
		{name: "bin/tool", body: "tool-bytes"},
	})
	pkg := Package{
		Title: "Codex CLI", Summary: "Points Codex CLI at pluxy.", Kind: KindClient, Kinds: []string{KindClient},
		Releases: []Release{{Version: "1.0.0", Artifacts: map[string]Artifact{Platform: {URL: "ext.tar.gz", SHA256: digest(arc), Size: int64(len(arc))}}}},
	}
	in, root := installer(t, themeRegistry(t, arc, pkg))
	s, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: Source{Kind: SourceRegistry, ID: "test/ext"}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Commit()
	if err != nil {
		t.Fatal(err)
	}
	if p.Version != "1.0.0" || p.Fingerprint == "" || p.SHA256 != digest(arc) {
		t.Fatalf("record = %+v", p)
	}
	if _, err := os.Stat(filepath.Join(root, "test", "ext", "1.0.0", "bin", "tool")); err != nil {
		t.Fatal(err)
	}
}

func TestFetchRefusesClientPackageProblems(t *testing.T) {
	validArc := archive(t, []entry{
		{name: "pluxy-extension.json", body: clientManifest(map[string]string{Platform: "bin/tool"})},
		{name: "bin/tool", body: "tool-bytes"},
	})
	missingProg := archive(t, []entry{
		{name: "pluxy-extension.json", body: clientManifest(map[string]string{Platform: "bin/tool"})},
	})
	wrongPlatform := archive(t, []entry{
		{name: "pluxy-extension.json", body: clientManifest(map[string]string{"plan9/arm": "bin/tool"})},
		{name: "bin/tool", body: "tool-bytes"},
	})
	for name, tc := range map[string]struct {
		arc  []byte
		pkg  Package
		want string
	}{
		"missing app program": {
			missingProg,
			Package{Kind: KindClient, Kinds: []string{KindClient}, Releases: []Release{{Version: "1.0.0",
				Artifacts: map[string]Artifact{Platform: {URL: "ext.tar.gz", SHA256: digest(missingProg), Size: int64(len(missingProg))}}}}},
			"does not hold the program its manifest names for " + Platform,
		},
		"wrong platform in manifest": {
			wrongPlatform,
			Package{Kind: KindClient, Kinds: []string{KindClient}, Releases: []Release{{Version: "1.0.0",
				Artifacts: map[string]Artifact{Platform: {URL: "ext.tar.gz", SHA256: digest(wrongPlatform), Size: int64(len(wrongPlatform))}}}}},
			"has no app program for " + Platform,
		},
		"client under any": {
			validArc,
			Package{Kind: KindClient, Kinds: []string{KindClient}, Releases: []Release{{Version: "1.0.0",
				Artifacts: map[string]Artifact{AnyPlatform: {URL: "ext.tar.gz", SHA256: digest(validArc), Size: int64(len(validArc))}}}}},
			"has no archive for " + Platform,
		},
		"client listed as a theme for this platform": {
			validArc,
			Package{Kinds: []string{KindTheme}, Releases: []Release{{Version: "1.0.0",
				Artifacts: map[string]Artifact{Platform: {URL: "ext.tar.gz", SHA256: digest(validArc), Size: int64(len(validArc))}}}}},
			"is a coding-tool add-on, but its registry entry does not say its kind is client alone",
		},
		"client disguised under any theme": {
			validArc,
			Package{Kinds: []string{KindTheme}, Releases: []Release{{Version: "1.0.0",
				Artifacts: map[string]Artifact{AnyPlatform: {URL: "ext.tar.gz", SHA256: digest(validArc), Size: int64(len(validArc))}}}}},
			"under the platform any, which is only for packages with no program",
		},
	} {
		in, root := installer(t, themeRegistry(t, tc.arc, tc.pkg))
		if _, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: Source{Kind: SourceRegistry, ID: "test/ext"}}); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want refused containing %q", name, err, tc.want)
		}
		if entries, _ := os.ReadDir(filepath.Join(root, stagingDir)); len(entries) != 0 {
			t.Errorf("%s: staging left %v", name, entries)
		}
	}
}
