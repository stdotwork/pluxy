package e2e

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/internal/testenv"
)

type packManifest struct {
	ID          string                     `json:"id"`
	Version     string                     `json:"version"`
	Title       string                     `json:"title"`
	Summary     string                     `json:"summary"`
	Protocol    []int                      `json:"protocol"`
	Programs    map[string]string          `json:"programs"`
	Contributes map[string]json.RawMessage `json:"contributes"`
}

func (m packManifest) hasProgram() bool { return len(m.Programs) > 0 || len(m.Protocol) > 0 }

func (m packManifest) wantKind(t *testing.T) string {
	t.Helper()
	if _, ok := m.Contributes["hooks"]; ok && m.hasProgram() {
		return "hook"
	}
	if _, ok := m.Contributes["events"]; ok && m.hasProgram() {
		return "listener"
	}
	if m.hasProgram() {
		return "provider"
	}
	if _, ok := m.Contributes["rules"]; ok {
		return "rules"
	}
	if _, ok := m.Contributes["pieces"]; ok {
		return "piece"
	}
	t.Fatalf("%s has no program and contributes no rules or pieces: say which kind the index lists it as", m.ID)
	return ""
}

type packIndex struct {
	RegistryVersion int `json:"registry_version"`
	Packages        map[string]struct {
		Title    string   `json:"title"`
		Summary  string   `json:"summary"`
		Kind     string   `json:"kind"`
		Tier     string   `json:"tier"`
		Suggest  []string `json:"suggest"`
		Releases []struct {
			Version   string `json:"version"`
			Protocol  []int  `json:"protocol"`
			Artifacts map[string]struct {
				URL    string `json:"url"`
				SHA256 string `json:"sha256"`
				Size   int64  `json:"size"`
			} `json:"artifacts"`
		} `json:"releases"`
	} `json:"packages"`
}

func extensionManifests(t *testing.T) map[string]packManifest {
	t.Helper()
	dir := filepath.Join("..", "..", "extensions")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	manifests := map[string]packManifest{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name(), "pluxy-extension.json"))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		var m packManifest
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("%s: %v", e.Name(), err)
		}
		if m.ID == "" {
			t.Fatalf("%s: manifest has no id", e.Name())
		}
		manifests[m.ID] = m
	}
	if len(manifests) == 0 {
		t.Fatal("no extension manifests under ../../extensions")
	}
	return manifests
}

func buildPackTool(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), testenv.Exe("pluxy-pack"))
	cmd := exec.Command("go", "build", "-o", bin, "./cmd/pluxy-pack")
	cmd.Dir = "../.."
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building pluxy-pack: %v: %s", err, out)
	}
	return bin
}

func runPack(t *testing.T, bin, out string, args ...string) string {
	t.Helper()
	cmd := exec.Command(bin, append([]string{"-out", out}, args...)...)
	cmd.Dir = "../.."
	b, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("pluxy-pack %v: %v: %s", args, err, b)
	}
	return string(b)
}

func readPackIndex(t *testing.T, out string) packIndex {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(out, "bundled", "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	var ix packIndex
	if err := json.Unmarshal(b, &ix); err != nil {
		t.Fatal(err)
	}
	return ix
}

func packCore(t *testing.T, index string) string {
	t.Helper()
	dir := t.TempDir()
	cfg := map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(dir, "credentials"),
		"packages":        map[string]any{"dir": filepath.Join(dir, "packages")},
	}
	base, _, _ := runCoreArgs(t, cfg, "-bundled", index)
	return base
}

func TestPackToolBundlesEveryExtension(t *testing.T) {
	t.Parallel()
	manifests := extensionManifests(t)
	offered := map[string]bool{}
	for _, id := range []string{"pluxy/codex", "pluxy/claude", "pluxy/openai-compatible", "pluxy/gemini", "pluxy/xai", "pluxy/kimi", "pluxy/antigravity", "pluxy/secret-guard", "pluxy/cache-keeper"} {
		offered[id] = true
	}
	bin := buildPackTool(t)
	out := t.TempDir()
	runPack(t, bin, out)

	ix := readPackIndex(t, out)
	if ix.RegistryVersion != 1 {
		t.Fatalf("registry_version = %d, want 1", ix.RegistryVersion)
	}
	if len(ix.Packages) != len(manifests) {
		t.Fatalf("index lists %d packages, want the %d extensions", len(ix.Packages), len(manifests))
	}
	digests := map[string]string{}
	for id, m := range manifests {
		p, ok := ix.Packages[id]
		if !ok {
			t.Errorf("index does not list %s", id)
			continue
		}
		if p.Title == "" || p.Title != m.Title || p.Summary != m.Summary || p.Kind != m.wantKind(t) || p.Tier != "verified" || slices.Contains(p.Suggest, "setup") != offered[id] {
			t.Errorf("%s: described as %q, %q, %s, %s, suggested %v; want the manifest's title and summary, %s, verified, suggested at setup %v", id, p.Title, p.Summary, p.Kind, p.Tier, p.Suggest, m.wantKind(t), offered[id])
		}
		if len(p.Releases) != 1 {
			t.Errorf("%s: %d releases, want 1", id, len(p.Releases))
			continue
		}
		rel := p.Releases[0]
		if rel.Version != m.Version {
			t.Errorf("%s: release version %q, want the manifest's %q", id, rel.Version, m.Version)
		}
		if !slices.Equal(rel.Protocol, m.Protocol) {
			t.Errorf("%s: release protocol %v, want the manifest's %v", id, rel.Protocol, m.Protocol)
		}
		wantPlatform := platform
		if !m.hasProgram() {
			wantPlatform = packages.AnyPlatform
			if len(rel.Artifacts) != 1 {
				t.Errorf("%s: %d artifacts, want the one for %s", id, len(rel.Artifacts), wantPlatform)
			}
		}
		art, ok := rel.Artifacts[wantPlatform]
		if !ok {
			t.Errorf("%s: no archive for %s", id, wantPlatform)
			continue
		}
		b, err := os.ReadFile(filepath.Join(out, "bundled", filepath.FromSlash(art.URL)))
		if err != nil {
			t.Errorf("%s: %v", id, err)
			continue
		}
		sum := sha256.Sum256(b)
		digest := hex.EncodeToString(sum[:])
		if art.SHA256 != digest {
			t.Errorf("%s: index pins sha256 %s, the archive's is %s", id, art.SHA256, digest)
		}
		if art.Size != int64(len(b)) {
			t.Errorf("%s: index pins size %d, the archive's is %d", id, art.Size, len(b))
		}
		digests[id] = digest
	}

	base := packCore(t, filepath.Join(out, "bundled", "index.json"))
	if ps := listPackages(t, base); len(ps) != 0 {
		t.Errorf("a fresh core installed %+v", ps)
	}
	var regs registriesView
	if code := manage(t, base, "GET", "/registries", nil, &regs); code != http.StatusOK || len(regs.Registries) != 1 {
		t.Fatalf("registries: %d %+v", code, regs)
	}
	titles := map[string]string{}
	for _, p := range regs.Registries[0].Packages {
		titles[p.ID] = p.Title
	}
	for id, m := range manifests {
		if titles[id] != m.Title {
			t.Errorf("core offers %s with the title %q, want %q", id, titles[id], m.Title)
		}
	}
	installBundled(t, base, slices.Sorted(maps.Keys(digests))...)
	installed := map[string]packageView{}
	for _, p := range listPackages(t, base) {
		installed[p.ID] = p
	}
	if len(installed) != len(digests) {
		t.Errorf("core lists %d packages, want %d", len(installed), len(digests))
	}
	for id, digest := range digests {
		p, ok := installed[id]
		if !ok {
			t.Errorf("core does not list %s", id)
			continue
		}
		if !p.Enabled || p.State == "failed" {
			t.Errorf("%s is not enabled, or failed: %+v", id, p)
		}
		if p.SHA256 != digest {
			t.Errorf("%s: core records sha256 %s, the archive's is %s", id, p.SHA256, digest)
		}
	}
}

func TestPackToolIsReproducible(t *testing.T) {
	t.Parallel()
	bin := buildPackTool(t)
	first, second := t.TempDir(), t.TempDir()
	runPack(t, bin, first)
	runPack(t, bin, second)

	a := packTree(t, filepath.Join(first, "bundled"))
	b := packTree(t, filepath.Join(second, "bundled"))
	if len(a) == 0 {
		t.Fatal("the first pack wrote no files")
	}
	for name, data := range a {
		other, ok := b[name]
		if !ok {
			t.Errorf("%s is missing from the second pack", name)
			continue
		}
		if !bytes.Equal(data, other) {
			t.Errorf("%s differs between two packs", name)
		}
	}
	for name := range b {
		if _, ok := a[name]; !ok {
			t.Errorf("%s is extra in the second pack", name)
		}
	}
}

func packTree(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)], err = os.ReadFile(p)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

type appToolManifest struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Title   string `json:"title"`
	Summary string `json:"summary"`
	Kind    string `json:"kind"`
	App     struct {
		Programs map[string]string `json:"programs"`
		UI       *struct {
			Dir string `json:"dir"`
		} `json:"ui"`
	} `json:"app"`
}

func appToolManifests(t *testing.T) map[string]appToolManifest {
	t.Helper()
	dir := filepath.Join("..", "..", "coding-tools")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	manifests := map[string]appToolManifest{}
	for _, e := range entries {
		if !e.IsDir() || e.Name() == "usage-fixture" {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name(), "pluxy-extension.json"))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		var m appToolManifest
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("%s: %v", e.Name(), err)
		}
		manifests[m.ID] = m
	}
	if len(manifests) < 10 {
		t.Fatalf("only %d app tool manifests under ../../coding-tools", len(manifests))
	}
	withUI := 0
	for _, m := range manifests {
		if m.App.UI != nil {
			withUI++
		}
	}
	if withUI == 0 {
		t.Fatal("no app tool manifest has app.ui: the pages check would check nothing")
	}
	return manifests
}

type packedFile struct {
	mode int64
	body []byte
}

func archiveFiles(t *testing.T, b []byte) map[string]packedFile {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	files := map[string]packedFile{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return files
		}
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		files[h.Name] = packedFile{h.Mode, body}
	}
}

func TestPackToolPacksAppTools(t *testing.T) {
	t.Parallel()
	manifests := appToolManifests(t)
	platforms := []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64"}
	programs := t.TempDir()
	want := 0
	for id, m := range manifests {
		for _, p := range platforms {
			program, ok := m.App.Programs[p]
			if !ok {
				continue
			}
			want++
			dir := filepath.Join(programs, strings.ReplaceAll(p, "/", "-"))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			body := []byte(id + " for " + p)
			if err := os.WriteFile(filepath.Join(dir, path.Base(program)), body, 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	bin := buildPackTool(t)
	out := t.TempDir()
	runPack(t, bin, out, "-app-tools", programs, "-platforms", strings.Join(platforms, ","))
	again := t.TempDir()
	runPack(t, bin, again, "-app-tools", programs, "-platforms", strings.Join(platforms, ","))
	if a, b := packTree(t, filepath.Join(out, "app-tools")), packTree(t, filepath.Join(again, "app-tools")); !maps.EqualFunc(a, b, bytes.Equal) {
		t.Error("two packs of the app tools differ")
	}

	dest := filepath.Join(out, "app-tools")
	b, err := os.ReadFile(filepath.Join(dest, "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	var ix packIndex
	if err := json.Unmarshal(b, &ix); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte(`"protocol"`)) {
		t.Errorf("the app tools' index names a protocol: %s", b)
	}
	if _, ok := ix.Packages["pluxy/usage-fixture"]; ok {
		t.Error("the index lists the test fixture pluxy/usage-fixture")
	}
	archives, _ := filepath.Glob(filepath.Join(dest, "*.tar.gz"))
	if len(archives) != want {
		t.Errorf("%d archives, want %d (each tool's named platforms)", len(archives), want)
	}
	appTier := map[string]string{}
	for id := range manifests {
		appTier[id] = "verified"
	}
	for _, id := range []string{"pluxy/claude-code", "pluxy/codex-setup", "pluxy/opencode", "pluxy/pi-setup", "pluxy/omp-setup",
		"pluxy/claude-desktop", "pluxy/grok-setup", "pluxy/hermes-setup", "pluxy/gemini-setup", "pluxy/aider-setup", "pluxy/crush-setup", "pluxy/kilo-setup"} {
		appTier[id] = "pick"
	}
	clients := 0
	defer func() {
		if clients != 12 {
			t.Errorf("%d app tools are described as clients, want the 12 client writers", clients)
		}
	}()
	for id, m := range manifests {
		p, ok := ix.Packages[id]
		if !ok || len(p.Releases) != 1 {
			t.Errorf("index lists %s as %+v, want one release", id, p)
			continue
		}
		if p.Title != m.Title || p.Summary != m.Summary || p.Kind != m.Kind || p.Tier != appTier[id] {
			t.Errorf("%s: described as %q, %q, %q, %s; want the manifest's title, summary and kind, %s", id, p.Title, p.Summary, p.Kind, p.Tier, appTier[id])
		}
		if m.Kind == "client" {
			clients++
		}
		rel := p.Releases[0]
		if rel.Version != m.Version {
			t.Errorf("%s: release version %q, want %q", id, rel.Version, m.Version)
		}
		raw, err := os.ReadFile(filepath.Join("..", "..", "coding-tools", filepath.Base(manifestFolder(t, id)), "pluxy-extension.json"))
		if err != nil {
			t.Fatal(err)
		}
		for _, platform := range platforms {
			program, named := m.App.Programs[platform]
			art, packed := rel.Artifacts[platform]
			if named != packed {
				t.Errorf("%s: %s named %v, packed %v", id, platform, named, packed)
				continue
			}
			if !packed {
				continue
			}
			b, err := os.ReadFile(filepath.Join(dest, art.URL))
			if err != nil {
				t.Errorf("%s: %v", id, err)
				continue
			}
			sum := sha256.Sum256(b)
			if art.SHA256 != hex.EncodeToString(sum[:]) || art.Size != int64(len(b)) {
				t.Errorf("%s %s: the index pins %s/%d, the archive is %x/%d", id, platform, art.SHA256, art.Size, sum, len(b))
			}
			files := archiveFiles(t, b)
			if f := files[program]; f.mode != 0o755 || string(f.body) != id+" for "+platform {
				t.Errorf("%s %s: %s holds %q mode %o", id, platform, program, f.body, f.mode)
			}
			if !bytes.Equal(files["pluxy-extension.json"].body, raw) {
				t.Errorf("%s %s: the archive's manifest is not the tool's", id, platform)
			}
			want := map[string]packedFile{"pluxy-extension.json": {0o644, raw}, program: {0o755, files[program].body}}
			if m.App.UI != nil {
				maps.Copy(want, uiTree(t, filepath.Join("..", "..", "coding-tools", manifestFolder(t, id)), m.App.UI.Dir))
			}
			for name, w := range want {
				g, ok := files[name]
				switch {
				case !ok:
					t.Errorf("%s %s: the archive does not hold %s", id, platform, name)
				case g.mode != w.mode || !bytes.Equal(g.body, w.body):
					t.Errorf("%s %s: the archive holds %s with mode %o and %d bytes, want mode %o and the tool's %d bytes", id, platform, name, g.mode, len(g.body), w.mode, len(w.body))
				}
			}
			for name := range files {
				if _, ok := want[name]; !ok {
					t.Errorf("%s %s: the archive holds %s, which is not the tool's", id, platform, name)
				}
			}
		}
	}

	if err := os.Remove(filepath.Join(programs, "windows-amd64", "claude-code.exe")); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "-out", t.TempDir(), "-app-tools", programs, "-platforms", "windows/amd64")
	cmd.Dir = "../.."
	got, err := cmd.CombinedOutput()
	if err == nil || !bytes.Contains(got, []byte("pluxy/claude-code: its program for windows/amd64")) {
		t.Errorf("packing without claude-code.exe: %v: %s", err, got)
	}
}

func uiTree(t *testing.T, dir, ui string) map[string]packedFile {
	t.Helper()
	files := map[string]packedFile{}
	root := filepath.Join(dir, filepath.FromSlash(ui))
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		body, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		mode := int64(0o644)
		if info.Mode().Perm()&0o111 != 0 {
			mode = 0o755
		}
		files[path.Join(ui, filepath.ToSlash(rel))] = packedFile{mode, body}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatalf("%s holds no files", root)
	}
	return files
}

func manifestFolder(t *testing.T, id string) string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join("..", "..", "coding-tools"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join("..", "..", "coding-tools", e.Name(), "pluxy-extension.json"))
		if err != nil {
			continue
		}
		var m appToolManifest
		if json.Unmarshal(b, &m) == nil && m.ID == id {
			return e.Name()
		}
	}
	t.Fatalf("no coding-tools folder has %s", id)
	return ""
}
