package packages

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/private"
)

const journalFile = "journal.json"

type journal struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Aside   string `json:"aside"`
}

func ReplayStaging(dir string, st State) (repairs, kept []string, err error) {
	entries, err := os.ReadDir(filepath.Join(dir, stagingDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		folder := filepath.Join(stagingDir, e.Name())
		aside := filepath.Join(folder, "replaced")
		b, err := root.ReadFile(filepath.Join(folder, journalFile))
		missing := errors.Is(err, fs.ErrNotExist)
		if err != nil && !missing {
			return repairs, kept, err
		}
		var j journal
		if missing || json.Unmarshal(b, &j) != nil || !host.ValidID(j.ID) || !host.ValidVersion(j.Version) || j.Aside != aside {
			if _, err := root.Lstat(aside); errors.Is(err, fs.ErrNotExist) {
				if !missing {
					repairs = append(repairs, fmt.Sprintf("the install journal %s is not valid; its folder is cleared", filepath.Join(dir, folder, journalFile)))
				}
				continue
			} else if err != nil {
				return repairs, kept, err
			}
			var ok bool
			if j, ok = asideJournal(dir, aside, st); !ok {
				kept = append(kept, filepath.Join(dir, folder))
				repairs = append(repairs, fmt.Sprintf("the install journal in %s is missing or not valid, and the copy an install set aside in %s cannot be matched to the install record to put it back; the folder is kept", filepath.Join(dir, folder), filepath.Join(dir, aside)))
				continue
			}
		}
		repair, err := replay(root, dir, folder, j, st)
		if err != nil {
			return repairs, kept, fmt.Errorf("putting back package %s %s from %s: %w", j.ID, j.Version, filepath.Join(dir, j.Aside), err)
		}
		if repair != "" {
			repairs = append(repairs, repair)
		}
	}
	return repairs, kept, nil
}

func asideJournal(dir, aside string, st State) (journal, bool) {
	m, err := host.LoadManifest(filepath.Join(dir, aside, host.ManifestFile))
	if err != nil {
		return journal{}, false
	}
	want, ok := recorded(st, m.ID, m.Version)
	if !ok {
		return journal{}, false
	}
	if fp, err := host.Fingerprint(filepath.Join(dir, aside, host.ManifestFile)); err != nil || fp != want.Fingerprint {
		return journal{}, false
	}
	if fp, err := host.Fingerprint(want.Manifest(dir)); err == nil && fp == want.Fingerprint {
		return journal{}, false
	}
	return journal{ID: m.ID, Version: m.Version, Aside: aside}, true
}

func recorded(st State, id, version string) (Installed, bool) {
	p, ok := st[id]
	switch {
	case !ok:
		return Installed{}, false
	case p.Version == version:
		return p, true
	case p.Previous != nil && p.Previous.Version == version:
		return p.Previous.Restore(id), true
	}
	return Installed{}, false
}

func replay(root *os.Root, dir, folder string, j journal, st State) (string, error) {
	want, ok := recorded(st, j.ID, j.Version)
	if !ok {
		return "", nil
	}
	if _, err := root.Lstat(j.Aside); err != nil {
		return "", nil
	}
	final := want.rel()
	asideFP, _ := host.Fingerprint(filepath.Join(dir, j.Aside, host.ManifestFile))
	_, statErr := root.Lstat(final)
	present := statErr == nil
	if present {
		fp, err := host.Fingerprint(filepath.Join(dir, final, host.ManifestFile))
		if (err == nil && fp == want.Fingerprint) || asideFP != want.Fingerprint {
			return "", nil
		}
		failed, err := unusedName(root, filepath.Join(folder, "failed"))
		if err != nil {
			return "", err
		}
		if err := private.Rename(root, final, failed); err != nil {
			return "", err
		}
	}
	if err := root.MkdirAll(filepath.Dir(final), 0o755); err != nil {
		return "", err
	}
	if err := private.Rename(root, j.Aside, final); err != nil {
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
