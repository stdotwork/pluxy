package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/sdk/bounded"
)

const (
	platform     = runtime.GOOS + "/" + runtime.GOARCH
	startTimeout = 20 * time.Second
	stopTimeout  = 10 * time.Second
)

var exe = func() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}()

func main() {
	prepare := flag.String("prepare", "", "only build core and its bundled test packages into this folder, then exit")
	withTLS := flag.Bool("tls", false, "reach core's API through an https proxy with a certificate from a new authority")
	probe := flag.Bool("probe", false, "also offer test/probe, the desktop app's native test page")
	tray := flag.Bool("tray", false, "also install test/tray, whose one tray piece counts today's matches of its rule, which matches nothing")
	pieces := flag.Bool("pieces", false, "install Secret guard (packed by pluxy-pack, with its pieces) and test/pieces, whose program serves a good and a bad home card (not with -first-run or -prepare)")
	firstRun := flag.Bool("first-run", false, "start core as a new install: nothing installed, no accounts, a PATH of its own")
	cpa := flag.Bool("cpa", false, "with -first-run: put a CLIProxyAPI setup (a config.yaml and three auth files, all made up) in the home folder")
	pool := flag.Bool("pool", false, "fill core with a realistic pool: three providers, plan tiers, subscriptions and API keys, a week of usage from three coding tools, 30 days of quota readings for the accounts with quota, and pluxy/quota-history to install from the bundled registry (not with -demo, -first-run or -prepare)")
	history := flag.Int("history", 0, "with -pool: about this many requests over the last 90 days instead of a week of them")
	store := flag.Bool("store", false, "fill the Extensions page: a signed registry (test, whose key core trusts), an unsigned one (community) and the bundled one with packages to find, try and install, three install sources on disk (folder, package file, git repository; printed under \"store\"), sunset-themes installed with an update offered, jo/count installed unverified and pluxy/quota-alerts installed (not with -first-run or -prepare)")
	commands := flag.Bool("commands", false, "also install pluxy/example-count, whose command example-count the panel's command palette lists and runs (not with -first-run or -prepare)")
	demoMode := flag.Bool("demo", false, "fill core with accounts in every state, usage and request logs (not with -first-run or -prepare)")
	listen := flag.String("listen", "127.0.0.1:0", "the address core listens on (default: a random free port on loopback)")
	keyFile := flag.String("key-file", "", "read core's management key from this file when non-empty, or write the generated key to it (mode 0600)")
	tools := flag.String("tools", "", "give core a PATH of its own holding stand-ins for these coding tools, comma separated (claude, codex, opencode), or none for an empty one; without it core sees this PATH (with -first-run: claude)")
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println(standInVersion(filepath.Base(os.Args[0])))
		return
	}
	flag.Parse()
	if *tools != "" {
		standIns = []string{}
		for _, name := range strings.Split(*tools, ",") {
			name = strings.TrimSpace(name)
			if name == "none" || name == "" {
				continue
			}
			if !slices.Contains(standInNames, name) {
				fmt.Fprintf(os.Stderr, "panelcore: -tools takes %s or none, not %q\n", strings.Join(standInNames, ", "), name)
				os.Exit(2)
			}
			standIns = append(standIns, name)
		}
	}
	if *demoMode && *pool {
		fmt.Fprintln(os.Stderr, "panelcore: -demo and -pool each fill core with data of their own: use one")
		os.Exit(2)
	}
	if *commands && (*firstRun || *prepare != "") {
		fmt.Fprintln(os.Stderr, "panelcore: -commands installs a package into a running core: it does not go with -first-run or -prepare")
		os.Exit(2)
	}
	for name, on := range map[string]bool{"-demo": *demoMode, "-pool": *pool, "-pieces": *pieces, "-store": *store} {
		if on && (*firstRun || *prepare != "") {
			fmt.Fprintf(os.Stderr, "panelcore: %s fills a running core with data: it does not go with -first-run or -prepare\n", name)
			os.Exit(2)
		}
	}
	if *probe {
		testPackages = append(testPackages, probePackage)
	}
	if *pieces {
		testPackages = append(testPackages, piecesPackage)
	}
	if *tray {
		testPackages = append(testPackages, trayPackage)
	}
	if *demoMode {
		testPackages = append(testPackages, demoPackages...)
	}
	if *pool {
		testPackages = append(testPackages, poolPackages...)
	}
	var err error
	switch {
	case *prepare != "":
		err = prepareOnly(*prepare)
	case *firstRun:
		testPackages = []pkg{firstRunPackage}
		err = serve(*withTLS, true, *cpa, false, false, false, false, false, 0, *listen, *keyFile)
	default:
		err = serve(*withTLS, false, false, *demoMode, *pool, *pieces, *store, *commands, *history, *listen, *keyFile)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "panelcore:", err)
		os.Exit(1)
	}
}

func prepareOnly(dir string) error {
	root, err := moduleRoot()
	if err != nil {
		return err
	}
	if dir, err = filepath.Abs(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	pluxy := filepath.Join(dir, "pluxy"+exe)
	testext := filepath.Join(dir, "testext"+exe)
	if err := buildBinary(root, testext, "./tests/e2e/testext"); err != nil {
		return err
	}
	clients, err := clientAddOns(root)
	if err != nil {
		return err
	}
	index, err := writeRegistry(dir, "bundled", testext, filepath.Join(root, "ui"), clients)
	if err != nil {
		return err
	}
	if err := buildCore(root, pluxy, index); err != nil {
		return err
	}
	out, err := json.Marshal(map[string]string{"core": pluxy})
	if err != nil {
		return err
	}
	_, err = os.Stdout.Write(append(out, '\n'))
	return err
}

func serve(withTLS, firstRun, cpa, demo, pool, pieces, store, commands bool, history int, listen, keyFile string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	root, err := moduleRoot()
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "pluxy-panelcore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	pluxy := filepath.Join(dir, "pluxy"+exe)
	testext := filepath.Join(dir, "testext"+exe)
	if err := buildBinary(root, testext, "./tests/e2e/testext"); err != nil {
		return err
	}
	if !firstRun {
		if _, err := writeLocal(dir, testext); err != nil {
			return err
		}
	}
	if commands {
		count, err := countPackage(root, dir)
		if err != nil {
			return err
		}
		testPackages = append(testPackages, count)
	}
	var packed []packedPackage
	var storeCfg *storeSetup
	if pieces || store || pool {
		var names []string
		switch {
		case store:
			names = slices.Clone(storeBundled)
		case pieces:
			names = []string{"secret-guard"}
		}
		if pool && !slices.Contains(names, "quota-history") {
			names = append(names, "quota-history")
		}
		if packed, err = packExtensions(root, dir, names...); err != nil {
			return err
		}
		for i := range packed {
			packed[i].install = (pieces && packed[i].id == "pluxy/secret-guard") || (store && packed[i].id == "pluxy/quota-alerts")
		}
	}
	if store {
		if storeCfg, err = prepareStore(root, dir); err != nil {
			return err
		}
	}
	clients, err := clientAddOns(root)
	if err != nil {
		return err
	}
	packed = append(packed, clients...)
	index, err := writeRegistry(dir, "registry", testext, filepath.Join(root, "ui"), packed)
	if err != nil {
		return err
	}
	if err := buildCore(root, pluxy, index); err != nil {
		return err
	}
	mgmtKey, err := managementKey(keyFile)
	if err != nil {
		return err
	}
	clientKey, err := randomKey()
	if err != nil {
		return err
	}
	var setup *demoSetup
	if demo || pool {
		keys := []string{clientKey}
		for range 2 {
			k, err := randomKey()
			if err != nil {
				return err
			}
			keys = append(keys, k)
		}
		setup = &demoSetup{now: time.Now(), keys: keys, pool: pool, history: history}
	}
	cfgPath, err := writeConfig(dir, clientKey, mgmtKey, listen, withTLS, firstRun, setup, storeCfg)
	if err != nil {
		return err
	}
	if setup != nil {
		write := writeDemoUsage
		if setup.pool {
			write = writePoolUsage
		}
		if err := write(dir, setup); err != nil {
			return err
		}
	}
	env, err := coreEnv(dir, firstRun)
	if err != nil {
		return err
	}
	if store {
		env = append(env, storeGitFileEnv)
	}
	if cpa {
		if err := writeCPASetup(filepath.Join(dir, "home")); err != nil {
			return err
		}
	}

	c, err := startCore(pluxy, cfgPath, index, env)
	if err != nil {
		return err
	}
	defer c.stop()
	base, err := c.waitListening(ctx)
	if err != nil {
		return err
	}
	if !firstRun {
		for _, p := range testPackages {
			if err := installPackage(base, mgmtKey, p.id); err != nil {
				return err
			}
		}
		if err := disablePackage(base, mgmtKey, "test/beta"); err != nil {
			return err
		}
		for _, p := range packed {
			if !p.install {
				continue
			}
			if err := installPackage(base, mgmtKey, p.id); err != nil {
				return err
			}
		}
		if storeCfg != nil {
			if err := installStorePackages(base, mgmtKey); err != nil {
				return err
			}
		}
	}
	switch {
	case setup != nil && setup.pool:
		if err := seedPool(base, mgmtKey, setup); err != nil {
			return err
		}
		if err := appendPoolQuotaHistory(dir, setup); err != nil {
			return err
		}
	case setup != nil:
		if err := seedDemo(base, mgmtKey, setup); err != nil {
			return err
		}
		stopRunning := startDemoRunning(ctx, base, setup.keys)
		defer stopRunning()
	}
	ready := map[string]any{"base": base, "key": mgmtKey, "client_key": clientKey, "config": cfgPath}
	if storeCfg != nil {
		ready["store"] = storeCfg.sources
	}
	if withTLS {
		tlsBase, caFile, closeTLS, err := serveTLS(dir, base)
		if err != nil {
			return err
		}
		defer closeTLS()
		ready["base"], ready["ca"] = tlsBase, caFile
	}
	out, err := json.Marshal(ready)
	if err != nil {
		return err
	}
	if _, err := os.Stdout.Write(append(out, '\n')); err != nil {
		return err
	}

	stdinDone := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		close(stdinDone)
	}()
	select {
	case <-stdinDone:
	case <-ctx.Done():
	case <-c.done:
		return fmt.Errorf("core exited while running: %v", c.err)
	}
	return nil
}

func moduleRoot() (string, error) {
	out, err := exec.Command("go", "env", "GOMOD").Output()
	if err != nil {
		return "", fmt.Errorf("go env GOMOD: %w", err)
	}
	mod := strings.TrimSpace(string(out))
	if mod == "" || mod == os.DevNull {
		return "", errors.New("run panelcore from the repository root: go run ./tests/e2e/panelcore")
	}
	return filepath.Dir(mod), nil
}

func buildCore(root, out, index string) error {
	b, err := os.ReadFile(index)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(b)
	return buildBinary(root, out, "./cmd/pluxy", "-ldflags", "-X github.com/stdotwork/pluxy/internal/buildinfo.BundledIndex="+hex.EncodeToString(sum[:]))
}

func buildBinary(root, out, pkg string, flags ...string) error {
	cmd := exec.Command("go", append(append([]string{"build", "-buildvcs=false"}, flags...), "-o", out, pkg)...)
	cmd.Dir = root
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("building %s: %w", pkg, err)
	}
	return nil
}

type manifest struct {
	ManifestVersion int               `json:"manifest_version"`
	ID              string            `json:"id"`
	Version         string            `json:"version"`
	Protocol        []int             `json:"protocol"`
	Programs        map[string]string `json:"programs"`
	Title           string            `json:"title,omitempty"`
	Summary         string            `json:"summary,omitempty"`
	UI              any               `json:"ui,omitempty"`
	Config          any               `json:"config,omitempty"`
	Contributes     any               `json:"contributes,omitempty"`
}

type pkg struct {
	program, manifestFile      string
	id, version, file          string
	ui, config, contributes    any
	fixture                    string
	title, summary, kind, tier string
}

var testPackages = []pkg{
	{
		id: "test/alpha", version: "0.2.0", file: "alpha.tar.gz", fixture: "alpha",
		ui: map[string]any{
			"version": 0, "dir": "ui", "permissions": []string{"config.read", "config.write"},
			"pages": []any{map[string]any{"id": "usage", "title": "Alpha usage", "short": "Alpha", "path": "index.html"}},
		},
		config: map[string]any{"version": 0, "schema": json.RawMessage(`{
			"type": "object",
			"properties": {
				"greeting": {"type": "string", "title": "Greeting", "maxLength": 40, "default": "hello"},
				"interval": {"type": "integer", "title": "Interval (seconds)", "minimum": 1, "maximum": 3600, "default": 60},
				"unit": {"type": "string", "title": "Unit", "enum": ["tokens", "requests"], "default": "tokens"},
				"detailed": {"type": "boolean", "title": "Detailed view", "default": false},
				"token": {"type": "string", "title": "Export token", "writeOnly": true}
			},
			"required": ["greeting"]
		}`)},
	},
	{id: "test/beta", version: "1.0.0", file: "beta.tar.gz"},
	{
		id: "test/hostile", version: "0.1.0", file: "hostile.tar.gz", fixture: "hostile",
		ui: map[string]any{
			"version": 0, "dir": "ui", "permissions": []string{"config.read"},
			"pages": []any{map[string]any{"id": "hostile", "title": "Hostile", "short": "Evil", "path": "index.html"}},
		},
		config: map[string]any{"version": 0, "schema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"canary": map[string]any{"type": "string", "title": "Canary"},
				"panel":  map[string]any{"type": "string", "title": "Panel"},
			},
		}},
	},
}

const piecesPackageID = "test/pieces"

var piecesPackage = pkg{
	id: piecesPackageID, version: "0.1.0", file: "pieces.tar.gz",
	title: "Test pieces", summary: "Two home cards from the test program: one with good data, one with bad.",
	contributes: map[string]any{
		"pieces_version": 0,
		"pieces": []any{
			map[string]any{"slot": "home.card", "id": "good", "title": "Good piece", "shape": "stat", "refresh_seconds": 5},
			map[string]any{"slot": "home.card", "id": "bad", "title": "Bad piece", "shape": "stat", "refresh_seconds": 5},
		},
	},
}

var trayPackage = pkg{
	id: "test/tray", version: "0.1.0", file: "tray.tar.gz",
	title: "Test tray", summary: "One tray line: how often its rule matched today.",
	contributes: map[string]any{
		"rules": []any{
			map[string]any{"id": "never", "phase": "request", "match": `pluxy-tray-never-[a-z]{1,8}`, "replace": "x", "on_error": "pass"},
		},
		"pieces_version": 0,
		"pieces": []any{
			map[string]any{"slot": "tray", "id": "matches", "title": "Tray test", "shape": "stat", "source": "counter", "counter": "rule_matches", "refresh_seconds": 5},
		},
	},
}

var probePackage = pkg{
	id: "test/probe", version: "0.1.0", file: "probe.tar.gz", fixture: "probe",
	ui: map[string]any{
		"version": 0, "dir": "ui", "permissions": []string{"config.read", "config.write"},
		"pages": []any{map[string]any{"id": "probe", "title": "Probe", "short": "Probe", "path": "index.html"}},
	},
	config: map[string]any{"version": 0, "schema": map[string]any{
		"type": "object",
		"properties": map[string]any{
			"report": map[string]any{"type": "string", "title": "Report", "maxLength": 4096},
		},
	}},
}

func countPackage(root, dir string) (pkg, error) {
	program := filepath.Join(dir, "count"+exe)
	if err := buildBinary(root, program, "./examples/count"); err != nil {
		return pkg{}, err
	}
	manifestFile := filepath.Join(root, "examples", "count", "pluxy-extension.json")
	raw, err := os.ReadFile(manifestFile)
	if err != nil {
		return pkg{}, err
	}
	var m struct {
		ID      string `json:"id"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return pkg{}, err
	}
	return pkg{id: m.ID, version: m.Version, file: "count.tar.gz", program: program, manifestFile: manifestFile}, nil
}

func writeCPASetup(home string) error {
	port, err := freeCPAPort()
	if err != nil {
		return err
	}
	dir := filepath.Join(home, ".cli-proxy-api")
	files := map[string]string{
		"config.yaml": fmt.Sprintf("host: 127.0.0.1\nport: %d\napi-keys: [fake-cpa-client-key]\nauth-dir: auths\ndebug: on\n", port),
		filepath.Join("auths", "claude-work.json"): `{"type": "claude", "access_token": "fake-claude-work"}`,
		filepath.Join("auths", "claude-home.json"): `{"type": "claude", "access_token": "fake-claude-home"}`,
		filepath.Join("auths", "qwen-a.json"):      `{"type": "qwen", "access_token": "fake-qwen"}`,
	}
	if err := os.MkdirAll(filepath.Join(dir, "auths"), 0o700); err != nil {
		return err
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			return err
		}
	}
	return nil
}

func freeCPAPort() (int, error) {
	for range 10 {
		port, err := testenv.FreePort()
		if err != nil {
			return 0, err
		}
		if port != 8317 {
			return port, nil
		}
	}
	return 0, errors.New("no free port for the CLIProxyAPI setup")
}

var firstRunPackage = pkg{
	id: "pluxy/claude", version: "0.1.0", file: "claude.tar.gz",
	title: "Claude", summary: "Claude subscriptions and API keys", kind: "provider", tier: "pick",
}

const fakeClaudeVersion = "2.4.1"

var standInNames = []string{"claude", "codex", "opencode"}

var standIns []string

func standInVersion(program string) string {
	switch strings.TrimSuffix(program, exe) {
	case "codex":
		return "codex-cli 0.173.0"
	case "opencode":
		return "2.4.4"
	}
	return fakeClaudeVersion + " (Claude Code)"
}

func coreEnv(dir string, firstRun bool) ([]string, error) {
	home := filepath.Join(dir, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		return nil, err
	}
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		k = strings.ToUpper(k)
		return k == "HOME" || k == "CODEX_HOME" || k == "CLAUDE_CONFIG_DIR" || k == "USERPROFILE" || k == "APPDATA" || k == "LOCALAPPDATA" || k == "PLUXY_TAILSCALE" || strings.HasPrefix(k, "XDG_") || ((firstRun || standIns != nil) && k == "PATH")
	})
	env = append(env, "PLUXY_TAILSCALE="+filepath.Join(dir, "no-tailscale"), "HOME="+home, "USERPROFILE="+home, "APPDATA="+filepath.Join(home, "AppData", "Roaming"), "LOCALAPPDATA="+filepath.Join(home, "AppData", "Local"))
	tools := standIns
	if tools == nil && firstRun {
		tools = []string{"claude"}
	}
	if tools == nil {
		return env, nil
	}
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		return nil, err
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	prog, err := os.ReadFile(self)
	if err != nil {
		return nil, err
	}
	for _, name := range tools {
		if err := os.WriteFile(filepath.Join(bin, name+exe), prog, 0o755); err != nil {
			return nil, err
		}
	}
	return append(env, "PATH="+bin), nil
}

func writeLocal(dir, testext string) (string, error) {
	local := filepath.Join(dir, "local")
	if err := os.Mkdir(local, 0o755); err != nil {
		return "", err
	}
	prog, err := os.ReadFile(testext)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(local, "testext"+exe), prog, 0o755); err != nil {
		return "", err
	}
	m, err := json.Marshal(manifest{
		ID: "test/local", Version: "0.1.0", Protocol: []int{0},
		Programs: map[string]string{platform: "testext" + exe},
	})
	if err != nil {
		return "", err
	}
	path := filepath.Join(local, "pluxy-extension.json")
	if err := os.WriteFile(path, m, 0o644); err != nil {
		return "", err
	}
	return path, nil
}

type packedPackage struct {
	id      string
	offer   json.RawMessage
	files   map[string][]byte
	install bool
}

func packExtensions(root, dir string, names ...string) ([]packedPackage, error) {
	return pack(root, dir, "packed-"+strings.Join(names, "-"), []string{"-extensions", strings.Join(names, ",")}, func(string, json.RawMessage) bool { return true })
}

func clientAddOns(root string) ([]packedPackage, error) {
	programs := os.Getenv("PLUXY_CLIENT_PROGRAMS")
	if programs == "" {
		if _, err := exec.LookPath("cargo"); err != nil {
			fmt.Fprintln(os.Stderr, "panelcore: cargo is not on PATH and PLUXY_CLIENT_PROGRAMS is not set, so the coding-tool add-ons are not bundled: connecting a tool answers 409")
			return nil, nil
		}
	}
	scratch, err := os.MkdirTemp("", "pluxy-panelcore-clients-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(scratch)
	if programs == "" {
		if programs, err = buildClientPrograms(root, scratch); err != nil {
			return nil, err
		}
	}
	key, err := clientsKey(root, programs)
	if err != nil {
		return nil, err
	}
	cache := filepath.Join(goCache(), "pluxy-panelcore-clients")
	out := filepath.Join(cache, key)
	if _, err := os.Stat(filepath.Join(out, "bundled", "index.json")); err != nil {
		if err := os.MkdirAll(cache, 0o755); err != nil {
			return nil, err
		}
		stage, err := os.MkdirTemp(cache, ".stage-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(stage)
		packed := filepath.Join(stage, "packed")
		if err := runPack(root, scratch, packed, []string{"-extensions", "secret-guard", "-clients", programs}); err != nil {
			return nil, err
		}
		if err := os.Rename(packed, out); err != nil {
			if _, statErr := os.Stat(filepath.Join(out, "bundled", "index.json")); statErr != nil {
				return nil, err
			}
		}
	}
	return readPacked(out, func(_ string, offer json.RawMessage) bool {
		var listed struct {
			Kind string `json:"kind"`
		}
		return json.Unmarshal(offer, &listed) == nil && listed.Kind == "client"
	})
}

func goCache() string {
	if out, err := exec.Command("go", "env", "GOCACHE").Output(); err == nil && strings.TrimSpace(string(out)) != "" {
		return strings.TrimSpace(string(out))
	}
	return os.TempDir()
}

func clientsKey(root, programs string) (string, error) {
	h := sha256.New()
	var files []string
	for _, pattern := range []string{
		filepath.Join(root, "coding-tools", "*", "pluxy-extension.json"),
		filepath.Join(root, "cmd", "pluxy-pack", "*.go"),
		filepath.Join(programs, "*", "*"),
	} {
		matched, err := filepath.Glob(pattern)
		if err != nil {
			return "", err
		}
		files = append(files, matched...)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s/%s %d\n", filepath.Base(filepath.Dir(f)), filepath.Base(f), len(b))
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))[:24], nil
}

func buildClientPrograms(root, dir string) (string, error) {
	manifests, err := filepath.Glob(filepath.Join(root, "coding-tools", "*", "pluxy-extension.json"))
	if err != nil {
		return "", err
	}
	var bins []string
	for _, path := range manifests {
		b, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		var m struct {
			Kind string `json:"kind"`
			App  struct {
				Programs map[string]string `json:"programs"`
			} `json:"app"`
		}
		if err := json.Unmarshal(b, &m); err != nil {
			return "", fmt.Errorf("%s: %w", path, err)
		}
		if prog := m.App.Programs[platform]; m.Kind == "client" && prog != "" {
			bins = append(bins, strings.TrimSuffix(filepath.Base(prog), exe))
		}
	}
	target := filepath.Join(root, "coding-tools", "target")
	args := []string{"build", "--release", "--locked"}
	for _, b := range bins {
		args = append(args, "--bin", b)
	}
	cmd := exec.Command("cargo", args...)
	cmd.Dir = filepath.Join(root, "coding-tools")
	cmd.Env = append(os.Environ(), "CARGO_TARGET_DIR="+target)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("building the coding-tool add-ons: %w", err)
	}
	programs := filepath.Join(dir, "client-programs")
	into := filepath.Join(programs, runtime.GOOS+"-"+runtime.GOARCH)
	if err := os.MkdirAll(into, 0o755); err != nil {
		return "", err
	}
	for _, b := range bins {
		body, err := os.ReadFile(filepath.Join(target, "release", b+exe))
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(into, b+exe), body, 0o755); err != nil {
			return "", err
		}
	}
	return programs, nil
}

func pack(root, dir, name string, args []string, keep func(id string, offer json.RawMessage) bool) ([]packedPackage, error) {
	out := filepath.Join(dir, name)
	if err := runPack(root, dir, out, args); err != nil {
		return nil, err
	}
	return readPacked(out, keep)
}

func runPack(root, dir, out string, args []string) error {
	tool := filepath.Join(dir, "pluxy-pack"+exe)
	if _, err := os.Stat(tool); err != nil {
		if err := buildBinary(root, tool, "./cmd/pluxy-pack"); err != nil {
			return err
		}
	}
	cmd := exec.Command(tool, append([]string{"-out", out}, args...)...)
	cmd.Dir = root
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("pluxy-pack %s: %w", strings.Join(args, " "), err)
	}
	return nil
}

func readPacked(out string, keep func(id string, offer json.RawMessage) bool) ([]packedPackage, error) {
	bundled := filepath.Join(out, "bundled")
	b, err := os.ReadFile(filepath.Join(bundled, "index.json"))
	if err != nil {
		return nil, err
	}
	var ix struct {
		Packages map[string]json.RawMessage `json:"packages"`
	}
	if err := json.Unmarshal(b, &ix); err != nil {
		return nil, err
	}
	var packed []packedPackage
	for _, id := range slices.Sorted(maps.Keys(ix.Packages)) {
		offer := ix.Packages[id]
		if !keep(id, offer) {
			continue
		}
		var listed struct {
			Releases []struct {
				Artifacts map[string]struct {
					URL string `json:"url"`
				} `json:"artifacts"`
			} `json:"releases"`
		}
		if err := json.Unmarshal(offer, &listed); err != nil {
			return nil, err
		}
		files := map[string][]byte{}
		for _, r := range listed.Releases {
			for _, a := range r.Artifacts {
				if files[a.URL], err = os.ReadFile(filepath.Join(bundled, a.URL)); err != nil {
					return nil, err
				}
			}
		}
		packed = append(packed, packedPackage{id: id, offer: offer, files: files})
	}
	return packed, nil
}

func writeRegistry(dir, folder, testext, uiRoot string, packed []packedPackage) (string, error) {
	prog, err := os.ReadFile(testext)
	if err != nil {
		return "", err
	}
	reg := filepath.Join(dir, folder)
	if err := os.Mkdir(reg, 0o755); err != nil {
		return "", err
	}
	pkgs := map[string]any{}
	for _, p := range testPackages {
		ui, err := pageFiles(uiRoot, p.fixture)
		if err != nil {
			return "", err
		}
		archive, err := packageArchive(p, prog, ui)
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(reg, p.file), archive, 0o644); err != nil {
			return "", err
		}
		sum := sha256.Sum256(archive)
		offer := map[string]any{"releases": []any{map[string]any{
			"version": p.version, "protocol": []int{0},
			"artifacts": map[string]any{platform: map[string]any{
				"url": p.file, "sha256": hex.EncodeToString(sum[:]), "size": len(archive),
			}},
		}}}
		for name, value := range map[string]string{"title": p.title, "summary": p.summary, "kind": p.kind, "tier": p.tier} {
			if value != "" {
				offer[name] = value
			}
		}
		if len(packed) > 0 {
			offer["permissions"] = uiPermissions(p)
		}
		pkgs[p.id] = offer
	}
	version := 0
	for _, p := range packed {
		for name, body := range p.files {
			if err := os.WriteFile(filepath.Join(reg, name), body, 0o644); err != nil {
				return "", err
			}
		}
		pkgs[p.id] = p.offer
		version = 1
	}
	index, err := json.Marshal(map[string]any{"registry_version": version, "packages": pkgs})
	if err != nil {
		return "", err
	}
	path := filepath.Join(reg, "index.json")
	if err := os.WriteFile(path, index, 0o644); err != nil {
		return "", err
	}
	return path, nil
}

func uiPermissions(p pkg) []string {
	if ui, ok := p.ui.(map[string]any); ok {
		if permissions, ok := ui["permissions"].([]string); ok {
			return permissions
		}
	}
	return []string{}
}

func pageFiles(uiRoot, fixture string) (map[string][]byte, error) {
	if fixture == "" {
		return nil, nil
	}
	files := map[string][]byte{}
	dir := filepath.Join(uiRoot, "e2e", "fixtures", fixture)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.Type().IsRegular() {
			if files[e.Name()], err = os.ReadFile(filepath.Join(dir, e.Name())); err != nil {
				return nil, err
			}
		}
	}
	if files["pluxy-page.js"], err = os.ReadFile(filepath.Join(uiRoot, "extension-pages", "pluxy-page.js")); err != nil {
		return nil, err
	}
	return files, nil
}

func packageArchive(p pkg, prog []byte, ui map[string][]byte) ([]byte, error) {
	programName := "testext" + exe
	var m []byte
	var err error
	if p.program != "" {
		programName = filepath.Base(p.program)
		if prog, err = os.ReadFile(p.program); err != nil {
			return nil, err
		}
		m, err = programManifest(p.manifestFile, programName)
	} else {
		mf := manifest{
			ID: p.id, Version: p.version, Protocol: []int{0},
			Programs: map[string]string{platform: "bin/" + programName},
			UI:       p.ui, Config: p.config,
		}
		if p.contributes != nil {
			mf.ManifestVersion, mf.Title, mf.Summary, mf.Contributes = 2, p.title, p.summary, p.contributes
		}
		m, err = json.Marshal(mf)
	}
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	type entry struct {
		name string
		mode int64
		body []byte
	}
	entries := []entry{{"pluxy-extension.json", 0o644, m}, {"bin/", 0o755, nil}, {"bin/" + programName, 0o755, prog}}
	if len(ui) > 0 {
		entries = append(entries, entry{"ui/", 0o755, nil})
		for _, name := range slices.Sorted(maps.Keys(ui)) {
			entries = append(entries, entry{"ui/" + name, 0o644, ui[name]})
		}
	}
	for _, f := range entries {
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

func programManifest(file, program string) ([]byte, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	m["programs"] = map[string]string{platform: "bin/" + program}
	return json.Marshal(m)
}

func managementKey(path string) (string, error) {
	if path == "" {
		return randomKey()
	}
	b, err := os.ReadFile(path)
	if err == nil {
		if k := strings.TrimSpace(string(b)); k != "" {
			return k, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("reading key file %s: %w", path, err)
	}
	k, err := randomKey()
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(k+"\n"), 0o600); err != nil {
		return "", fmt.Errorf("writing key file %s: %w", path, err)
	}
	return k, nil
}

func randomKey() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func writeConfig(dir, clientKey, mgmtKey, listen string, remote, firstRun bool, demo *demoSetup, store *storeSetup) (string, error) {
	cfg := map[string]any{
		"listen":          listen,
		"client_keys":     []string{clientKey},
		"management_key":  mgmtKey,
		"credentials_dir": filepath.Join(dir, "credentials"),
		"logs":            map[string]any{"to_file": true},
		"packages":        map[string]any{"dir": filepath.Join(dir, "packages")},
		"extension": map[string]any{
			"manifest": filepath.Join(dir, "local", "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id": "local-1", "models": []string{"fake-model"},
				"credential": map[string]any{"kind": "api_key", "api_key": "fake-upstream-key"},
			}},
		},
		"extensions": map[string]any{"test/alpha": map[string]any{"accounts": []any{
			map[string]any{
				"id": "alpha-1", "models": []string{"alpha-model"},
				"credential": map[string]any{"kind": "api_key", "api_key": "fake-alpha-key"},
			},
			map[string]any{
				"id": "alpha-2", "models": []string{"alpha-model"},
				"credential": map[string]any{"kind": "api_key", "api_key": "fake-alpha-key-2"},
			},
		}}},
	}
	if firstRun {
		delete(cfg, "extension")
		delete(cfg, "extensions")
	}
	switch {
	case demo != nil && demo.pool:
		if err := poolConfig(cfg, demo, dir); err != nil {
			return "", err
		}
	case demo != nil:
		demoConfig(cfg, demo)
	}
	if store != nil {
		store.configure(cfg)
	}
	if remote {
		cfg["management_allow_remote"] = true
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

type core struct {
	cmd       *exec.Cmd
	listening chan string
	done      chan struct{}
	err       error
}

func startCore(bin, cfgPath, index string, env []string) (*core, error) {
	cmd := exec.Command(bin, "-config", cfgPath, "-bundled", index, "-watch-interval", "0")
	cmd.Env = env
	testenv.Interruptible(cmd)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c := &core{cmd: cmd, listening: make(chan string, 1), done: make(chan struct{})}
	go func() {
		sc := bufio.NewScanner(stderr)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			line := sc.Text()
			fmt.Fprintln(os.Stderr, "core: "+line)
			if addr, ok := strings.CutPrefix(line, "pluxy: listening on "); ok {
				select {
				case c.listening <- addr:
				default:
				}
			}
		}
		_, _ = io.Copy(io.Discard, stderr)
		c.err = cmd.Wait()
		close(c.done)
	}()
	return c, nil
}

func (c *core) waitListening(ctx context.Context) (string, error) {
	select {
	case base := <-c.listening:
		return base, nil
	case <-c.done:
		return "", fmt.Errorf("core exited before listening: %v", c.err)
	case <-ctx.Done():
		return "", errors.New("interrupted before core listened")
	}
}

func (c *core) stop() {
	_ = testenv.Interrupt(c.cmd.Process)
	timer := time.NewTimer(stopTimeout)
	defer timer.Stop()
	select {
	case <-c.done:
	case <-timer.C:
		_ = c.cmd.Process.Kill()
		<-c.done
	}
}

func installPackage(base, key, id string) error {
	body := strings.NewReader(`{"id":"` + id + `","registry":"bundled","enable":true}`)
	req, err := http.NewRequest(http.MethodPost, base+"/v0/management/packages", body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: startTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("install %s: %w", id, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := bounded.ReadAll(resp.Body, 512)
		return fmt.Errorf("install %s: status %d: %s", id, resp.StatusCode, b)
	}
	return nil
}

func disablePackage(base, key, id string) error {
	req, err := http.NewRequest(http.MethodPost, base+"/v0/management/packages/"+id+"/disable", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	client := &http.Client{Timeout: stopTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("disable %s: %w", id, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := bounded.ReadAll(resp.Body, 512)
		return fmt.Errorf("disable %s: status %d: %s", id, resp.StatusCode, body)
	}
	return nil
}
