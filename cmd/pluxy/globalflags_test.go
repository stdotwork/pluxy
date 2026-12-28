package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

type seenRequest struct{ path, auth string }

func fakeManagementCore(t *testing.T) (*httptest.Server, *[]seenRequest) {
	t.Helper()
	var seen []seenRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, seenRequest{r.URL.Path, r.Header.Get("Authorization")})
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"version": "1.0.0"})
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

func leading(args ...string) (rest []string, code int, handled bool, stdout, stderr string) {
	var out, errOut bytes.Buffer
	rest, code, handled = runLeadingFlags(args, strings.NewReader(""), &out, &errOut, noEnv, false)
	return rest, code, handled, out.String(), errOut.String()
}

func TestGlobalFlagsBeforeTheCommandReachTheSameCore(t *testing.T) {
	srv, seen := fakeManagementCore(t)
	for _, c := range []struct {
		name string
		args []string
	}{
		{"before", []string{"--url", srv.URL, "--key", "K1", "status", "--json"}},
		{"after", []string{"status", "--url", srv.URL, "--key", "K1", "--json"}},
		{"before with json", []string{"--json", "--url", srv.URL, "--key", "K1", "status"}},
		{"mixed", []string{"--url", srv.URL, "status", "--key", "K1", "--json"}},
		{"equals form", []string{"--url=" + srv.URL, "-key=K1", "-json", "status"}},
		{"one dash", []string{"-url", srv.URL, "-key", "K1", "status", "-json"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			*seen = nil
			rest, code, handled, stdout, stderr := leading(c.args...)
			if !handled {
				var out, errOut bytes.Buffer
				code = runCLIWithInput(rest, strings.NewReader(""), &out, &errOut, noEnv, false)
				stdout, stderr = out.String(), errOut.String()
			}
			if code != exitOK {
				t.Fatalf("exit %d, stderr %q", code, stderr)
			}
			if !json.Valid([]byte(stdout)) {
				t.Errorf("stdout is not JSON: %q", stdout)
			}
			if len(*seen) != 1 || (*seen)[0].path != "/v0/management/status" || (*seen)[0].auth != "Bearer K1" {
				t.Errorf("core saw %+v", *seen)
			}
		})
	}
}

func TestGlobalFlagsBeforeAGroupCommand(t *testing.T) {
	srv, seen := fakeManagementCore(t)
	_, code, handled, stdout, stderr := leading("--json", "--url", srv.URL, "--key", "K1", "key", "list")
	if !handled || code != exitOK || !json.Valid([]byte(stdout)) {
		t.Fatalf("handled %v exit %d stdout %q stderr %q", handled, code, stdout, stderr)
	}
	if len(*seen) != 1 || (*seen)[0].auth != "Bearer K1" {
		t.Errorf("core saw %+v", *seen)
	}
	_, code, handled, stdout, _ = leading("--json", "key")
	if !handled || code != exitOK || !strings.Contains(stdout, `"commands"`) {
		t.Errorf("group with --json before it: handled %v exit %d stdout %q", handled, code, stdout)
	}
}

func TestGlobalFlagsBeforeAnExtensionCommand(t *testing.T) {
	var got struct {
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.Write([]byte(`{"type":"exit","code":0}` + "\n"))
	}))
	defer srv.Close()
	_, code, handled, _, stderr := leading("--json", "--url", srv.URL, "--key", "K1", "mycmd", "one")
	if !handled || code != exitOK {
		t.Fatalf("handled %v exit %d stderr %q", handled, code, stderr)
	}
	if auth != "Bearer K1" || got.Command != "mycmd" || !slices.Equal(got.Args, []string{"--json", "one"}) {
		t.Errorf("auth %q, request %+v", auth, got)
	}
}

func TestServeOnlyFlagBeforeACommandIsRefused(t *testing.T) {
	_, code, handled, _, stderr := leading("-port", "0", "status")
	if !handled || code != exitUsage {
		t.Fatalf("handled %v exit %d", handled, code)
	}
	for _, want := range []string{"--port", "pluxy serve", "status"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr %q lacks %q", stderr, want)
		}
	}
	_, code, _, _, stderr = leading("--json", "--listen=127.0.0.1:0", "status")
	if code != exitUsage || !strings.HasPrefix(stderr, `{"error"`) {
		t.Errorf("with --json: exit %d, stderr %q", code, stderr)
	}
}

func TestLeadingFlagsWithNoCommandStayServes(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"--config", "f"},
		{"-port", "0"},
		{"--port=0", "--safe-mode"},
		{"--config"},
		{"--bogus", "status"},
		{"--", "status"},
		{"--url", "x"},
	} {
		rest, _, handled, _, _ := leading(args...)
		if handled || !slices.Equal(rest, args) {
			t.Errorf("%v: handled %v, rest %v: want the line left for serve", args, handled, rest)
		}
	}
}

func TestLeadingFlagsMoveAfterStandaloneCommands(t *testing.T) {
	for _, c := range []struct{ args, want []string }{
		{[]string{"--config", "f", "mcp", "--allow-changes"}, []string{"mcp", "--config", "f", "--allow-changes"}},
		{[]string{"--json", "version"}, []string{"version", "--json"}},
		{[]string{"--config", "f", "init", "--port", "0"}, []string{"init", "--config", "f", "--port", "0"}},
		{[]string{"--config", "f", "serve"}, []string{"serve", "--config", "f"}},
		{[]string{"-port", "0", "serve"}, []string{"serve", "-port", "0"}},
		{[]string{"--json", "help", "status"}, []string{"help", "--json", "status"}},
	} {
		rest, _, handled, _, stderr := leading(c.args...)
		if handled || !slices.Equal(rest, c.want) {
			t.Errorf("%v: handled %v rest %v stderr %q, want %v", c.args, handled, rest, stderr, c.want)
		}
	}
	_, code, handled, _, _ := leading("--url", "http://x", "help")
	if !handled || code != exitUsage {
		t.Errorf("help with --url: handled %v exit %d", handled, code)
	}
}

func TestTerminalHelpShowsOnlySupportedFlags(t *testing.T) {
	onTerminal(t, 80)
	for _, words := range []string{"repair", "service install", "uninstall", "ext new", "status"} {
		var out, errOut bytes.Buffer
		code := runCLIWithInput(strings.Fields(words+" -h"), strings.NewReader(""), &out, &errOut, noEnv, false)
		if code != exitOK || errOut.Len() != 0 {
			t.Fatalf("%s -h: exit %d, %s", words, code, errOut.String())
		}
		_, flags, _ := strings.Cut(out.String(), "\nflags:\n")
		cmd, _ := find(strings.Fields(words))
		fs, _, _, _, _, _ := flagSetFor(cmd, new(opts))
		for _, name := range commonFlags {
			want := fs.Lookup(name) != nil
			if strings.Contains(flags, "--"+name) != want {
				t.Errorf("%s -h: want --%s shown=%t\n%s", words, name, want, out.String())
				break
			}
		}
	}
}

func TestHelpDescribesFlagsBeforeTheCommand(t *testing.T) {
	var out bytes.Buffer
	help(&out, "")
	if !strings.Contains(out.String(), "pluxy [--json] [--verbose] [--config file | --url address --key key] <command>") {
		t.Errorf("help does not show the flags before the command:\n%s", out.String())
	}
	out.Reset()
	helpJSON(&out, "status")
	if !strings.Contains(out.String(), "before or after") {
		t.Errorf("help --json does not say where global flags go: %s", out.String())
	}
}
