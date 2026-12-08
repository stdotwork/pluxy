package core

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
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
