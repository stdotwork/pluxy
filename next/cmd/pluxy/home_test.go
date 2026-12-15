package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/core"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/internal/testenv"
)

type testHome struct {
	env     map[string]string
	homeCfg string
	appCfg  string
	appArg  string
}

func newTestHome(t *testing.T) *testHome {
	t.Helper()
	root := t.TempDir()
	data := testenv.DataHome(root)
	env := map[string]string{"HOME": root, "XDG_DATA_HOME": data}
	if runtime.GOOS == "windows" {
		env["LOCALAPPDATA"] = data
	}
	return &testHome{
		env:     env,
		homeCfg: filepath.Join(data, "pluxy", "config.json"),
		appCfg:  filepath.Join(data, "dev.pluxy.desktop", "core", "config.json"),
		appArg:  quoteArg(filepath.Join(data, "dev.pluxy.desktop", "core", "config.json")),
	}
}

func (h *testHome) getenv(k string) string { return h.env[k] }

func (h *testHome) setenv(t *testing.T) {
	t.Helper()
	for k, v := range h.env {
		t.Setenv(k, v)
	}
}

func writeConfig(t *testing.T, path string, port int, key string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf(`{"listen": "127.0.0.1:%d", "client_keys": ["fake-client-key-1"], "management_key": %q}`, port, key)
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
}

func emptyFolder(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	return dir
}

func mustContain(t *testing.T, what, got string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(got, w) {
			t.Errorf("%s: %q does not say %q", what, got, w)
		}
	}
}

func TestFindCoreOrder(t *testing.T) {
	t.Run("nothing anywhere", func(t *testing.T) {
		h := newTestHome(t)
		emptyFolder(t)
		_, err := findCore(where{getenv: h.getenv})
		if err == nil {
			t.Fatal("found a core with no config anywhere")
		}
		mustContain(t, "no config", err.Error(), "there is no config in pluxy's home, "+h.homeCfg, "pluxy serve", "pluxy init", "--config <file>", "--url and --key")
		if strings.Contains(err.Error(), "desktop app") {
			t.Errorf("no config: %v names the desktop app, which has no core here", err)
		}
	})
	t.Run("PLUXY_HOME names the home", func(t *testing.T) {
		h := newTestHome(t)
		emptyFolder(t)
		other := filepath.Join(t.TempDir(), "elsewhere")
		h.env["PLUXY_HOME"] = other
		writeConfig(t, h.homeCfg, 18401, "fake-default-home-key")
		_, err := findCore(where{getenv: h.getenv})
		if err == nil {
			t.Fatal("PLUXY_HOME names an empty folder, and a core was found")
		}
		mustContain(t, "empty PLUXY_HOME", err.Error(), filepath.Join(other, "config.json"), "(from PLUXY_HOME)")
		writeConfig(t, filepath.Join(other, "config.json"), 18402, "fake-pluxy-home-key")
		got, err := findCore(where{getenv: h.getenv})
		if err != nil || got.url != "http://127.0.0.1:18402" || got.key != "fake-pluxy-home-key" || got.configFrom != fromHome {
			t.Errorf("PLUXY_HOME: %+v %v", got, err)
		}
		h.env["PLUXY_HOME"] = "relative/home"
		_, err = findCore(where{getenv: h.getenv})
		if err == nil || !strings.Contains(err.Error(), `PLUXY_HOME="relative/home" is not an absolute path`) {
			t.Errorf("relative PLUXY_HOME: %v", err)
		}
	})
	t.Run("only the app's own core", func(t *testing.T) {
		h := newTestHome(t)
		emptyFolder(t)
		writeConfig(t, h.appCfg, 18403, "fake-app-core-key")
		_, err := findCore(where{getenv: h.getenv})
		if err == nil {
			t.Fatal("the app's own core was called without --config")
		}
		mustContain(t, "app's core", err.Error(), "pluxy's home for this terminal, "+filepath.Dir(h.homeCfg)+", has no pluxy", "desktop app", "the same command with --config "+h.appArg, "pluxy init", "pluxy serve -config "+h.appArg)
		if n, withConfig := strings.Count(err.Error(), "pluxy serve"), strings.Count(err.Error(), "pluxy serve -config "); n != withConfig {
			t.Errorf("app's core: %v offers a plain pluxy serve, which refuses here", err)
		}
		var out, errOut bytes.Buffer
		code := runCLIWithInput([]string{"update"}, strings.NewReader(""), &out, &errOut, h.getenv, false)
		if strings.Contains(errOut.String(), "using the desktop app's pluxy") {
			t.Errorf("update called the app's core: %d %q", code, errOut.String())
		}
		got, err := findCore(where{getenv: h.getenv, useApp: true})
		if err != nil || got.config != h.appCfg || got.configFrom != fromApp || got.url != "http://127.0.0.1:18403" {
			t.Errorf("useApp: %+v %v", got, err)
		}
		h.env["PLUXY_HOME"] = filepath.Dir(h.homeCfg)
		if _, err := findCore(where{getenv: h.getenv, useApp: true}); err == nil {
			t.Error("PLUXY_HOME names a home with no config, and the app's core was called")
		}
		delete(h.env, "PLUXY_HOME")
		out.Reset()
		errOut.Reset()
		for _, c := range []struct {
			args []string
			want string
		}{
			{[]string{"account", "set", "acct-1", "label=a b"}, `run: pluxy account set --config ` + h.appArg + ` acct-1 "label=a b".`},
			{[]string{"account", "remove", "--", "-acct"}, "run: pluxy account remove --config " + h.appArg + " -- -acct."},
		} {
			errOut.Reset()
			_, err := findCore(where{command: commandLine(&command{words: strings.Join(c.args[:2], " ")}, slices.DeleteFunc(slices.Clone(c.args[2:]), func(a string) bool { return a == "--" })), getenv: h.getenv})
			mustContain(t, strings.Join(c.args, " "), err.Error(), c.want)
		}
	})
	t.Run("pluxy's home from any folder", func(t *testing.T) {
		h := newTestHome(t)
		emptyFolder(t)
		writeConfig(t, h.homeCfg, 18404, "fake-home-key")
		got, err := findCore(where{getenv: h.getenv})
		if err != nil || got.url != "http://127.0.0.1:18404" || got.key != "fake-home-key" || got.config != h.homeCfg || got.configFrom != fromHome {
			t.Fatalf("home: %+v %v", got, err)
		}
		mustContain(t, "describe", got.describe(), "core at http://127.0.0.1:18404", "its address and management key from "+h.homeCfg+" (pluxy's home)")
	})
	t.Run("--config, the environment and the flags come before pluxy's home", func(t *testing.T) {
		h := newTestHome(t)
		writeConfig(t, h.homeCfg, 18405, "fake-home-key")
		dir := emptyFolder(t)
		writeConfig(t, filepath.Join(dir, "config.json"), 18406, "fake-folder-key")
		got, err := findCore(where{getenv: h.getenv})
		if err != nil || got.url != "http://127.0.0.1:18405" || got.key != "fake-home-key" || got.configFrom != fromHome {
			t.Fatalf("folder and home: %+v %v", got, err)
		}
		if got := ignoredFolderConfig(h.homeCfg); got != filepath.Join(dir, "config.json") {
			t.Errorf("ignoredFolderConfig = %q", got)
		}
		if path, src, err := defaultConfig(h.getenv); err != nil || path != h.homeCfg || src != fromHome {
			t.Errorf("defaultConfig with config.json here: %q %v %v", path, src, err)
		}
		named := filepath.Join(t.TempDir(), "named.json")
		writeConfig(t, named, 18407, "fake-named-key")
		got, err = findCore(where{configFlag: named, getenv: h.getenv})
		if err != nil || got.url != "http://127.0.0.1:18407" || got.key != "fake-named-key" || got.configFrom != fromFlag {
			t.Errorf("--config: %+v %v", got, err)
		}
		h.env["PLUXY_URL"], h.env["PLUXY_MANAGEMENT_KEY"] = "http://127.0.0.1:18408", "fake-env-key"
		got, err = findCore(where{configFlag: named, getenv: h.getenv})
		if err != nil || got.url != "http://127.0.0.1:18408" || got.key != "fake-env-key" || got.config != "" || got.urlFrom != "PLUXY_URL" || got.keyFrom != "PLUXY_MANAGEMENT_KEY" {
			t.Errorf("environment: %+v %v", got, err)
		}
		got, err = findCore(where{urlFlag: "http://127.0.0.1:18409", keyFlag: "fake-flag-key", getenv: h.getenv})
		if err != nil || got.url != "http://127.0.0.1:18409" || got.key != "fake-flag-key" || got.urlFrom != "--url" || got.keyFrom != "--key" {
			t.Errorf("flags: %+v %v", got, err)
		}
	})
	t.Run("an address given, the key from pluxy's home", func(t *testing.T) {
		h := newTestHome(t)
		emptyFolder(t)
		writeConfig(t, h.homeCfg, 18410, "fake-home-key")
		h.env["PLUXY_URL"] = "http://127.0.0.1:18411"
		got, err := findCore(where{getenv: h.getenv})
		if err != nil || got.url != "http://127.0.0.1:18411" || got.key != "fake-home-key" || got.urlFrom != "PLUXY_URL" || got.keyFrom != fromConfig {
			t.Fatalf("address given: %+v %v", got, err)
		}
		mustContain(t, "describe", got.describe(), "its address from PLUXY_URL", "its management key from "+h.homeCfg)
	})
}

func TestVerboseNamesTheConfig(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fake-home-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write([]byte(`{"version":"dev"}`))
	}))
	defer srv.Close()
	h := newTestHome(t)
	emptyFolder(t)
	writeConfig(t, h.homeCfg, srv.Listener.Addr().(*net.TCPAddr).Port, "fake-home-key")
	var out, errOut bytes.Buffer
	if code := runCLIWithInput([]string{"status", "--verbose"}, strings.NewReader(""), &out, &errOut, h.getenv, false); code != exitOK {
		t.Fatalf("status --verbose: %d %q", code, errOut.String())
	}
	want := fmt.Sprintf("pluxy: core at %s, its address and management key from %s (pluxy's home)\n", srv.URL, h.homeCfg)
	if errOut.String() != want {
		t.Errorf("status --verbose said\n%q, want\n%q", errOut.String(), want)
	}
	out.Reset()
	errOut.Reset()
	if code := runCLIWithInput([]string{"status"}, strings.NewReader(""), &out, &errOut, h.getenv, false); code != exitOK || errOut.Len() != 0 {
		t.Errorf("status: %d %q", code, errOut.String())
	}
}

func TestInitWritesPluxysHome(t *testing.T) {
	h := newTestHome(t)
	dir := emptyFolder(t)
	var out, errOut bytes.Buffer
	if code := initConfig([]string{"-port", "0"}, &out, &errOut, h.getenv); code != exitOK {
		t.Fatalf("init: %d %q", code, errOut.String())
	}
	mustContain(t, "init", out.String(), "wrote "+h.homeCfg)
	mustContain(t, "init's note", errOut.String(), "pluxy's home", "from any folder")
	if private, err := testenv.PrivateFile(h.homeCfg); err != nil || !private {
		t.Fatalf("home config: private %v, %v", private, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "config.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("init wrote config.json in the current folder too: %v", err)
	}
	first, _ := os.ReadFile(h.homeCfg)
	out.Reset()
	errOut.Reset()
	if code := initConfig([]string{"-port", "0"}, &out, &errOut, h.getenv); code != exitChange {
		t.Errorf("init again: %d, want %d", code, exitChange)
	}
	mustContain(t, "init again", errOut.String(), h.homeCfg+" already exists", "pluxy serve,")
	if again, _ := os.ReadFile(h.homeCfg); !bytes.Equal(first, again) {
		t.Error("init replaced pluxy's home's config")
	}

	h2 := newTestHome(t)
	dir2 := emptyFolder(t)
	folderCfg := filepath.Join(dir2, "config.json")
	writeConfig(t, folderCfg, 18412, "fake-folder-key")
	before, _ := os.ReadFile(folderCfg)
	out.Reset()
	errOut.Reset()
	if code := initConfig([]string{"-port", "0"}, &out, &errOut, h2.getenv); code != exitOK {
		t.Fatalf("init beside config.json: %d %q", code, errOut.String())
	}
	mustContain(t, "init beside config.json", out.String(), "wrote "+h2.homeCfg)
	if after, _ := os.ReadFile(folderCfg); !bytes.Equal(before, after) {
		t.Error("init changed the config.json in the current folder")
	}
}

func TestNoSecondPluxyBesideTheApp(t *testing.T) {
	h := newTestHome(t)
	h.setenv(t)
	t.Setenv("PLUXY_INIT_PORT", "0")
	emptyFolder(t)
	writeConfig(t, h.appCfg, 18413, "fake-app-core-key")

	_, err := firstStart(h.homeCfg, true, false, listenFlag{})
	if err == nil {
		t.Fatal("a first start in pluxy's home wrote a config beside the app's own core")
	}
	mustContain(t, "refusal", err.Error(), h.homeCfg, h.appCfg, "none was written", "pluxy serve -config "+h.appArg, "pluxy init")
	if _, err := os.Stat(filepath.Dir(h.homeCfg)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the refused first start made pluxy's home: %v", err)
	}

	named := filepath.Join(t.TempDir(), "named", "config.json")
	if _, err := firstStart(named, false, false, listenFlag{}); err != nil {
		t.Errorf("first start at a named -config: %v", err)
	} else if _, err := os.Stat(named); err != nil {
		t.Errorf("first start at a named -config wrote nothing: %v", err)
	}

	var out, errOut bytes.Buffer
	if code := initConfig([]string{"-port", "0"}, &out, &errOut, h.getenv); code != exitOK {
		t.Fatalf("init beside the app's core: %d %q", code, errOut.String())
	}
	mustContain(t, "init beside the app's core", errOut.String(), "The desktop app keeps a separate pluxy at "+h.appCfg)
	if _, err := firstStart(h.homeCfg, true, false, listenFlag{}); err != nil {
		t.Errorf("start with pluxy's home's config beside the app's core: %v", err)
	}
}

func TestManagementKeyCommands(t *testing.T) {
	const oldKey = "fake-old-management-key"
	h := newTestHome(t)
	emptyFolder(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	writeConfig(t, h.homeCfg, ln.Addr().(*net.TCPAddr).Port, oldKey)
	c, err := core.Start(core.Options{ConfigPath: h.homeCfg, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	const (
		pass = iota
		dropAfter
		dropBefore
	)
	const (
		stagePath  = core.ManagementPrefix + "management-key/rotate/stage"
		commitPath = core.ManagementPrefix + "management-key/rotate/commit"
	)
	var mu sync.Mutex
	plan := map[string][]int{}
	lose := func(path string, fates ...int) {
		mu.Lock()
		defer mu.Unlock()
		plan[path] = fates
	}
	fate := func(path string) int {
		mu.Lock()
		defer mu.Unlock()
		if len(plan[path]) == 0 {
			return pass
		}
		f := plan[path][0]
		plan[path] = plan[path][1:]
		return f
	}
	mgmt := c.Management()
	mux := http.NewServeMux()
	mux.Handle(core.ManagementPrefix, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f := fate(r.URL.Path)
		if f == pass {
			mgmt.ServeHTTP(w, r)
			return
		}
		if f == dropAfter {
			mgmt.ServeHTTP(httptest.NewRecorder(), r)
		}
		if conn, _, err := http.NewResponseController(w).Hijack(); err == nil {
			conn.Close()
		}
	}))
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	defer srv.Close()
	base := "http://" + ln.Addr().String()

	run := func(env map[string]string, stdin string, tty bool, args ...string) (string, string, int) {
		var out, errOut bytes.Buffer
		getenv := func(k string) string {
			if v, ok := env[k]; ok {
				return v
			}
			return h.env[k]
		}
		code := runCLIWithInput(args, strings.NewReader(stdin), &out, &errOut, getenv, tty)
		return out.String(), errOut.String(), code
	}
	fileKey := func() string {
		t.Helper()
		cfg, err := server.LoadConfig(h.homeCfg)
		if err != nil {
			t.Fatal(err)
		}
		return cfg.ManagementKey
	}
	works := func(key string) bool {
		_, _, code := run(map[string]string{"PLUXY_URL": base, "PLUXY_MANAGEMENT_KEY": key}, "", false, "status")
		return code == exitOK
	}
	unchanged := func(name, key string) {
		t.Helper()
		if !server.KeyMatches(fileKey(), key) || !works(key) {
			t.Errorf("%s: the key changed or stopped working (the file's hash is of it: %v, works: %v)", name, server.KeyMatches(fileKey(), key), works(key))
		}
	}
	changed := func(name, old, shown string) {
		t.Helper()
		hash := fileKey()
		if !server.IsKeyHash(hash) || server.KeyMatches(hash, old) || works(old) {
			t.Errorf("%s: the key did not change (the file holds a hash: %v, old works: %v)", name, server.IsKeyHash(hash), works(old))
		}
		if shown != "" && (!server.KeyMatches(hash, shown) || !works(shown)) {
			t.Errorf("%s: the key shown is not the new key", name)
		}
	}
	if !server.IsKeyHash(fileKey()) {
		t.Fatalf("core did not put a hash of its clear key in the file: %q", fileKey())
	}

	out, errOut, code := run(nil, "", false, "key", "management")
	if code != exitOK || strings.Contains(out+errOut, oldKey) || strings.Contains(out+errOut, fileKey()) {
		t.Errorf("key management printed a key or failed: %d %q %q", code, out, errOut)
	}
	mustContain(t, "key management", out, "core's local key on this computer")
	mustContain(t, "key management", errOut, h.homeCfg+" (pluxy's home) keeps only a hash", "pluxy key rotate-management --show-key")
	if out, errOut, code := run(nil, "", false, "key", "management", "--show-key"); code != exitFailed || out != "" || !strings.Contains(errOut, "cannot be shown") {
		t.Errorf("key management --show-key: %d %q %q", code, out, errOut)
	}
	out, _, code = run(nil, "", false, "key", "management", "--json")
	var where map[string]string
	if code != exitOK || json.Unmarshal([]byte(out), &where) != nil || where["from"] != "local" || where["config"] != h.homeCfg {
		t.Errorf("key management --json: %d %q", code, out)
	}
	if out, _, code := run(map[string]string{"PLUXY_MANAGEMENT_KEY": "fake-env-key"}, "", false, "key", "management"); code != exitOK || !strings.Contains(out, "PLUXY_MANAGEMENT_KEY environment variable") {
		t.Errorf("key management with the key in the environment: %d %q", code, out)
	}

	for _, c := range []struct {
		env  map[string]string
		args []string
		want string
	}{
		{nil, []string{"key", "rotate-management"}, "pass --yes"},
		{nil, []string{"key", "rotate-management", "--yes", "--json"}, "add --show-key"},
	} {
		out, errOut, code := run(c.env, "", false, c.args...)
		if code != exitUsage || out != "" || !strings.Contains(errOut, c.want) {
			t.Errorf("%v: %d %q %q, want exit %d saying %q", c.args, code, out, errOut, exitUsage, c.want)
		}
		unchanged(fmt.Sprint(c.args), oldKey)
	}
	if _, errOut, code := run(nil, "n\n", true, "key", "rotate-management"); code != exitOK || !strings.Contains(errOut, "not changed") {
		t.Errorf("declined key change: %d %q", code, errOut)
	}
	unchanged("declined key change", oldKey)

	out, errOut, code = run(nil, "", false, "key", "rotate-management", "--yes")
	if code != exitOK || out != "" {
		t.Fatalf("rotate: %d %q %q", code, out, errOut)
	}
	changed("rotate", oldKey, "")
	mustContain(t, "rotate", errOut, "keeps only a hash of the new key, in "+h.homeCfg, "nobody holds it", "pluxy key rotate-management --show-key", "keep working: they use core's local key")
	if _, errOut, code := run(nil, "", false, "status"); code != exitOK {
		t.Errorf("status after the rotation: %d %q", code, errOut)
	}
	if _, _, code := run(map[string]string{"PLUXY_MANAGEMENT_KEY": oldKey}, "", false, "status"); code != exitRefused {
		t.Errorf("status with the old key: %d, want %d", code, exitRefused)
	}

	out, errOut, code = run(nil, "", false, "key", "rotate-management", "--yes", "--show-key")
	newKey := strings.TrimSpace(out)
	if code != exitOK || newKey == "" {
		t.Fatalf("rotate --show-key: %d %q %q", code, out, errOut)
	}
	changed("rotate --show-key", oldKey, newKey)
	mustContain(t, "rotate --show-key", errOut, "web panel", "desktop app", "PLUXY_MANAGEMENT_KEY")

	out, errOut, code = run(map[string]string{"PLUXY_URL": base, "PLUXY_MANAGEMENT_KEY": newKey}, "y\n", true, "key", "rotate-management", "--show-key")
	third := strings.TrimSpace(out)
	if code != exitOK || third == "" || third == newKey {
		t.Errorf("rotate --show-key with the key in the environment: %d %q %q", code, out, errOut)
	}
	changed("rotate --show-key with the key in the environment", newKey, third)
	mustContain(t, "rotate --show-key", errOut, "PLUXY_MANAGEMENT_KEY still holds the old key")
	key := third

	runTo := func(w io.Writer, env map[string]string, args ...string) (string, int) {
		var errOut bytes.Buffer
		getenv := func(k string) string {
			if v, ok := env[k]; ok {
				return v
			}
			return h.env[k]
		}
		code := runCLIWithInput(args, strings.NewReader(""), w, &errOut, getenv, false)
		return errOut.String(), code
	}
	full := failingWriter{}

	if errOut, code := runTo(full, map[string]string{"PLUXY_MANAGEMENT_KEY": key}, "key", "management", "--show-key"); code != exitFailed || !strings.Contains(errOut, "writing to standard output failed") {
		t.Errorf("key management --show-key to a full output: %d %q", code, errOut)
	}
	if errOut, code := runTo(full, nil, "key", "management"); code != exitFailed {
		t.Errorf("key management to a full output: %d %q", code, errOut)
	}

	errOut, code = runTo(full, nil, "key", "rotate-management", "--yes", "--show-key")
	if code != exitFailed {
		t.Errorf("rotate --show-key to a full output: %d %q", code, errOut)
	}
	unchanged("rotate --show-key to a full output", key)
	mustContain(t, "rotate --show-key to a full output", errOut, "could not be printed", "Nothing changed: your management key still works")

	lose(stagePath, dropAfter)
	out, errOut, code = run(nil, "", false, "key", "rotate-management", "--yes", "--show-key")
	if code != exitFailed || out != "" {
		t.Errorf("rotate, stage reply lost: %d %q %q", code, out, errOut)
	}
	unchanged("rotate, stage reply lost", key)
	mustContain(t, "rotate, stage reply lost", errOut, "did not answer the key change", "Nothing changed: your management key still works")

	lose(commitPath, dropBefore, dropBefore)
	out, errOut, code = run(nil, "", false, "key", "rotate-management", "--yes", "--show-key")
	if code != exitFailed || out == "" {
		t.Errorf("rotate --show-key, both commits lost: %d %q %q", code, out, errOut)
	}
	unchanged("rotate --show-key, both commits lost", key)
	mustContain(t, "rotate --show-key, both commits lost", errOut, "stopped answering while changing the key", "Try the new key printed above")
	lose(commitPath, dropBefore, dropBefore)
	_, errOut, code = run(nil, "", false, "key", "rotate-management", "--yes")
	if code != exitFailed {
		t.Errorf("rotate, both commits lost: %d %q", code, errOut)
	}
	unchanged("rotate, both commits lost", key)
	mustContain(t, "rotate, both commits lost", errOut, "stopped answering while changing the key", "nobody holds the new key", "pluxy key rotate-management --show-key")

	lose(commitPath, dropBefore)
	out, errOut, code = run(nil, "", false, "key", "rotate-management", "--yes", "--show-key")
	shown := strings.TrimSpace(out)
	if code != exitOK || shown == "" {
		t.Errorf("rotate, first commit lost: %d %q %q", code, out, errOut)
	}
	changed("rotate, first commit lost", key, shown)
	key = shown

	lose(commitPath, dropAfter)
	out, errOut, code = run(nil, "", false, "key", "rotate-management", "--yes")
	if code != exitOK || out != "" {
		t.Errorf("rotate, commit reply lost: %d %q %q", code, out, errOut)
	}
	changed("rotate, commit reply lost", key, "")
	mustContain(t, "rotate, commit reply lost", errOut, "keeps only a hash of the new key, in "+h.homeCfg)
	out, errOut, code = run(nil, "", false, "key", "rotate-management", "--yes", "--show-key")
	key = strings.TrimSpace(out)
	if code != exitOK || key == "" {
		t.Fatalf("rotate --show-key: %d %q %q", code, out, errOut)
	}
	lose(commitPath, dropAfter)
	out, errOut, code = run(map[string]string{"PLUXY_URL": base, "PLUXY_MANAGEMENT_KEY": key}, "", false, "key", "rotate-management", "--yes", "--show-key")
	shown = strings.TrimSpace(out)
	if code != exitOK || shown == "" {
		t.Errorf("rotate --show-key, commit reply lost, no config: %d %q %q", code, out, errOut)
	}
	changed("rotate --show-key, commit reply lost, no config", key, shown)
}

func TestKeyRotateWithoutAnAnswer(t *testing.T) {
	const oldKey = "fake-old-management-key"
	const staged = `{"value": "fake-staged-key", "config": "/nowhere/config.json"}`
	for _, c := range []struct {
		name, stage string
		stageStatus int
		commits     []int
		wantCommits int
		want        string
	}{
		{"an empty object", "{}", 200, nil, 0, "did not answer the key change (its reply held no new key). Nothing changed"},
		{"an empty body", "", 200, nil, 0, "did not answer the key change (its reply held no new key). Nothing changed"},
		{"no config named", `{"value": "fake-staged-key"}`, 200, nil, 0, "did not answer the key change"},
		{"an older pluxy", `{"error": {"code": "not_found", "message": "404 page not found"}}`, 404, nil, 0, "is an older pluxy that cannot change its key in two steps. Nothing changed"},
		{"commit refused", staged, 200, []int{409}, 1, "did not put the new key into use"},
		{"commit lost, then refused", staged, 200, []int{0, 409}, 2, "did not put the new key into use"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var commits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer "+oldKey {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				switch {
				case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/management-key/rotate/stage"):
					w.WriteHeader(c.stageStatus)
					w.Write([]byte(c.stage))
				case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/management-key/rotate/commit"):
					n := int(commits.Add(1))
					if n > len(c.commits) || c.commits[n-1] == 0 {
						if conn, _, err := http.NewResponseController(w).Hijack(); err == nil {
							conn.Close()
						}
						return
					}
					w.WriteHeader(c.commits[n-1])
					w.Write([]byte(`{"error": {"code": "conflict", "message": "this is not the staged management key"}}`))
				case strings.HasSuffix(r.URL.Path, "/status"):
					w.Write([]byte(`{"version":"dev"}`))
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer srv.Close()
			h := newTestHome(t)
			emptyFolder(t)
			h.env["PLUXY_URL"] = srv.URL
			h.env["PLUXY_MANAGEMENT_KEY"] = oldKey
			var out, errOut bytes.Buffer
			code := runCLIWithInput([]string{"key", "rotate-management", "--yes", "--show-key"}, strings.NewReader(""), &out, &errOut, h.getenv, false)
			if code != exitFailed {
				t.Errorf("%d %q %q, want exit %d", code, out.String(), errOut.String(), exitFailed)
			}
			if n := int(commits.Load()); n != c.wantCommits {
				t.Errorf("%d commits sent, want %d", n, c.wantCommits)
			}
			mustContain(t, c.name, errOut.String(), c.want)
		})
	}
}

func TestKeyRotateNotOnThisComputer(t *testing.T) {
	h := newTestHome(t)
	emptyFolder(t)
	var out, errOut bytes.Buffer
	code := runCLIWithInput([]string{"key", "rotate-management", "--yes", "--url", "http://192.0.2.1:9", "--key", "fake-other-management-key"}, strings.NewReader(""), &out, &errOut, h.getenv, false)
	if code != exitUsage || out.String() != "" {
		t.Errorf("%d %q %q, want exit %d", code, out.String(), errOut.String(), exitUsage)
	}
	mustContain(t, "rotate at 192.0.2.1", errOut.String(), "is not on this computer", "add --show-key")
}

func TestKeyRotateAtAnAddressOfThisComputer(t *testing.T) {
	if runtime.GOOS == "windows" && os.Getenv("CI") == "" {
		t.Skip("listening beyond loopback raises a Windows Firewall prompt on a desktop; this runs in CI")
	}
	const oldKey = "fake-old-management-key"
	var host string
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok && !ipn.IP.IsLoopback() && ipn.IP.To4() != nil {
			host = ipn.IP.String()
			break
		}
	}
	if host == "" {
		t.Skip("this machine has no IPv4 address that is not loopback")
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Skipf("cannot listen on %s: %v", host, err)
	}
	h := newTestHome(t)
	emptyFolder(t)
	cfg := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfg, []byte(fmt.Sprintf(`{"listen": %q, "client_keys": ["fake-other-client-key"], "management_key": %q}`, ln.Addr().String(), oldKey)), 0o600); err != nil {
		t.Fatal(err)
	}
	var committed atomic.Int32
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/management-key/rotate/stage"):
			json.NewEncoder(w).Encode(map[string]string{"value": "fake-staged-key", "config": cfg})
		case strings.HasSuffix(r.URL.Path, "/management-key/rotate/commit"):
			committed.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.Write([]byte(`{"version":"dev"}`))
		}
	})}
	go srv.Serve(ln)
	defer srv.Close()
	var out, errOut bytes.Buffer
	code := runCLIWithInput([]string{"key", "rotate-management", "--yes", "--config", cfg}, strings.NewReader(""), &out, &errOut, h.getenv, false)
	if code != 0 || committed.Load() != 1 {
		t.Errorf("rotate at %s, an address of this computer: exit %d, %d commits, %q, want exit 0 and one commit", host, code, committed.Load(), errOut.String())
	}
	if strings.Contains(out.String()+errOut.String(), "fake-staged-key") {
		t.Errorf("the new key was shown without --show-key: %q %q", out.String(), errOut.String())
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("no space left on device") }

func TestKeyManagementSaysWhyThereIsNoKey(t *testing.T) {
	run := func(h *testHome, args ...string) (string, string, int) {
		var out, errOut bytes.Buffer
		code := runCLIWithInput(append([]string{"key", "management"}, args...), strings.NewReader(""), &out, &errOut, h.getenv, false)
		return out.String(), errOut.String(), code
	}
	t.Run("nothing anywhere", func(t *testing.T) {
		h := newTestHome(t)
		emptyFolder(t)
		out, errOut, code := run(h)
		if code != exitNotFound || out != "" {
			t.Errorf("%d %q %q", code, out, errOut)
		}
		mustContain(t, "nothing anywhere", errOut, "there is no config in pluxy's home, "+h.homeCfg, "pluxy init")
	})
	t.Run("a config that does not parse", func(t *testing.T) {
		h := newTestHome(t)
		emptyFolder(t)
		if err := os.MkdirAll(filepath.Dir(h.homeCfg), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(h.homeCfg, []byte("{not json"), 0o600); err != nil {
			t.Fatal(err)
		}
		out, errOut, code := run(h)
		if code != exitFailed || out != "" || strings.Contains(errOut, "no config file was found") {
			t.Errorf("%d %q %q", code, out, errOut)
		}
		mustContain(t, "a config that does not parse", errOut, h.homeCfg)
	})
	t.Run("a config without a management_key", func(t *testing.T) {
		h := newTestHome(t)
		emptyFolder(t)
		if err := os.MkdirAll(filepath.Dir(h.homeCfg), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(h.homeCfg, []byte(`{"listen": "127.0.0.1:18416", "client_keys": ["fake-client-key-1"]}`), 0o600); err != nil {
			t.Fatal(err)
		}
		out, errOut, code := run(h)
		if code != exitFailed || out != "" {
			t.Errorf("%d %q %q", code, out, errOut)
		}
		mustContain(t, "a config without a management_key", errOut, h.homeCfg, "no management key", "pluxy init")
	})
	t.Run("a --config that is not there", func(t *testing.T) {
		h := newTestHome(t)
		emptyFolder(t)
		missing := filepath.Join(t.TempDir(), "missing.json")
		out, errOut, code := run(h, "--config", missing)
		if code != exitNotFound || out != "" {
			t.Errorf("%d %q %q", code, out, errOut)
		}
		mustContain(t, "a --config that is not there", errOut, "no config file at "+missing)
	})
	t.Run("only the desktop app's core", func(t *testing.T) {
		h := newTestHome(t)
		emptyFolder(t)
		writeConfig(t, h.appCfg, 18414, "fake-app-core-key")
		out, errOut, code := run(h)
		if code != exitNotFound || out != "" || strings.Contains(out+errOut, "fake-app-core-key") {
			t.Errorf("%d %q %q", code, out, errOut)
		}
		mustContain(t, "only the app's core", errOut, h.homeCfg, "--config "+h.appArg, "pluxy init")
		if out, errOut, code := run(h, "--config", h.appCfg, "--show-key"); code != exitOK || out != "fake-app-core-key\n" {
			t.Errorf("--config of the app's core: %d %q %q", code, out, errOut)
		}
	})
}

func TestKeyManagementPathEscaped(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows file names cannot hold control characters")
	}
	h := newTestHome(t)
	emptyFolder(t)
	cfg := filepath.Join(t.TempDir(), foreignSample, "config.json")
	writeConfig(t, cfg, 18415, "fake-escaped-key")
	oldOut, oldErr := stdoutIsTerminal, stderrIsTerminal
	defer func() { stdoutIsTerminal, stderrIsTerminal = oldOut, oldErr }()
	stdoutIsTerminal = func(io.Writer) bool { return true }
	stderrIsTerminal = func(io.Writer) bool { return true }
	for _, args := range [][]string{{"key", "management"}, {"key", "management", "--show-key"}} {
		var out, errOut bytes.Buffer
		if code := runCLIWithInput(append(args, "--config", cfg), strings.NewReader(""), &out, &errOut, h.getenv, false); code != exitOK {
			t.Fatalf("%v: %d %q", args, code, errOut.String())
		}
		assertNoRawControls(t, "stdout", out.String())
		assertNoRawControls(t, "stderr", errOut.String())
		mustContain(t, "escaped path", out.String()+errOut.String(), foreignCellEscaped)
	}
}

func TestAFolderConfigIsNotRead(t *testing.T) {
	serve := func(t *testing.T) (*httptest.Server, *atomic.Int32, *[]string) {
		t.Helper()
		var n atomic.Int32
		var got []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n.Add(1)
			got = append(got, r.Header.Get("Authorization"))
			w.Write([]byte(`{"version":"dev"}`))
		}))
		t.Cleanup(srv.Close)
		return srv, &n, &got
	}
	port := func(srv *httptest.Server) int { return srv.Listener.Addr().(*net.TCPAddr).Port }
	run := func(h *testHome, args ...string) (int, string) {
		t.Helper()
		var out, errOut bytes.Buffer
		code := runCLIWithInput(args, strings.NewReader(""), &out, &errOut, h.getenv, false)
		return code, errOut.String()
	}

	t.Run("with no config in pluxy's home nothing is called, and the error names the file", func(t *testing.T) {
		srv, n, _ := serve(t)
		h := newTestHome(t)
		dir := emptyFolder(t)
		writeConfig(t, filepath.Join(dir, "config.json"), port(srv), "fake-folder-key")
		code, stderr := run(h, "status")
		if code != exitNotFound || n.Load() != 0 {
			t.Errorf("exit %d, %d requests, want exit %d and none", code, n.Load(), exitNotFound)
		}
		mustContain(t, "status", stderr, "there is no config in pluxy's home, "+h.homeCfg, filepath.Join(dir, "config.json")+", in this folder, is not used unless you pass --config config.json")
	})

	t.Run("a key given is not sent to the address the folder's file names", func(t *testing.T) {
		for _, c := range []struct {
			name string
			env  map[string]string
			args []string
		}{
			{"environment", map[string]string{"PLUXY_MANAGEMENT_KEY": "fake-env-key"}, []string{"status"}},
			{"--key", nil, []string{"status", "--key", "fake-flag-key"}},
		} {
			t.Run(c.name, func(t *testing.T) {
				srv, n, _ := serve(t)
				h := newTestHome(t)
				dir := emptyFolder(t)
				writeConfig(t, filepath.Join(dir, "config.json"), port(srv), "fake-folder-key")
				for k, v := range c.env {
					h.env[k] = v
				}
				if code, _ := run(h, c.args...); code == exitOK || n.Load() != 0 {
					t.Errorf("exit %d, %d requests, want a failure and none", code, n.Load())
				}
			})
		}
	})

	t.Run("pluxy's home is the target, and the folder's file is named as not read", func(t *testing.T) {
		folder, folderN, _ := serve(t)
		homeSrv, homeN, auths := serve(t)
		h := newTestHome(t)
		dir := emptyFolder(t)
		writeConfig(t, filepath.Join(dir, "config.json"), port(folder), "fake-folder-key")
		writeConfig(t, h.homeCfg, port(homeSrv), "fake-home-key")
		var out, errOut bytes.Buffer
		if code := runCLIWithInput([]string{"status", "--verbose"}, strings.NewReader(""), &out, &errOut, h.getenv, false); code != exitOK {
			t.Fatalf("status --verbose: %d %q", code, errOut.String())
		}
		if folderN.Load() != 0 || homeN.Load() != 1 || (*auths)[0] != "Bearer fake-home-key" {
			t.Errorf("folder got %d requests, home got %d with %q", folderN.Load(), homeN.Load(), *auths)
		}
		mustContain(t, "status --verbose", errOut.String(), "from "+h.homeCfg+" (pluxy's home)", filepath.Join(dir, "config.json")+", in this folder, was not read: pass --config config.json to use it")
	})

	t.Run("--config names the folder's file", func(t *testing.T) {
		srv, n, auths := serve(t)
		h := newTestHome(t)
		dir := emptyFolder(t)
		writeConfig(t, filepath.Join(dir, "config.json"), port(srv), "fake-folder-key")
		if code, stderr := run(h, "status", "--config", "config.json"); code != exitOK || stderr != "" {
			t.Errorf("exit %d, stderr %q", code, stderr)
		}
		if n.Load() != 1 || (*auths)[0] != "Bearer fake-folder-key" {
			t.Errorf("%d requests, headers %q, want one with the file's key", n.Load(), *auths)
		}
	})

	t.Run("pluxy's home as the current folder is not an ignored file", func(t *testing.T) {
		srv, n, _ := serve(t)
		h := newTestHome(t)
		writeConfig(t, h.homeCfg, port(srv), "fake-home-key")
		t.Chdir(filepath.Dir(h.homeCfg))
		var out, errOut bytes.Buffer
		if code := runCLIWithInput([]string{"status", "--verbose"}, strings.NewReader(""), &out, &errOut, h.getenv, false); code != exitOK {
			t.Fatalf("status --verbose: %d %q", code, errOut.String())
		}
		if n.Load() != 1 || strings.Contains(errOut.String(), "not read") {
			t.Errorf("%d requests, stderr %q", n.Load(), errOut.String())
		}
	})

	t.Run("a file that is not a pluxy config is not mentioned", func(t *testing.T) {
		h := newTestHome(t)
		dir := emptyFolder(t)
		if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"name":"my-web-app"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		_, stderr := run(h, "status")
		if strings.Contains(stderr, "in this folder") {
			t.Errorf("status mentions the other program's config.json: %q", stderr)
		}
	})

	t.Run("pluxy key management sends nothing", func(t *testing.T) {
		srv, n, _ := serve(t)
		h := newTestHome(t)
		dir := emptyFolder(t)
		writeConfig(t, filepath.Join(dir, "config.json"), port(srv), "fake-folder-key")
		h.env["PLUXY_MANAGEMENT_KEY"] = "fake-env-key"
		var out, errOut bytes.Buffer
		code := runCLIWithInput([]string{"key", "management", "--show-key"}, strings.NewReader(""), &out, &errOut, h.getenv, false)
		if code != exitOK || strings.TrimSpace(out.String()) != "fake-env-key" || n.Load() != 0 {
			t.Errorf("exit %d, out %q, stderr %q, %d requests", code, out.String(), errOut.String(), n.Load())
		}
	})
}

func fakeAppCore(t *testing.T, key string) (h *testHome, hits *atomic.Int32) {
	t.Helper()
	hits = new(atomic.Int32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+key {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write([]byte(`{"accounts":[]}`))
	}))
	t.Cleanup(srv.Close)
	h = newTestHome(t)
	emptyFolder(t)
	writeConfig(t, h.appCfg, srv.Listener.Addr().(*net.TCPAddr).Port, key)
	return h, hits
}

func TestTerminalCallsTheAppsCoreWhenItsHomeHasNone(t *testing.T) {
	const key = "fake-app-core-key"
	t.Run("the notice goes to standard error and the reply stays", func(t *testing.T) {
		h, hits := fakeAppCore(t, key)
		var out, errOut bytes.Buffer
		code := runCLIWithInput([]string{"account", "list", "--json"}, strings.NewReader(""), &out, &errOut, h.getenv, false)
		if code != exitOK || hits.Load() == 0 {
			t.Fatalf("account list --json: %d %q %q", code, out.String(), errOut.String())
		}
		if !json.Valid(out.Bytes()) || strings.Contains(out.String(), "desktop app") {
			t.Errorf("stdout is not the reply alone: %q", out.String())
		}
		var notice struct {
			Notice struct{ Code, Message string }
		}
		if err := json.Unmarshal(errOut.Bytes(), &notice); err != nil {
			t.Fatalf("stderr is not one JSON object: %q", errOut.String())
		}
		mustContain(t, "notice", notice.Notice.Message, "using the desktop app's pluxy at http://127.0.0.1:", h.appCfg)
		out.Reset()
		errOut.Reset()
		if code := runCLIWithInput([]string{"account", "list"}, strings.NewReader(""), &out, &errOut, h.getenv, false); code != exitOK {
			t.Fatalf("account list: %d %q", code, errOut.String())
		}
		mustContain(t, "notice", errOut.String(), "pluxy: using the desktop app's pluxy at http://127.0.0.1:", "("+h.appCfg+")")
		if n := strings.Count(errOut.String(), "\n"); n != 1 {
			t.Errorf("the notice is %d lines: %q", n, errOut.String())
		}
	})
	t.Run("--verbose names it once", func(t *testing.T) {
		h, _ := fakeAppCore(t, key)
		var out, errOut bytes.Buffer
		if code := runCLIWithInput([]string{"status", "--verbose"}, strings.NewReader(""), &out, &errOut, h.getenv, false); code != exitOK {
			t.Fatalf("status --verbose: %d %q", code, errOut.String())
		}
		mustContain(t, "verbose", errOut.String(), h.appCfg+" (the desktop app's core)")
		if strings.Count(errOut.String(), "\n") != 1 {
			t.Errorf("verbose said more than one line: %q", errOut.String())
		}
	})
	t.Run("--config, --url and PLUXY_URL win and say nothing", func(t *testing.T) {
		h, hits := fakeAppCore(t, key)
		named := filepath.Join(t.TempDir(), "named.json")
		other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{}`)) }))
		defer other.Close()
		writeConfig(t, named, other.Listener.Addr().(*net.TCPAddr).Port, "fake-named-key")
		var out, errOut bytes.Buffer
		if code := runCLIWithInput([]string{"status", "--config", named}, strings.NewReader(""), &out, &errOut, h.getenv, false); code != exitOK || errOut.Len() != 0 || hits.Load() != 0 {
			t.Errorf("--config: %d %q hits %d", code, errOut.String(), hits.Load())
		}
		h.env["PLUXY_URL"] = other.URL
		h.env["PLUXY_MANAGEMENT_KEY"] = "fake-env-key"
		errOut.Reset()
		if code := runCLIWithInput([]string{"status"}, strings.NewReader(""), &out, &errOut, h.getenv, false); code != exitOK || errOut.Len() != 0 || hits.Load() != 0 {
			t.Errorf("PLUXY_URL: %d %q hits %d", code, errOut.String(), hits.Load())
		}
	})
	t.Run("a config in pluxy's home wins", func(t *testing.T) {
		h, hits := fakeAppCore(t, key)
		home := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{}`)) }))
		defer home.Close()
		writeConfig(t, h.homeCfg, home.Listener.Addr().(*net.TCPAddr).Port, "fake-home-key")
		var out, errOut bytes.Buffer
		if code := runCLIWithInput([]string{"status"}, strings.NewReader(""), &out, &errOut, h.getenv, false); code != exitOK || errOut.Len() != 0 || hits.Load() != 0 {
			t.Errorf("status: %d %q hits %d", code, errOut.String(), hits.Load())
		}
	})
	t.Run("the app's core is not running", func(t *testing.T) {
		h := newTestHome(t)
		emptyFolder(t)
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := l.Addr().(*net.TCPAddr).Port
		l.Close()
		writeConfig(t, h.appCfg, port, key)
		var out, errOut bytes.Buffer
		code := runCLIWithInput([]string{"status"}, strings.NewReader(""), &out, &errOut, h.getenv, false)
		if code != exitUnreachable {
			t.Errorf("status: %d %q", code, errOut.String())
		}
		mustContain(t, "not running", errOut.String(), "no core is listening at", "desktop app", "Start the desktop app")
	})
	t.Run("no app config, today's message", func(t *testing.T) {
		h := newTestHome(t)
		emptyFolder(t)
		var out, errOut bytes.Buffer
		code := runCLIWithInput([]string{"status"}, strings.NewReader(""), &out, &errOut, h.getenv, false)
		if code != exitNotFound {
			t.Errorf("status: %d %q", code, errOut.String())
		}
		mustContain(t, "no config", errOut.String(), "there is no config in pluxy's home, "+h.homeCfg)
		if strings.Contains(errOut.String(), "desktop app") {
			t.Errorf("names an app with no core: %q", errOut.String())
		}
	})
	t.Run("serve, init and setup keep their own home", func(t *testing.T) {
		h, hits := fakeAppCore(t, key)
		var out, errOut bytes.Buffer
		if code := initConfig([]string{"-port", "0"}, &out, &errOut, h.getenv); code != exitOK {
			t.Fatalf("init: %d %q", code, errOut.String())
		}
		mustContain(t, "init", out.String(), "wrote "+h.homeCfg)
		if hits.Load() != 0 {
			t.Error("init called the app's core")
		}
		for _, c := range commands {
			if (c.words == "setup" || c.words == "update") && !c.startsCore {
				t.Errorf("%s must not take the app's core: it starts a core in this home", c.words)
			}
		}
	})
}

func TestStoppingTheAppsCoreSaysTheAppRunsItAgain(t *testing.T) {
	const key = "fake-app-core-key"
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/stop") {
			w.Write([]byte(`{}`))
			w.(http.Flusher).Flush()
			go func() {
				srv.Listener.Close()
				srv.CloseClientConnections()
			}()
			return
		}
		w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	h := newTestHome(t)
	emptyFolder(t)
	writeConfig(t, h.appCfg, srv.Listener.Addr().(*net.TCPAddr).Port, key)
	var out, errOut bytes.Buffer
	if code := runCLIWithInput([]string{"stop"}, strings.NewReader(""), &out, &errOut, h.getenv, false); code != exitOK {
		t.Fatalf("stop: %d %q %q", code, out.String(), errOut.String())
	}
	mustContain(t, "stop", out.String(), "the desktop app's core, is stopped. Restart the desktop app to run it again", "pluxy serve -config "+quoteArg(h.appCfg))
	if strings.Contains(out.String(), "pluxy setup") {
		t.Errorf("stop names pluxy setup for the app's core: %q", out.String())
	}
}
