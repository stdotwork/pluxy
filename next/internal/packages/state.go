package packages

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/internal/host"
)

const StateFile = "packages.json"

const StateFormat = 0

type Installed struct {
	ID          string    `json:"id"`
	Version     string    `json:"version"`
	Folder      string    `json:"folder,omitempty"`
	Source      Source    `json:"source,omitzero"`
	Registry    string    `json:"registry"`
	URL         string    `json:"url"`
	SHA256      string    `json:"sha256"`
	Fingerprint string    `json:"fingerprint"`
	Tier        string    `json:"tier,omitempty"`
	Signer      string    `json:"signer,omitempty"`
	Revoked     string    `json:"revoked,omitempty"`
	Enabled     bool      `json:"enabled"`
	Trial       bool      `json:"trial,omitempty"`
	InstalledAt time.Time `json:"installed_at"`

	Pinned     bool        `json:"pinned,omitempty"`
	Previous   *Previous   `json:"previous,omitempty"`
	RolledBack *RolledBack `json:"rolled_back,omitempty"`
}

func (in Installed) Trust() string {
	if in.Tier == TierVerified || in.Tier == TierBundled {
		return in.Tier
	}
	return TierUnverified
}

func (in Installed) Dir(root string) string { return filepath.Join(root, in.rel()) }

func (in Installed) rel() string {
	pub, name, _ := strings.Cut(in.ID, "/")
	folder := cmp.Or(in.Folder, in.Version)
	if in.Trial {
		return filepath.Join(trialDir, pub, name, folder)
	}
	return filepath.Join(pub, name, folder)
}

func folderName(version string, n int) string {
	if n < 2 {
		return ""
	}
	return version + "~" + strconv.Itoa(n)
}

func validFolder(version, folder string) bool {
	if folder == "" {
		return true
	}
	n, ok := strings.CutPrefix(folder, version+"~")
	i, err := strconv.Atoi(n)
	return ok && err == nil && folderName(version, i) == folder
}

func (in Installed) Manifest(root string) string {
	return filepath.Join(in.Dir(root), host.ManifestFile)
}

type State map[string]Installed

func (s State) Clone() State { return maps.Clone(s) }

func (s State) Sorted() []Installed {
	out := slices.Collect(maps.Values(s))
	slices.SortFunc(out, func(a, b Installed) int { return strings.Compare(a.ID, b.ID) })
	return out
}

type stateFile struct {
	Format   int         `json:"format"`
	Packages []Installed `json:"packages"`
}

func LoadState(dir string) (s State, ok bool, err error) {
	b, err := os.ReadFile(filepath.Join(dir, StateFile))
	if errors.Is(err, os.ErrNotExist) {
		return State{}, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var f stateFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, false, fmt.Errorf("%s: %w", filepath.Join(dir, StateFile), err)
	}
	if f.Format != StateFormat {
		return nil, false, fmt.Errorf("%s has format %d; this core reads %d", filepath.Join(dir, StateFile), f.Format, StateFormat)
	}
	s = State{}
	for _, in := range f.Packages {
		if !host.ValidID(in.ID) || !host.ValidVersion(in.Version) || !validFolder(in.Version, in.Folder) || s[in.ID].ID != "" || !in.Previous.valid(in.Version) {
			return nil, false, fmt.Errorf("%s: package %q %q is not valid or is listed twice", filepath.Join(dir, StateFile), in.ID, in.Version)
		}
		s[in.ID] = in
	}
	return s, true, nil
}

func SaveState(dir string, s State) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	kept := slices.DeleteFunc(s.Sorted(), func(in Installed) bool { return in.Trial })
	b, err := json.MarshalIndent(stateFile{Format: StateFormat, Packages: kept}, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, StateFile+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, StateFile))
}
