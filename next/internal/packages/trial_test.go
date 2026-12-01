package packages

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestATrialLivesUnderItsOwnFolderAndIsNeverSaved(t *testing.T) {
	arc := archive(t, good())
	in, root := installer(t, localRegistry(t, arc, nil))
	s, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Trial: true, Source: Source{Kind: SourceRegistry, ID: "test/ext"}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Commit()
	if err != nil {
		t.Fatal(err)
	}
	s.Keep()
	if !p.Trial || p.Dir(root) != filepath.Join(root, ".trial", "test", "ext", "1.0.0") {
		t.Fatalf("trial record = %+v in %s", p, p.Dir(root))
	}
	if _, err := os.Stat(filepath.Join(p.Dir(root), "bin", "ext")); err != nil {
		t.Fatal(err)
	}
	other := Installed{ID: "test/other", Version: "2.0.0"}
	if err := SaveState(root, State{p.ID: p, other.ID: other}); err != nil {
		t.Fatal(err)
	}
	st, _, err := LoadState(root)
	if err != nil || len(st) != 1 || st["test/other"].Version != "2.0.0" {
		t.Fatalf("saved state = %+v %v, want only test/other", st, err)
	}

	staged, err := in.Keep(p)
	if err != nil {
		t.Fatal(err)
	}
	kept, err := staged.Commit()
	if err != nil {
		t.Fatal(err)
	}
	staged.Keep()
	if kept.Trial || kept.Fingerprint != p.Fingerprint || kept.SHA256 != p.SHA256 || kept.Dir(root) != filepath.Join(root, "test", "ext", "1.0.0") {
		t.Fatalf("kept record = %+v", kept)
	}
	if _, err := os.Stat(filepath.Join(kept.Dir(root), "bin", "ext")); err != nil {
		t.Fatal(err)
	}
	if err := Remove(root, p); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(root, ".trial")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("removing the trial left %v", err)
	}
	if _, err := os.Stat(filepath.Join(kept.Dir(root), "bin", "ext")); err != nil {
		t.Errorf("removing the trial took the kept copy: %v", err)
	}
	if _, err := in.Keep(kept); !errors.Is(err, ErrConflict) {
		t.Errorf("keeping a package that is not a trial: %v", err)
	}
}

func TestKeepRefusesATrialWhoseFilesChanged(t *testing.T) {
	in, root := installer(t, localRegistry(t, archive(t, good()), nil))
	s, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Trial: true, Source: Source{Kind: SourceRegistry, ID: "test/ext"}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Commit()
	if err != nil {
		t.Fatal(err)
	}
	s.Keep()
	if err := os.WriteFile(filepath.Join(p.Dir(root), "bin", "ext"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := in.Keep(p); !errors.Is(err, ErrRefused) {
		t.Fatalf("keeping a trial whose program changed: %v, want refused", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "test")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused keep left files: %v", err)
	}
	if err := ClearTrials(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(root, ".trial")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("ClearTrials left %v", err)
	}
}
