package packages

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/host"
)

func titledFolder(t *testing.T, version, title string) string {
	t.Helper()
	dir := t.TempDir()
	b, _ := json.Marshal(map[string]any{"manifest_version": 0, "id": "test/ext", "version": version, "title": title, "protocol": []int{0},
		"programs": map[string]string{Platform: "bin/ext"}})
	if err := os.WriteFile(filepath.Join(dir, host.ManifestFile), b, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin", "ext"), []byte("#!/bin/sh\n# "+title+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func stageFolder(t *testing.T, in *Installer, dir string) *Staged {
	t.Helper()
	s, err := in.Fetch(context.Background(), Request{Source: Source{Kind: SourceFolder, Path: dir}, AllowUnverified: true})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

type replacing struct {
	in       *Installer
	root     string
	recorded Installed
	staged   *Staged
	final    string
}

func replaceInstalled(t *testing.T) replacing {
	t.Helper()
	in, root := installer(t, "")
	first := stageFolder(t, in, titledFolder(t, "1.0.0", "first"))
	p, err := first.Commit()
	if err != nil {
		t.Fatal(err)
	}
	first.Keep()
	if err := SaveState(root, State{p.ID: p}); err != nil {
		t.Fatal(err)
	}
	second := stageFolder(t, in, titledFolder(t, "1.0.0", "second"))
	if second.Fingerprint == p.Fingerprint {
		t.Fatal("the two copies have the same fingerprint, so the test cannot tell them apart")
	}
	if _, err := second.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(second.dir, journalFile)); err != nil {
		t.Fatalf("no journal beside the set-aside copy: %v", err)
	}
	return replacing{in: in, root: root, recorded: p, staged: second, final: p.Dir(root)}
}

func (r replacing) replayAndCheck(t *testing.T, wantRepair bool) {
	t.Helper()
	st, _, err := LoadState(r.root)
	if err != nil {
		t.Fatal(err)
	}
	repairs, err := ReplayStaging(r.root, st)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(repairs) == 1; got != wantRepair {
		t.Fatalf("repairs = %q, want a repair: %v", repairs, wantRepair)
	}
	if err := ClearStaging(r.root); err != nil {
		t.Fatal(err)
	}
	fp, err := host.Fingerprint(filepath.Join(r.final, host.ManifestFile))
	if err != nil || fp != st[r.recorded.ID].Fingerprint {
		t.Fatalf("after the replay the installed copy has fingerprint %q (%v), want the recorded %q", fp, err, st[r.recorded.ID].Fingerprint)
	}
}

func TestReplayPutsBackTheCopyWhenTheNewOneWasMovedInButNotRecorded(t *testing.T) {
	r := replaceInstalled(t)
	r.replayAndCheck(t, true)
}

func TestReplayPutsBackTheCopySetAsideBeforeTheNewOneMovedIn(t *testing.T) {
	r := replaceInstalled(t)
	if err := os.RemoveAll(r.final); err != nil {
		t.Fatal(err)
	}
	r.replayAndCheck(t, true)
}

func TestReplayPutsBackTheCopyAfterAFailedPutBack(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a folder that refuses writes")
	}
	r := replaceInstalled(t)
	if err := os.Chmod(r.staged.dir, 0o555); err != nil {
		t.Fatal(err)
	}
	putBack, err := r.staged.Undo()
	if err := os.Chmod(r.staged.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if !putBack || err == nil || !strings.Contains(err.Error(), "putting back") {
		t.Fatalf("Undo in a read-only staging folder = %v, %v; want a failed put-back", putBack, err)
	}
	r.replayAndCheck(t, true)
}

func TestReplayKeepsTheCopyThatMatchesTheRecord(t *testing.T) {
	r := replaceInstalled(t)
	if err := SaveState(r.root, State{r.recorded.ID: r.staged.Installed}); err != nil {
		t.Fatal(err)
	}
	r.replayAndCheck(t, false)
	if _, err := os.Stat(filepath.Join(r.root, stagingDir)); !os.IsNotExist(err) {
		t.Errorf("the staging folder is still there: %v", err)
	}
}

func TestReplayPutsBackAPreviousVersion(t *testing.T) {
	r := replaceInstalled(t)
	current := Installed{ID: r.recorded.ID, Version: "2.0.0", Fingerprint: "sha256:other", Previous: r.recorded.AsPrevious()}
	if err := SaveState(r.root, State{current.ID: current}); err != nil {
		t.Fatal(err)
	}
	st, _, err := LoadState(r.root)
	if err != nil {
		t.Fatal(err)
	}
	if repairs, err := ReplayStaging(r.root, st); err != nil || len(repairs) != 1 {
		t.Fatalf("replay with the replaced version recorded as previous: %q %v", repairs, err)
	}
	if fp, _ := host.Fingerprint(filepath.Join(r.final, host.ManifestFile)); fp != r.recorded.Fingerprint {
		t.Errorf("the previous version's copy has fingerprint %q, want %q", fp, r.recorded.Fingerprint)
	}
}

func TestKeepAndDiscardTakeTheJournalAway(t *testing.T) {
	r := replaceInstalled(t)
	r.staged.Keep()
	if _, err := os.Stat(r.staged.dir); !os.IsNotExist(err) {
		t.Errorf("after Keep the staging folder with its journal is still there: %v", err)
	}
	if repairs, err := ReplayStaging(r.root, State{}); err != nil || len(repairs) != 0 {
		t.Errorf("replay after Keep: %q %v", repairs, err)
	}
}
