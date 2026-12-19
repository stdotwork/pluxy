package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/internal/host"
)

var appToolFixtures = []string{"usage-fixture"}

const appToolsSourceDir = "coding-tools"

type appManifest struct {
	ManifestVersion int    `json:"manifest_version"`
	ID              string `json:"id"`
	Version         string `json:"version"`
	Title           string `json:"title"`
	Summary         string `json:"summary"`
	Kind            string `json:"kind"`
	App             *struct {
		Tier     string            `json:"tier"`
		Programs map[string]string `json:"programs"`
		UI       *struct {
			Version int    `json:"version"`
			Dir     string `json:"dir"`
		} `json:"ui,omitempty"`
	} `json:"app"`
}

func loadAppTools(root string) ([]extension, error) {
	dir := filepath.Join(root, appToolsSourceDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("%s folder: %w", appToolsSourceDir, err)
	}
	var tools []extension
	for _, entry := range entries {
		if !entry.IsDir() || slices.Contains(appToolFixtures, entry.Name()) {
			continue
		}
		toolDir := filepath.Join(dir, entry.Name())
		raw, err := os.ReadFile(filepath.Join(toolDir, manifestFile))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var m appManifest
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, fmt.Errorf("%s/%s: %w", appToolsSourceDir, entry.Name(), err)
		}
		if err := m.validate(); err != nil {
			return nil, fmt.Errorf("%s/%s: %w", appToolsSourceDir, entry.Name(), err)
		}
		e := extension{name: entry.Name(), dir: toolDir, raw: raw, manifest: manifest{
			ID:       m.ID,
			Version:  m.Version,
			Title:    m.Title,
			Summary:  m.Summary,
			Kind:     m.Kind,
			Programs: m.App.Programs,
			UI:       m.App.UI,
		}}
		tools = append(tools, e)
	}
	if len(tools) == 0 {
		return nil, fmt.Errorf("no app tool with a %s under %s", manifestFile, dir)
	}
	return tools, nil
}

func (m *appManifest) validate() error {
	if m.ManifestVersion != 1 {
		return fmt.Errorf("manifest_version %d is not an app tool's (1)", m.ManifestVersion)
	}
	if !host.ValidID(m.ID) {
		return fmt.Errorf("id %q is not of the form publisher/name", m.ID)
	}
	if !host.ValidVersion(m.Version) {
		return fmt.Errorf("version %q is not 1 to 64 letters, digits, '.', '+', '_' and '-' starting with a letter or digit", m.Version)
	}
	if m.Kind == kindClient || m.Title != "" || m.Summary != "" {
		if err := checkDescription(m.Title, m.Summary); err != nil {
			return err
		}
	}
	if m.Kind != "" && m.Kind != kindClient {
		return fmt.Errorf("kind %q: an app tool packed here is a %s, or names no kind", m.Kind, kindClient)
	}
	if m.App == nil || m.App.Tier != "native" || len(m.App.Programs) == 0 {
		return errors.New("not a native tool with programs (app.tier native, app.programs)")
	}
	for platform, program := range m.App.Programs {
		goos, goarch, ok := strings.Cut(platform, "/")
		if !ok || goos == "" || goarch == "" || strings.Contains(goarch, "/") {
			return fmt.Errorf("app.programs: %q is not of the form GOOS/GOARCH", platform)
		}
		if !storePath(program) {
			return fmt.Errorf("program for %s must be a path inside the package folder", platform)
		}
		if exe := strings.HasSuffix(program, ".exe"); exe != (goos == "windows") {
			return fmt.Errorf("program for %s is %s: a .exe on Windows and only there", platform, program)
		}
	}
	if m.App.UI != nil {
		if !storePath(m.App.UI.Dir) {
			return errors.New("app.ui.dir must be a folder inside the package folder")
		}
	}
	return nil
}

func storePath(p string) bool {
	if p == "" || strings.ContainsAny(p, "\\\x00:") {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

func packToolArchives(tool extension, programs, dest string, platforms []string, builtBy map[string]string, stdout io.Writer) (map[string]indexArtifact, error) {
	artifacts := map[string]indexArtifact{}
	for _, platform := range platforms {
		program, ok := tool.manifest.Programs[platform]
		if !ok {
			continue
		}
		goos, goarch, _ := strings.Cut(platform, "/")
		key := platform + " " + path.Base(program)
		if other, ok := builtBy[key]; ok {
			return nil, fmt.Errorf("%s and %s both name the program file %s for %s", other, tool.manifest.ID, path.Base(program), platform)
		}
		builtBy[key] = tool.manifest.ID
		built := filepath.Join(programs, goos+"-"+goarch, path.Base(program))
		info, err := os.Lstat(built)
		if err != nil {
			return nil, fmt.Errorf("%s: its program for %s: %w", tool.manifest.ID, platform, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s: its program for %s, %s, is not a regular file (a link or other)", tool.manifest.ID, platform, built)
		}
		archive, err := tool.archive(program, built)
		if err != nil {
			return nil, err
		}
		name := archiveName(tool.manifest, platform)
		if err := os.WriteFile(filepath.Join(dest, name), archive, 0o644); err != nil {
			return nil, err
		}
		sum := sha256.Sum256(archive)
		artifacts[platform] = indexArtifact{
			URL:    name,
			SHA256: hex.EncodeToString(sum[:]),
			Size:   int64(len(archive)),
		}
		fmt.Fprintf(stdout, "%s %s %s\n", tool.manifest.ID, tool.manifest.Version, platform)
	}
	return artifacts, nil
}

func loadClientTools(root string) ([]extension, error) {
	tools, err := loadAppTools(root)
	if err != nil {
		return nil, err
	}
	var clients []extension
	for _, tool := range tools {
		if tool.manifest.Kind == kindClient {
			tool.kinds = []string{kindClient}
			clients = append(clients, tool)
		}
	}
	if len(clients) == 0 {
		return nil, fmt.Errorf("no %s app tool with a %s under %s", kindClient, manifestFile, filepath.Join(root, appToolsSourceDir))
	}
	return clients, nil
}

const clientsFromSource = "build"

func cargoTargetDir() string {
	if dir := os.Getenv("CARGO_TARGET_DIR"); dir != "" {
		if abs, err := filepath.Abs(dir); err == nil {
			return abs
		}
		return dir
	}
	if out, err := exec.Command("go", "env", "GOCACHE").Output(); err == nil {
		if cache := strings.TrimSpace(string(out)); cache != "" {
			return filepath.Join(cache, "pluxy-apptools-target")
		}
	}
	return filepath.Join(os.TempDir(), "pluxy-apptools-target")
}

func buildClientPrograms(root, work string, platforms []string, stderr io.Writer) (string, error) {
	host := runtime.GOOS + "/" + runtime.GOARCH
	if len(platforms) != 1 || platforms[0] != host {
		return "", fmt.Errorf("-clients %s builds only for the host platform %s; pass -clients <programs> for %s", clientsFromSource, host, strings.Join(platforms, ","))
	}
	clients, err := loadClientTools(root)
	if err != nil {
		return "", err
	}
	var bins, programs []string
	for _, tool := range clients {
		program, ok := tool.manifest.Programs[host]
		if !ok {
			continue
		}
		name := path.Base(program)
		bins = append(bins, strings.TrimSuffix(name, ".exe"))
		programs = append(programs, name)
	}
	if len(bins) == 0 {
		return "", fmt.Errorf("no %s app tool names a program for %s", kindClient, host)
	}
	target := cargoTargetDir()
	args := []string{"build", "--release", "--locked", "--target-dir", target}
	for _, bin := range bins {
		args = append(args, "--bin", bin)
	}
	cmd := exec.Command("cargo", args...)
	cmd.Dir = filepath.Join(root, appToolsSourceDir)
	cmd.Stdout, cmd.Stderr = stderr, stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("building the %s add-ons in %s: %w (install Rust/Cargo, or pass -clients <programs>)", kindClient, cmd.Dir, err)
	}
	goos, goarch, _ := strings.Cut(host, "/")
	folder := filepath.Join(work, "programs", goos+"-"+goarch)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return "", err
	}
	for _, name := range programs {
		body, err := os.ReadFile(filepath.Join(target, "release", name))
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(folder, name), body, 0o755); err != nil {
			return "", err
		}
	}
	return filepath.Join(work, "programs"), nil
}

func packClientTools(root, bundled, programs string, platforms []string, signed bool, ix *registryIndex, stdout io.Writer) (int, error) {
	clients, err := loadClientTools(root)
	if err != nil {
		return 0, err
	}
	count := 0
	builtBy := map[string]string{}
	for _, tool := range clients {
		if _, ok := ix.Packages[tool.manifest.ID]; ok {
			return 0, fmt.Errorf("two packages have the package ID %s", tool.manifest.ID)
		}
		artifacts, err := packToolArchives(tool, programs, bundled, platforms, builtBy, stdout)
		if err != nil {
			return 0, err
		}
		if len(artifacts) > 0 {
			release := registryRelease{Version: tool.manifest.Version, Artifacts: artifacts}
			ix.Packages[tool.manifest.ID] = tool.registryPackage(release, signed)
			count += len(artifacts)
		}
	}
	if count == 0 {
		return 0, errors.New("no client tool names any of the platforms asked for")
	}
	return count, nil
}

func packAppTools(root, out, programs string, platforms []string, only string, stdout io.Writer) error {
	tools, err := loadAppTools(root)
	if err != nil {
		return err
	}
	tools, err = selectExtensions(tools, only, "app tool")
	if err != nil {
		return err
	}
	dest := filepath.Join(out, "app-tools")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	ix := index{RegistryVersion: 0, Packages: map[string]indexPackage{}}
	count := 0
	builtBy := map[string]string{}
	for _, tool := range tools {
		if _, ok := ix.Packages[tool.manifest.ID]; ok {
			return fmt.Errorf("two app tools have the package ID %s", tool.manifest.ID)
		}
		artifacts, err := packToolArchives(tool, programs, dest, platforms, builtBy, stdout)
		if err != nil {
			return err
		}
		if len(artifacts) > 0 {
			release := indexRelease{Version: tool.manifest.Version, Artifacts: artifacts}
			ix.Packages[tool.manifest.ID] = indexPackage{Title: tool.manifest.Title, Summary: tool.manifest.Summary, Kind: tool.manifest.Kind,
				Tier: tier(tool.manifest.ID), Releases: []indexRelease{release}}
			count += len(artifacts)
		}
	}
	if count == 0 {
		return errors.New("no app tool names any of the platforms asked for")
	}
	body, err := json.MarshalIndent(ix, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	indexPath := filepath.Join(dest, "index.json")
	if err := os.WriteFile(indexPath, body, 0o644); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "wrote %d archives and %s\n", count, indexPath)
	return nil
}
