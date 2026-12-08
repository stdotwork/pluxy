package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/packages"
)

const (
	storeTrustedName       = "test"
	storeRegistry          = "test"
	storeCommunityRegistry = "community"
	storeGitFileEnv        = "PLUXY_TEST_GIT_FILE=1"
)

var storeBundled = []string{"secret-guard", "quota-alerts", "cache-keeper"}

type storeSources struct {
	Folder string `json:"folder"`
	File   string `json:"file"`
	Git    string `json:"git"`
}

type storeSetup struct {
	trusted    packages.KeyPair
	registries []map[string]string
	sources    storeSources
}

type storeInstall struct {
	registry, id, version string
	unverified            bool
}

var storeInstalls = []storeInstall{
	{registry: storeRegistry, id: "acme/sunset-themes", version: "1.0.0"},
	{registry: storeCommunityRegistry, id: "jo/count", unverified: true},
}

type storePackage struct {
	id, title, summary string
	versions           []string
	example            string
	manifest           map[string]any
	themes             func(version string) map[string]string
	categories         []string
	slots              []string
	permissions        []string
}

type archiveFile struct {
	name string
	mode int64
	body []byte
}

func theme(id, name, appearance string, tokens map[string]string) string {
	b, err := json.Marshal(map[string]any{"theme_version": 0, "id": id, "name": name, "appearance": appearance, "tokens": tokens})
	if err != nil {
		panic(err)
	}
	return string(b)
}

func fixedThemes(themes map[string]string) func(string) map[string]string {
	return func(string) map[string]string { return themes }
}

func sunsetThemes(version string) map[string]string {
	accent := "#e0703a"
	if version == "1.1.0" {
		accent = "#f08a4b"
	}
	return map[string]string{
		"dusk": theme("acme/sunset-dusk", "Sunset dusk", "dark", map[string]string{"color.bg": "#1d1416", "color.surface": "#261a1c", "color.text": "#f6e7df", "color.accent": accent}),
		"dawn": theme("acme/sunset-dawn", "Sunset dawn", "light", map[string]string{"color.bg": "#fff6ee", "color.surface": "#ffffff", "color.text": "#3a2218", "color.accent": accent}),
	}
}

func themeManifest(id string) map[string]any {
	return map[string]any{
		"manifest_version": 2, "id": id,
		"contributes": map[string]any{"themes": []string{"themes/*.json"}},
	}
}

var testRegistryPackages = []storePackage{
	{
		id: "acme/quota-pacing", title: "Quota pacing", versions: []string{"1.0.0"},
		summary:    "Spends the account furthest ahead of its weekly allowance first, so no account runs dry while another sits unused.",
		example:    "examples/weekly-pacing",
		categories: []string{"routing", "quota"},
		slots:      []string{"routing.strategy"},
	},
	{
		id: "acme/auto-model", title: "Auto model", versions: []string{"1.0.0"},
		summary:    "Adds a model called auto that reads your prompt and picks a strong or a fast model for it.",
		example:    "examples/auto",
		categories: []string{"routing", "models"},
	},
	{
		id: "acme/sunset-themes", title: "Sunset themes", versions: []string{"1.1.0", "1.0.0"},
		summary:    "Two warm themes, one dark and one light, in the colours of a sunset.",
		manifest:   themeManifest("acme/sunset-themes"),
		themes:     sunsetThemes,
		categories: []string{"themes"},
	},
	{
		id: "acme/pool-forecast", title: "Quota forecast", versions: []string{"1.0.0"},
		summary: "A card on Home that shows how much of each provider's quota is left across all your accounts.",
		manifest: map[string]any{
			"manifest_version": 2, "id": "acme/pool-forecast",
			"contributes": map[string]any{"pieces_version": 0, "pieces": []any{map[string]any{
				"slot": "home.card", "id": "forecast", "title": "Quota forecast", "shape": "meters", "source": "quota.pool", "refresh_seconds": 30,
			}}},
		},
		categories: []string{"quota", "dashboard"},
	},
}

var communityRegistryPackages = []storePackage{
	{
		id: "jo/midnight", title: "Midnight", versions: []string{"1.0.0"},
		summary:  "A near-black theme with a cool blue accent.",
		manifest: themeManifest("jo/midnight"),
		themes: fixedThemes(map[string]string{
			"midnight": theme("jo/midnight", "Midnight", "dark", map[string]string{"color.bg": "#07090f", "color.surface": "#0d111a", "color.text": "#dfe6f5", "color.accent": "#5b8cff"}),
		}),
		categories: []string{"themes"},
	},
	{
		id: "jo/low-quota-ping", title: "Low quota ping", versions: []string{"1.0.0"},
		summary:     "Pings you when an account's limit is running low, used up or back.",
		example:     "extensions/quota-alerts",
		categories:  []string{"quota", "notifications"},
		permissions: []string{"accounts.read", "notify", "quota.read"},
	},
	{
		id: "jo/count", title: "Count", versions: []string{"1.0.0"},
		summary:    "A command that counts to a number, one line at a time.",
		example:    "examples/count",
		categories: []string{"cli"},
	},
}

func tarGz(files []archiveFile) ([]byte, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range files {
		h := &tar.Header{Name: f.name, Mode: f.mode, Size: int64(len(f.body)), Typeflag: tar.TypeReg}
		if strings.HasSuffix(f.name, "/") {
			h.Typeflag = tar.TypeDir
		}
		if err := tw.WriteHeader(h); err != nil {
			return nil, err
		}
		if _, err := tw.Write(f.body); err != nil {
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

func themePackageFiles(m map[string]any, themes map[string]string) ([]archiveFile, error) {
	body, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	files := []archiveFile{{"pluxy-extension.json", 0o644, body}}
	if len(themes) > 0 {
		files = append(files, archiveFile{"themes/", 0o755, nil})
		for _, name := range slices.Sorted(maps.Keys(themes)) {
			files = append(files, archiveFile{"themes/" + name + ".json", 0o644, []byte(themes[name])})
		}
	}
	return files, nil
}

func writeFolder(dir string, files []archiveFile) error {
	for _, f := range files {
		path := filepath.Join(dir, filepath.FromSlash(f.name))
		if strings.HasSuffix(f.name, "/") {
			if err := os.MkdirAll(path, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.WriteFile(path, f.body, os.FileMode(f.mode)); err != nil {
			return err
		}
	}
	return nil
}

type storeRelease struct {
	archive []byte
	url     string
	entry   map[string]any
	meta    *host.Manifest
}

func (s storePackage) build(root, programs, stage, version string) (storeRelease, error) {
	m := map[string]any{}
	var files []archiveFile
	target := "any"
	if s.example != "" {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(s.example), "pluxy-extension.json"))
		if err != nil {
			return storeRelease{}, err
		}
		if err := json.Unmarshal(raw, &m); err != nil {
			return storeRelease{}, err
		}
		name := filepath.Base(s.example) + exe
		prog, err := os.ReadFile(filepath.Join(programs, name))
		if err != nil {
			return storeRelease{}, err
		}
		m["programs"] = map[string]string{platform: "bin/" + name}
		target = platform
		files = []archiveFile{{"bin/", 0o755, nil}, {"bin/" + name, 0o755, prog}}
	} else {
		maps.Copy(m, s.manifest)
	}
	m["id"], m["title"], m["summary"], m["version"] = s.id, s.title, s.summary, version
	if len(s.permissions) > 0 {
		m["permissions"] = s.permissions
	}
	var themes map[string]string
	if s.themes != nil {
		themes = s.themes(version)
	}
	head, err := themePackageFiles(m, themes)
	if err != nil {
		return storeRelease{}, err
	}
	files = append(head, files...)
	archive, err := tarGz(files)
	if err != nil {
		return storeRelease{}, err
	}
	if err := writeFolder(stage, head[:1]); err != nil {
		return storeRelease{}, err
	}
	meta, err := host.LoadManifest(filepath.Join(stage, "pluxy-extension.json"))
	if err != nil {
		return storeRelease{}, err
	}
	sum := sha256.Sum256(archive)
	url := strings.ReplaceAll(s.id, "/", "-") + "-" + version + ".tar.gz"
	entry := map[string]any{"version": version, "artifacts": map[string]any{target: map[string]any{
		"url": url, "sha256": hex.EncodeToString(sum[:]), "size": len(archive),
	}}}
	if len(meta.Protocol) > 0 {
		entry["protocol"] = meta.Protocol
	}
	if core := meta.Requirements().Core; core != "" {
		entry["requires"] = map[string]string{"core": core}
	}
	return storeRelease{archive: archive, url: url, entry: entry, meta: meta}, nil
}

func buildStorePrograms(root, programs string, lists ...[]storePackage) error {
	built := map[string]bool{}
	for _, list := range lists {
		for _, s := range list {
			if s.example == "" || built[s.example] {
				continue
			}
			built[s.example] = true
			if err := buildBinary(root, filepath.Join(programs, filepath.Base(s.example)+exe), "./"+s.example); err != nil {
				return err
			}
		}
	}
	return nil
}

func writeStoreRegistry(root, dir, name string, list []storePackage, secret []byte, keyID string) (string, error) {
	reg, stage := filepath.Join(dir, "store-"+name), filepath.Join(dir, "store-stage-"+name)
	for _, d := range []string{reg, stage} {
		if err := os.Mkdir(d, 0o755); err != nil {
			return "", err
		}
	}
	tier := packages.TierUnverified
	if secret != nil {
		tier = packages.TierVerified
	}
	listed := map[string]any{}
	for _, s := range list {
		var releases []any
		var newest *host.Manifest
		for _, version := range s.versions {
			r, err := s.build(root, filepath.Join(dir, "store-programs"), stage, version)
			if err != nil {
				return "", fmt.Errorf("%s %s: %w", s.id, version, err)
			}
			if err := os.WriteFile(filepath.Join(reg, r.url), r.archive, 0o644); err != nil {
				return "", err
			}
			if newest == nil {
				newest = r.meta
			}
			releases = append(releases, r.entry)
		}
		permissions := slices.Concat(newest.Permissions, newest.UIPermissions())
		if permissions == nil {
			permissions = []string{}
		}
		offer := map[string]any{
			"title": s.title, "summary": s.summary, "tier": tier,
			"permissions": slices.Compact(slices.Sorted(slices.Values(permissions))), "categories": s.categories, "releases": releases,
		}
		if kinds := newest.Kinds(); len(kinds) > 0 {
			offer["kind"], offer["kinds"] = kinds[0], kinds
		}
		if newest.ReadsPrompt() {
			offer["reads_prompt"] = true
		}
		slots := slices.Clone(s.slots)
		for _, p := range newest.Contributions().Pieces {
			if !slices.Contains(slots, p.Slot) {
				slots = append(slots, p.Slot)
			}
		}
		if len(slots) > 0 {
			offer["slots"] = slots
		}
		listed[s.id] = offer
	}
	ix := map[string]any{"registry_version": packages.IndexVersion, "packages": listed}
	if secret != nil {
		ix["key_id"] = keyID
	}
	body, err := json.MarshalIndent(ix, "", "  ")
	if err != nil {
		return "", err
	}
	body = append(body, '\n')
	path := filepath.Join(reg, "index.json")
	if err := os.WriteFile(path, body, 0o644); err != nil {
		return "", err
	}
	if secret != nil {
		sig, err := packages.Sign(secret, body, "index.json", time.Now())
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(path+packages.SignatureSuffix, sig, 0o644); err != nil {
			return "", err
		}
	}
	return path, nil
}

func writeStoreSources(dir string) (storeSources, error) {
	root := filepath.Join(dir, "store-sources")
	if err := os.Mkdir(root, 0o755); err != nil {
		return storeSources{}, err
	}
	paper := filepath.Join(root, "paper")
	forest := filepath.Join(root, "forest")
	for _, d := range []string{paper, forest} {
		if err := os.Mkdir(d, 0o755); err != nil {
			return storeSources{}, err
		}
	}
	local := func(id, title, summary, name string, appearance string, tokens map[string]string) ([]archiveFile, error) {
		m := themeManifest(id)
		m["title"], m["summary"], m["version"] = title, summary, "1.0.0"
		return themePackageFiles(m, map[string]string{name: theme(id, title, appearance, tokens)})
	}
	sources := []struct {
		dir   string
		files func() ([]archiveFile, error)
	}{
		{paper, func() ([]archiveFile, error) {
			return local("local/paper", "Paper", "A plain off-white theme for reading.", "paper", "light",
				map[string]string{"color.bg": "#f7f3ea", "color.surface": "#fffdf7", "color.text": "#2b2a26", "color.accent": "#8a5a2b"})
		}},
		{forest, func() ([]archiveFile, error) {
			return local("local/forest", "Forest", "Deep greens on a dark ground.", "forest", "dark",
				map[string]string{"color.bg": "#0f1a14", "color.surface": "#15231b", "color.text": "#dcebdd", "color.accent": "#4fbf7a"})
		}},
	}
	for _, s := range sources {
		files, err := s.files()
		if err != nil {
			return storeSources{}, err
		}
		if err := writeFolder(s.dir, files); err != nil {
			return storeSources{}, err
		}
	}
	ink, err := local("local/ink", "Ink", "Black on white, nothing else.", "ink", "light",
		map[string]string{"color.bg": "#ffffff", "color.surface": "#ffffff", "color.text": "#000000", "color.accent": "#000000"})
	if err != nil {
		return storeSources{}, err
	}
	archive, err := tarGz(ink)
	if err != nil {
		return storeSources{}, err
	}
	file := filepath.Join(root, "local-ink-1.0.0.tar.gz")
	if err := os.WriteFile(file, archive, 0o644); err != nil {
		return storeSources{}, err
	}
	bare := filepath.Join(root, "forest.git")
	for _, args := range [][]string{
		{"-C", forest, "init", "-q", "-b", "main"},
		{"-C", forest, "add", "."},
		{"-C", forest, "-c", "user.name=pluxy", "-c", "user.email=pluxy@example.com", "commit", "-q", "-m", "Forest theme"},
		{"clone", "-q", "--bare", forest, bare},
	} {
		cmd := exec.Command("git", args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			return storeSources{}, fmt.Errorf("git %s: %w\n%s", strings.Join(args, " "), err, out)
		}
	}
	return storeSources{Folder: paper, File: file, Git: "file://" + filepath.ToSlash(bare)}, nil
}

func prepareStore(root, dir string) (*storeSetup, error) {
	pair, err := packages.GenerateKey()
	if err != nil {
		return nil, err
	}
	programs := filepath.Join(dir, "store-programs")
	if err := os.Mkdir(programs, 0o755); err != nil {
		return nil, err
	}
	if err := buildStorePrograms(root, programs, testRegistryPackages, communityRegistryPackages); err != nil {
		return nil, err
	}
	signed, err := writeStoreRegistry(root, dir, storeRegistry, testRegistryPackages, []byte(pair.Secret), pair.ID)
	if err != nil {
		return nil, err
	}
	community, err := writeStoreRegistry(root, dir, storeCommunityRegistry, communityRegistryPackages, nil, "")
	if err != nil {
		return nil, err
	}
	sources, err := writeStoreSources(dir)
	if err != nil {
		return nil, err
	}
	return &storeSetup{
		trusted: pair,
		registries: []map[string]string{
			{"name": storeRegistry, "url": signed},
			{"name": storeCommunityRegistry, "url": community},
		},
		sources: sources,
	}, nil
}

func (s *storeSetup) configure(cfg map[string]any) {
	_, line, _ := strings.Cut(strings.TrimSpace(s.trusted.Public), "\n")
	p := cfg["packages"].(map[string]any)
	p["registries"] = s.registries
	p["trusted_keys"] = []map[string]string{{"name": storeTrustedName, "key": line}}
}

func installStorePackages(base, key string) error {
	for _, in := range storeInstalls {
		body := map[string]any{
			"source":           map[string]any{"kind": "registry", "id": in.id, "registry": in.registry},
			"enable":           true,
			"allow_unverified": in.unverified,
		}
		if in.version != "" {
			body["version"] = in.version
		}
		if err := managementPost(base, key, "/packages", body); err != nil {
			return fmt.Errorf("install %s: %w", in.id, err)
		}
	}
	if err := managementPost(base, key, "/packages/updates/check", nil); err != nil {
		return fmt.Errorf("check for updates: %w", err)
	}
	return nil
}

func managementPost(base, key, path string, body any) error {
	var in io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		in = bytes.NewReader(b)
	}
	req, err := http.NewRequest(http.MethodPost, base+"/v0/management"+path, in)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: startTimeout}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := bounded.ReadAll(resp.Body, 512)
		return fmt.Errorf("status %d: %s", resp.StatusCode, b)
	}
	return nil
}
