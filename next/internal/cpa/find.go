package cpa

import (
	"cmp"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/internal/legacy"
	"github.com/stdotwork/pluxy/next/internal/private"
)

const (
	maxConfigBytes = 4 << 20
	defaultPort    = 8317

	foundProcess = "process"
	foundService = "service"
	foundApp     = "app"
	foundFolder  = "folder"
)

type Env struct {
	Home  string
	Proc  string
	UID   int
	table processTable
}

func (e Env) processTable() processTable {
	switch {
	case e.table != nil:
		return e.table
	case e.Proc == "":
		return systemTable()
	}
	return nil
}

func (e Env) procRoot() string { return cmp.Or(e.Proc, "/proc") }

type Setup struct {
	Config    string
	AuthDir   string
	Address   string
	TLS       bool
	Found     string
	Runner    *Runner
	Unit      string
	Autostart string
}

type Runner struct {
	PID     int
	Exe     string
	Args    []string
	Cwd     string
	Started uint64
	Unit    string
	System  bool
	App     string
}

func Find(env Env) []Setup {
	home, ok := resolveHome(env.Home)
	if !ok {
		return nil
	}
	var setups []*Setup
	var files []os.FileInfo
	add := func(path, found string, runner *Runner) *Setup {
		config, ok := resolveConfig(home, path)
		if !ok {
			return nil
		}
		info, err := os.Stat(config)
		if err != nil {
			return nil
		}
		var setup *Setup
		for i, f := range files {
			if os.SameFile(f, info) {
				setup = setups[i]
				break
			}
		}
		if setup == nil {
			setup = &Setup{Config: config, Found: found}
			setups = append(setups, setup)
			files = append(files, info)
		}
		if runner != nil && (setup.Runner == nil || runner.PID < setup.Runner.PID) {
			setup.Runner = runner
			setup.Found = found
		}
		return setup
	}
	for _, p := range scanProcesses(env) {
		runner := p.Runner
		add(p.config, p.found, &runner)
	}
	for _, u := range serviceConfigs(env.Home) {
		if s := add(u.config, foundService, nil); s != nil && s.Unit == "" {
			s.Unit = u.name
		}
	}
	for _, a := range autostartConfigs(env.Home) {
		if s := add(a.config, foundApp, nil); s != nil && s.Autostart == "" {
			s.Autostart = a.name
		}
	}
	inHome := map[string]bool{}
	if entries, err := os.ReadDir(env.Home); err == nil {
		for _, e := range entries {
			inHome[e.Name()] = true
		}
	}
	for _, name := range []string{".cli-proxy-api", "cliproxyapi", "CLIProxyAPI"} {
		if inHome[name] {
			add(filepath.Join(env.Home, name, "config.yaml"), foundFolder, nil)
		}
	}
	out := make([]Setup, 0, len(setups))
	for _, setup := range setups {
		setup.AuthDir, setup.Address, setup.TLS = describe(filepath.Clean(env.Home), setup.Config)
		out = append(out, *setup)
	}
	slices.SortFunc(out, func(a, b Setup) int {
		if (a.Runner != nil) != (b.Runner != nil) {
			if a.Runner != nil {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Config, b.Config)
	})
	return out
}

func Load(env Env, config string) (Setup, error) {
	home, ok := resolveHome(env.Home)
	if !ok {
		return Setup{}, fmt.Errorf("the home folder %q cannot be read", env.Home)
	}
	resolved, err := filepath.EvalSymlinks(config)
	if err != nil {
		return Setup{}, err
	}
	if !within(home, resolved) {
		return Setup{}, fmt.Errorf("%s is not inside the home folder %s; pluxy switches only from a CLIProxyAPI setup of the user it runs as", config, home)
	}
	path, ok := resolveConfig(home, config)
	if !ok {
		return Setup{}, fmt.Errorf("%s is not a file", config)
	}
	s := Setup{Config: path, Found: foundFolder}
	s.AuthDir, s.Address, s.TLS = describe(filepath.Clean(env.Home), path)
	for _, u := range serviceConfigs(env.Home) {
		if got, ok := resolveConfig(home, u.config); ok && sameFile(got, path) && s.Unit == "" {
			s.Unit, s.Found = u.name, foundService
		}
	}
	for _, a := range autostartConfigs(env.Home) {
		if got, ok := resolveConfig(home, a.config); ok && sameFile(got, path) && s.Autostart == "" {
			s.Autostart, s.Found = a.name, foundApp
		}
	}
	if rs := Runners(env, path); len(rs) > 0 {
		s.Runner, s.Found = rs[0], foundProcess
	}
	return s, nil
}

func Runners(env Env, config string) []*Runner {
	home, ok := resolveHome(env.Home)
	if !ok {
		return nil
	}
	want, ok := resolveConfig(home, config)
	if !ok {
		return nil
	}
	var out []*Runner
	for _, p := range scanProcesses(env) {
		if got, ok := resolveConfig(home, p.config); ok && sameFile(got, want) {
			runner := p.Runner
			out = append(out, &runner)
		}
	}
	slices.SortFunc(out, func(a, b *Runner) int { return a.PID - b.PID })
	return out
}

func resolveHome(home string) (string, bool) {
	if !filepath.IsAbs(home) {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(home)
	if err != nil {
		return "", false
	}
	return resolved, true
}

func resolveConfig(home, path string) (string, bool) {
	if !filepath.IsAbs(path) {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || !within(home, resolved) {
		return "", false
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	return resolved, true
}

func sameFile(a, b string) bool {
	if a == b {
		return true
	}
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ia, ib)
}

func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func describe(home, config string) (authDir, address string, tls bool) {
	authDir = filepath.Join(home, ".cli-proxy-api")
	address = ":" + strconv.Itoa(defaultPort)
	file, err := private.Open(config)
	if err != nil {
		return authDir, address, false
	}
	defer file.Close()
	b, err := bounded.ReadAll(file, maxConfigBytes)
	if err != nil {
		return authDir, address, false
	}
	var doc map[string]any
	if yaml.Unmarshal(b, &doc) != nil {
		return authDir, address, false
	}
	address = addressOf(doc)
	tls = tlsOn(doc)
	named := ""
	if res, err := legacy.Translate(b); err == nil {
		named = res.AuthDir
	} else {
		named = rawAuthDir(doc)
	}
	return authDirPath(home, filepath.Dir(config), named, authDir), address, tls
}

func tlsOn(doc map[string]any) bool {
	server, _ := doc["server"].(map[string]any)
	t, ok := server["tls"].(map[string]any)
	if !ok {
		t, _ = doc["tls"].(map[string]any)
	}
	on, _ := t["enable"].(bool)
	return on
}

func rawAuthDir(doc map[string]any) string {
	if oauth, ok := doc["oauth"].(map[string]any); ok {
		if dir, ok := oauth["auth-dir"].(string); ok {
			return dir
		}
	}
	dir, _ := doc["auth-dir"].(string)
	return dir
}

func authDirPath(home, configDir, named, fallback string) string {
	named = strings.TrimSpace(named)
	switch {
	case named == "":
		return fallback
	case named == "~":
		return home
	case strings.HasPrefix(named, "~/"):
		return filepath.Join(home, named[2:])
	case filepath.IsAbs(named):
		return filepath.Clean(named)
	default:
		return filepath.Join(configDir, named)
	}
}

func addressOf(doc map[string]any) string {
	server, _ := doc["server"].(map[string]any)
	host, port := "", 0
	hostValue, hasHost := server["host"]
	if !hasHost {
		hostValue = doc["host"]
	}
	if s, ok := hostValue.(string); ok {
		host = strings.Trim(strings.TrimSpace(s), "[]")
	}
	portValue, hasPort := server["port"]
	if !hasPort {
		portValue = doc["port"]
	}
	port = portOf(portValue)
	if port == 0 {
		port = defaultPort
	}
	if host == "" {
		return ":" + strconv.Itoa(port)
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

func portOf(v any) int {
	n := 0
	switch p := v.(type) {
	case int:
		n = p
	case int64:
		n = int(p)
	case uint64:
		if p <= 65535 {
			n = int(p)
		}
	case string:
		n, _ = strconv.Atoi(strings.TrimSpace(p))
	}
	if n < 1 || n > 65535 {
		return 0
	}
	return n
}
