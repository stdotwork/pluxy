package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/core"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/network"
	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/internal/service"
	"github.com/stdotwork/pluxy/management"
)

const fakeManagementKey = "fake-management-key"

type fakeCore struct {
	t         *testing.T
	home      string
	config    string
	mu        sync.Mutex
	srv       *httptest.Server
	calls     []string
	packages  []string
	refuse    map[string]string
	filesGone bool
	toolsLeft string
	stoppable bool
	addons    map[string]string
}

func (f *fakeCore) log(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}

func (f *fakeCore) called() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func (f *fakeCore) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.Write([]byte("ok"))
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+fakeManagementKey {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		path := strings.TrimPrefix(r.URL.Path, management.Prefix)
		f.log(r.Method + " " + path)
		switch {
		case r.Method == http.MethodGet && path == "/packages":
			f.mu.Lock()
			var reply management.PackagesReply
			for _, id := range f.packages {
				reply.Packages = append(reply.Packages, management.Package{Installed: packages.Installed{ID: id}})
			}
			f.mu.Unlock()
			json.NewEncoder(w).Encode(reply)
		case r.Method == http.MethodDelete && strings.HasPrefix(path, "/packages/"):
			id := strings.TrimPrefix(path, "/packages/")
			f.mu.Lock()
			for i, p := range f.packages {
				if p == id {
					f.packages = append(f.packages[:i], f.packages[i+1:]...)
					break
				}
			}
			f.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && strings.HasSuffix(path, "/disconnect"):
			tool := strings.TrimSuffix(strings.TrimPrefix(path, "/setup/clients/"), "/disconnect")
			if why := f.refuse[tool]; why != "" {
				w.WriteHeader(http.StatusConflict)
				json.NewEncoder(w).Encode(management.ErrorBody{Error: management.ErrorDetail{Code: "conflict", Message: why}})
				return
			}
			if f.toolsLeft == "" {
				_ = os.Remove(filepath.Join(f.home, "state", "tools", tool+".json"))
			}
			f.mu.Lock()
			f.packages = slices.DeleteFunc(f.packages, func(id string) bool { return id == f.addons[tool] })
			f.mu.Unlock()
			files := []management.ClientConnectionFile{{Path: "~/." + tool + "/settings.json", Change: management.ClientFileRestored}}
			if f.filesGone {
				files = nil
			}
			json.NewEncoder(w).Encode(management.ClientConnection{
				Client:            management.SetupClient{ID: tool, Name: tool},
				Files:             files,
				AgentToolsProblem: f.toolsLeft,
			})
		case r.Method == http.MethodPost && path == "/stop":
			w.WriteHeader(http.StatusAccepted)
			w.Write([]byte(`{"stopping":true}`))
			if f.stoppable {
				go func() {
					time.Sleep(50 * time.Millisecond)
					f.srv.Close()
				}()
			}
		default:
			http.NotFound(w, r)
		}
	})
}

func (f *fakeCore) serve(addr string) {
	f.t.Helper()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		f.t.Fatal(err)
	}
	f.srv = httptest.NewUnstartedServer(f.handler())
	f.srv.Listener = ln
	f.srv.Start()
	f.t.Cleanup(f.srv.Close)
}

func (f *fakeCore) listening() bool {
	c, err := net.DialTimeout("tcp", strings.TrimPrefix(f.srv.URL, "http://"), 200*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func installedHome(t *testing.T, listen string, extra string) (home, config string) {
	t.Helper()
	home = filepath.Join(t.TempDir(), "pluxy")
	config = filepath.Join(home, "config.json")
	writeFile(t, config, fmt.Sprintf(`{"listen":%q,"client_keys":["fake-client-key-1"],"management_key":%q%s}`, listen, fakeManagementKey, extra))
	writeFile(t, filepath.Join(home, "credentials", "acct.json"), "{}")
	writeFile(t, filepath.Join(home, "packages", "acme", "one", "manifest.json"), "{}")
	writeFile(t, filepath.Join(home, "state", "setup.json"), "{}")
	writeFile(t, filepath.Join(home, "state", "tools", "claude-code.json"), "{}")
	writeFile(t, filepath.Join(home, "usage", "2026-12.jsonl"), "{}")
	writeFile(t, filepath.Join(home, "logs", "main.log"), "x")
	return home, config
}

func runningCore(t *testing.T, extra string) (*fakeCore, string) {
	t.Helper()
	f := &fakeCore{t: t, stoppable: true, packages: []string{"acme/one", "acme/two"}, refuse: map[string]string{}}
	f.serve("127.0.0.1:0")
	home, config := installedHome(t, strings.TrimPrefix(f.srv.URL, "http://"), extra)
	f.home, f.config = home, config
	return f, config
}

func noService(t *testing.T) {
	t.Helper()
	old := newService
	newService = func(func(string) string) (service.Manager, error) { return nil, service.ErrUnsupported }
	t.Cleanup(func() { newService = old })
}

func runUninstallCLI(t *testing.T, stdin string, tty bool, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	getenv := func(k string) string {
		switch k {
		case "PLUXY_URL":
			return "http://127.0.0.1:1"
		case "PLUXY_MANAGEMENT_KEY":
			return "wrong-key"
		}
		return ""
	}
	code := runCLIWithInput(append([]string{"uninstall"}, args...), strings.NewReader(stdin), &out, &errb, getenv, tty)
	return code, out.String(), errb.String()
}

func changes(f *fakeCore) []string {
	var out []string
	for _, c := range f.called() {
		if !strings.HasPrefix(c, "GET ") {
			out = append(out, c)
		}
	}
	return out
}

func exists0(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestUninstallSaysHowToRestartCodexsServer(t *testing.T) {
	noService(t)
	_, config := runningCore(t, "")
	writeFile(t, filepath.Join(filepath.Dir(config), "state", "tools", "codex.json"), "{}")
	code, out, errOut := runUninstallCLI(t, "", false, "--config", config, "--yes")
	if code != exitOK || strings.Count(out, "codex app-server daemon restart") != 1 {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
}

func TestUninstallTakesEverythingOut(t *testing.T) {
	noService(t)
	f, config := runningCore(t, "")
	home := filepath.Dir(config)
	code, out, errOut := runUninstallCLI(t, "", false, "--config", config, "--yes")
	if code != exitOK {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
	for _, want := range []string{
		"Put back the settings of Claude Code: ~/.claude-code/settings.json restored",
		"Removed the extension acme/one", "Removed the extension acme/two",
		"Stopped pluxy at " + f.srv.URL,
		"Removed " + config, "Removed " + filepath.Join(home, "credentials"), "Removed " + filepath.Join(home, "state"),
		"Removed the folder " + home,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if exists0(home) {
		t.Errorf("pluxy's folder is still there")
	}
	if f.listening() {
		t.Errorf("core still listens")
	}
	calls := strings.Join(f.called(), "\n")
	order := []string{"POST /setup/clients/claude-code/disconnect", "DELETE /packages/acme/one", "DELETE /packages/acme/two", "POST /stop"}
	last := -1
	for _, c := range order {
		i := strings.Index(calls, c)
		if i < 0 || i < last {
			t.Fatalf("core calls not in order, %q missing or early:\n%s", c, calls)
		}
		last = i
	}
}

func TestUninstallSaysWhenAToolsFilesWereGone(t *testing.T) {
	noService(t)
	f, config := runningCore(t, "")
	f.filesGone = true
	code, out, errOut := runUninstallCLI(t, "", false, "--config", config, "--yes")
	if code != exitOK || !strings.Contains(out, "Disconnected Claude Code: the files pluxy changed are gone, so there was nothing to put back") {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
}

func TestUninstallGoesOnWhenAgentToolsCannotBeTakenOut(t *testing.T) {
	const why = `~/.claude.json is larger than 4 MiB, so pluxy's agent tools stay in ~/.claude.json: take the MCP server "pluxy" out by hand`
	for name, set := range map[string]func(f *fakeCore, record string){
		"with the settings put back": func(f *fakeCore, _ string) { f.toolsLeft = why },
		"with nothing but them left": func(f *fakeCore, record string) {
			f.refuse["claude-code"] = why
			writeFile(t, record, `{"agent_tools_only":true}`)
		},
	} {
		for _, keepData := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, --keep-data=%t", name, keepData), func(t *testing.T) {
				noService(t)
				f, config := runningCore(t, "")
				home := filepath.Dir(config)
				f.packages = append(f.packages, "pluxy/claude-code")
				set(f, filepath.Join(home, "state", "tools", "claude-code.json"))
				args := []string{"--config", config, "--yes"}
				if keepData {
					args = append(args, "--keep-data")
				}
				code, out, errOut := runUninstallCLI(t, "", false, args...)
				if code != exitOK || !strings.Contains(out, "Kept pluxy's agent tools in Claude Code: "+why) || !strings.Contains(out, "Stopped pluxy at ") {
					t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
				}
				if exists0(home) != keepData || strings.Contains(out, "Kept the extension pluxy/claude-code") != keepData {
					t.Errorf("--keep-data=%t: pluxy's folder is there: %t\n%s", keepData, exists0(home), out)
				}
				if slices.Contains(f.called(), "DELETE /packages/pluxy/claude-code") {
					t.Errorf("uninstall asked core to remove the add-on that keeps the agent tools' record")
				}
			})
		}
	}
}

func TestUninstallKeepData(t *testing.T) {
	noService(t)
	f, config := runningCore(t, "")
	home := filepath.Dir(config)
	code, out, errOut := runUninstallCLI(t, "", false, "--config", config, "--yes", "--keep-data")
	if code != exitOK {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
	for _, kept := range []string{config, "credentials/acct.json", "state/setup.json", "usage/2026-12.jsonl", "logs/main.log"} {
		if !exists0(filepath.Join(home, kept)) && kept != config {
			t.Errorf("--keep-data removed %s", kept)
		}
	}
	if !exists0(config) {
		t.Errorf("--keep-data removed the config")
	}
	if exists0(filepath.Join(home, "state", "tools", "claude-code.json")) {
		t.Errorf("the connect record stayed after the tool was put back")
	}
	if !strings.Contains(out, "Kept "+home) || !strings.Contains(out, "Removed the extension acme/one") || f.listening() {
		t.Errorf("keep-data output (core listening %v):\n%s", f.listening(), out)
	}
}

func TestUninstallNeedsYesWithoutATerminal(t *testing.T) {
	noService(t)
	f, config := runningCore(t, "")
	code, _, errOut := runUninstallCLI(t, "y\ny\n", false, "--config", config)
	if code != exitUsage || !strings.Contains(errOut, "--yes") {
		t.Errorf("exit %d, %s", code, errOut)
	}
	if changes(f) != nil || !exists0(config) {
		t.Errorf("something was done: %v", f.called())
	}
}

func TestUninstallAsksBeforeDeletingSignIns(t *testing.T) {
	noService(t)
	f, config := runningCore(t, "")
	home := filepath.Dir(config)
	code, out, errOut := runUninstallCLI(t, "y\nn\n", true, "--config", config)
	if code != exitOK {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
	if !strings.Contains(errOut, "Delete pluxy's config and sign-ins in "+home) {
		t.Errorf("it did not ask about the sign-ins:\n%s", errOut)
	}
	if !exists0(filepath.Join(home, "credentials", "acct.json")) || !exists0(config) || f.listening() {
		t.Errorf("answering no to the sign-ins: credentials %v, config %v, core listening %v", exists0(filepath.Join(home, "credentials", "acct.json")), exists0(config), f.listening())
	}

	_, config = runningCore(t, "")
	home = filepath.Dir(config)
	if code, out, errOut := runUninstallCLI(t, "y\ny\n", true, "--config", config); code != exitOK || exists0(home) {
		t.Errorf("answering yes twice: exit %d, folder there %v\n%s%s", code, exists0(home), out, errOut)
	}

	f, config = runningCore(t, "")
	if code, _, _ := runUninstallCLI(t, "n\n", true, "--config", config); code != exitOK || changes(f) != nil || !exists0(config) {
		t.Errorf("answering no to the uninstall: exit %d, calls %v", code, f.called())
	}
}

func TestUninstallStopsBeforeRemovingWhenAToolCannotBePutBack(t *testing.T) {
	noService(t)
	f, config := runningCore(t, "")
	home := filepath.Dir(config)
	f.refuse["claude-code"] = "Change ~/.claude/settings.json by hand"
	code, out, errOut := runUninstallCLI(t, "", false, "--config", config, "--yes")
	if code != exitFailed || !strings.Contains(errOut, "Claude Code") || !strings.Contains(errOut, "Change ~/.claude/settings.json by hand") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
	if !exists0(config) || !exists0(filepath.Join(home, "credentials", "acct.json")) || !f.listening() {
		t.Errorf("a failed put-back still removed things: config %v, core listening %v", exists0(config), f.listening())
	}
	for _, c := range f.called() {
		if strings.HasPrefix(c, "DELETE") || c == "POST /stop" {
			t.Errorf("it went on after the failure: %s", c)
		}
	}
}

func TestUninstallStartsCoreToPutToolsBack(t *testing.T) {
	uninstallStartsCoreToPutToolsBack(t, nil)
}

func uninstallStartsCoreToPutToolsBack(t *testing.T, sd service.Manager) {
	t.Helper()
	f := &fakeCore{t: t, stoppable: true, refuse: map[string]string{}}
	port := freePort(t)
	listen := fmt.Sprintf("127.0.0.1:%d", port)
	home, config := installedHome(t, listen, "")
	f.home, f.config = home, config
	oldSpawn, oldExe := spawnCore, executable
	spawnCore = func(program string, args []string, dir string, log *os.File) (spawned, error) {
		f.serve(listen)
		return spawned{pid: 4242, exited: make(chan error), stop: func() {}}, nil
	}
	program := filepath.Join(t.TempDir(), "pluxy")
	executable = func() (string, error) { return program, nil }
	t.Cleanup(func() { spawnCore, executable = oldSpawn, oldExe })
	if sd == nil {
		noService(t)
	} else {
		old := newService
		newService = func(func(string) string) (service.Manager, error) { return sd, nil }
		t.Cleanup(func() { newService = old })
		if err := sd.SetStarts(t.Context(), service.Unit{Program: program, Config: config}, true); err != nil {
			t.Fatal(err)
		}
	}
	code, out, errOut := runUninstallCLI(t, "", false, "--config", config, "--yes")
	if code != exitOK {
		t.Fatalf("exit %d, calls %v\nstdout:\n%s\nstderr:\n%s", code, f.called(), out, errOut)
	}
	calls := strings.Join(f.called(), "\n")
	if !strings.Contains(calls, "POST /setup/clients/claude-code/disconnect") || !strings.Contains(calls, "POST /stop") || exists0(home) {
		t.Errorf("calls:\n%s\nfolder there: %v", calls, exists0(home))
	}
}

func TestUninstallWithNoCoreAndNoToolsNeedsNoCore(t *testing.T) {
	noService(t)
	home, config := installedHome(t, fmt.Sprintf("127.0.0.1:%d", freePort(t)), "")
	if err := os.Remove(filepath.Join(home, "state", "tools", "claude-code.json")); err != nil {
		t.Fatal(err)
	}
	oldSpawn := spawnCore
	spawnCore = func(string, []string, string, *os.File) (spawned, error) {
		t.Error("it started a core with nothing to put back")
		return spawned{}, errors.New("no")
	}
	t.Cleanup(func() { spawnCore = oldSpawn })
	code, out, errOut := runUninstallCLI(t, "", false, "--config", config, "--yes")
	if code != exitOK || exists0(home) {
		t.Errorf("exit %d, folder there %v\n%s%s", code, exists0(home), out, errOut)
	}
}

func TestUninstallLeavesWhatIsNotPluxys(t *testing.T) {
	noService(t)
	outside := filepath.Join(t.TempDir(), "elsewhere")
	writeFile(t, filepath.Join(outside, "acct.json"), "{}")
	port := freePort(t)
	home, config := installedHome(t, fmt.Sprintf("127.0.0.1:%d", port), fmt.Sprintf(`,"credentials_dir":%q`, outside))
	if err := os.Remove(filepath.Join(home, "state", "tools", "claude-code.json")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(home, "notes.txt"), "mine")
	code, out, errOut := runUninstallCLI(t, "", false, "--config", config, "--yes")
	if code != exitOK {
		t.Fatalf("exit %d\n%s%s", code, out, errOut)
	}
	if !exists0(filepath.Join(outside, "acct.json")) || !strings.Contains(out, "Kept "+outside) {
		t.Errorf("a sign-in folder outside pluxy's was removed or not reported:\n%s", out)
	}
	if !exists0(filepath.Join(home, "notes.txt")) || exists0(config) || exists0(filepath.Join(home, "state")) || !strings.Contains(out, "notes.txt") {
		t.Errorf("a file that is not pluxy's was removed, or pluxy's stayed:\n%s", out)
	}
}

func TestUninstallJSON(t *testing.T) {
	noService(t)
	_, config := runningCore(t, "")
	code, out, errOut := runUninstallCLI(t, "", false, "--config", config, "--yes", "--json")
	if code != exitOK {
		t.Fatalf("exit %d\n%s%s", code, out, errOut)
	}
	var r uninstallReport
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.Config != config || len(r.Done) < 5 || len(r.Failed) != 0 {
		t.Errorf("report %+v, err %v\n%s", r, err, out)
	}
}

func TestUninstallWithNothingThere(t *testing.T) {
	noService(t)
	config := filepath.Join(t.TempDir(), "config.json")
	code, out, _ := runUninstallCLI(t, "", false, "--config", config, "--yes")
	if code != exitOK || !strings.Contains(out, "Nothing to uninstall") {
		t.Errorf("exit %d: %s", code, out)
	}
}

func TestUninstallRefusesAConfigItCannotRead(t *testing.T) {
	noService(t)
	config := filepath.Join(t.TempDir(), "config.json")
	writeFile(t, config, `{"some":"other program's config"`)
	writeFile(t, filepath.Join(filepath.Dir(config), "state", "x"), "x")
	code, _, errOut := runUninstallCLI(t, "", false, "--config", config, "--yes")
	if code == exitOK || errOut == "" || !exists0(config) || !exists0(filepath.Join(filepath.Dir(config), "state", "x")) {
		t.Errorf("exit %d, %s; config kept %v", code, errOut, exists0(config))
	}
}

func TestUninstallKeepsDataWhenInitialProbeIsCancelled(t *testing.T) {
	uninstallWithFailedProbe(t, false, context.Canceled.Error())
}

func TestUninstallKeepsDataWhenShutdownProbeIsCancelled(t *testing.T) {
	uninstallWithFailedProbe(t, true, context.Canceled.Error())
}

func TestUninstallKeepsDataWhenHealthCheckTimesOut(t *testing.T) {
	uninstallWithFailedProbe(t, true, context.DeadlineExceeded.Error())
}

func TestUninstallKeepsDataWhenHealthCheckFails(t *testing.T) {
	uninstallWithFailedProbe(t, false, "HTTP 503")
}

func uninstallWithFailedProbe(t *testing.T, afterStop bool, want string) {
	t.Helper()
	noService(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f := &fakeCore{t: t}
	handler := f.handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" && slices.Contains(f.called(), "POST /stop") == afterStop {
			switch want {
			case context.Canceled.Error():
				cancel()
			case "HTTP 503":
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			<-r.Context().Done()
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer srv.Close()
	f.home, f.config = installedHome(t, strings.TrimPrefix(srv.URL, "http://"), "")
	if err := os.Remove(filepath.Join(f.home, "state", "tools", "claude-code.json")); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	x := &invocation{
		ctx: ctx, configFlag: f.config, opts: opts{yes: true},
		getenv: func(string) string { return "" }, stdout: io.Discard, stderr: &stderr,
	}
	err := runUninstall(x)
	if err == nil || !strings.Contains(err.Error()+stderr.String(), want) || !exists0(f.config) {
		t.Errorf("uninstall: %v, stderr: %s, config retained: %v", err, stderr.String(), exists0(f.config))
	}
}

func TestTemporaryCoreCleanupAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	f, _ := runningCore(t, "")
	u := &uninstaller{
		x: &invocation{ctx: ctx}, started: true,
		target: target{url: f.srv.URL, http: f.srv.Client()},
		client: &management.Client{URL: f.srv.URL, HTTP: f.srv.Client()},
	}
	u.stopStartedCore()
	if len(u.report.Failed) != 1 || !strings.Contains(u.report.Failed[0].Error, "401") || !f.listening() {
		t.Errorf("failed stop: %v, listening: %v", u.report.Failed, f.listening())
	}
	u.client.Key = fakeManagementKey
	u.stopStartedCore()
	if len(u.report.Failed) != 1 || f.listening() {
		t.Errorf("retry: %v, listening: %v", u.report.Failed, f.listening())
	}
}

func TestStopCommand(t *testing.T) {
	noService(t)
	f, config := runningCore(t, "")
	var out, errb bytes.Buffer
	getenv := func(string) string { return "" }
	code := runCLIWithInput([]string{"stop", "--config", config}, strings.NewReader(""), &out, &errb, getenv, false)
	if code != exitOK || !strings.Contains(out.String(), "pluxy at "+f.srv.URL+" is stopped") || f.listening() {
		t.Errorf("exit %d\n%s%s\ncore listening: %v", code, out.String(), errb.String(), f.listening())
	}
	out.Reset()
	errb.Reset()
	if code := runCLIWithInput([]string{"stop", "--config", config}, strings.NewReader(""), &out, &errb, getenv, false); code != exitUnreachable {
		t.Errorf("stop with nothing running: exit %d\n%s%s", code, out.String(), errb.String())
	}
}

func TestUninstallSaysItRemovedEachExtensionItsPlanCounted(t *testing.T) {
	noService(t)
	f, config := runningCore(t, "")
	f.packages = append(f.packages, "pluxy/claude-code")
	f.addons = map[string]string{"claude-code": "pluxy/claude-code"}
	code, out, errOut := runUninstallCLI(t, "", false, "--config", config, "--yes")
	if code != exitOK {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
	if !strings.Contains(out, "remove its 3 extensions, with their data") {
		t.Fatalf("the plan does not count 3 extensions:\n%s", out)
	}
	if n := strings.Count(out, "Removed the extension "); n != 3 {
		t.Errorf("the plan counted 3 extensions and the result names %d:\n%s", n, out)
	}
	for _, id := range []string{"pluxy/claude-code", "acme/one", "acme/two"} {
		if !strings.Contains(out, "Removed the extension "+id+"\n") {
			t.Errorf("output lacks the removal of %s:\n%s", id, out)
		}
	}
	if strings.Contains(strings.Join(f.called(), "\n"), "DELETE /packages/pluxy/claude-code") {
		t.Errorf("uninstall removed the add-on again after putting Claude Code back removed it:\n%s", strings.Join(f.called(), "\n"))
	}
}

func TestUninstallRemovesTheFoldersExtensionsLeftBehind(t *testing.T) {
	noService(t)
	tmp := t.TempDir()
	removeExtensionLeftovers = func() []string { return host.RemoveLeftovers(tmp) }
	t.Cleanup(func() { removeExtensionLeftovers = func() []string { return nil } })
	left := filepath.Join(tmp, "pluxy-ext-1234")
	if err := os.Mkdir(left, 0o700); err != nil {
		t.Fatal(err)
	}
	minutesAgo := time.Now().Add(-5 * time.Minute)
	if err := os.Chtimes(left, minutesAgo, minutesAgo); err != nil {
		t.Fatal(err)
	}
	_, config := runningCore(t, "")
	code, out, errOut := runUninstallCLI(t, "", false, "--config", config, "--yes")
	if code != exitOK {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
	if exists0(left) {
		t.Errorf("%s, left by an extension of a core that was killed, is still there", left)
	}
	if want := "Removed " + left + ", the folder of an extension that no longer runs"; !strings.Contains(out, want) {
		t.Errorf("output lacks %q:\n%s", want, out)
	}
}

func TestUninstallNamesEachFolderTheExtensionFoldersWereRemovedFrom(t *testing.T) {
	noService(t)
	mine, other := t.TempDir(), t.TempDir()
	removeExtensionLeftovers = func() []string {
		return []string{
			filepath.Join(mine, "pluxy-ext-1"),
			filepath.Join(mine, "pluxy-ext-2"),
			filepath.Join(other, "pluxy-ext-3"),
			filepath.Join(other, "pluxy-ext-4"),
		}
	}
	t.Cleanup(func() { removeExtensionLeftovers = func() []string { return nil } })
	_, config := runningCore(t, "")
	code, out, errOut := runUninstallCLI(t, "", false, "--config", config, "--yes")
	if code != exitOK {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
	for _, dir := range []string{mine, other} {
		if want := "Removed the folders of 2 extensions that no longer run, in " + dir + "\n"; !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestUninstallFromAnUnpackedFolderRemovesTheKeptEarlierVersionAndNamesTheFolder(t *testing.T) {
	noService(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	name := "pluxy"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	program := filepath.Join(dir, name)
	previous := filepath.Join(dir, "previous")
	for _, f := range []string{program, filepath.Join(dir, "bundled", "index.json"), filepath.Join(previous, name), filepath.Join(previous, "bundled", "index.json")} {
		if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	oldExe := executable
	executable = func() (string, error) { return program, nil }
	t.Cleanup(func() { executable = oldExe })
	_, config := runningCore(t, "")
	code, out, errOut := runUninstallCLI(t, "", false, "--config", config, "--yes")
	if code != exitOK {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
	if exists0(previous) {
		t.Errorf("%s, the earlier version pluxy update kept, is still there", previous)
	}
	for _, want := range []string{
		"  - remove " + previous + ", the earlier version pluxy update kept\n",
		"Removed " + previous + ", the earlier version pluxy update kept",
		"The program stays where it is, in the folder it was unpacked into with the files that came with it: " + dir + ". Delete that folder to finish.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if !exists0(program) || !exists0(filepath.Join(dir, "bundled")) {
		t.Errorf("uninstall removed the program or its bundled folder, which stay for the person to delete")
	}

	if err := os.Mkdir(filepath.Join(dir, "app-tools"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, config = runningCore(t, "")
	code, out, errOut = runUninstallCLI(t, "", false, "--config", config, "--yes")
	if code != exitOK {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
	if want := "The program stays where it is: " + program + ". Delete it to finish."; !strings.Contains(out, want) || strings.Contains(out, "Delete that folder") {
		t.Errorf("uninstall run by the desktop app's pluxy asks to delete the app's folder; want %q:\n%s", want, out)
	}
}

func TestUninstallUnshareFailureGivesASafeRetry(t *testing.T) {
	share := core.Share{ID: "tailscale", Label: "Tailscale", Shared: network.Shared{
		URL: "https://home.tail.example", OffCommand: "tailscale serve --https=443 --set-path=/ off",
	}}
	for _, problem := range []management.NetworkProblem{
		{Code: management.TailscaleProblemOtherUser, Message: "pluxy cannot confirm this is the Tailscale profile that shared home.tail.example.", Fix: "switch back to that Tailscale profile and wait for its name to appear before trying again"},
		{Code: management.TailscaleProblemFailed, Message: "Tailscale did not report the node ID pluxy needs to check this share.", Fix: "wait for Tailscale to report this computer's ID in tailscale status --json and try again"},
		{Code: management.TailscaleProblemNotRunning, Message: "Tailscale is installed, but its service is not running.", Fix: "open the Tailscale app"},
		{Code: management.TailscaleProblemNeedsOperator, Message: "Tailscale on this computer lets only an administrator change what it shares, and pluxy runs as test.", Fix: "run pluxy as an administrator of this computer"},
	} {
		t.Run(problem.Code, func(t *testing.T) {
			body, err := json.Marshal(map[string]any{"error": problem})
			if err != nil {
				t.Fatal(err)
			}
			client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				if r.Method != http.MethodDelete || r.URL.Path != management.Prefix+"/network/tailscale/share" {
					t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				return &http.Response{StatusCode: http.StatusConflict, Body: io.NopCloser(bytes.NewReader(body))}, nil
			})}
			x := &invocation{ctx: t.Context()}
			u := uninstaller{x: x, config: "work setup/config.json", running: true, keepData: true, shares: []core.Share{share}, client: &management.Client{URL: "http://core.invalid", HTTP: client}}
			err = u.unshare()
			if err == nil || len(u.report.Failed) != 1 || len(u.report.Done) != 0 {
				t.Fatalf("error %v, report %+v", err, u.report)
			}
			failure := u.report.Failed[0]
			msg := failure.What + ": " + failure.Error + "\n" + err.Error()
			wantNone(t, "failure", msg, share.OffCommand, "still serves core", "removes it by hand", "--yes")
			wantAll(t, "failure", msg, problem.Message, problem.Fix, "saved address "+share.URL, `pluxy uninstall --config "work setup/config.json" --keep-data`)
		})
	}
}
