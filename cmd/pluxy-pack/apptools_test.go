package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/packages"
)

func appToolJSON(t *testing.T, platform, program, uiDir string) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"manifest_version": 1, "id": "pluxy/t", "version": "0.1.0",
		"app": map[string]any{
			"tier":     "native",
			"programs": map[string]string{platform: program},
			"ui":       map[string]any{"version": 0, "dir": uiDir},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestAppManifestValidateRefusesWhatTheAppRefuses(t *testing.T) {
	check := func(platform, program, uiDir string) error {
		t.Helper()
		var m appManifest
		if err := json.Unmarshal(appToolJSON(t, platform, program, uiDir), &m); err != nil {
			t.Fatal(err)
		}
		return m.validate()
	}
	if err := check("linux/amd64", "bin/t", "pages"); err != nil {
		t.Fatalf("a valid manifest: %v", err)
	}
	if err := check("windows/amd64", "bin/t.exe", "pages/ui"); err != nil {
		t.Fatalf("a valid Windows manifest: %v", err)
	}
	bad := []string{"", "a/./b", "a/../b", "./a", "../a", "a/", "/a", "a//b", ".", "..", `a\b`, "C:a", "a:b", "a\x00b"}
	for _, p := range bad {
		if err := check("linux/amd64", p, "pages"); err == nil || !strings.Contains(err.Error(), "program for linux/amd64") {
			t.Errorf("program %q: %v, want refused", p, err)
		}
		if err := check("linux/amd64", "bin/t", p); err == nil || !strings.Contains(err.Error(), "app.ui.dir") {
			t.Errorf("app.ui.dir %q: %v, want refused", p, err)
		}
	}
	for _, platform := range []string{"linux/amd64/v2", "linux", "/amd64", "linux/", "linux//amd64"} {
		if err := check(platform, "bin/t", "pages"); err == nil || !strings.Contains(err.Error(), "GOOS/GOARCH") {
			t.Errorf("platform %q: %v, want refused", platform, err)
		}
	}
}

func appToolsTree(t *testing.T, tools map[string]string) (root, programs string) {
	t.Helper()
	root, programs = t.TempDir(), t.TempDir()
	for name, program := range tools {
		b, err := json.Marshal(map[string]any{
			"manifest_version": 1, "id": "pluxy/" + name, "version": "0.1.0",
			"app": map[string]any{"tier": "native", "programs": map[string]string{"linux/amd64": program}},
		})
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(root, "coding-tools", name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, manifestFile), b, 0o644); err != nil {
			t.Fatal(err)
		}
		built := filepath.Join(programs, "linux-amd64")
		if err := os.MkdirAll(built, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(built, path.Base(program)), []byte(name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root, programs
}

func TestPackAppToolsRefusesTwoToolsWithOneProgramName(t *testing.T) {
	root, programs := appToolsTree(t, map[string]string{"a": "bin/tool", "b": "other/tool", "c": "bin/c"})
	err := packAppTools(root, t.TempDir(), programs, []string{"linux/amd64"}, "", io.Discard)
	if err == nil || !strings.Contains(err.Error(), "pluxy/a and pluxy/b both name the program file tool for linux/amd64") {
		t.Fatalf("two tools with the program tool: %v", err)
	}
	root, programs = appToolsTree(t, map[string]string{"a": "bin/tool", "b": "bin/b", "c": "bin/c"})
	if err := packAppTools(root, t.TempDir(), programs, []string{"linux/amd64"}, "", io.Discard); err != nil {
		t.Fatalf("three tools with their own programs: %v", err)
	}
}

func TestPackAppToolsRefusesALinkedProgramAndNamesAppTools(t *testing.T) {
	root, programs := appToolsTree(t, map[string]string{"a": "bin/a"})
	built := filepath.Join(programs, "linux-amd64", "a")
	elsewhere := filepath.Join(t.TempDir(), "a")
	if err := os.Rename(built, elsewhere); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, built); err != nil {
		t.Skipf("this account cannot make a symbolic link: %v", err)
	}
	err := packAppTools(root, t.TempDir(), programs, []string{"linux/amd64"}, "", io.Discard)
	if err == nil || !strings.Contains(err.Error(), "is not a regular file (a link or other)") {
		t.Fatalf("a linked program: %v", err)
	}
	err = packAppTools(root, t.TempDir(), programs, []string{"linux/amd64"}, "nosuch", io.Discard)
	if err == nil || !strings.Contains(err.Error(), "-extensions: no app tool is named nosuch; the app tools are: a (pluxy/a)") {
		t.Fatalf("-extensions nosuch: %v", err)
	}
}

func writeClientTool(t *testing.T, root, programs, folder, id, title, summary, kind, program string) {
	t.Helper()
	platform := runtime.GOOS + "/" + runtime.GOARCH
	if runtime.GOOS == "windows" && !strings.HasSuffix(program, ".exe") {
		program += ".exe"
	}
	m := map[string]any{
		"manifest_version": 1, "id": id, "version": "0.1.0",
		"title": title, "summary": summary,
		"app": map[string]any{
			"version": 0, "tier": "native", "host_versions": []int{0},
			"programs": map[string]string{platform: program},
			"operations": []any{map[string]any{
				"id": "apply", "description": "Apply settings",
				"input_schema": map[string]any{"type": "object"}, "output_schema": map[string]any{"type": "object"},
			}},
			"state": map[string]any{"version": 0, "readable_versions": []int{0}},
		},
	}
	if kind != "" {
		m["kind"] = kind
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "coding-tools", folder)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, manifestFile), b, 0o644); err != nil {
		t.Fatal(err)
	}
	goos, goarch, _ := strings.Cut(platform, "/")
	builtDir := filepath.Join(programs, goos+"-"+goarch)
	if err := os.MkdirAll(builtDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(builtDir, path.Base(program)), []byte("fake-"+folder), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestPackClientsIncludesOnlyClientAddOnsInBundledIndex(t *testing.T) {
	platform := runtime.GOOS + "/" + runtime.GOARCH
	root := fakeModule(t)
	programs := t.TempDir()
	writeClientTool(t, root, programs, "codex", "pluxy/codex-setup", "Codex CLI", "Points Codex CLI at pluxy.", kindClient, "bin/codex-setup")
	writeClientTool(t, root, programs, "grok-setup", "pluxy/grok-setup", "Grok Build", "Points Grok at pluxy.", kindClient, "bin/grok-setup")
	writeClientTool(t, root, programs, "agent-usage", "pluxy/agent-usage", "", "", "", "bin/agent-usage")

	ix, out, err := packed(t, root, "-clients", programs)
	if err != nil {
		t.Fatal(err)
	}
	if ix.RegistryVersion != packages.IndexVersion {
		t.Fatalf("registry_version = %d, want %d", ix.RegistryVersion, packages.IndexVersion)
	}
	if _, ok := ix.Packages["fake/current"]; !ok {
		t.Fatalf("missing provider fake/current in %v", ix.Packages)
	}
	if _, ok := ix.Packages["pluxy/agent-usage"]; ok {
		t.Fatal("non-client app tool pluxy/agent-usage was packed into bundled index")
	}
	codex, ok := ix.Packages["pluxy/codex-setup"]
	if !ok {
		t.Fatal("missing pluxy/codex-setup")
	}
	if codex.Kind != kindClient || !slices.Equal(codex.Kinds, []string{kindClient}) || codex.Title != "Codex CLI" || codex.Summary != "Points Codex CLI at pluxy." || codex.Tier != packages.TierVerified || !slices.Equal(codex.Suggest, []string{packages.SuggestSetup}) {
		t.Fatalf("pluxy/codex-setup entry = %+v", codex)
	}
	if len(codex.Releases) != 1 || len(codex.Releases[0].Protocol) != 0 {
		t.Fatalf("pluxy/codex-setup releases = %+v", codex.Releases)
	}
	if _, ok := codex.Releases[0].Artifacts[platform]; !ok || len(codex.Releases[0].Artifacts) != 1 {
		t.Fatalf("pluxy/codex-setup artifacts = %+v, want only %s", codex.Releases[0].Artifacts, platform)
	}
	grok, ok := ix.Packages["pluxy/grok-setup"]
	if !ok || !slices.Equal(grok.Suggest, []string{packages.SuggestSetup}) {
		t.Fatalf("pluxy/grok-setup = %+v, want it offered at setup", grok)
	}

	indexPath := filepath.Join(out, "bundled", "index.json")
	in := &packages.Installer{
		Dir:        filepath.Join(t.TempDir(), "packages"),
		Registries: []packages.Registry{{Name: "bundled", URL: indexPath, Bundled: true}},
		Protocols:  []int{0},
	}
	staged, err := in.Fetch(context.Background(), packages.Request{
		Source:          packages.Source{Kind: packages.SourceRegistry, ID: "pluxy/codex-setup"},
		AllowUnverified: true,
	})
	if err != nil {
		t.Fatalf("installer Fetch of packed client: %v", err)
	}
	p, err := staged.Commit()
	if err != nil {
		t.Fatalf("installer Commit of packed client: %v", err)
	}
	if p.ID != "pluxy/codex-setup" || p.Fingerprint == "" {
		t.Fatalf("installed record = %+v", p)
	}
}

func TestPackClientsFlagConflictsAndMissingProgram(t *testing.T) {
	root := fakeModule(t)
	programs := t.TempDir()
	writeClientTool(t, root, programs, "codex", "pluxy/codex-setup", "Codex CLI", "Points Codex CLI at pluxy.", kindClient, "bin/codex-setup")

	if _, _, err := packed(t, root, "-dir", t.TempDir(), "-clients", programs); err == nil || !strings.Contains(err.Error(), "-clients cannot be used with -dir") {
		t.Errorf("-clients with -dir: %v", err)
	}
	if _, _, err := packed(t, root, "-app-tools", programs, "-clients", programs); err == nil || !strings.Contains(err.Error(), "-clients cannot be used with -app-tools") {
		t.Errorf("-clients with -app-tools: %v", err)
	}
	if _, _, err := packed(t, root, "-clients", t.TempDir()); err == nil || !strings.Contains(err.Error(), "pluxy/codex-setup: its program for ") {
		t.Errorf("-clients with empty programs dir: %v", err)
	}
	other := "linux/arm64"
	if runtime.GOOS == "linux" && runtime.GOARCH == "arm64" {
		other = "linux/amd64"
	}
	if _, _, err := packed(t, root, "-platforms", other, "-clients", "build"); err == nil || !strings.Contains(err.Error(), "-clients build builds only for the host platform") {
		t.Errorf("-clients build for non-host platform: %v", err)
	}
	if _, _, err := packed(t, root, "-core-platform", runtime.GOOS+"/"+runtime.GOARCH); err == nil || !strings.Contains(err.Error(), "-core-platform and -core-ldflags need -core") {
		t.Errorf("-core-platform without -core: %v", err)
	}
	if _, _, err := packed(t, root, "-core-ldflags", "-X a=b"); err == nil || !strings.Contains(err.Error(), "-core-platform and -core-ldflags need -core") {
		t.Errorf("-core-ldflags without -core: %v", err)
	}
	if _, _, err := packed(t, root, "-dir", t.TempDir(), "-core"); err == nil || !strings.Contains(err.Error(), "-core cannot be used with -dir") {
		t.Errorf("-core with -dir: %v", err)
	}
	if _, _, err := packed(t, root, "-app-tools", programs, "-core"); err == nil || !strings.Contains(err.Error(), "-core cannot be used with -app-tools") {
		t.Errorf("-core with -app-tools: %v", err)
	}
	if _, _, err := packed(t, root, "-core", "-clients", programs, "-core-platform", other); err == nil || !strings.Contains(err.Error(), "is not among -platforms") {
		t.Errorf("-core-platform not in -platforms: %v", err)
	}
}

func fakeCoreModule(t *testing.T) string {
	t.Helper()
	root := fakeModule(t)
	write := func(name, body string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module github.com/stdotwork/pluxy\n\ngo 1.24\n")
	write("internal/buildinfo/buildinfo.go", "package buildinfo\n\nvar (\n\tVersion string\n\tBundledIndex string\n)\n")
	write("cmd/pluxy/main.go", `package main

import (
	"fmt"
	"github.com/stdotwork/pluxy/internal/buildinfo"
)

func main() {
	fmt.Printf("%s %s\n", buildinfo.Version, buildinfo.BundledIndex)
}
`)
	return root
}

func TestPackCoreStampsBundledIndexAndLdflags(t *testing.T) {
	root := fakeCoreModule(t)
	programs := t.TempDir()
	writeClientTool(t, root, programs, "codex", "pluxy/codex-setup", "Codex CLI", "Points Codex CLI at pluxy.", kindClient, "bin/codex-setup")

	ix, out, err := packed(t, root, "-core", "-clients", programs, "-core-ldflags", "-X "+buildinfoPackage+".Version=9.8.7")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := ix.Packages["pluxy/codex-setup"]; !ok {
		t.Fatalf("missing pluxy/codex-setup in %v", ix.Packages)
	}
	raw, err := os.ReadFile(filepath.Join(out, "bundled", "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	wantDigest := hex.EncodeToString(sum[:])

	name := "pluxy"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	got, err := exec.Command(filepath.Join(out, name)).CombinedOutput()
	if err != nil {
		t.Fatalf("running built core: %v: %s", err, got)
	}
	if want := "9.8.7 " + wantDigest; strings.TrimSpace(string(got)) != want {
		t.Fatalf("core printed %q, want %q", strings.TrimSpace(string(got)), want)
	}
}

func TestPackCoreRecordsTheCommitItWasBuiltFrom(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	root := fakeCoreModule(t)
	if err := os.WriteFile(filepath.Join(root, "cmd", "pluxy", "main.go"), []byte(`package main

import (
	"fmt"
	"runtime/debug"
)

func main() {
	bi, _ := debug.ReadBuildInfo()
	for _, s := range bi.Settings {
		if s.Key == "vcs.revision" {
			fmt.Println(s.Value)
		}
	}
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	programs := t.TempDir()
	writeClientTool(t, root, programs, "codex", "pluxy/codex-setup", "Codex CLI", "Points Codex CLI at pluxy.", kindClient, "bin/codex-setup")
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", "-A"},
		{"-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "fake"},
	} {
		cmd := exec.Command(git, args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	head := exec.Command(git, "rev-parse", "HEAD")
	head.Dir = root
	rev, err := head.Output()
	if err != nil {
		t.Fatal(err)
	}

	_, out, err := packed(t, root, "-core", "-clients", programs)
	if err != nil {
		t.Fatal(err)
	}
	name := "pluxy"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	got, err := exec.Command(filepath.Join(out, name)).CombinedOutput()
	if err != nil {
		t.Fatalf("running built core: %v: %s", err, got)
	}
	if strings.TrimSpace(string(got)) != strings.TrimSpace(string(rev)) {
		t.Errorf("core records commit %q, want %q: a plain build must carry the commit it was built from", strings.TrimSpace(string(got)), strings.TrimSpace(string(rev)))
	}
}

func TestPackCoreBuildsClientsFromSourceByDefault(t *testing.T) {
	root := fakeCoreModule(t)
	writeClientTool(t, root, t.TempDir(), "claude-code", "pluxy/claude-code", "Claude Code", "Points Claude Code at pluxy.", kindClient, "bin/claude-code")

	fakeBinDir := t.TempDir()
	cargoName := "cargo"
	if runtime.GOOS == "windows" {
		cargoName += ".exe"
	}
	cargoSrc := t.TempDir()
	if err := os.WriteFile(filepath.Join(cargoSrc, "go.mod"), []byte("module example.com/fakecargo\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const fakeCargo = `package main

import (
	"os"
	"path/filepath"
	"runtime"
)

func main() {
	var target string
	var bins []string
	for i := 1; i < len(os.Args); i++ {
		switch os.Args[i] {
		case "--target-dir":
			i++
			target = os.Args[i]
		case "--bin":
			i++
			bins = append(bins, os.Args[i])
		}
	}
	dir := filepath.Join(target, "release")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		os.Exit(1)
	}
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	for _, b := range bins {
		if err := os.WriteFile(filepath.Join(dir, b+ext), []byte("built-"+b), 0o755); err != nil {
			os.Exit(1)
		}
	}
}
`
	if err := os.WriteFile(filepath.Join(cargoSrc, "main.go"), []byte(fakeCargo), 0o644); err != nil {
		t.Fatal(err)
	}
	buildCmd := exec.Command("go", "build", "-o", filepath.Join(fakeBinDir, cargoName), ".")
	buildCmd.Dir = cargoSrc
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("building fake cargo: %v: %s", err, out)
	}

	t.Setenv("PATH", fakeBinDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	custom := filepath.Join(t.TempDir(), "cargo-target")
	t.Setenv("CARGO_TARGET_DIR", custom)

	ix, out, err := packed(t, root, "-core")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := ix.Packages["pluxy/claude-code"]; !ok {
		t.Fatalf("missing pluxy/claude-code in %v", ix.Packages)
	}
	raw, err := os.ReadFile(filepath.Join(out, "bundled", "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	wantDigest := hex.EncodeToString(sum[:])

	name := "pluxy"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	got, err := exec.Command(filepath.Join(out, name)).CombinedOutput()
	if err != nil {
		t.Fatalf("running built core: %v: %s", err, got)
	}
	if strings.TrimSpace(string(got)) != wantDigest {
		t.Fatalf("core printed %q, want %q", strings.TrimSpace(string(got)), wantDigest)
	}

	dir := filepath.Join("release", "claude-code"+filepath.Ext(name))
	if _, err := os.Stat(filepath.Join(custom, dir)); err != nil {
		t.Fatalf("explicit Cargo target: %v", err)
	}
	t.Setenv("CARGO_TARGET_DIR", "")
	t.Setenv("GOCACHE", t.TempDir())
	for _, workspace := range []string{root, t.TempDir()} {
		if workspace != root {
			writeClientTool(t, workspace, t.TempDir(), "claude-code", "pluxy/claude-code", "Claude Code", "Points Claude Code at pluxy.", kindClient, "bin/claude-code")
		}
		if _, err := buildClientPrograms(workspace, t.TempDir(), []string{runtime.GOOS + "/" + runtime.GOARCH}, os.Stderr); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(workspace, appToolsSourceDir, "target", dir)); err != nil {
			t.Errorf("missing checkout-local Cargo output: %v", err)
		}
	}
}

func readCoreArchive(t *testing.T, path string) map[string]struct {
	mode int64
	body []byte
} {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]struct {
		mode int64
		body []byte
	}{}
	var order []string
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag != tar.TypeReg || h.Uid != 0 || h.Gid != 0 || !h.ModTime.Equal(time.Unix(0, 0)) {
			t.Errorf("%s: type %c, owner %d:%d, time %v; want a regular file owned by root with no date", h.Name, h.Typeflag, h.Uid, h.Gid, h.ModTime)
		}
		files[h.Name] = struct {
			mode int64
			body []byte
		}{h.Mode, body}
		order = append(order, h.Name)
	}
	if !slices.IsSorted(order) {
		t.Errorf("the archive's files are not sorted: %v", order)
	}
	return files
}

func TestPackCoreArchiveHoldsCoreItsBundledFolderAndTheNotices(t *testing.T) {
	root := fakeCoreModule(t)
	if err := os.WriteFile(filepath.Join(root, "THIRD_PARTY_NOTICES.md"), []byte("notices\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	programs := t.TempDir()
	writeClientTool(t, root, programs, "codex", "pluxy/codex-setup", "Codex CLI", "Points Codex CLI at pluxy.", kindClient, "bin/codex-setup")

	_, out, err := packed(t, root, "-core", "-clients", programs, "-core-archive", "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	top := "pluxy-1.2.3-" + runtime.GOOS + "-" + runtime.GOARCH
	archive := filepath.Join(out, top+".tar.gz")
	files := readCoreArchive(t, archive)

	program := top + "/pluxy"
	if runtime.GOOS == "windows" {
		program += ".exe"
	}
	if f, ok := files[program]; !ok || f.mode != 0o755 {
		t.Errorf("%s in the archive: %v, mode %o", program, ok, f.mode)
	}
	index, err := os.ReadFile(filepath.Join(out, "bundled", "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	if f := files[top+"/bundled/index.json"]; !bytes.Equal(f.body, index) || f.mode != 0o644 {
		t.Errorf("the archive's bundled/index.json is not the one core was stamped with")
	}
	if f := files[top+"/"+noticesFile]; string(f.body) != "notices\n" {
		t.Errorf("notices in the archive: %q", f.body)
	}
	for name := range files {
		if !strings.HasPrefix(name, top+"/") {
			t.Errorf("%s is outside the folder %s", name, top)
		}
	}
	bundledFiles := 0
	entries, err := os.ReadDir(filepath.Join(out, "bundled"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if _, ok := files[top+"/bundled/"+e.Name()]; !ok {
			t.Errorf("bundled/%s is not in the archive", e.Name())
		}
		bundledFiles++
	}
	if len(files) != bundledFiles+2 {
		t.Errorf("%d files in the archive, want core, the notices and %d bundled files", len(files), bundledFiles)
	}

	sum := sha256.Sum256(index)
	got, err := exec.Command(filepath.Join(out, filepath.Base(program))).CombinedOutput()
	if err != nil {
		t.Fatalf("running built core: %v: %s", err, got)
	}
	if want := "1.2.3 " + hex.EncodeToString(sum[:]); strings.TrimSpace(string(got)) != want {
		t.Errorf("core printed %q, want %q: the version is stamped and the digest is the bundled index's", strings.TrimSpace(string(got)), want)
	}
	if !bytes.Equal(files[program].body, mustRead(t, filepath.Join(out, filepath.Base(program)))) {
		t.Errorf("the archive holds another core than the one built")
	}

	_, again, err := packed(t, root, "-core", "-clients", programs, "-core-archive", "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(mustRead(t, archive), mustRead(t, filepath.Join(again, top+".tar.gz"))) {
		t.Errorf("packing the same inputs twice made two different archives")
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestPackCoreArchiveRefusesWhatItCannotName(t *testing.T) {
	root := fakeCoreModule(t)
	programs := t.TempDir()
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-core-archive", "1.2.3"}, "-core-archive needs -core"},
		{[]string{"-core", "-clients", programs, "-core-archive", "1.2"}, "is not a version"},
		{[]string{"-core", "-clients", programs, "-core-archive", "v1.2.3"}, "is not a version"},
		{[]string{"-core", "-clients", programs, "-core-archive", "1.02.3"}, "is not a version"},
		{[]string{"-core", "-clients", programs, "-core-archive", "1.2.3-rc.01"}, "is not a version"},
		{[]string{"-core", "-clients", programs, "-core-archive", "../1.2.3"}, "is not a version"},
	} {
		if _, _, err := packed(t, root, tc.args...); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: %v, want an error with %q", tc.args, err, tc.want)
		}
	}
}
