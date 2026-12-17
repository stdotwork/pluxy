package main

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/management"
)

func TestExtensionCommandsCallTheAppsCoreWhenTheHomeHasNone(t *testing.T) {
	const key = "fake-app-core-key"
	appCommandCore := func(t *testing.T) (*testHome, *commandCore) {
		t.Helper()
		c := newCommandCore(t)
		c.commands = []management.Command{{Name: "count", Summary: "count things", Package: "pluxy/example-count", PackageTitle: "Count"}}
		c.run = func(w http.ResponseWriter, r *http.Request, req management.CommandRunRequest) {
			emit(w, outLine("counted\n"), exitLine(0))
		}
		h := newTestHome(t)
		emptyFolder(t)
		writeConfig(t, h.appCfg, c.srv.Listener.Addr().(*net.TCPAddr).Port, key)
		return h, c
	}
	runLine := func(h *testHome, args ...string) (code int, stdout, stderr string) {
		var out, errOut bytes.Buffer
		rest, code, handled := runLeadingFlags(args, strings.NewReader(""), &out, &errOut, h.getenv, false)
		if !handled {
			code = runCLIWithInput(rest, strings.NewReader(""), &out, &errOut, h.getenv, false)
		}
		return code, out.String(), errOut.String()
	}
	t.Run("a command runs and the notice goes to standard error", func(t *testing.T) {
		h, c := appCommandCore(t)
		code, out, errOut := runLine(h, "count")
		if code != exitOK || out != "counted\n" || len(c.requests()) != 1 {
			t.Fatalf("count: %d %q %q", code, out, errOut)
		}
		mustContain(t, "notice", errOut, "pluxy: using the desktop app's pluxy at http://127.0.0.1:", "("+h.appCfg+")")
		if n := strings.Count(errOut, "\n"); n != 1 {
			t.Errorf("the notice is %d lines: %q", n, errOut)
		}
		_, _, errOut = runLine(h, "--json", "count")
		var notice struct {
			Notice struct{ Code, Message string }
		}
		if err := json.Unmarshal([]byte(errOut), &notice); err != nil || notice.Notice.Code != "app_core" {
			t.Errorf("stderr with --json is not the JSON notice: %q", errOut)
		}
	})
	t.Run("--verbose names it once, without the notice", func(t *testing.T) {
		h, _ := appCommandCore(t)
		code, _, errOut := runLine(h, "--verbose", "count")
		if code != exitOK {
			t.Fatalf("count: %d %q", code, errOut)
		}
		mustContain(t, "verbose", errOut, h.appCfg+" (the desktop app's core)")
		if strings.Contains(errOut, "using the desktop app's pluxy") || strings.Count(errOut, "\n") != 1 {
			t.Errorf("verbose stderr: %q", errOut)
		}
	})
	t.Run("a key given alone goes to the app's core", func(t *testing.T) {
		h, c := appCommandCore(t)
		h.env["PLUXY_MANAGEMENT_KEY"] = "fake-env-key"
		code, out, errOut := runLine(h, "count")
		if code != exitOK || out != "counted\n" || len(c.requests()) != 1 || !slices.Contains(c.auths, "Bearer fake-env-key") {
			t.Fatalf("count: %d %q %q, auths %q", code, out, errOut, c.auths)
		}
		mustContain(t, "notice", errOut, "pluxy: using the desktop app's pluxy at")
	})
	t.Run("ext run and ext commands take the same step", func(t *testing.T) {
		h, c := appCommandCore(t)
		code, out, errOut := runLine(h, "ext", "run", "pluxy/example-count", "count")
		if code != exitOK || out != "counted\n" || len(c.requests()) != 1 {
			t.Fatalf("ext run: %d %q %q", code, out, errOut)
		}
		mustContain(t, "ext run notice", errOut, "pluxy: using the desktop app's pluxy at")
		code, out, errOut = runLine(h, "ext", "commands")
		if code != exitOK || !strings.Contains(out, "pluxy/example-count") {
			t.Fatalf("ext commands: %d %q %q", code, out, errOut)
		}
		mustContain(t, "ext commands notice", errOut, "pluxy: using the desktop app's pluxy at")
	})
	t.Run("--config and a config in pluxy's home win and say nothing", func(t *testing.T) {
		h, c := appCommandCore(t)
		other := newCommandCore(t)
		other.run = c.run
		named := filepath.Join(t.TempDir(), "named.json")
		writeConfig(t, named, other.srv.Listener.Addr().(*net.TCPAddr).Port, "fake-named-key")
		code, _, errOut := runLine(h, "--config", named, "count")
		if code != exitOK || errOut != "" || len(c.requests()) != 0 || len(other.requests()) != 1 {
			t.Errorf("--config: %d %q, app %d, other %d", code, errOut, len(c.requests()), len(other.requests()))
		}
		writeConfig(t, h.homeCfg, other.srv.Listener.Addr().(*net.TCPAddr).Port, "fake-home-key")
		code, _, errOut = runLine(h, "count")
		if code != exitOK || errOut != "" || len(c.requests()) != 0 || len(other.requests()) != 2 {
			t.Errorf("home config: %d %q, app %d, other %d", code, errOut, len(c.requests()), len(other.requests()))
		}
	})
	t.Run("PLUXY_URL, --url and PLUXY_HOME mean no app step", func(t *testing.T) {
		h, c := appCommandCore(t)
		other := newCommandCore(t)
		other.run = c.run
		h.env["PLUXY_URL"] = other.srv.URL
		h.env["PLUXY_MANAGEMENT_KEY"] = "fake-env-key"
		code, _, errOut := runLine(h, "count")
		if code != exitOK || errOut != "" || len(c.requests()) != 0 || len(other.requests()) != 1 {
			t.Errorf("PLUXY_URL: %d %q, app %d, other %d", code, errOut, len(c.requests()), len(other.requests()))
		}
		delete(h.env, "PLUXY_URL")
		code, _, errOut = runLine(h, "--url", other.srv.URL, "count")
		if code != exitOK || errOut != "" || len(c.requests()) != 0 {
			t.Errorf("--url: %d %q, app %d", code, errOut, len(c.requests()))
		}
		delete(h.env, "PLUXY_MANAGEMENT_KEY")
		h.env["PLUXY_HOME"] = t.TempDir()
		code, _, errOut = runLine(h, "count")
		if code == exitOK || strings.Contains(errOut, "using the desktop app's pluxy") || len(c.requests()) != 0 {
			t.Errorf("PLUXY_HOME: %d %q, app %d", code, errOut, len(c.requests()))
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
		code, _, errOut := runLine(h, "count")
		if code != exitUnreachable {
			t.Errorf("count: %d %q", code, errOut)
		}
		mustContain(t, "not running", errOut, "no core is listening at", "Start the desktop app")
		if strings.Contains(errOut, "to call it, run") {
			t.Errorf("still offers the config to run: %q", errOut)
		}
	})
	t.Run("help lists the app's commands and prints no notice", func(t *testing.T) {
		h, _ := appCommandCore(t)
		var out, errOut bytes.Buffer
		if code := runHelp(nil, &out, &errOut, h.getenv); code != exitOK {
			t.Fatalf("help: %d %q", code, errOut.String())
		}
		mustContain(t, "help", out.String(), "From extensions", "count things (Count)")
		if strings.Contains(out.String(), "could not be listed") || errOut.Len() != 0 || strings.Contains(out.String(), "desktop app") {
			t.Errorf("help: %q / %q", out.String(), errOut.String())
		}
		out.Reset()
		if code := runHelp([]string{"count"}, &out, &errOut, h.getenv); code != exitOK {
			t.Fatalf("help count: %d %q", code, errOut.String())
		}
		mustContain(t, "help count", out.String(), "usage: pluxy count", "pluxy/example-count")
	})
	t.Run("help with PLUXY_URL asks that core, not the app's", func(t *testing.T) {
		h, c := appCommandCore(t)
		other := newCommandCore(t)
		h.env["PLUXY_URL"] = other.srv.URL
		h.env["PLUXY_MANAGEMENT_KEY"] = "fake-env-key"
		var out, errOut bytes.Buffer
		runHelp(nil, &out, &errOut, h.getenv)
		if strings.Contains(out.String(), "count things") || len(c.auths) != 0 {
			t.Errorf("help asked the app's core: %q", out.String())
		}
	})
}
