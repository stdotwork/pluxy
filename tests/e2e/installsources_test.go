package e2e

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/extensions/codex/codextest"
	"github.com/stdotwork/pluxy/internal/testenv"
	mgmt "github.com/stdotwork/pluxy/management"
)

func themePackageFolder(t *testing.T, parent, id string) string {
	t.Helper()
	pkg := filepath.Join(parent, strings.ReplaceAll(id, "/", "-"))
	if err := os.MkdirAll(filepath.Join(pkg, "themes"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"pluxy-extension.json": `{"manifest_version": 2, "id": "` + id + `", "version": "1.0.0",
			"title": "Themes", "summary": "One theme.", "contributes": {"themes": ["themes/*.json"]}}`,
		"themes/dusk.json": duskTheme,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(pkg, filepath.FromSlash(name)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return pkg
}

func packThemes(t *testing.T, pack, id string) string {
	t.Helper()
	parent := t.TempDir()
	themePackageFolder(t, parent, id)
	out := t.TempDir()
	runPack(t, pack, out, "-dir", parent)
	return filepath.Join(out, "bundled")
}

func codexFolder(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "codex")
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := `{"manifest_version": 0, "id": "pluxy/codex", "version": "0.1.0", "protocol": [0], "programs": {"` + platform + `": "bin/` + testenv.Exe("pluxy-codex") + `"}}`
	if err := os.WriteFile(filepath.Join(dir, "pluxy-extension.json"), []byte(m), 0o644); err != nil {
		t.Fatal(err)
	}
	prog, err := os.ReadFile(filepath.Join(binDir, "codex", testenv.Exe("pluxy-codex")))
	if err != nil {
		t.Fatal(err)
	}
	if err := testenv.WriteProgram(filepath.Join(dir, "bin", testenv.Exe("pluxy-codex")), prog); err != nil {
		t.Fatal(err)
	}
	return dir
}

func bareThemeRepo(t *testing.T, id string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git program")
	}
	work := themePackageFolder(t, t.TempDir(), id)
	bare := filepath.Join(t.TempDir(), "themes.git")
	for _, args := range [][]string{
		{"-C", work, "init", "-q", "-b", "main"},
		{"-C", work, "add", "."},
		{"-C", work, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "themes"},
		{"-C", work, "tag", "v1"},
		{"clone", "-q", "--bare", work, bare},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return bare
}

func hasTheme(t *testing.T, env []string, id string) bool {
	t.Helper()
	return slices.Contains(themeIDs(cliThemes(t, env)), id+"/dusk=package")
}

func TestInstallFromEverySourceWhileCoreRuns(t *testing.T) {
	pack := buildPackTool(t)
	registry := packThemes(t, pack, "acme/themes")
	urlRegistry := packThemes(t, pack, "acme/url-themes")
	release := packThemes(t, pack, "acme/gh-themes")
	fileOut := packThemes(t, pack, "acme/file-themes")
	archives, _ := filepath.Glob(filepath.Join(fileOut, "*.tar.gz"))
	if len(archives) != 1 {
		t.Fatalf("pluxy-pack wrote %v", archives)
	}
	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(archives[0], filepath.Join(work, "file-themes.tar.gz")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(codexFolder(t), filepath.Join(work, "codex")); err != nil {
		t.Fatal(err)
	}
	bare := bareThemeRepo(t, "acme/git-themes")

	mux := http.NewServeMux()
	mux.Handle("/url/", http.StripPrefix("/url/", http.FileServer(http.Dir(urlRegistry))))
	mux.Handle("/acme/gh-themes/releases/download/v1/", http.StripPrefix("/acme/gh-themes/releases/download/v1/", http.FileServer(http.Dir(release))))
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	certFile := filepath.Join(t.TempDir(), "cert.pem")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", certFile)
	t.Setenv("PLUXY_TEST_GITHUB_URL", srv.URL)
	t.Setenv("PLUXY_TEST_GIT_FILE", "1")

	u := answeringUpstream(t)
	codexUp := codextest.New(t)
	base, pkgDir := packagesCore(t, u, codexUp, filepath.Join(registry, "index.json"))
	env := []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}
	cliEnv := append([]string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH")}, env...)

	sources := []struct {
		id, from string
		args     []string
		kind     string
		state    string
	}{
		{"acme/themes", "registry test", []string{"acme/themes"}, "registry", "active"},
		{"acme/url-themes", "registry " + srv.URL + "/url/index.json", []string{srv.URL + "/url/index.json", "acme/url-themes"}, "url", "active"},
		{"acme/gh-themes", "github:acme/gh-themes@v1", []string{"github:acme/gh-themes@v1"}, "github", "active"},
		{"acme/git-themes", "git+file://" + filepath.ToSlash(bare) + "#v1", []string{"git+file://" + filepath.ToSlash(bare) + "#v1"}, "git", "active"},
		{"pluxy/codex", "folder " + filepath.Join(work, "codex"), []string{"./codex"}, "folder", "idle"},
		{"acme/file-themes", "an uploaded package file", []string{"./file-themes.tar.gz"}, "file", "active"},
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		sources = slices.DeleteFunc(sources, func(s struct {
			id, from string
			args     []string
			kind     string
			state    string
		}) bool {
			return s.kind == "url" || s.kind == "github"
		})
	}
	for _, s := range sources {
		r := runCLIIn(t, work, cliEnv, append([]string{"ext", "install"}, s.args...)...)
		if r.code != 6 || !strings.Contains(r.stderr, "is unverified and was not installed: run again with --sha256 ") {
			t.Fatalf("ext install %v without consent, from a source no trusted key vouches for: %s", s.args, r)
		}
		if s.kind == "git" && !strings.Contains(r.stderr, "Commit: ") {
			t.Fatalf("git gate lacks Commit: %s", r)
		}
		r = runCLIIn(t, work, cliEnv, withFlags(append([]string{"ext", "install"}, s.args...), agreeFlags(t, r))...)
		if r.code != 0 || !strings.Contains(r.stdout, s.id+" ") || !slices.ContainsFunc(installStates(s.id, s.state), func(state string) bool {
			return strings.Contains(r.stdout, "installed from "+s.from+": "+state+", Unverified")
		}) {
			t.Fatalf("ext install %v with what the refusal said to add: %s", s.args, r)
		}
	}

	var pkgs mgmt.PackagesReply
	if code := manage(t, base, "GET", "/packages", nil, &pkgs); code != http.StatusOK || len(pkgs.Packages) != len(sources) {
		t.Fatalf("GET /packages: %d %+v", code, pkgs)
	}
	for _, s := range sources {
		i := slices.IndexFunc(pkgs.Packages, func(p mgmt.Package) bool { return p.ID == s.id })
		if i < 0 {
			t.Fatalf("%s is not listed: %+v", s.id, pkgs.Packages)
		}
		if p := pkgs.Packages[i]; p.Source.Kind != s.kind || p.Source.ID != s.id || len(p.SHA256) != 64 || !slices.Contains(installStates(s.id, s.state), p.State) || !p.Enabled || p.Tier != "unverified" {
			t.Errorf("%s: %+v", s.id, p)
		}
	}
	if git := pkgs.Packages[slices.IndexFunc(pkgs.Packages, func(p mgmt.Package) bool { return p.ID == "acme/git-themes" })]; len(git.Source.Commit) < 40 {
		t.Errorf("the git install has no commit: %+v", git.Source)
	}
	r := runCLI(t, env, "ext", "list")
	for _, s := range sources {
		if r.code != 0 || !strings.Contains(r.stdout, s.from) {
			t.Errorf("ext list does not show %s: %s", s.from, r)
		}
	}

	for _, s := range sources {
		if s.id == "pluxy/codex" {
			waitStatus(t, base, "codex running", codexRunning)
			if code, body := askCodex(t, base); code != http.StatusOK || !strings.Contains(body, "Hello from the conformance kit.") {
				t.Fatalf("the Codex model from a folder: %d %s", code, body)
			}
		} else if !hasTheme(t, env, s.id) {
			t.Fatalf("%s's theme is not listed: %v", s.id, themeIDs(cliThemes(t, env)))
		}
	}

	if err := os.WriteFile(filepath.Join(work, "codex", "NOTES"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := runCLIInAgreeing(t, work, cliEnv, "ext", "install", "./codex"); r.code == 0 {
		t.Fatalf("ext install of a changed folder at the same version, without --replace: %s", r)
	}
	if r := runCLIInAgreeing(t, work, cliEnv, "ext", "install", "--replace", "./codex"); r.code != 0 || !strings.Contains(r.stdout, "pluxy/codex 0.1.0 installed from folder") {
		t.Fatalf("ext install --replace of the running provider at the same version: %s", r)
	}
	if notes, err := filepath.Glob(filepath.Join(pkgDir, "pluxy", "codex", "*", "NOTES")); err != nil || len(notes) != 1 {
		t.Errorf("the replaced copy lacks the changed folder's file: %v %v", notes, err)
	}
	waitStatus(t, base, "codex running", codexRunning)
	if code, body := askCodex(t, base); code != http.StatusOK || !strings.Contains(body, "Hello from the conformance kit.") {
		t.Fatalf("the Codex model after replacing its package: %d %s", code, body)
	}

	for _, s := range sources {
		if r := runCLI(t, env, "ext", "remove", s.id); r.code != 0 {
			t.Fatalf("ext remove %s: %s", s.id, r)
		}
		if s.id == "pluxy/codex" {
			waitStatus(t, base, "codex stopped", func(st coreStatus) bool { return !codexRunning(st) })
			if code, _ := askCodex(t, base); code == http.StatusOK {
				t.Error("after remove: the Codex model was served")
			}
		} else if hasTheme(t, env, s.id) {
			t.Errorf("%s's theme is listed after remove", s.id)
		}
	}
	if ps := listPackages(t, base); len(ps) != 0 {
		t.Errorf("packages after removing all: %+v", ps)
	}
	if code, body := ask(t, base, "gpt-4o"); code != http.StatusOK {
		t.Errorf("core after the removals: gpt-4o status %d: %s", code, body)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		left, _ := os.ReadDir(pkgDir)
		left = slices.DeleteFunc(left, func(e os.DirEntry) bool { return !e.IsDir() || strings.HasPrefix(e.Name(), ".") })
		if len(left) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("package files after remove: %v", left)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		t.Skip("the url and github sources were left out: on Windows and macOS, Go checks a server's certificate against the system store and ignores SSL_CERT_FILE, so pluxy cannot be made to trust the test's HTTPS server (https://pkg.go.dev/crypto/x509#SystemCertPool)")
	}
}

func installStates(id, state string) []string {
	if id == "pluxy/codex" {
		return []string{state, "starting", "active"}
	}
	return []string{state}
}
