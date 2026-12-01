package packages

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/stdotwork/pluxy/next/internal/host"
)

const journalFile = "journal.json"

type journal struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Aside   string `json:"aside"`
}

func writeJournal(root *os.Root, folder string, j journal) error {
	b, err := json.Marshal(j)
	if err != nil {
		return err
	}
	f, err := root.OpenFile(filepath.Join(folder, journalFile), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func ReplayStaging(dir string, st State) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(dir, stagingDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var repairs []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		folder := filepath.Join(stagingDir, e.Name())
		b, err := root.ReadFile(filepath.Join(folder, journalFile))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return repairs, err
		}
		var j journal
		if err := json.Unmarshal(b, &j); err != nil || !host.ValidID(j.ID) || !host.ValidVersion(j.Version) || j.Aside != filepath.Join(folder, "replaced") {
			repairs = append(repairs, fmt.Sprintf("the install journal %s is not valid; its folder is cleared", filepath.Join(dir, folder, journalFile)))
			continue
		}
		repair, err := replay(root, dir, folder, j, st)
		if err != nil {
			return repairs, fmt.Errorf("putting back package %s %s from %s: %w", j.ID, j.Version, filepath.Join(dir, j.Aside), err)
		}
		if repair != "" {
			repairs = append(repairs, repair)
		}
	}
	return repairs, nil
}

func recorded(st State, id, version string) (string, bool) {
	p, ok := st[id]
	switch {
	case !ok:
		return "", false
	case p.Version == version:
		return p.Fingerprint, true
	case p.Previous != nil && p.Previous.Version == version:
		return p.Previous.Fingerprint, true
	}
	return "", false
}

func replay(root *os.Root, dir, folder string, j journal, st State) (string, error) {
	want, ok := recorded(st, j.ID, j.Version)
	if !ok {
		return "", nil
	}
	if _, err := root.Lstat(j.Aside); err != nil {
		return "", nil
	}
	final := Installed{ID: j.ID, Version: j.Version}.rel()
	asideFP, _ := host.Fingerprint(filepath.Join(dir, j.Aside, host.ManifestFile))
	_, statErr := root.Lstat(final)
	present := statErr == nil
	if present {
		fp, err := host.Fingerprint(filepath.Join(dir, final, host.ManifestFile))
		if (err == nil && fp == want) || asideFP != want {
			return "", nil
		}
		failed, err := unusedName(root, filepath.Join(folder, "failed"))
		if err != nil {
			return "", err
		}
		if err := root.Rename(final, failed); err != nil {
			return "", err
		}
	}
	if err := root.MkdirAll(filepath.Dir(final), 0o755); err != nil {
		return "", err
	}
	if err := root.Rename(j.Aside, final); err != nil {
		return "", err
	}
	why := "its folder was missing"
	if present {
		why = "the copy in its folder is not the one recorded"
	}
	return fmt.Sprintf("package %s %s: %s, so the copy set aside by an install that did not finish is put back", j.ID, j.Version, why), nil
}

func unusedName(root *os.Root, base string) (string, error) {
	name := base
	for i := 2; ; i++ {
		if _, err := root.Lstat(name); errors.Is(err, fs.ErrNotExist) {
			return name, nil
		} else if err != nil {
			return "", err
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
}
