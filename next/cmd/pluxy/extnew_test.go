package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestDefaultPackageIDComesFromTheFolderName(t *testing.T) {
	for dir, want := range map[string]string{
		"/x/my-provider":      "local/my-provider",
		"/x/My Provider":      "local/my-provider",
		"/x/.Hidden_Thing!":   "local/hidden-thing-",
		"/x/acme.tools":       "local/acme.tools",
		"/x/---":              "local/package",
		"/x/ÜberCool":         "local/bercool",
		"/x/2024 notes (old)": "local/2024-notes-old-",
	} {
		got := defaultPackageID(dir)
		if got != want || !host.ValidID(got) {
			t.Errorf("defaultPackageID(%q) = %q (valid: %v), want %q", dir, got, host.ValidID(got), want)
		}
	}
}

func TestPseudoVersionNamesTheCommitAndItsTime(t *testing.T) {
	v, ok := pseudoVersion("c88613930aa0b1c2d3e4f5a6b7c8d9e0f1a2b3c4", "2026-11-30T21:04:05+02:00")
	if !ok || v != "v0.0.0-20261130190405-c88613930aa0" {
		t.Errorf("pseudoVersion = %q %v, want v0.0.0-20261130190405-c88613930aa0", v, ok)
	}
	for _, c := range [][2]string{{"unknown", "2026-11-30T21:04:05Z"}, {"c88613930aa0b1c2", "unknown"}, {"c886139", "2026-11-30T21:04:05Z"}} {
		if v, ok := pseudoVersion(c[0], c[1]); ok {
			t.Errorf("pseudoVersion(%q, %q) = %q, want none", c[0], c[1], v)
		}
	}
}

func newPackageIn(t *testing.T, args ...string) (string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	if code := runCLI(append([]string{"ext", "new"}, args...), &out, &errOut, func(string) string { return "" }); code != 0 {
		t.Fatalf("pluxy ext new %v: exit %d\n%s%s", args, code, out.String(), errOut.String())
	}
	return out.String(), errOut.String()
}

func TestNewThemePackageInstallsAsIs(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Dusk Themes")
	out, _ := newPackageIn(t, dir, "--kind", "theme")
	m, err := host.LoadManifest(filepath.Join(dir, host.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "local/dusk-themes" || m.ManifestVersion != 2 || m.Runs() || strings.Join(m.Kinds(), ",") != "theme" {
		t.Fatalf("manifest = %+v, kinds %v", m, m.Kinds())
	}
	files, err := m.ThemeFiles()
	if err != nil || len(files) != 1 || filepath.Base(files[0]) != "dusk-themes.json" {
		t.Fatalf("theme files = %v %v", files, err)
	}
	if _, err := host.Fingerprint(filepath.Join(dir, host.ManifestFile)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "pluxy ext dev .") || !strings.Contains(out, "pluxy theme set local/dusk-themes/dusk-themes") {
		t.Errorf("next steps:\n%s", out)
	}
}

func TestNewRulesPackagePassesCoresInstallChecks(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Key Stop")
	out, _ := newPackageIn(t, dir, "--kind", "rules")
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != host.ManifestFile {
		t.Fatalf("files = %v %v, want only %s", entries, err, host.ManifestFile)
	}
	m, err := host.LoadManifest(filepath.Join(dir, host.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "local/key-stop" || m.Version != "0.1.0" || m.Title != "Key stop" || m.ManifestVersion != 2 || m.Runs() || strings.Join(m.Kinds(), ",") != "rules" {
		t.Fatalf("manifest = %+v, kinds %v", m, m.Kinds())
	}
	decls := m.Contributions().Rules
	if len(decls) != 1 || decls[0].Phase != "request" || decls[0].Refuse == "" || decls[0].OnError != "refuse" || len(decls[0].SetHeaders) != 0 {
		t.Fatalf("rules = %+v", decls)
	}
	in := &packages.Installer{Dir: t.TempDir(), Protocols: []int{protocol.Version}}
	staged, err := in.Fetch(context.Background(), packages.Request{AllowUnverified: true, Source: packages.Source{Kind: packages.SourceFolder, Path: dir}})
	if err != nil {
		t.Fatalf("core's install refuses the new rules package: %v", err)
	}
	staged.Discard()
	for _, want := range []string{"with core running on this computer (pluxy serve starts it)", "pluxy ext dev .", "-----BEGIN PRIVATE KEY-----", "pluxy status lists each rule of local/key-stop"} {
		if !strings.Contains(out, want) {
			t.Errorf("next steps lack %q:\n%s", want, out)
		}
	}
}

func TestExtNewUsageListsEveryKind(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := runCLI([]string{"ext", "new", "-h"}, &out, &errOut, func(string) string { return "" }); code != exitOK {
		t.Fatalf("pluxy ext new -h: exit %d\n%s%s", code, out.String(), errOut.String())
	}
	if want := "what the package adds: provider, theme, rules, hook, router"; !strings.Contains(out.String()+errOut.String(), want) {
		t.Errorf("usage lacks %q:\n%s%s", want, out.String(), errOut.String())
	}
}

func TestExtNewRefusesWhatItCannotWrite(t *testing.T) {
	full := t.TempDir()
	if err := os.WriteFile(filepath.Join(full, "notes"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{full, "--kind", "theme"}, "is not empty"},
		{[]string{filepath.Join(full, "x"), "--kind", "widget"}, "--kind must be one of: provider, theme, rules, hook, router"},
		{[]string{filepath.Join(full, "y"), "--kind", "theme", "--id", "Acme Themes"}, "is not a package ID"},
		{[]string{filepath.Join(full, "z"), "--kind", "provider", "--sdk", full}, "is not pluxy's next folder"},
	} {
		var out, errOut bytes.Buffer
		if code := runCLI(append([]string{"ext", "new"}, c.args...), &out, &errOut, func(string) string { return "" }); code != exitUsage || !strings.Contains(errOut.String(), c.want) {
			t.Errorf("ext new %v: exit %d %s, want %d and %q", c.args, code, errOut.String(), exitUsage, c.want)
		}
	}
	if entries, _ := os.ReadDir(full); len(entries) != 1 {
		t.Errorf("a refused ext new wrote into the folder: %v", entries)
	}
}

func goModuleEnv(t *testing.T) string {
	t.Helper()
	next, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	goEnv := exec.Command("go", "env", "GOCACHE", "GOMODCACHE", "GOPATH")
	goEnv.Env = startEnv
	vals, err := goEnv.Output()
	if err != nil {
		t.Fatalf("go env: %v", err)
	}
	for i, v := range strings.Split(strings.TrimSpace(string(vals)), "\n") {
		t.Setenv([]string{"GOCACHE", "GOMODCACHE", "GOPATH"}[i], v)
	}
	t.Setenv("GOFLAGS", "-mod=mod")
	t.Setenv("GOPROXY", "off")
	return next
}

func checkGoPackage(t *testing.T, dir string) {
	t.Helper()
	for _, c := range [][]string{{"go", "vet", "./..."}, {"go", "test", "-count=1", "./..."}} {
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Dir = dir
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s in the new package: %v\n%s", strings.Join(c, " "), err, b)
		}
	}
	cmd := exec.Command("gofmt", "-l", ".")
	cmd.Dir = dir
	if b, err := cmd.CombinedOutput(); err != nil || len(b) > 0 {
		t.Fatalf("gofmt -l in the new package: %v %s", err, b)
	}
}

func TestNewProviderBuildsAndPassesTheConformanceKit(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a Go module and runs the conformance kit")
	}
	next := goModuleEnv(t)
	dir := filepath.Join(t.TempDir(), "my-provider")
	out, errOut := newPackageIn(t, dir, "--kind", "provider", "--sdk", next, "--id", "acme/echo")
	m, err := host.LoadManifest(filepath.Join(dir, host.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "acme/echo" || m.ManifestVersion != 2 || strings.Join(m.Kinds(), ",") != "provider" || m.Programs["linux/amd64"] != "bin/echo" || m.Programs["windows/amd64"] != "bin/echo.exe" {
		t.Fatalf("manifest = %+v", m)
	}
	mod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil || !strings.Contains(string(mod), "replace github.com/stdotwork/pluxy/next => "+next) {
		t.Fatalf("go.mod:\n%s %v", mod, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "go.sum")); err != nil {
		t.Fatalf("go mod tidy did not run: %v\n%s", err, errOut)
	}
	if !strings.Contains(out, "acme/echo") || !strings.Contains(out, "echo-model") {
		t.Errorf("next steps:\n%s", out)
	}
	checkGoPackage(t, dir)
}

func TestNewHookPackageBuildsPassesItsTestsAndCoresInstallChecks(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a Go module and runs the conformance kit")
	}
	next := goModuleEnv(t)
	dir := filepath.Join(t.TempDir(), "Word Stop")
	out, errOut := newPackageIn(t, dir, "--kind", "hook", "--sdk", next)
	m, err := host.LoadManifest(filepath.Join(dir, host.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "local/word-stop" || m.Version != "0.1.0" || m.ManifestVersion != 2 || !m.Runs() || strings.Join(m.Kinds(), ",") != "hook" || m.Programs["linux/amd64"] != "bin/word-stop" || m.Programs["windows/arm64"] != "bin/word-stop.exe" {
		t.Fatalf("manifest = %+v, kinds %v", m, m.Kinds())
	}
	decls := m.Contributions().Hooks
	if len(decls) != 1 || decls[0].ID != "blocked-word" || decls[0].Phase != protocol.HookPhaseRequest || decls[0].Mode != protocol.HookGate ||
		strings.Join(decls[0].Fields, ",") != "messages.last" || decls[0].BudgetMS == nil || *decls[0].BudgetMS != 100 || decls[0].OnError != "pass" {
		t.Fatalf("hooks = %+v", decls)
	}
	for _, name := range []string{"go.mod", "go.sum", "main.go", "main_test.go", host.ManifestFile} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("the new hook package lacks %s: %v\n%s", name, err, errOut)
		}
	}
	if ignore, err := os.ReadFile(filepath.Join(dir, ".gitignore")); err != nil || string(ignore) != "/bin/\n" {
		t.Errorf(".gitignore = %q %v, want the program folder /bin/", ignore, err)
	}
	mod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil || !strings.Contains(string(mod), "replace github.com/stdotwork/pluxy/next => "+next) {
		t.Fatalf("go.mod:\n%s %v", mod, err)
	}
	checkGoPackage(t, dir)
	build := exec.Command("go", "build", "-o", filepath.FromSlash(m.Programs[runtime.GOOS+"/"+runtime.GOARCH]), ".")
	build.Dir = dir
	if b, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build in the new hook package: %v\n%s", err, b)
	}
	in := &packages.Installer{Dir: t.TempDir(), Protocols: []int{protocol.Version}}
	staged, err := in.Fetch(context.Background(), packages.Request{AllowUnverified: true, Source: packages.Source{Kind: packages.SourceFolder, Path: dir}})
	if err != nil {
		t.Fatalf("core's install refuses the new hook package: %v", err)
	}
	staged.Discard()
	for _, want := range []string{"pluxy ext dev .", "last message holds the word stopword", "status 403", "pluxy status lists the hook of local/word-stop"} {
		if !strings.Contains(out, want) {
			t.Errorf("next steps lack %q:\n%s", want, out)
		}
	}
}

func TestNewRouterPackageBuildsPassesItsTestsAndCoresInstallChecks(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a Go module and runs the conformance kit")
	}
	next := goModuleEnv(t)
	dir := filepath.Join(t.TempDir(), "Quiet Router")
	out, errOut := newPackageIn(t, dir, "--kind", "router", "--sdk", next)
	m, err := host.LoadManifest(filepath.Join(dir, host.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "local/quiet-router" || m.Version != "0.1.0" || m.ManifestVersion != 2 || !m.Runs() || strings.Join(m.Kinds(), ",") != "strategy,virtual_model" ||
		m.Programs["linux/amd64"] != "bin/quiet-router" || m.Programs["windows/arm64"] != "bin/quiet-router.exe" {
		t.Fatalf("manifest = %+v, kinds %v", m, m.Kinds())
	}
	routing := m.Contributions().Routing
	if len(routing.Strategies) != 1 || routing.Strategies[0].ID != "least-busy" || len(routing.Models) != 1 || routing.Models[0].ID != "auto" {
		t.Fatalf("routing = %+v", routing)
	}
	for _, name := range []string{"go.mod", "go.sum", "main.go", "main_test.go", host.ManifestFile} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("the new router package lacks %s: %v\n%s", name, err, errOut)
		}
	}
	checkGoPackage(t, dir)
	build := exec.Command("go", "build", "-o", filepath.FromSlash(m.Programs[runtime.GOOS+"/"+runtime.GOARCH]), ".")
	build.Dir = dir
	if b, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build in the new router package: %v\n%s", err, b)
	}
	in := &packages.Installer{Dir: t.TempDir(), Protocols: []int{protocol.Version}}
	staged, err := in.Fetch(context.Background(), packages.Request{AllowUnverified: true, Source: packages.Source{Kind: packages.SourceFolder, Path: dir}})
	if err != nil {
		t.Fatalf("core's install refuses the new router package: %v", err)
	}
	staged.Discard()
	for _, want := range []string{"pluxy ext dev .", "ask for the model auto", "claude-sonnet-5-5"} {
		if !strings.Contains(out, want) {
			t.Errorf("next steps lack %q:\n%s", want, out)
		}
	}
}
