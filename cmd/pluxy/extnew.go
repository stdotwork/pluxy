package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"text/template"

	"github.com/stdotwork/pluxy/internal/buildinfo"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/internal/selfupdate"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

//go:embed newpackage
var newPackageFiles embed.FS

const (
	sdkModule   = "github.com/stdotwork/pluxy"
	goModuleDir = "gomodule"
)

type newKind struct {
	name     string
	goModule bool
	next     func(p newPackage) []string
}

var newKinds = []newKind{
	{name: host.KindProvider, goModule: true, next: func(p newPackage) []string {
		return []string{
			fmt.Sprintf("To send it requests, give it an account in core's config, \"extensions\": {%q: {\"accounts\": [{\"id\": %q}]}}, and ask for the model %s.", p.ID, p.Name, p.Model),
			"go test runs pluxy's conformance kit on it.",
		}
	}},
	{name: host.KindTheme, next: func(p newPackage) []string {
		return []string{fmt.Sprintf("Then pluxy theme set %s/%s uses its theme.", p.ID, p.Theme)}
	}},
	{name: host.KindRules, next: func(p newPackage) []string {
		return []string{
			"Then send a request whose text holds -----BEGIN PRIVATE KEY-----: core refuses it with status 400.",
			fmt.Sprintf("pluxy status lists each rule of %s with how often it ran and matched.", p.ID),
		}
	}},
	{name: host.KindHook, goModule: true, next: func(p newPackage) []string {
		return []string{
			fmt.Sprintf("Then send a request whose last message holds the word %s: core refuses it with status 403.", p.Word),
			fmt.Sprintf("pluxy status lists the hook of %s with its calls, refusals and timeouts.", p.ID),
			"go test runs pluxy's conformance kit on it and tries the handler.",
		}
	}},
	{name: "router", goModule: true, next: func(p newPackage) []string {
		return []string{
			"Then ask for the model auto: core sends the request to the model named in the package's settings, claude-sonnet-5-5 until you change it.",
			"To pick accounts with its strategy: pluxy settings set routing.strategy=" + p.ID + "/least-busy (pluxy strategy list shows it, pluxy status shows its calls).",
			"go test runs pluxy's conformance kit on it and tries both routers.",
		}
	}},
	{name: "command", goModule: true, next: func(p newPackage) []string {
		lines := []string{
			fmt.Sprintf("Then, in another terminal, run pluxy %s, or pluxy %s --json, or pluxy %s Ada: core runs the package's program and pluxy prints what it writes.", p.Command, p.Command, p.Command),
			"pluxy ext commands lists it, and pluxy ext run " + p.ID + " " + p.Command + " runs it by its package.",
			"go test tries the handler.",
		}
		if isBuiltinWord(p.Command) {
			lines[0] = fmt.Sprintf("pluxy %s is one of pluxy's own commands, so the command is run with pluxy ext run %s %s.", p.Command, p.ID, p.Command)
			lines[1] = "pluxy ext commands lists it."
		}
		return lines
	}},
	{name: "card", goModule: true, next: func(p newPackage) []string {
		return []string{
			"Open Home to see " + p.Title + ", or run pluxy pieces home.card in another terminal.",
			"go test checks the card against two failed requests in a fake core.",
		}
	}},
}

func commandName(name string) string {
	n := strings.Trim(notInID.ReplaceAllString(strings.ReplaceAll(name, ".", "-"), "-"), "-")
	if n == "" || n[0] < 'a' || n[0] > 'z' {
		n = "run-" + n
	}
	if len(n) > 64 {
		n = n[:64]
	}
	return strings.TrimRight(n, "-")
}

func newKindNames() []string {
	names := make([]string, len(newKinds))
	for i, k := range newKinds {
		names[i] = k.name
	}
	return names
}

type newPackage struct {
	ID, Name, Title, Summary string
	Model, Reply, Word       string
	Theme, ThemeID, Command  string
	Protocol                 int
	Programs                 string
	Module, GoVersion        string
	SDKVersion, Replace      string
}

var notInID = regexp.MustCompile(`[^a-z0-9.-]+`)

func defaultPackageID(dir string) string {
	name := notInID.ReplaceAllString(strings.ToLower(filepath.Base(dir)), "-")
	name = strings.TrimLeft(name, ".-")
	if name == "" {
		name = "package"
	}
	return "local/" + name
}

func runExtNew(x *invocation) error {
	i := slices.IndexFunc(newKinds, func(k newKind) bool { return k.name == x.opts.kind })
	if i < 0 {
		return usageError{fmt.Sprintf("--kind must be one of: %s", strings.Join(newKindNames(), ", "))}
	}
	kind := newKinds[i]
	dir := x.args[0]
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if entries, err := os.ReadDir(abs); err == nil && len(entries) > 0 {
		return usageError{fmt.Sprintf("%s is not empty: pluxy ext new writes only into a new or empty folder", dir)}
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	id := x.opts.id
	if id == "" {
		id = defaultPackageID(abs)
	} else if !host.ValidID(id) {
		return usageError{fmt.Sprintf("--id %q is not a package ID: write publisher/name in lower-case letters, digits, '-' and '.'", id)}
	}
	p := packageData(id)
	if kind.goModule {
		if err := p.useSDK(x.opts.sdk); err != nil {
			return err
		}
	}
	if err := writePackage(kind, p, abs); err != nil {
		return err
	}
	if !x.json {
		x.printf("Wrote the %s package %s into %s.\n", kind.name, p.ID, dir)
	}
	var warnings []string
	if kind.goModule {
		if err := tidy(x.ctx, abs); err != nil {
			retry := fmt.Sprintf("keep the files in %s. Run go mod tidy there once Go and the dependencies are available.", dir)
			if x.opts.sdk == "" {
				retry += " To use a local pluxy checkout, first run go mod edit -replace " + sdkModule + "=/absolute/path/to/pluxy in that folder."
			}
			warnings = []string{err.Error(), retry}
			if !x.json {
				x.eprintf("pluxy: %s\npluxy: %s\n", warnings[0], warnings[1])
			}
		}
	}
	if x.json {
		b, err := json.Marshal(newResult{ID: p.ID, Kind: kind.name, Folder: abs,
			Next: append([]string{"pluxy ext dev " + quoteArg(abs)}, kind.next(p)...), Warnings: warnings})
		if err != nil {
			return err
		}
		x.printf("%s\n", b)
		return nil
	}
	x.printf("Next, with core running on this computer (pluxy serve starts it):\n  cd %s\n  pluxy ext dev .\n", quoteArg(dir))
	for _, line := range kind.next(p) {
		x.printf("%s\n", line)
	}
	return nil
}

type newResult struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	Folder   string   `json:"folder"`
	Next     []string `json:"next"`
	Warnings []string `json:"warnings,omitempty"`
}

func packageData(id string) newPackage {
	publisher, name, _ := strings.Cut(id, "/")
	theme := strings.Trim(notInID.ReplaceAllString(strings.ReplaceAll(name, ".", "-"), "-"), "-")
	if theme == "" {
		theme = "theme"
	}
	title := strings.ToUpper(name[:1]) + strings.ReplaceAll(name[1:], "-", " ")
	p := newPackage{ID: id, Name: name, Title: title, Theme: theme, ThemeID: publisher + "/" + theme, Command: commandName(name),
		Model: name + "-model", Reply: "Hello from " + id + ".", Word: "stopword", Protocol: protocol.Version, Module: id, GoVersion: goVersion()}
	p.Summary = fmt.Sprintf("Answers %s with a fixed reply.", p.Model)
	programs := map[string]string{}
	for _, platform := range append([]string{runtime.GOOS + "/" + runtime.GOARCH}, "linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64", "windows/arm64") {
		prog := "bin/" + name
		if strings.HasPrefix(platform, "windows/") {
			prog += ".exe"
		}
		programs[platform] = prog
	}
	b, _ := json.MarshalIndent(programs, "  ", "  ")
	p.Programs = string(b)
	return p
}

func goVersion() string {
	v := strings.TrimPrefix(runtime.Version(), "go")
	if i := strings.IndexAny(v, " -"); i >= 0 {
		v = v[:i]
	}
	if !regexp.MustCompile(`^1\.\d+(\.\d+)?$`).MatchString(v) {
		return "1.26"
	}
	return v
}

func (p *newPackage) useSDK(sdk string) error {
	if sdk == "" {
		info, _ := debug.ReadBuildInfo()
		p.SDKVersion = sdkVersion(buildinfo.ModuleVersion, info)
		if p.SDKVersion == "" {
			return usageError{"this pluxy does not know its Go module version: pass --sdk <pluxy's checkout root>"}
		}
		return nil
	}
	abs, err := filepath.Abs(sdk)
	if err != nil {
		return err
	}
	b, err := private.ReadFile(filepath.Join(abs, "go.mod"))
	first, _, _ := bytes.Cut(bytes.TrimSpace(b), []byte("\n"))
	if err != nil || string(bytes.TrimSpace(first)) != "module "+sdkModule {
		return usageError{fmt.Sprintf("--sdk %s is not the root of a pluxy checkout: it has no go.mod for %s", sdk, sdkModule)}
	}
	p.SDKVersion = "v0.0.0-00010101000000-000000000000"
	p.Replace = abs
	if strings.ContainsAny(abs, " \t\"\\") {
		p.Replace = strconv.Quote(abs)
	}
	return nil
}

func sdkVersion(v string, info *debug.BuildInfo) string {
	if v == "" && info != nil && info.Main.Path == sdkModule {
		v = strings.TrimSuffix(info.Main.Version, "+dirty")
	}
	if !strings.HasPrefix(v, "v0.") && !strings.HasPrefix(v, "v1.") {
		return ""
	}
	if !selfupdate.ReleaseVersion(v[1:]) {
		return ""
	}
	return v
}

func writePackage(kind newKind, p newPackage, dir string) error {
	roots := []string{kind.name}
	if kind.goModule {
		roots = append(roots, goModuleDir)
	}
	for _, root := range roots {
		if err := writeTree(path.Join("newpackage", root), p, dir); err != nil {
			return err
		}
	}
	return nil
}

func writeTree(root string, p newPackage, dir string) error {
	funcs := template.FuncMap{"json": func(s string) (string, error) {
		b, err := json.Marshal(s)
		return string(b), err
	}}
	return fs.WalkDir(newPackageFiles, root, func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel := strings.TrimSuffix(strings.TrimPrefix(name, root+"/"), ".tmpl")
		rel = strings.ReplaceAll(rel, "THEME", p.Theme)
		if rel == "gitignore" {
			rel = ".gitignore"
		}
		src, err := newPackageFiles.ReadFile(name)
		if err != nil {
			return err
		}
		t, err := template.New(rel).Funcs(funcs).Option("missingkey=error").Parse(string(src))
		if err != nil {
			return err
		}
		var out bytes.Buffer
		if err := t.Execute(&out, p); err != nil {
			return err
		}
		dst := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return private.WritePath(dst, out.Bytes(), private.WriteOptions{Mode: 0o644})
	})
}

func tidy(ctx context.Context, dir string) error {
	if _, err := exec.LookPath("go"); err != nil {
		return errors.New("go is not on PATH, so the package's go.sum was not written")
	}
	cmd := exec.CommandContext(ctx, "go", "mod", "tidy")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("go mod tidy failed: %v\n%s", err, bytes.TrimSpace(out))
	}
	return nil
}
