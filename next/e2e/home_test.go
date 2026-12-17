package e2e

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/testenv"
)

type pluxyHome struct {
	env     []string
	homeCfg string
	appCfg  string
}

func newPluxyHome(t *testing.T) pluxyHome {
	t.Helper()
	root := t.TempDir()
	data := testenv.DataHome(root)
	env := []string{"HOME=" + root, "XDG_DATA_HOME=" + data, "PLUXY_INIT_PORT=0", "PATH=" + os.Getenv("PATH")}
	if runtime.GOOS == "windows" {
		env = append(env, "LOCALAPPDATA="+data)
	}
	return pluxyHome{
		env:     env,
		homeCfg: filepath.Join(data, "pluxy", "config.json"),
		appCfg:  filepath.Join(data, "dev.pluxy.desktop", "core", "config.json"),
	}
}

func (h pluxyHome) run(t *testing.T, dir string, extra []string, args ...string) cliResult {
	t.Helper()
	return runCLIIn(t, dir, append(append([]string{}, h.env...), extra...), args...)
}

func managementKeyIn(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		ManagementKey string `json:"management_key"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil || cfg.ManagementKey == "" {
		t.Fatalf("%s: no management key: %v", path, err)
	}
	return cfg.ManagementKey
}

func TestPluxysHomeFromAnyFolder(t *testing.T) {
	t.Parallel()
	h := newPluxyHome(t)
	r := h.run(t, t.TempDir(), nil, "init", "-port", "0")
	if r.code != 0 || !strings.Contains(r.stdout, "wrote "+h.homeCfg) {
		t.Fatalf("init: %s", r)
	}
	serveDir := t.TempDir()
	base, logs, _, err := startCoreDir(t, h.env, serveDir, filepath.Join(binDir, "pluxy"), "serve", "-watch-interval", "0")
	if err != nil {
		t.Fatal(err)
	}
	if !logs.contains("config: " + h.homeCfg + " (pluxy's home)") {
		t.Errorf("serve did not say it serves pluxy's home's config")
	}
	if _, err := os.Stat(filepath.Join(serveDir, "config.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("serve wrote a config.json in the folder it ran in: %v", err)
	}

	elsewhere := t.TempDir()
	if r := h.run(t, elsewhere, nil, "status"); r.code != 0 {
		t.Fatalf("status from another folder: %s", r)
	}
	if r := h.run(t, elsewhere, nil, "status", "--verbose"); r.code != 0 || !strings.Contains(r.stderr, "core at "+base+", its address from "+h.homeCfg+" (pluxy's home), its management key from core's local key, "+filepath.Join(filepath.Dir(h.homeCfg), "state", "local-management-key")) {
		t.Errorf("status --verbose: %s", r)
	}

	oldHash := managementKeyIn(t, h.homeCfg)
	if r := h.run(t, elsewhere, nil, "key", "management"); r.code != 0 || !strings.Contains(r.stdout, filepath.Join(filepath.Dir(h.homeCfg), "state", "local-management-key")) || strings.Contains(r.stdout+r.stderr, oldHash) {
		t.Errorf("key management: %s", r)
	}
	if r := h.run(t, elsewhere, nil, "key", "management", "--show-key"); r.code == 0 || r.stdout != "" || !strings.Contains(r.stderr, "only a hash") {
		t.Errorf("key management --show-key: %s", r)
	}
	r = h.run(t, elsewhere, nil, "key", "rotate-management", "--yes", "--show-key")
	shown := strings.TrimSpace(r.stdout)
	if r.code != 0 || shown == "" || managementKeyIn(t, h.homeCfg) == oldHash {
		t.Fatalf("rotate --show-key: %s", r)
	}
	if r := h.run(t, elsewhere, []string{"PLUXY_MANAGEMENT_KEY=" + shown}, "status"); r.code != 0 {
		t.Errorf("status with the key shown: %s", r)
	}
	r = h.run(t, elsewhere, nil, "key", "rotate-management", "--yes")
	if r.code != 0 || r.stdout != "" || !strings.Contains(r.stderr, "nobody holds it") {
		t.Fatalf("rotate: %s", r)
	}
	if r := h.run(t, elsewhere, nil, "status"); r.code != 0 {
		t.Errorf("status after the rotation: %s", r)
	}
	if r := h.run(t, elsewhere, []string{"PLUXY_MANAGEMENT_KEY=" + shown}, "status"); r.code != 4 {
		t.Errorf("status with the old key: %s, want exit 4", r)
	}

	own, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ownCfg := filepath.Join(own, "config.json")
	if err := os.WriteFile(ownCfg, []byte(`{"listen": "127.0.0.1:1", "client_keys": ["fake-client-key-1"], "management_key": "fake-folder-key"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	r = h.run(t, own, nil, "status", "--verbose")
	if r.code != 0 || !strings.Contains(r.stderr, "core at "+base) || !strings.Contains(r.stderr, ownCfg+", in this folder, was not read: pass --config config.json to use it") {
		t.Errorf("status in a folder with its own config.json: %s", r)
	}
	if r := h.run(t, own, nil, "status", "--config", "config.json"); r.code != 3 {
		t.Errorf("status --config config.json: %s, want exit 3, the file's address", r)
	}

	ownServe := t.TempDir()
	if err := os.WriteFile(filepath.Join(ownServe, "config.json"), []byte(`{"listen": "127.0.0.1:0", "client_keys": ["fake-client-key-1"], "management_key": "fake-folder-key"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, logs, _, err = startCoreDir(t, h.env, ownServe, filepath.Join(binDir, "pluxy"), "serve", "-config", "config.json", "-watch-interval", "0", "-safe-mode")
	if err != nil {
		t.Fatal(err)
	}
	if logs.contains("(pluxy's home)") {
		t.Errorf("serve -config config.json served pluxy's home")
	}
}

func TestServeIgnoresAConfigJSONInTheFolder(t *testing.T) {
	t.Parallel()
	h := newPluxyHome(t)
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	folderCfg := filepath.Join(folder, "config.json")
	body := `{"listen": "127.0.0.1:0", "client_keys": ["fake-client-key-1"], "management_key": "fake-folder-key"}`
	if err := os.WriteFile(folderCfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	_, logs, _, err := startCoreDir(t, h.env, folder, filepath.Join(binDir, "pluxy"), "serve", "-watch-interval", "0", "-safe-mode")
	if err != nil {
		t.Fatal(err)
	}
	if !logs.contains("config: "+h.homeCfg+" (pluxy's home)") || !logs.contains("config: "+folderCfg+", in this folder, was not used: pluxy serve -config config.json serves it") {
		t.Errorf("serve in a folder with a config.json did not serve pluxy's home and name the file it left")
	}
	if got, err := os.ReadFile(folderCfg); err != nil || string(got) != body {
		t.Errorf("serve changed the config.json in the folder: %q %v", got, err)
	}
}

func TestPluxysHomeNotFound(t *testing.T) {
	t.Parallel()
	h := newPluxyHome(t)
	r := h.run(t, t.TempDir(), nil, "status")
	if r.code != 5 || !strings.Contains(r.stderr, "there is no config in pluxy's home, "+h.homeCfg) || !strings.Contains(r.stderr, "pluxy serve") {
		t.Errorf("status with no config anywhere: %s", r)
	}

	if err := os.MkdirAll(filepath.Dir(h.appCfg), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.appCfg, []byte(`{"listen": "127.0.0.1:1", "client_keys": ["fake-client-key-1"], "management_key": "fake-app-core-key"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	r = h.run(t, t.TempDir(), nil, "serve")
	if r.code != 1 || !strings.Contains(r.stderr, "desktop app keeps a pluxy of its own") || !strings.Contains(r.stderr, h.appCfg) || !strings.Contains(r.stderr, "none was written") {
		t.Errorf("serve beside the app's own core: %s", r)
	}
	if _, err := os.Stat(filepath.Dir(h.homeCfg)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the refused serve made pluxy's home: %v", err)
	}
	r = h.run(t, t.TempDir(), nil, "status")
	if r.code != 3 || !strings.Contains(r.stderr, "using the desktop app's pluxy at http://127.0.0.1:1 ("+h.appCfg+")") ||
		!strings.Contains(r.stderr, "Start the desktop app") || !strings.Contains(r.stderr, "pluxy serve -config "+shellArg(h.appCfg)) {
		t.Errorf("status beside the app's own core, which is not running: %s", r)
	}
	if strings.Count(r.stderr, "pluxy serve") != strings.Count(r.stderr, "pluxy serve -config ") {
		t.Errorf("status beside the app's own core offers a plain pluxy serve, which refuses: %s", r)
	}
	r = h.run(t, t.TempDir(), nil, "key", "management")
	if r.code != 5 || r.stdout != "" || !strings.Contains(r.stderr, h.homeCfg) || !strings.Contains(r.stderr, "--config "+shellArg(h.appCfg)) {
		t.Errorf("key management beside the app's own core: %s", r)
	}
}

func shellArg(s string) string {
	if strings.ContainsAny(s, " \t") {
		return `"` + s + `"`
	}
	return s
}
