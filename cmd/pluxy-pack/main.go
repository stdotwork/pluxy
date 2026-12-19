package main

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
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
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/internal/selfupdate"
	"github.com/stdotwork/pluxy/internal/uipiece"
)

const manifestFile = "pluxy-extension.json"

const usage = `pluxy-pack builds the release archives of the extensions in ./extensions and the registry
index that installs them. Run it from the repository root (the folder with go.mod).

usage: pluxy-pack -out <folder> [-platforms <goos>/<goarch>,...] [-extensions <name>,...] [-clients <programs>|build] [-core]
       pluxy-pack -out <folder> -dir <packages> [-platforms ...] [-extensions ...]
       pluxy-pack -out <folder> ... -sign-key <file.key>
       pluxy-pack -out <folder> -app-tools <programs> [-platforms ...] [-extensions ...]
       pluxy-pack -keygen <path>
       pluxy-pack -sign <index.json> -sign-key <file.key>
       pluxy-pack -sign-file <file> -sign-key <file.key>

For every extension and platform it builds the program, writes
<folder>/bundled/<publisher>-<name>-<version>-<goos>-<goarch>.tar.gz and lists every archive
in <folder>/bundled/index.json, a registry index of version 1. Start core with
-bundled <folder>/bundled/index.json (or put the bundled folder beside the pluxy program) to
read them. Core installs none of them until asked, and setup offers the ones marked so.

A package with no programs (one that only contributes data, such as themes) gets one archive for
every platform, <publisher>-<name>-<version>.tar.gz, listed under the platform "any".

With -dir it packs the packages in that folder, one package per subfolder, instead of
./extensions: each is built in its own folder (as its own module) and listed with the tier
"unverified", or "verified" when -sign-key is given. It needs no go.mod around it when no package
there has programs.

Every package lists the permissions its manifest asks for (its permissions and its ui.permissions)
and, when its manifest sets requires.core, the core version each release needs.

With -sign-key it names the key in the index (key_id), writes the index, and writes the signature
of exactly those bytes beside it as <folder>/bundled/index.json.sig. Without -sign-key it removes
an index.json.sig left there by an earlier run, which would no longer match.

-keygen <path> makes a key pair: <path>.key, the secret key (keep it private), and <path>.pub, the
public key. It refuses to overwrite either file, writes nothing else, and prints the key ID and the
public key line, which is what core is given to trust the key. The folder of <path> must exist.

-sign <index.json> signs an index you edited by hand, for example to add a revoked entry: it sets
key_id to the key's, rewrites the index in place (two-space indent) and writes <index.json>.sig.
It takes no other flag but -sign-key, and refuses an index that is not registry_version 1.

-sign-file <file> signs any file, such as a release's SHA256SUMS, and writes the signature of its
exact bytes beside it as <file>.sig, in the same layout. It changes nothing in the file and takes
no other flag but -sign-key.

With -clients it also packs every coding-tool add-on under ./coding-tools whose kind is "client",
for each platform a tool's manifest names among -platforms, from the program built beforehand at
<programs>/<goos>-<goarch>/<program file name>, into <folder>/bundled/ and <folder>/bundled/index.json
beside the extensions. With -clients build it builds those programs here instead, with cargo in
./coding-tools, and packs them for the platform this runs on; a released index is packed with
-clients <programs> from the programs built on each platform. It cannot be used with -dir or
-app-tools.

With -core it also builds core, ./cmd/pluxy, into <folder>/pluxy (<folder>/pluxy.exe when
targeting windows) with the digest of the index it just wrote stamped in, so core trusts the
packages beside it as the ones it comes with. Without -clients, -core also builds and packs the
coding-tool add-ons as with -clients build. It cannot be used with -dir or -app-tools.
-core-archive <version> also stamps that version into core (as -core-ldflags with buildinfo.Version
would) and writes <folder>/pluxy-<version>-<goos>-<goarch>.tar.gz: one folder of that name holding
core (pluxy), the bundled folder core was stamped with, and THIRD_PARTY_NOTICES.md. Its files are
sorted and carry no dates or owners, so the same inputs make the same archive. It is what
install.sh downloads. The version is X.Y.Z or X.Y.Z-suffix.
-core-platform names the platform to build core for (default: the single -platforms entry, or the
platform this runs on) and -core-ldflags gives it further linker flags, such as
-X github.com/stdotwork/pluxy/internal/buildinfo.Version=1.2.3.

With -app-tools it packs the desktop app's native tools under ./coding-tools instead, for each
platform a tool's manifest names among -platforms, from the program built beforehand at
<programs>/<goos>-<goarch>/<program file name>; it builds nothing. It writes the archives the
same way into <folder>/app-tools, and <folder>/app-tools/index.json, an index for the app's
device registries. The app installs a native tool only with a curated signature, which this
does not make.

flags:
`

func main() {
	os.Exit(execute(os.Args[1:], os.Stdout, os.Stderr))
}

func execute(args []string, stdout, stderr io.Writer) int {
	if err := run(args, stdout, stderr); err != nil {
		fmt.Fprintln(stderr, "pluxy-pack:", err)
		return 1
	}
	return 0
}

func run(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("pluxy-pack", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	out := flags.String("out", "", "output folder (required)")
	platformsFlag := flags.String("platforms", runtime.GOOS+"/"+runtime.GOARCH, "comma-separated GOOS/GOARCH platforms (default: the host platform)")
	extensionsFlag := flags.String("extensions", "", "comma-separated extension folder names to pack (default: all)")
	clientsFlag := flags.String("clients", "", "also pack coding-tool add-ons (kind client) under ./coding-tools into bundled/, from programs built in this folder as <folder>/<goos>-<goarch>/<program>, or from source with \"build\"")
	appToolsFlag := flags.String("app-tools", "", "pack the app's native tools from the programs built in this folder, as <folder>/<goos>-<goarch>/<program>")
	dirFlag := flags.String("dir", "", "pack the packages in this folder's subfolders instead of ./extensions (tier unverified, or verified with -sign-key)")
	coreFlag := flags.Bool("core", false, "also build ./cmd/pluxy into <folder>/pluxy with the bundled index's digest stamped in, and pack coding-tool add-ons unless -clients is given")
	corePlatformFlag := flags.String("core-platform", "", "with -core: the GOOS/GOARCH to build core for (default: the single -platforms entry, or the host platform)")
	coreArchiveFlag := flags.String("core-archive", "", "with -core: stamp this version into core and write <out>/pluxy-<version>-<goos>-<goarch>.tar.gz holding core, its bundled folder and the notices")
	coreLdflagsFlag := flags.String("core-ldflags", "", "with -core: further linker flags for core, such as -X .../buildinfo.Version=1.2.3")
	signKeyFlag := flags.String("sign-key", "", "the secret key file (made by -keygen) that signs the index")
	keygenFlag := flags.String("keygen", "", "make a key pair, <path>.key and <path>.pub, and print the key ID and public key")
	signFlag := flags.String("sign", "", "sign this existing registry index in place with -sign-key and write <index.json>.sig")
	signFileFlag := flags.String("sign-file", "", "sign this file's exact bytes with -sign-key and write <file>.sig, leaving the file as it is")
	flags.Usage = func() {
		fmt.Fprint(stderr, usage)
		flags.SetOutput(stderr)
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	given := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { given[f.Name] = true })
	switch {
	case *keygenFlag != "":
		if err := onlyFlags(given, "keygen"); err != nil {
			return err
		}
		return keygen(*keygenFlag, stdout)
	case *signFlag != "":
		if err := onlyFlags(given, "sign", "sign-key"); err != nil {
			return err
		}
		if *signKeyFlag == "" {
			return errors.New("-sign needs -sign-key")
		}
		return signIndexFile(*signFlag, *signKeyFlag, stdout)
	case *signFileFlag != "":
		if err := onlyFlags(given, "sign-file", "sign-key"); err != nil {
			return err
		}
		if *signKeyFlag == "" {
			return errors.New("-sign-file needs -sign-key")
		}
		return signFile(*signFileFlag, *signKeyFlag, stdout)
	}
	if *out == "" {
		flags.Usage()
		return errors.New("-out is required")
	}
	var secret []byte
	var keyID string
	if *signKeyFlag != "" {
		if *appToolsFlag != "" {
			return errors.New("-sign-key cannot be used with -app-tools")
		}
		var err error
		if secret, keyID, err = readSecretKey(*signKeyFlag); err != nil {
			return err
		}
	}
	platforms, err := parsePlatforms(*platformsFlag)
	if err != nil {
		return err
	}
	if *coreArchiveFlag != "" {
		if !*coreFlag {
			return errors.New("-core-archive needs -core")
		}
		if !selfupdate.ReleaseVersion(*coreArchiveFlag) {
			return fmt.Errorf("-core-archive %q is not a version like 1.2.3 or 1.2.3-rc.1", *coreArchiveFlag)
		}
	}
	corePlatform := ""
	if *coreFlag || *coreLdflagsFlag != "" || given["core-platform"] {
		if !*coreFlag {
			return errors.New("-core-platform and -core-ldflags need -core")
		}
		if given["core-platform"] {
			named, err := parsePlatforms(*corePlatformFlag)
			if err != nil {
				return fmt.Errorf("-core-platform: %w", err)
			}
			if len(named) != 1 {
				return errors.New("-core-platform names one platform")
			}
			corePlatform = named[0]
		} else if len(platforms) == 1 {
			corePlatform = platforms[0]
		} else {
			corePlatform = runtime.GOOS + "/" + runtime.GOARCH
		}
		if !slices.Contains(platforms, corePlatform) {
			return fmt.Errorf("-core-platform %s is not among -platforms (%s)", corePlatform, strings.Join(platforms, ","))
		}
	}
	var root string
	var extensions []extension
	if *dirFlag != "" {
		if *appToolsFlag != "" {
			return errors.New("-dir cannot be used with -app-tools")
		}
		if *clientsFlag != "" {
			return errors.New("-clients cannot be used with -dir")
		}
		if *coreFlag {
			return errors.New("-core cannot be used with -dir")
		}
		if extensions, err = readExtensions(*dirFlag, true); err != nil {
			return fmt.Errorf("-dir: %w", err)
		}
		if len(extensions) == 0 {
			return fmt.Errorf("no package with a %s under %s", manifestFile, *dirFlag)
		}
	} else {
		if root, err = moduleRoot(); err != nil {
			return err
		}
		if *appToolsFlag != "" {
			if *clientsFlag != "" {
				return errors.New("-clients cannot be used with -app-tools")
			}
			if *coreFlag {
				return errors.New("-core cannot be used with -app-tools")
			}
			return packAppTools(root, *out, *appToolsFlag, platforms, *extensionsFlag, stdout)
		}
		if extensions, err = loadExtensions(root); err != nil {
			return err
		}
	}
	clients := *clientsFlag
	if *coreFlag && clients == "" {
		clients = clientsFromSource
	}
	if clients == clientsFromSource {
		host := runtime.GOOS + "/" + runtime.GOARCH
		if len(platforms) != 1 || platforms[0] != host {
			return fmt.Errorf("-clients %s builds only for the host platform %s; pass -clients <programs> for %s", clientsFromSource, host, strings.Join(platforms, ","))
		}
	}
	extensions, err = selectExtensions(extensions, *extensionsFlag, "extension")
	if err != nil {
		return err
	}

	bundled := filepath.Join(*out, "bundled")
	if err := os.MkdirAll(bundled, 0o755); err != nil {
		return err
	}
	buildDir, err := os.MkdirTemp("", "pluxy-pack-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(buildDir)

	ix := registryIndex{RegistryVersion: packages.IndexVersion, KeyID: keyID, Packages: map[string]registryPackage{}}
	count := 0
	for _, ext := range extensions {
		if _, ok := ix.Packages[ext.manifest.ID]; ok {
			return fmt.Errorf("two extensions have the package ID %s", ext.manifest.ID)
		}
		release := registryRelease{Version: ext.manifest.Version, Protocol: slices.Clone(ext.manifest.Protocol), Requires: ext.requires(), Artifacts: map[string]indexArtifact{}}
		targets := platforms
		if !ext.runs() {
			targets = []string{anyPlatform}
		}
		for _, platform := range targets {
			var archive []byte
			if ext.runs() {
				program, ok := ext.manifest.Programs[platform]
				if !ok {
					return fmt.Errorf("%s has no program for %s in its manifest", ext.manifest.ID, platform)
				}
				goos, goarch, _ := strings.Cut(platform, "/")
				built := filepath.Join(buildDir, ext.name+"-"+goos+"-"+goarch)
				if err := ext.build(root, built, goos, goarch, stderr); err != nil {
					return err
				}
				if archive, err = ext.archive(program, built); err != nil {
					return err
				}
			} else if archive, err = ext.archive("", ""); err != nil {
				return err
			}
			name := archiveName(ext.manifest, platform)
			if err := os.WriteFile(filepath.Join(bundled, name), archive, 0o644); err != nil {
				return err
			}
			sum := sha256.Sum256(archive)
			release.Artifacts[platform] = indexArtifact{
				URL:    name,
				SHA256: hex.EncodeToString(sum[:]),
				Size:   int64(len(archive)),
			}
			count++
			fmt.Fprintf(stdout, "%s %s %s\n", ext.manifest.ID, ext.manifest.Version, platform)
		}
		ix.Packages[ext.manifest.ID] = ext.registryPackage(release, secret != nil)
	}
	if clients != "" {
		programs := clients
		if clients == clientsFromSource {
			if programs, err = buildClientPrograms(root, buildDir, platforms, stderr); err != nil {
				return err
			}
		}
		n, err := packClientTools(root, bundled, programs, platforms, secret != nil, &ix, stdout)
		if err != nil {
			return err
		}
		count += n
	}

	body, err := json.MarshalIndent(ix, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	indexPath := filepath.Join(bundled, "index.json")
	if err := os.WriteFile(indexPath, body, 0o644); err != nil {
		return err
	}
	if secret != nil {
		if err := writeSignature(indexPath, secret, body); err != nil {
			return err
		}
	} else if err := os.Remove(indexPath + packages.SignatureSuffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	sum := sha256.Sum256(body)
	fmt.Fprintf(stdout, "wrote %d archives and %s\n", count, indexPath)
	if *coreFlag {
		ldflags := *coreLdflagsFlag
		if *coreArchiveFlag != "" {
			ldflags = "-X " + buildinfoPackage + ".Version=" + *coreArchiveFlag + " " + ldflags
		}
		if err := buildCore(root, *out, corePlatform, hex.EncodeToString(sum[:]), ldflags, stdout, stderr); err != nil {
			return err
		}
		if *coreArchiveFlag != "" {
			return writeCoreArchive(root, *out, corePlatform, *coreArchiveFlag, stdout)
		}
	}
	return nil
}

func parsePlatforms(s string) ([]string, error) {
	var platforms []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		goos, goarch, ok := strings.Cut(p, "/")
		if !ok || goos == "" || goarch == "" || strings.Contains(goarch, "/") {
			return nil, fmt.Errorf("platform %q is not of the form GOOS/GOARCH", p)
		}
		if !slices.Contains(platforms, p) {
			platforms = append(platforms, p)
		}
	}
	if len(platforms) == 0 {
		return nil, errors.New("-platforms names no platform")
	}
	return platforms, nil
}

func moduleRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("run inside the pluxy checkout: no go.mod in this folder or its parents")
		}
		dir = parent
	}
}

type extension struct {
	name       string
	dir        string
	standalone bool
	manifest   manifest
	raw        []byte
	kinds      []string
	themes     []string

	permissions []string
	readsPrompt bool
	needsCore   string
	pieceSlots  []string
}

type manifest struct {
	ManifestVersion int               `json:"manifest_version"`
	ID              string            `json:"id"`
	Version         string            `json:"version"`
	Title           string            `json:"title"`
	Summary         string            `json:"summary"`
	Kind            string            `json:"kind"`
	Protocol        []int             `json:"protocol"`
	Programs        map[string]string `json:"programs"`
	UI              *struct {
		Version int    `json:"version"`
		Dir     string `json:"dir"`
	} `json:"ui,omitempty"`
}

const anyPlatform = "any"

func (e extension) runs() bool { return len(e.manifest.Programs) > 0 || len(e.manifest.Protocol) > 0 }

func loadExtensions(root string) ([]extension, error) {
	dir := filepath.Join(root, "extensions")
	extensions, err := readExtensions(dir, false)
	if err != nil {
		return nil, fmt.Errorf("extensions folder: %w", err)
	}
	if len(extensions) == 0 {
		return nil, fmt.Errorf("no extension with a %s under %s", manifestFile, dir)
	}
	return extensions, nil
}

func readExtensions(dir string, standalone bool) ([]extension, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var extensions []extension
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		extDir := filepath.Join(dir, entry.Name())
		raw, err := os.ReadFile(filepath.Join(extDir, manifestFile))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var m manifest
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, fmt.Errorf("%s: %w", entry.Name(), err)
		}
		if err := m.validate(); err != nil {
			return nil, fmt.Errorf("%s: %w", entry.Name(), err)
		}
		ext := extension{name: entry.Name(), dir: extDir, standalone: standalone, manifest: m, raw: raw, kinds: []string{cmp.Or(m.Kind, kindProvider)}}
		if m.ManifestVersion == 2 {
			hm, err := host.LoadManifest(filepath.Join(extDir, manifestFile))
			if err != nil {
				return nil, fmt.Errorf("%s: %w", entry.Name(), err)
			}
			if ext.themes, _, err = hm.Themes(); err != nil {
				return nil, fmt.Errorf("%s: %w", entry.Name(), err)
			}
			ext.kinds = hm.Kinds()
			ext.permissions = slices.Concat(hm.Permissions, hm.UIPermissions())
			ext.readsPrompt = hm.ReadsPrompt()
			ext.needsCore = hm.Requirements().Core
			ext.pieceSlots = pieceSlots(hm.Contributions().Pieces)
		}
		extensions = append(extensions, ext)
	}
	return extensions, nil
}

func (m *manifest) validate() error {
	if m.ManifestVersion != 0 && m.ManifestVersion != 2 {
		return fmt.Errorf("manifest_version %d is not supported (pluxy-pack packs 0 and 2)", m.ManifestVersion)
	}
	if !host.ValidID(m.ID) {
		return fmt.Errorf("id %q is not of the form publisher/name", m.ID)
	}
	if !host.ValidVersion(m.Version) {
		return fmt.Errorf("version %q is not 1 to 64 letters, digits, '.', '+', '_' and '-' starting with a letter or digit", m.Version)
	}
	if len(m.Protocol) == 0 && (m.ManifestVersion == 0 || len(m.Programs) > 0) {
		return errors.New("protocol must list at least one version")
	}
	if err := checkDescription(m.Title, m.Summary); err != nil {
		return err
	}
	if m.Kind != "" && m.Kind != kindProvider {
		return fmt.Errorf("kind %q: an extension core runs is a %s", m.Kind, kindProvider)
	}
	for platform, program := range m.Programs {
		if program == "" || !filepath.IsLocal(filepath.FromSlash(program)) || strings.Contains(program, `\`) {
			return fmt.Errorf("program for %s must be a path inside the package folder", platform)
		}
	}
	if m.UI != nil && m.UI.Dir != "" {
		if !filepath.IsLocal(filepath.FromSlash(m.UI.Dir)) || strings.Contains(m.UI.Dir, `\`) {
			return errors.New("ui.dir must be a folder inside the package folder")
		}
	}
	return nil
}

func selectExtensions(extensions []extension, list, kind string) ([]extension, error) {
	var names []string
	for _, name := range strings.Split(list, ",") {
		if name = strings.TrimSpace(name); name != "" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return extensions, nil
	}
	var chosen []extension
	for _, ext := range extensions {
		if slices.Contains(names, ext.name) || slices.Contains(names, ext.manifest.ID) {
			chosen = append(chosen, ext)
		}
	}
	var unknown []string
	for _, name := range names {
		if !slices.ContainsFunc(extensions, func(ext extension) bool {
			return ext.name == name || ext.manifest.ID == name
		}) {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		known := make([]string, 0, len(extensions))
		for _, ext := range extensions {
			known = append(known, ext.name+" ("+ext.manifest.ID+")")
		}
		return nil, fmt.Errorf("-extensions: no %s is named %s; the %ss are: %s", kind, strings.Join(unknown, ", "), kind, strings.Join(known, ", "))
	}
	return chosen, nil
}

func archiveName(m manifest, platform string) string {
	name := strings.ReplaceAll(m.ID, "/", "-")
	if platform == anyPlatform {
		return fmt.Sprintf("%s-%s.tar.gz", name, m.Version)
	}
	goos, goarch, _ := strings.Cut(platform, "/")
	return fmt.Sprintf("%s-%s-%s-%s.tar.gz", name, m.Version, goos, goarch)
}

func (e extension) build(root, out, goos, goarch string, stderr io.Writer) error {
	if e.standalone {
		return buildProgram(e.dir, ".", out, goos, goarch, stderr)
	}
	return buildProgram(root, "./extensions/"+e.name, out, goos, goarch, stderr)
}

func buildProgram(dir, pkg, out, goos, goarch string, stderr io.Writer) error {
	cmd := exec.Command("go", "build", "-buildvcs=false", "-trimpath", "-ldflags", "-s -w", "-o", out, pkg)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0")
	cmd.Stdout, cmd.Stderr = stderr, stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("building %s for %s/%s: %w", pkg, goos, goarch, err)
	}
	return nil
}

const buildinfoPackage = "github.com/stdotwork/pluxy/internal/buildinfo"

func buildCore(root, out, platform, digest, extra string, stdout, stderr io.Writer) error {
	goos, goarch, _ := strings.Cut(platform, "/")
	name := "pluxy"
	if goos == "windows" {
		name += ".exe"
	}
	path := filepath.Join(out, name)
	ldflags := []string{"-s", "-w"}
	if extra = strings.TrimSpace(extra); extra != "" {
		ldflags = append(ldflags, extra)
	}
	ldflags = append(ldflags, "-X "+buildinfoPackage+".BundledIndex="+digest)
	cmd := exec.Command("go", "build", "-buildvcs=false", "-trimpath", "-ldflags", strings.Join(ldflags, " "), "-o", path, "./cmd/pluxy")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0")
	cmd.Stdout, cmd.Stderr = stderr, stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("building ./cmd/pluxy for %s: %w", platform, err)
	}
	fmt.Fprintf(stdout, "built %s\n", path)
	return nil
}

func (e extension) archive(programName, programPath string) ([]byte, error) {
	var entries []archiveEntry
	if programName != "" {
		program, err := os.ReadFile(programPath)
		if err != nil {
			return nil, err
		}
		entries = append(entries, archiveEntry{name: programName, mode: 0o755, body: program})
	}
	ui, err := e.uiFiles()
	if err != nil {
		return nil, err
	}
	entries = append(entries, ui...)
	for _, name := range e.themes {
		body, err := os.ReadFile(filepath.Join(e.dir, filepath.FromSlash(name)))
		if err != nil {
			return nil, err
		}
		entries = append(entries, archiveEntry{name: name, mode: 0o644, body: body})
	}
	slices.SortFunc(entries, func(a, b archiveEntry) int { return strings.Compare(a.name, b.name) })
	entries = append([]archiveEntry{{name: manifestFile, mode: 0o644, body: e.raw}}, entries...)

	seen := map[string]bool{}
	for _, entry := range entries {
		if seen[entry.name] {
			return nil, fmt.Errorf("%s: the archive would hold %s twice", e.manifest.ID, entry.name)
		}
		seen[entry.name] = true
		if !filepath.IsLocal(filepath.FromSlash(entry.name)) || strings.Contains(entry.name, `\`) {
			return nil, fmt.Errorf("%s: the archive entry %q leaves the package folder", e.manifest.ID, entry.name)
		}
	}

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	gz.ModTime = time.Unix(0, 0)
	tw := tar.NewWriter(gz)
	for _, entry := range entries {
		header := &tar.Header{
			Name:     entry.name,
			Mode:     entry.mode,
			Size:     int64(len(entry.body)),
			Typeflag: tar.TypeReg,
			ModTime:  time.Unix(0, 0),
		}
		if err := tw.WriteHeader(header); err != nil {
			return nil, err
		}
		if _, err := tw.Write(entry.body); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type archiveEntry struct {
	name string
	mode int64
	body []byte
}

func (e extension) uiFiles() ([]archiveEntry, error) {
	if e.manifest.UI == nil || e.manifest.UI.Dir == "" {
		return nil, nil
	}
	root := filepath.Join(e.dir, filepath.FromSlash(e.manifest.UI.Dir))
	var entries []archiveEntry
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s: the ui folder may hold only regular files and folders; %s is not one", e.manifest.ID, p)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		body, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		mode := int64(0o644)
		if info.Mode().Perm()&0o111 != 0 {
			mode = 0o755
		}
		entries = append(entries, archiveEntry{name: path.Join(e.manifest.UI.Dir, filepath.ToSlash(rel)), mode: mode, body: body})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return entries, nil
}

type index struct {
	RegistryVersion int                     `json:"registry_version"`
	Packages        map[string]indexPackage `json:"packages"`
}

type indexPackage struct {
	Title    string         `json:"title,omitempty"`
	Summary  string         `json:"summary,omitempty"`
	Kind     string         `json:"kind,omitempty"`
	Kinds    []string       `json:"kinds,omitempty"`
	Tier     string         `json:"tier"`
	Releases []indexRelease `json:"releases"`
}

const (
	kindProvider = "provider"
	kindClient   = "client"
)

func tier(id string) string {
	if slices.Contains(packages.SetupPickOrder, id) {
		return "pick"
	}
	return "verified"
}

func (e extension) registryTier(signed bool) string {
	if e.standalone && !signed {
		return packages.TierUnverified
	}
	return packages.TierVerified
}

func pieceSlots(decls []uipiece.Decl) []string {
	var slots []string
	for _, d := range decls {
		if d.Slot != uipiece.SlotExtensionDetail && !slices.Contains(slots, d.Slot) {
			slots = append(slots, d.Slot)
		}
	}
	slices.Sort(slots)
	return slots
}

func (e extension) suggest() []string {
	if !e.standalone && slices.Contains(packages.SetupPickOrder, e.manifest.ID) {
		return []string{packages.SuggestSetup}
	}
	return nil
}

func (e extension) requires() *packages.Requires {
	if e.needsCore == "" {
		return nil
	}
	return &packages.Requires{Core: e.needsCore}
}

func (e extension) registryPackage(release registryRelease, signed bool) registryPackage {
	permissions := []string{}
	for _, p := range e.permissions {
		if !slices.Contains(permissions, p) {
			permissions = append(permissions, p)
		}
	}
	return registryPackage{Title: e.manifest.Title, Summary: e.manifest.Summary, Kind: e.kinds[0], Kinds: slices.Clone(e.kinds), Tier: e.registryTier(signed),
		Suggest: e.suggest(), Slots: slices.Clone(e.pieceSlots), Permissions: permissions, ReadsPrompt: e.readsPrompt, Releases: []registryRelease{release}}
}

func checkDescription(title, summary string) error {
	for _, f := range []struct {
		name, value string
		max         int
	}{{"title", title, 80}, {"summary", summary, 300}} {
		if f.value == "" || utf8.RuneCountInString(f.value) > f.max || strings.ContainsFunc(f.value, unicode.IsControl) {
			return fmt.Errorf("%s must be set: one line of at most %d characters that says what the package is", f.name, f.max)
		}
	}
	return nil
}

type registryIndex struct {
	RegistryVersion int                        `json:"registry_version"`
	KeyID           string                     `json:"key_id,omitempty"`
	Packages        map[string]registryPackage `json:"packages"`
}

type registryPackage struct {
	Title       string            `json:"title,omitempty"`
	Summary     string            `json:"summary,omitempty"`
	Kind        string            `json:"kind,omitempty"`
	Kinds       []string          `json:"kinds,omitempty"`
	Tier        string            `json:"tier"`
	Suggest     []string          `json:"suggest,omitempty"`
	Slots       []string          `json:"slots,omitempty"`
	Permissions []string          `json:"permissions"`
	ReadsPrompt bool              `json:"reads_prompt,omitempty"`
	Releases    []registryRelease `json:"releases"`
}

type registryRelease struct {
	Version   string                   `json:"version"`
	Protocol  []int                    `json:"protocol,omitempty"`
	Requires  *packages.Requires       `json:"requires,omitempty"`
	Artifacts map[string]indexArtifact `json:"artifacts"`
}

type indexRelease struct {
	Version   string                   `json:"version"`
	Protocol  []int                    `json:"protocol,omitempty"`
	Artifacts map[string]indexArtifact `json:"artifacts"`
}

type indexArtifact struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}
