package host

import (
	"os"
	"path/filepath"
	"slices"

	"github.com/stdotwork/pluxy/sdk/protocol"
)

type Stamp struct {
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"mtime_ns"`
	Inode   uint64 `json:"inode,omitempty"`
	Changed int64  `json:"ctime_ns,omitempty"`
}

type Checked struct {
	CoreMinor   int               `json:"core_minor"`
	Fingerprint string            `json:"fingerprint"`
	Stamps      []Stamp           `json:"stamps"`
	UIFiles     map[string]string `json:"ui_files,omitempty"`
	Versions    []int             `json:"versions,omitempty"`
	Info        *protocol.Info    `json:"info,omitempty"`
}

func (k *Checked) Current() bool {
	return k != nil && k.CoreMinor == protocol.Minor && k.Info != nil
}

func (k *Checked) describes(c *Contents, versions []int) bool {
	return k.Current() && k.Fingerprint == c.Fingerprint && slices.Equal(k.Versions, versions) && k.Info.ID == c.Manifest.ID
}

func stampFiles(manifestPath string, m *Manifest, ui, themes []string) ([]Stamp, error) {
	paths := []string{manifestPath}
	if m.Runs() {
		prog, err := m.Program()
		if err != nil {
			return nil, err
		}
		paths = append(paths, prog)
	} else if _, ok := m.AppTool(); ok {
		prog, err := m.AppProgram()
		if err != nil {
			return nil, err
		}
		paths = append(paths, prog)
	}
	for _, name := range ui {
		paths = append(paths, filepath.Join(m.UIDir(), filepath.FromSlash(name)))
	}
	for _, name := range themes {
		paths = append(paths, filepath.Join(m.dir, filepath.FromSlash(name)))
	}
	stamps := make([]Stamp, 0, len(paths))
	for _, p := range paths {
		fi, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		inode, changed := fileIdentity(fi)
		stamps = append(stamps, Stamp{Path: p, Size: fi.Size(), ModTime: fi.ModTime().UnixNano(), Inode: inode, Changed: changed})
	}
	return stamps, nil
}

func Inspect(manifestPath string, known *Checked) (*Contents, error) {
	if known == nil || known.Fingerprint == "" {
		return ReadContents(manifestPath)
	}
	m, err := LoadManifest(manifestPath)
	if err != nil {
		return nil, err
	}
	ui, err := m.uiFiles()
	if err != nil {
		return nil, err
	}
	themeFiles, err := m.ThemeFiles()
	if err != nil {
		return nil, err
	}
	stamps, err := stampFiles(manifestPath, m, ui, themeFiles)
	if err != nil {
		return nil, err
	}
	if !slices.Equal(stamps, known.Stamps) {
		return ReadContents(manifestPath)
	}
	themes, err := m.readThemes(themeFiles)
	if err != nil {
		return nil, err
	}
	return &Contents{Path: manifestPath, Manifest: m, Fingerprint: known.Fingerprint, UIFiles: known.UIFiles, Themes: themes, Stamps: stamps}, nil
}
