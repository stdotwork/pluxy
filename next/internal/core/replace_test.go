package core

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/internal/testenv"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func runningPackage(t *testing.T, id string) string {
	t.Helper()
	dir := t.TempDir()
	prog := testenv.Program(t, dir, "ext")
	m, _ := json.Marshal(map[string]any{"manifest_version": 2, "id": id, "version": "1.0.0", "title": "Replaced while it runs", "summary": "Runs while a copy replaces it.",
		"protocol": []int{protocol.Version}, "programs": map[string]string{packages.Platform: prog}})
	if err := os.WriteFile(filepath.Join(dir, "pluxy-extension.json"), m, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestReplacingARunningPackageAtTheSameVersionKeepsTheOldFolderUntilItsProgramExits(t *testing.T) {
	const id = "coretest/replace"
	dir := t.TempDir()
	c := trialCore(t, dir)
	src := runningPackage(t, id)
	if _, err := c.Install(context.Background(), folderRequest(src, false)); err != nil {
		t.Fatal(err)
	}
	old := c.cur.Load().exts[id]
	if old == nil {
		t.Fatal("the install started no generation")
	}
	s := old.Generate(context.Background(), protocol.Account{ID: "a"}, llm.Request{Model: "m"})
	for !s.Next().Terminal() {
	}
	s.Close()
	if !old.Running() {
		t.Fatalf("after a request the program does not run: %s", old.State())
	}
	oldFolder := filepath.Dir(old.Path())

	if err := os.WriteFile(filepath.Join(src, "notes.txt"), []byte("second copy"), 0o644); err != nil {
		t.Fatal(err)
	}
	req := folderRequest(src, false)
	req.Replace = true
	p, err := c.Install(context.Background(), req)
	if err != nil || !p.Enabled || p.Error != "" {
		t.Fatalf("replacing the running package at the same version: %+v %v", p, err)
	}
	if p.Folder != "" {
		t.Errorf("the package's view names its folder %q; the management API does not", p.Folder)
	}
	cur := c.cur.Load().exts[id]
	if cur == nil || cur == old {
		t.Fatalf("after the replace the generation is %v, want a new one", cur)
	}
	if b, err := os.ReadFile(filepath.Join(filepath.Dir(cur.Path()), "notes.txt")); err != nil || string(b) != "second copy" {
		t.Fatalf("the new generation's folder does not hold the new files: %q %v", b, err)
	}
	waitGone(t, oldFolder)

	c.Stop()
	c = trialCore(t, dir)
	ps := c.Packages()
	if len(ps) != 1 || ps[0].ID != id || ps[0].SHA256 != p.SHA256 || ps[0].Error != "" {
		t.Fatalf("after a restart: %+v, want %s with digest %s", ps, id, p.SHA256)
	}
	if g := c.cur.Load().exts[id]; g == nil || g.Path() != cur.Path() {
		t.Fatalf("after a restart core runs %v, want the program from %s", g, cur.Path())
	}
}

func copyFolders(t *testing.T, pkgDir, id string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(pkgDir, filepath.FromSlash(id)))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	names := []string{}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	slices.Sort(names)
	return names
}

func recordedFolders(t *testing.T, pkgDir, id string) []string {
	t.Helper()
	st, _, err := packages.LoadState(pkgDir)
	if err != nil {
		t.Fatal(err)
	}
	p, ok := st[id]
	if !ok {
		return []string{}
	}
	names := []string{filepath.Base(p.Dir(pkgDir))}
	if p.Previous != nil {
		names = append(names, filepath.Base(p.Previous.Restore(id).Dir(pkgDir)))
	}
	slices.Sort(names)
	return names
}

func wantOnlyRecordedFolders(t *testing.T, pkgDir, id string, n int) {
	t.Helper()
	got, want := copyFolders(t, pkgDir, id), recordedFolders(t, pkgDir, id)
	if !slices.Equal(got, want) || len(want) != n {
		t.Fatalf("%s has the folders %v; its install record names %v, want %d", id, got, want, n)
	}
}

func setManifestVersion(t *testing.T, folder, version string) {
	t.Helper()
	path := filepath.Join(folder, "pluxy-extension.json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	m["version"] = version
	if b, err = json.Marshal(m); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func install(t *testing.T, c *Core, folder string, replace bool) PackageView {
	t.Helper()
	req := folderRequest(folder, false)
	req.Replace = replace
	p, err := c.Install(context.Background(), req)
	if err != nil {
		t.Fatalf("installing from %s: %v", folder, err)
	}
	return p
}

func TestInstallingThePreviousVersionAgainLeavesOnlyTheRecordedFolders(t *testing.T) {
	dir := t.TempDir()
	pkgDir := filepath.Join(dir, "packages")
	c := trialCore(t, dir)
	src := themeFolder(t)
	install(t, c, src, false)
	setManifestVersion(t, src, "2.0.0")
	install(t, c, src, false)
	wantOnlyRecordedFolders(t, pkgDir, "acme/themes", 2)

	setManifestVersion(t, src, "1.0.0")
	if p := install(t, c, src, false); p.Version != "1.0.0" || p.Previous == nil || p.Previous.Version != "2.0.0" {
		t.Fatalf("installing 1.0.0 again: %+v, want 1.0.0 with 2.0.0 as previous", p)
	}
	wantOnlyRecordedFolders(t, pkgDir, "acme/themes", 2)

	if err := c.RemovePackage("acme/themes", false); err != nil {
		t.Fatal(err)
	}
	waitGone(t, filepath.Join(pkgDir, "acme"))
}

func TestStartRemovesCopiesNoInstallRecordNames(t *testing.T) {
	for _, leftover := range []struct {
		name  string
		leave func(t *testing.T, pkgDir, src string)
	}{
		{"a new copy whose install did not finish", func(t *testing.T, pkgDir, src string) {
			in := &packages.Installer{Dir: pkgDir, Protocols: []int{protocol.Version}}
			s, err := in.Fetch(context.Background(), packages.Request{Source: packages.Source{Kind: packages.SourceFolder, Path: src}, AllowUnverified: true})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.Commit(); err != nil {
				t.Fatal(err)
			}
			s.Keep()
		}},
		{"an old copy whose program still ran when core stopped", func(t *testing.T, pkgDir, src string) {
			st, _, err := packages.LoadState(pkgDir)
			if err != nil {
				t.Fatal(err)
			}
			p := st["acme/themes"]
			old := p
			old.Folder = ""
			if old.Dir(pkgDir) == p.Dir(pkgDir) {
				t.Fatalf("the replaced copy is in the version's own folder %s", p.Dir(pkgDir))
			}
			if err := os.CopyFS(old.Dir(pkgDir), os.DirFS(p.Dir(pkgDir))); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(leftover.name, func(t *testing.T) {
			dir := t.TempDir()
			pkgDir := filepath.Join(dir, "packages")
			c := trialCore(t, dir)
			src := themeFolder(t)
			install(t, c, src, false)
			if err := os.WriteFile(filepath.Join(src, "themes", "dawn.json"), []byte(`{"name": "Dawn"}`), 0o644); err != nil {
				t.Fatal(err)
			}
			if leftover.name != "a new copy whose install did not finish" {
				install(t, c, src, true)
			}
			c.Stop()
			leftover.leave(t, pkgDir, src)
			if got := copyFolders(t, pkgDir, "acme/themes"); len(got) != 2 {
				t.Fatalf("before the start acme/themes has the folders %v, want the recorded copy and one left over", got)
			}
			before := recordedFolders(t, pkgDir, "acme/themes")

			c = trialCore(t, dir)
			wantOnlyRecordedFolders(t, pkgDir, "acme/themes", 1)
			if got := recordedFolders(t, pkgDir, "acme/themes"); !slices.Equal(got, before) {
				t.Errorf("after the start the record names %v, want %v as before", got, before)
			}
			if ps := c.Packages(); len(ps) != 1 || ps[0].Error != "" || ps[0].State != "active" {
				t.Errorf("after the start: %+v, want acme/themes active", ps)
			}
		})
	}
}
