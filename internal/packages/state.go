package packages

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/private"
)

const (
	StateFile = "packages.json"
	stateCopy = "packages-copy.json"
)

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
	path, second := filepath.Join(dir, StateFile), filepath.Join(dir, stateCopy)
	b, err := private.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return State{}, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	s, err = parseState(path, b)
	kept, copyErr := private.ReadFile(second)
	if err == nil {
		if !bytes.Equal(b, kept) {
			writeCopy(dir, b)
		}
		return s, true, nil
	}
	if errors.Is(err, errOtherFormat) || copyErr != nil {
		return nil, false, err
	}
	s, copyErr = parseState(second, kept)
	if copyErr != nil {
		return nil, false, err
	}
	if werr := private.WritePath(path, kept, private.WriteOptions{}); werr != nil {
		log.Printf("error: %v", werr)
	}
	log.Printf("%v; the installed extensions are taken from its copy, %s", err, second)
	return s, true, nil
}

var errOtherFormat = errors.New("written by another version of pluxy")

func parseState(path string, b []byte) (State, error) {
	var f stateFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if f.Format != StateFormat {
		return nil, fmt.Errorf("%s has format %d; this core reads %d: %w", path, f.Format, StateFormat, errOtherFormat)
	}
	s := State{}
	for _, in := range f.Packages {
		if !host.ValidID(in.ID) || !host.ValidVersion(in.Version) || !validFolder(in.Version, in.Folder) || s[in.ID].ID != "" || !in.Previous.valid(in.Version) {
			return nil, fmt.Errorf("%s: package %q %q is not valid or is listed twice", path, in.ID, in.Version)
		}
		s[in.ID] = in
	}
	return s, nil
}

func writeCopy(dir string, b []byte) {
	if err := private.WritePath(filepath.Join(dir, stateCopy), b, private.WriteOptions{}); err != nil {
		log.Printf("error: the copy of %s is not written: %v", filepath.Join(dir, StateFile), err)
	}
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
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	b = append(b, '\n')
	if err := private.Write(root, dir, "."+StateFile+".tmp-", StateFile, b, private.WriteOptions{}); err != nil {
		return err
	}
	writeCopy(dir, b)
	return nil
}
