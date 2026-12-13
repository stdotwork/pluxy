package selfupdate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/next/internal/private"
)

const (
	ReceiptName  = "install.json"
	PreviousName = "previous"
	BundledName  = "bundled"
	NoticesName  = "THIRD_PARTY_NOTICES.md"
	stagePrefix  = ".pluxy-update-"
)

var releaseVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)

func ReleaseVersion(v string) bool { return releaseVersion.MatchString(v) }

type Kind string

const (
	KindInstaller Kind = "installer"
	KindFolder    Kind = "folder"
)

type Install struct {
	Kind    Kind
	Dir     string
	Program string
	Version string
	Receipt *Receipt
}

func (in *Install) programName() string { return filepath.Base(in.Program) }

func (in *Install) Previous() string { return filepath.Join(in.Dir, PreviousName) }

func (in *Install) HasPrevious() bool {
	info, err := os.Stat(filepath.Join(in.Previous(), in.programName()))
	return err == nil && info.Mode().IsRegular()
}

type Receipt struct {
	Format   int      `json:"format"`
	Version  string   `json:"version"`
	Platform string   `json:"platform"`
	Dir      string   `json:"dir"`
	Program  string   `json:"program"`
	Link     string   `json:"link"`
	Files    []string `json:"files"`
}

func ReadReceipt(program string) (*Receipt, error) {
	program, err := filepath.EvalSymlinks(program)
	if err != nil {
		return nil, nil
	}
	dir := filepath.Dir(program)
	raw, err := private.ReadFile(filepath.Join(dir, ReceiptName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r Receipt
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("%s is not readable: %w", ReceiptName, err)
	}
	if r.Format != 1 {
		return nil, fmt.Errorf("%s has format %d, which this pluxy does not read", ReceiptName, r.Format)
	}
	if r.Dir != dir || r.Program != program {
		return nil, fmt.Errorf("%s was written for %s, not for this program in %s", ReceiptName, r.Program, dir)
	}
	if r.Link != "" && !filepath.IsAbs(r.Link) {
		return nil, fmt.Errorf("%s names the link %q, which is not an absolute path", ReceiptName, r.Link)
	}
	for _, name := range r.Files {
		if !plainName(name) {
			return nil, fmt.Errorf("%s lists %q, which is not a file in %s", ReceiptName, name, dir)
		}
	}
	return &r, nil
}

func plainName(name string) bool {
	return name != "" && name == filepath.Base(name) && filepath.IsLocal(name)
}

type Reason string

const (
	ReasonSourceBuild    Reason = "source_build"
	ReasonPackageManager Reason = "package_manager"
	ReasonDesktopApp     Reason = "desktop_app"
	ReasonContainer      Reason = "container"
	ReasonLayout         Reason = "layout"
)

type NotUpdatable struct {
	Reason Reason
	Why    string
}

func (e *NotUpdatable) Error() string { return e.Why }

func Find(program, version string) (*Install, error) {
	resolved, err := filepath.EvalSymlinks(program)
	if err != nil {
		return nil, err
	}
	if resolved, err = filepath.Abs(resolved); err != nil {
		return nil, err
	}
	dir := filepath.Dir(resolved)
	if !ReleaseVersion(version) {
		return nil, &NotUpdatable{ReasonSourceBuild, fmt.Sprintf("this pluxy is version %s, built from source, not a release: it updates when you build it again", version)}
	}
	if name, how := packageManager(resolved); name != "" {
		return nil, &NotUpdatable{ReasonPackageManager, fmt.Sprintf("%s was installed by %s, which keeps it up to date: %s", resolved, name, how)}
	}
	if inDesktopApp(resolved) {
		return nil, &NotUpdatable{ReasonDesktopApp, "this pluxy comes with the desktop app, which updates it: use the app's Updates page"}
	}
	if inContainer() {
		return nil, &NotUpdatable{ReasonContainer, "this pluxy runs in a container: update it by running a newer image, keeping the config folder's volume"}
	}
	if want := ProgramName(runtime.GOOS + "/" + runtime.GOARCH); filepath.Base(resolved) != want {
		return nil, &NotUpdatable{ReasonLayout, fmt.Sprintf("the program %s is not named %s, as a release names it, so pluxy does not know which files are its own: update it the way it was installed", resolved, want)}
	}
	receipt, err := ReadReceipt(resolved)
	if err != nil {
		return nil, &NotUpdatable{ReasonLayout, fmt.Sprintf("the install in %s cannot be updated: %v", dir, err)}
	}
	if receipt != nil {
		return &Install{Kind: KindInstaller, Dir: dir, Program: resolved, Version: version, Receipt: receipt}, nil
	}
	if info, err := os.Stat(filepath.Join(dir, BundledName, "index.json")); err == nil && info.Mode().IsRegular() {
		return &Install{Kind: KindFolder, Dir: dir, Program: resolved, Version: version}, nil
	}
	return nil, &NotUpdatable{ReasonLayout, fmt.Sprintf("pluxy updates itself only where install.sh put it, or in a folder unpacked from a release archive (the program with %s beside it), and %s is neither: update it the way it was installed", BundledName, resolved)}
}

func packageManager(program string) (name, how string) {
	slash := filepath.ToSlash(program)
	lower := strings.ToLower(slash)
	switch {
	case strings.Contains(slash, "/Cellar/") || strings.HasPrefix(slash, "/opt/homebrew/") || strings.HasPrefix(slash, "/home/linuxbrew/.linuxbrew/"):
		return "Homebrew", "brew upgrade pluxy"
	case strings.HasPrefix(slash, "/nix/store/"):
		return "Nix", "update it through your Nix configuration"
	case strings.HasPrefix(slash, "/snap/"):
		return "Snap", "snap refresh pluxy"
	case strings.HasPrefix(slash, "/var/lib/flatpak/") || strings.Contains(slash, "/.local/share/flatpak/"):
		return "Flatpak", "flatpak update"
	case strings.Contains(lower, "/scoop/apps/"):
		return "Scoop", "scoop update pluxy"
	case strings.Contains(lower, "/chocolatey/"):
		return "Chocolatey", "choco upgrade pluxy"
	case strings.Contains(lower, "/winget/packages/") || strings.Contains(lower, "/windowsapps/"):
		return "WinGet", "winget upgrade pluxy"
	case runtime.GOOS != "windows" && !strings.HasPrefix(slash, "/usr/local/") &&
		slices.ContainsFunc([]string{"/usr/", "/bin/", "/sbin/", "/lib/", "/lib64/"}, func(p string) bool { return strings.HasPrefix(slash, p) }):
		return "the system's package manager", "update it with the system's package manager"
	}
	return "", ""
}

func inDesktopApp(program string) bool {
	dir := filepath.Dir(program)
	if strings.Contains(filepath.ToSlash(program), ".app/Contents/") {
		return true
	}
	for _, name := range []string{"app-tools", "pluxy-app", "pluxy-app.exe"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			return true
		}
	}
	return false
}

var containerMarkers = []string{"/.dockerenv", "/run/.containerenv"}

func inContainer() bool {
	for _, p := range containerMarkers {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}
