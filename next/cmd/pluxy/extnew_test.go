package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/host"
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
		{[]string{filepath.Join(full, "x"), "--kind", "hook"}, "--kind must be one of: provider, theme"},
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

func TestNewProviderBuildsAndPassesTheConformanceKit(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a Go module and runs the conformance kit")
	}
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
	cmd := exec.Command("go", "vet", "./...")
	cmd.Dir = dir
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go vet in the new provider: %v\n%s", err, b)
	}
	cmd = exec.Command("go", "test", "-count=1", "./...")
	cmd.Dir = dir
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go test in the new provider: %v\n%s", err, b)
	}
	cmd = exec.Command("gofmt", "-l", ".")
	cmd.Dir = dir
	if b, err := cmd.CombinedOutput(); err != nil || len(b) > 0 {
		t.Fatalf("gofmt -l in the new provider: %v %s", err, b)
	}
}
