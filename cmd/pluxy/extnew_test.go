package main

import (
	"bytes"
	"context"
	"encoding/json"
	"go/format"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/internal/buildinfo"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/sdk/protocol"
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

func TestSDKVersionUsesGoModuleMetadata(t *testing.T) {
	const afterTag = "v0.4.2-0.20261130190405-c88613930aa0"
	for _, c := range []struct{ stamp, main, want string }{
		{"v0.4.1", "(devel)", "v0.4.1"},
		{"v1.0.0-beta.2", "v0.4.1", "v1.0.0-beta.2"},
		{afterTag, "(devel)", afterTag},
		{"", "v0.4.1", "v0.4.1"},
		{"", "v1.0.0-beta.2", "v1.0.0-beta.2"},
		{"", afterTag + "+dirty", afterTag},
		{"", "(devel)", ""},
		{"0.4.1", "v0.4.1", ""},
		{"v1.0.0-beta.02", "", ""},
		{"v2.0.0", "", ""},
	} {
		info := &debug.BuildInfo{Main: debug.Module{Path: sdkModule, Version: c.main}}
		if got := sdkVersion(c.stamp, info); got != c.want {
			t.Errorf("stamp %q, main %q: got %q, want %q", c.stamp, c.main, got, c.want)
		}
	}
	other := &debug.BuildInfo{Main: debug.Module{Path: "example.org/other", Version: "v1.0.0"}}
	if sdkVersion("", nil) != "" || sdkVersion("", other) != "" {
		t.Error("used a missing or unrelated module")
	}
}

func TestExtNewKeepsTheSDKVersionWithoutGo(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	old, commit, date := buildinfo.ModuleVersion, buildinfo.Commit, buildinfo.Date
	t.Cleanup(func() { buildinfo.ModuleVersion, buildinfo.Commit, buildinfo.Date = old, commit, date })
	buildinfo.ModuleVersion = "v0.4.2-0.20261130190405-c88613930aa0"
	buildinfo.Commit, buildinfo.Date = "c88613930aa0b1c2", "2026-12-02T10:00:00Z"
	dir := filepath.Join(t.TempDir(), "echo")
	out, errOut := newPackageIn(t, dir, "--kind", "command", "--json")
	var result newResult
	if err := json.Unmarshal([]byte(out), &result); err != nil || len(result.Warnings) == 0 || errOut != "" {
		t.Fatalf("expected a tidy warning: %s %s", out, errOut)
	}
	mod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	want := "require " + sdkModule + " " + buildinfo.ModuleVersion + "\n"
	if err != nil || !strings.Contains(string(mod), want) || bytes.Contains(mod, []byte("replace")) {
		t.Fatalf("go.mod: %s %v", mod, err)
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
	if want := "what the package adds: provider, theme, rules, hook, router, command, card"; !strings.Contains(out.String()+errOut.String(), want) {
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
		{[]string{filepath.Join(full, "x"), "--kind", "widget"}, "--kind must be one of: provider, theme, rules, hook, router, command, card"},
		{[]string{filepath.Join(full, "y"), "--kind", "theme", "--id", "Acme Themes"}, "is not a package ID"},
		{[]string{filepath.Join(full, "z"), "--kind", "provider", "--sdk", full}, "is not the root of a pluxy checkout"},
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

func TestExtNewTakesAnSDKFolderWithCRLFLineEndings(t *testing.T) {
	sdk := t.TempDir()
	if err := os.WriteFile(filepath.Join(sdk, "go.mod"), []byte("module "+sdkModule+"\r\n\r\ngo 1.26\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "crlf-provider")
	var out, errOut bytes.Buffer
	if code := runCLI([]string{"ext", "new", dir, "--kind", "provider", "--sdk", sdk}, &out, &errOut, func(string) string { return "" }); code != exitOK {
		t.Fatalf("ext new --sdk with a CRLF go.mod: exit %d %s", code, errOut.String())
	}
	if mod, err := os.ReadFile(filepath.Join(dir, "go.mod")); err != nil || !strings.Contains(string(mod), "replace "+sdkModule+" => ") {
		t.Errorf("the new package's go.mod does not build against the --sdk folder: %s %v", mod, err)
	}
}

func goModuleEnv(t *testing.T) string {
	t.Helper()
	root := repoRoot(t)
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
	return root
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
	sdk := goModuleEnv(t)
	dir := filepath.Join(t.TempDir(), "my-provider")
	out, errOut := newPackageIn(t, dir, "--kind", "provider", "--sdk", sdk, "--id", "acme/echo")
	m, err := host.LoadManifest(filepath.Join(dir, host.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "acme/echo" || m.ManifestVersion != 2 || strings.Join(m.Kinds(), ",") != "provider" || m.Programs["linux/amd64"] != "bin/echo" || m.Programs["windows/amd64"] != "bin/echo.exe" {
		t.Fatalf("manifest = %+v", m)
	}
	mod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil || !strings.Contains(string(mod), "replace github.com/stdotwork/pluxy => "+sdk) {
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
	sdk := goModuleEnv(t)
	dir := filepath.Join(t.TempDir(), "Word Stop")
	out, errOut := newPackageIn(t, dir, "--kind", "hook", "--sdk", sdk)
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
	if err != nil || !strings.Contains(string(mod), "replace github.com/stdotwork/pluxy => "+sdk) {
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
	sdk := goModuleEnv(t)
	dir := filepath.Join(t.TempDir(), "Quiet Router")
	out, errOut := newPackageIn(t, dir, "--kind", "router", "--sdk", sdk)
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

func TestCommandNameFollowsTheCommandNameRule(t *testing.T) {
	rule := regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)
	for name, want := range map[string]string{
		"quiet-command":                "quiet-command",
		"acme.tools":                   "acme-tools",
		"2fa":                          "run-2fa",
		"---":                          "run",
		"-x-":                          "x",
		"Ünï":                          "n",
		strings.Repeat("a", 80):        strings.Repeat("a", 64),
		strings.Repeat("a", 63) + "-b": strings.Repeat("a", 63),
	} {
		got := commandName(name)
		if got != want || !rule.MatchString(got) || strings.HasSuffix(got, "-") {
			t.Errorf("commandName(%q) = %q, want %q (a valid command name)", name, got, want)
		}
	}
}

func TestNewCommandPackageWritesItsFiles(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go mod tidy")
	}
	sdk := goModuleEnv(t)
	dir := filepath.Join(t.TempDir(), "Quiet Command")
	out, _ := newPackageIn(t, dir, "--kind", "command", "--sdk", sdk)
	for _, name := range []string{"go.mod", "main.go", "main_test.go", host.ManifestFile, ".gitignore"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("the new command package lacks %s: %v", name, err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, host.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		ID, Summary string
		Programs    map[string]string
		Contributes struct {
			Commands []struct{ Name, Summary, Usage string }
		}
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("the manifest is not JSON: %v\n%s", err, raw)
	}
	cmds := m.Contributes.Commands
	if m.ID != "local/quiet-command" || len(cmds) != 1 || cmds[0].Name != "quiet-command" || cmds[0].Summary == "" || cmds[0].Usage != "[--json] [name...]" ||
		m.Programs["linux/amd64"] != "bin/quiet-command" || m.Programs["windows/arm64"] != "bin/quiet-command.exe" || !strings.Contains(m.Summary, "quiet-command") {
		t.Errorf("manifest = %+v", m)
	}
	for _, name := range []string{"main.go", "main_test.go"} {
		src, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if formatted, err := format.Source(src); err != nil || !bytes.Equal(formatted, src) {
			t.Errorf("%s is not gofmt-clean: %v", name, err)
		}
		if strings.Contains(string(src), "//") {
			t.Errorf("%s has a comment", name)
		}
	}
	main, _ := os.ReadFile(filepath.Join(dir, "main.go"))
	for _, want := range []string{`const commandName = "quiet-command"`, "Commands: map[string]sdk.CommandHandler{commandName: greet}", "sdk.Exit(2)", `"json"`} {
		if !strings.Contains(string(main), want) {
			t.Errorf("main.go lacks %q", want)
		}
	}
	for _, want := range []string{"pluxy ext dev .", "run pluxy quiet-command, or pluxy quiet-command --json", "pluxy ext commands lists it", "pluxy ext run local/quiet-command quiet-command"} {
		if !strings.Contains(out, want) {
			t.Errorf("next steps lack %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "one of pluxy's own commands") {
		t.Errorf("next steps warn about a name that is free:\n%s", out)
	}
	hidden, _ := newPackageIn(t, filepath.Join(t.TempDir(), "status"), "--kind", "command", "--sdk", sdk, "--id", "acme/status")
	if strings.Contains(hidden, "run pluxy status") || strings.Contains(hidden, "pluxy status Ada") {
		t.Errorf("next steps invoke the built-in command:\n%s", hidden)
	}
	if want := "pluxy status is one of pluxy's own commands, so the command is run with pluxy ext run acme/status status."; !strings.Contains(hidden, want) {
		t.Errorf("next steps lack %q:\n%s", want, hidden)
	}
}

func TestNewCommandPackageBuildsPassesItsTestsAndCoresInstallChecks(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a Go module")
	}
	sdk := goModuleEnv(t)
	dir := filepath.Join(t.TempDir(), "Quiet Command")
	newPackageIn(t, dir, "--kind", "command", "--sdk", sdk)
	m, err := host.LoadManifest(filepath.Join(dir, host.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "local/quiet-command" || m.Version != "0.1.0" || m.ManifestVersion != 2 || !m.Runs() || strings.Join(m.Kinds(), ",") != "command" ||
		m.Programs["linux/amd64"] != "bin/quiet-command" || m.Programs["windows/arm64"] != "bin/quiet-command.exe" {
		t.Fatalf("manifest = %+v, kinds %v", m, m.Kinds())
	}
	checkGoPackage(t, dir)
	build := exec.Command("go", "build", "-o", filepath.FromSlash(m.Programs[runtime.GOOS+"/"+runtime.GOARCH]), ".")
	build.Dir = dir
	if b, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build in the new command package: %v\n%s", err, b)
	}
	in := &packages.Installer{Dir: t.TempDir(), Protocols: []int{protocol.Version}}
	staged, err := in.Fetch(context.Background(), packages.Request{AllowUnverified: true, Source: packages.Source{Kind: packages.SourceFolder, Path: dir}})
	if err != nil {
		t.Fatalf("core's install refuses the new command package: %v", err)
	}
	staged.Discard()
}

func TestNewCardQueriesUsageInItsOwnTest(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a Go module")
	}
	dir := filepath.Join(t.TempDir(), "Recent failures")
	out, _ := newPackageIn(t, dir, "--kind", "card", "--sdk", goModuleEnv(t))
	if !strings.Contains(out, "Open Home to see Recent failures") {
		t.Fatal(out)
	}
	checkGoPackage(t, dir)
}

func TestNewCardKeepsTheLocalSDKWhenGoIsMissing(t *testing.T) {
	root := repoRoot(t)
	t.Setenv("PATH", t.TempDir())
	_, warning := newPackageIn(t, t.TempDir(), "--kind", "card", "--sdk", root)
	if !strings.Contains(warning, "go mod tidy") || strings.Contains(warning, "--sdk") || strings.Contains(warning, "remove") {
		t.Fatal(warning)
	}
}
