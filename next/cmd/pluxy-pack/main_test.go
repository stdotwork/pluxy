package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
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
	write("archive/README.md", "Archived extensions.\n")
	write("archive/old/go.mod", "module example.com/fake/archive/old\n\ngo 1.24\n")
	write("archive/old/pluxy-extension.json", manifestOf("fake/old", "old"))
	write("archive/old/main.go", program)
	return root
}

func packed(t *testing.T, root string, args ...string) (index, string, error) {
	t.Helper()
	t.Chdir(root)
	out := t.TempDir()
	var stdout, stderr bytes.Buffer
	err := run(append([]string{"-out", out}, args...), &stdout, &stderr)
	if err != nil {
		return index{}, out, err
	}
	b, err := os.ReadFile(filepath.Join(out, "bundled", "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	var ix index
	if err := json.Unmarshal(b, &ix); err != nil {
		t.Fatal(err)
	}
	return ix, out, nil
}

func TestPackArchivedOnlyWhenAsked(t *testing.T) {
	root := fakeModule(t)

	ix, _, err := packed(t, root)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := ix.Packages["fake/old"]; ok || len(ix.Packages) != 1 {
		t.Errorf("packed without -archived: %v", ix.Packages)
	}
	if _, _, err := packed(t, root, "-extensions", "old"); err == nil || !strings.Contains(err.Error(), "no extension is named old") {
		t.Errorf("-extensions old without -archived: %v", err)
	}

	ix, out, err := packed(t, root, "-archived")
	if err != nil {
		t.Fatal(err)
	}
	if len(ix.Packages) != 2 || ix.Packages["fake/current"].Tier != "verified" || ix.Packages["fake/old"].Tier != "unverified" {
		t.Errorf("packed with -archived: %+v", ix.Packages)
	}
	old := ix.Packages["fake/old"].Releases[0].Artifacts[runtime.GOOS+"/"+runtime.GOARCH]
	if _, err := os.Stat(filepath.Join(out, "bundled", old.URL)); err != nil || old.Size == 0 || old.SHA256 == "" {
		t.Errorf("the archived extension's archive: %+v, %v", old, err)
	}

	ix, _, err = packed(t, root, "-archived", "-extensions", "fake/old")
	if err != nil {
		t.Fatal(err)
	}
	if len(ix.Packages) != 1 || ix.Packages["fake/old"].Tier != "unverified" {
		t.Errorf("packed only the archived extension: %+v", ix.Packages)
	}
}

func TestPackKinds(t *testing.T) {
	ix, _, err := packed(t, fakeModule(t))
	if err != nil {
		t.Fatal(err)
	}
	if p := ix.Packages["fake/current"]; p.Kind != "provider" || len(p.Kinds) != 1 || p.Kinds[0] != "provider" {
		t.Errorf("a provider's kinds: %+v", p)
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
