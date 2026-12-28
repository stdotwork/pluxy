package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/core"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
)

var laterCommands []string

var noCommand = []string{
	"GET /ui",
	"GET /devices/traffic",
	"GET /link/computers",
	"POST /link/reconnect/{revision}",
	"DELETE /link/switch/{revision}",
	"POST /management-key/rotate",
	"POST /setup/clients/{id}/models",
	"POST /setup/clients/{id}/update/seen",
	"GET /setup/clients/codex/models",
	"PUT /themes/{publisher}/{name}/{theme}",
	"GET /extensions/{publisher}/{name}/pieces/{piece}",
	"POST /panel/codes",
	"PUT /start-with-computer",
	"POST /panel/sign-in",
	"POST /panel/sessions",
	"POST /panel/sessions/current/confirm",
}

func TestEveryRouteHasACommand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := `{"listen": "127.0.0.1:0", "client_keys": ["fake-client-key-1"], "management_key": "fake-management-key"}`
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := core.Start(core.Options{ConfigPath: path, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	routes := c.Management().Routes()
	if len(routes) < 40 {
		t.Fatalf("core serves %d management calls, fewer than today's 43: the route list is not read whole", len(routes))
	}
	covered := map[string]string{}
	for _, cmd := range commands {
		for _, r := range cmd.routes {
			covered[r] = cmd.words
			if !slices.Contains(routes, r) {
				t.Errorf("pluxy %s calls %s, which core does not serve", cmd.words, r)
			}
		}
	}
	for _, r := range routes {
		_, has := covered[r]
		later, none := slices.Contains(laterCommands, r), slices.Contains(noCommand, r)
		switch {
		case !has && !later && !none:
			t.Errorf("core serves %s and no pluxy command calls it: add a command, or list it in laterCommands", r)
		case has && later:
			t.Errorf("pluxy %s calls %s: take it out of laterCommands", covered[r], r)
		}
	}
	for _, r := range append(slices.Clone(laterCommands), noCommand...) {
		if !slices.Contains(routes, r) {
			t.Errorf("%s is listed here but core does not serve it", r)
		}
	}
}

func TestParseStep(t *testing.T) {
	for _, c := range []struct {
		in, model, provider, kind string
		accounts                  []string
		bad                       bool
	}{
		{in: "gpt-6.1-sol", model: "gpt-6.1-sol"},
		{in: "claude-opus-5-5@pluxy/claude", model: "claude-opus-5-5", provider: "pluxy/claude"},
		{in: "claude-opus-5-5@pluxy/claude+api_key", model: "claude-opus-5-5", provider: "pluxy/claude", kind: "api_key"},
		{in: "claude-opus-5-5@pluxy/claude+oauth:a,b", model: "claude-opus-5-5", provider: "pluxy/claude", kind: "oauth", accounts: []string{"a", "b"}},
		{in: "claude-opus-5-5+api_key", model: "claude-opus-5-5", kind: "api_key"},
		{in: "claude-opus-5-5+oauth:a", model: "claude-opus-5-5", kind: "oauth", accounts: []string{"a"}},
		{in: "claude-opus-5-5@+api_key", model: "claude-opus-5-5", kind: "api_key"},
		{in: "claude-opus-5-5@pluxy/claude:a,b", model: "claude-opus-5-5", provider: "pluxy/claude", accounts: []string{"a", "b"}},
		{in: "claude-opus-5-5:a", model: "claude-opus-5-5", accounts: []string{"a"}},
		{in: "llama3:8b@", model: "llama3:8b"},
		{in: "llama3:8b@+api_key", model: "llama3:8b", kind: "api_key"},
		{in: "foo+bar", model: "foo", kind: "bar"},
		{in: "gemini-pro@pluxy/gemini+service_account", model: "gemini-pro", provider: "pluxy/gemini", kind: "service_account"},
		{in: "foo+Bar", model: "foo+Bar"},
		{in: "foo+bar@", model: "foo+bar"},
		{in: "foo+api_key@", model: "foo+api_key"},
		{in: "claude-opus-4-7@20260416", model: "claude-opus-4-7@20260416"},
		{in: "claude-opus-4-7@20260416+api_key", model: "claude-opus-4-7@20260416", kind: "api_key"},
		{in: "claude-opus-4-7@20260416:a", model: "claude-opus-4-7@20260416", accounts: []string{"a"}},
		{in: "claude-opus-4-7@20260416@pluxy/claude:a", model: "claude-opus-4-7@20260416", provider: "pluxy/claude", accounts: []string{"a"}},
		{in: "llama3:8b@pluxy/ollama", model: "llama3:8b", provider: "pluxy/ollama"},
		{in: "@pluxy/claude", bad: true},
		{in: "+api_key", bad: true},
		{in: "opus@pluxy/claude+Bogus", bad: true},
		{in: "opus@+a-b", bad: true},
		{in: "opus:", bad: true},
		{in: "opus:a,,b", bad: true},
	} {
		s, err := parseStep(c.in)
		switch {
		case c.bad && err == nil:
			t.Errorf("parseStep(%q) = %+v, want an error", c.in, s)
		case !c.bad && (err != nil || s.Model != c.model || s.Provider != c.provider || s.Kind != c.kind || !slices.Equal(s.Accounts, c.accounts)):
			t.Errorf("parseStep(%q) = %+v, %v; want %s, %q, %q, %v", c.in, s, err, c.model, c.provider, c.kind, c.accounts)
		}
	}
}

func TestStepTextRoundTrips(t *testing.T) {
	for _, model := range []string{"gpt-6.1-sol", "llama3:8b", "claude-opus-4-7@20260416", "x@pluxy/x", "x@pluxy/x:y", "x@pluxy/x+api_key", "x@", "x@+api_key", "a:b@c", "m+api_key", "m+other", "m+Other", "m+"} {
		for _, provider := range []string{"", "pluxy/claude"} {
			for _, kind := range []string{"", "oauth", "api_key", "service_account"} {
				for _, accounts := range [][]string{nil, {"a"}, {"a", "b"}} {
					s := management.ChainStep{Model: model, Provider: provider, Kind: kind, Accounts: accounts}
					got, err := parseStep(s.String())
					if err != nil || got.Model != s.Model || got.Provider != s.Provider || got.Kind != s.Kind || !slices.Equal(got.Accounts, s.Accounts) {
						t.Errorf("parseStep(%q) = %q %q %q %q, %v; want %q %q %q %q", s.String(), got.Model, got.Provider, got.Kind, got.Accounts, err, s.Model, s.Provider, s.Kind, s.Accounts)
					}
				}
			}
		}
	}
	for s, want := range map[*management.ChainStep]string{
		{Model: "gpt-6.1-sol"}:                                            "gpt-6.1-sol",
		{Model: "gpt-6.1-sol", Kind: "api_key"}:                           "gpt-6.1-sol+api_key",
		{Model: "gpt-6.1-sol", Provider: "pluxy/claude", Kind: "api_key"}: "gpt-6.1-sol@pluxy/claude+api_key",
		{Model: "llama3:8b", Accounts: []string{"a"}}:                     "llama3:8b:a",
		{Model: "llama3:8b", Kind: "api_key"}:                             "llama3:8b@+api_key",
		{Model: "claude-opus-4-7@20260416"}:                               "claude-opus-4-7@20260416",
		{Model: "llama3:8b"}:                                              "llama3:8b@",
		{Model: "m+api_key"}:                                              "m+api_key@",
		{Model: "x@pluxy/x", Accounts: []string{"a"}}:                     "x@pluxy/x@:a",
		{Model: "llama3:8b", Provider: "pluxy/ollama"}:                    "llama3:8b@pluxy/ollama",
	} {
		if got := s.String(); got != want {
			t.Errorf("%q %q %q %q written as %q, want %q", s.Model, s.Provider, s.Kind, s.Accounts, got, want)
		}
	}
}

func TestCLIOutput(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer k" {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error":{"code":"unauthorized","message":"invalid management key"}}`))
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v0/management/client-keys":
			w.Write([]byte(`{"keys":[{"id":"k1","masked":"sk******ab"}]}` + "\n"))
		case "POST /v0/management/client-keys":
			w.Write([]byte(`{"key":{"id":"k2","masked":"sk******cd"},"value":"sk-new-key"}` + "\n"))
		case "GET /v0/management/status":
			w.Write([]byte(`{"version":5,"active":{"revision":1}}` + "\n"))
		case "GET /v0/management/config":
			w.WriteHeader(http.StatusUnprocessableEntity)
			w.Write([]byte(`{"error":{"code":"invalid_config","message":"the config file does not parse, so it cannot be shown with its secrets hidden: bad"}}`))
		case "GET /v0/management/settings":
			w.WriteHeader(http.StatusUnprocessableEntity)
			w.Write([]byte(`{"error":{"code":"invalid_config","message":"the settings do not parse"}}`))
		case "PUT /v0/management/themes/t3/f":
			w.Write([]byte(`{"id":"t3/f","bytes":"12"}` + "\n"))
		case "PATCH /v0/management/accounts/a%2Fb", "PATCH /v0/management/accounts/a/b":
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			if r.URL.EscapedPath() != "/v0/management/accounts/a%2Fb" || body["disabled"] != true {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Write([]byte(`{"account":{"id":"a/b","source":"login","state":"active","disabled":true,"refreshable":false}}`))
		case "GET /v0/management/route":
			w.Write([]byte(`{"model":"m","order":[{"id":"soon","account":"acc_1","provider":"p","model":"m","pick":"soonest-reset","rank":{"reset":"2026-11-21T10:00:00Z","window_seconds":604800},"quota":{"label":"5-hour limit","left_percent":63,"resets_at":"2026-11-19T13:05:00Z","read_at":"2026-11-19T12:00:00Z"}},` +
				`{"id":"unread","account":"acc_2","provider":"p","model":"m","rank":{}},` +
				`{"id":"spent","account":"acc_3","provider":"p","model":"m","rank":{"reset":"2026-11-20T10:00:00Z","window_seconds":604800,"full_until":"2026-11-20T08:00:00Z"}}],"left_out":[]}`))
		case "GET /v0/management/accounts/a1/models":
			w.Write([]byte(`{"models":[{"id":"m1","names":["m1"],"owned_by":"anthropic","context_length":200000,"max_completion_tokens":64000},{"id":"m2","names":[],"excluded":true,"owned_by":"anthropic"}],"from":"account"}` + "\n"))
		case "GET /v0/management/accounts/a%2Fb/models", "GET /v0/management/accounts/a/b/models":
			if r.URL.EscapedPath() != "/v0/management/accounts/a%2Fb/models" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Write([]byte(`{"models":[{"id":"m1","names":["m1"]}],"from":"extension"}` + "\n"))
		case "POST /v0/management/reload":
			w.WriteHeader(http.StatusUnprocessableEntity)
			w.Write([]byte(`{"desired":{"revision":2,"at":"2026-11-19T00:00:00Z","error":"bad listen"},"active":{"revision":1,"at":"2026-11-19T00:00:00Z"},"extensions":[]}`))
		case "POST /v0/management/models/refresh":
			var body struct {
				Account string `json:"account"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Account == "nobody" {
				w.WriteHeader(http.StatusNotFound)
				w.Write([]byte(`{"error":{"code":"not_found","message":"no account \"nobody\""}}`))
				return
			}
			if body.Account == "kept" {
				w.Write([]byte(`{"models":[{"id":"m1","upstream":"m1","extension":"pluxy/openai-compatible","accounts":["kept"]}],"accounts":[{"account":"kept","models":1,"kept":true,"error":"boom"}]}` + "\n"))
				return
			}
			w.Write([]byte(`{"models":[{"id":"m1","upstream":"m1","extension":"pluxy/openai-compatible","accounts":["a"]}],"accounts":[{"account":"a","models":1}]}` + "\n"))
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":{"code":"not_found","message":"nothing here"}}`))
		}
	}))
	defer srv.Close()
	run := func(args ...string) (string, string, int) {
		var out, errOut bytes.Buffer
		env := func(k string) string {
			return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
		}
		code := runCLI(args, &out, &errOut, env)
		return out.String(), errOut.String(), code
	}
	if out, errOut, code := run("key", "add"); code != 0 || out != "sk-new-key\n" || !strings.HasPrefix(errOut, "pluxy key show ") {
		t.Fatalf("key add: code=%d out=%q err=%q", code, out, errOut)
	}
	if out, errOut, code := run("key", "add", "--json"); code != 0 || errOut != "" || !strings.HasPrefix(out, `{"key":`) {
		t.Fatalf("key add --json: code=%d out=%q err=%q", code, out, errOut)
	}
	if out, _, code := run("key", "list", "--json"); code != 0 || out != `{"keys":[{"id":"k1","masked":"sk******ab"}]}`+"\n" {
		t.Errorf("key list --json: %d %q, want the body unchanged", code, out)
	}
	if out, errOut, code := run("status", "--json"); code != 0 || out != `{"version":5,"active":{"revision":1}}`+"\n" || errOut != "" {
		t.Errorf("status --json with a changed field type: %d %q %q, want the body unchanged", code, out, errOut)
	}
	if _, errOut, code := run("config", "show"); code != 1 || !strings.Contains(errOut, "does not parse") {
		t.Errorf("config show on a config that does not parse: %d %q, want 1 and the reason", code, errOut)
	}
	if _, errOut, code := run("settings", "list"); code != 1 || !strings.Contains(errOut, "do not parse") {
		t.Errorf("settings on settings that do not parse: %d %q, want 1 and the reason", code, errOut)
	}
	for _, args := range [][]string{{"theme", "show", "default"}, {"theme", "remove", "default"}} {
		if _, errOut, code := run(args...); code != 2 || !strings.Contains(errOut, "publisher/name") {
			t.Errorf("%q: exit %d %q, want 2 and how to write the ID", args, code, errOut)
		}
	}
	themeFile := filepath.Join(t.TempDir(), "f.json")
	if err := os.WriteFile(themeFile, []byte(`{"name":"F"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, errOut, code := run("theme", "add", themeFile, "--json"); code != 0 || out != `{"id":"t3/f","bytes":"12"}`+"\n" || errOut != "" {
		t.Errorf("theme add --json with a changed field type: %d %q %q, want the body unchanged", code, out, errOut)
	}
	if out, _, code := run("key", "list"); code != 0 || !strings.Contains(out, "k1") || !strings.Contains(out, "sk******ab") {
		t.Errorf("key list: %d %q", code, out)
	}
	if out, errOut, code := run("account", "disable", "a/b", "--json"); code != 0 || !strings.Contains(out, `"disabled":true`) {
		t.Errorf("account disable a/b --json: %d %q %q", code, out, errOut)
	}
	if _, errOut, code := run("reload"); code != 6 || !strings.Contains(errOut, "bad listen") {
		t.Errorf("refused reload: %d %q, want 6 and the reason", code, errOut)
	}
	if out, errOut, code := run("account", "quota", "x", "--json"); code != 5 || out != "" || !strings.Contains(errOut, `"not_found"`) {
		t.Errorf("not found --json: %d %q %q, want 5 and the error object on standard error", code, out, errOut)
	}
	if _, _, code := run("status", "--key", "wrong"); code != 4 {
		t.Errorf("wrong key: %d, want 4", code)
	}
	for _, args := range [][]string{{"account", "frobnicate"}, {"account", "enable"}, {"account", "enable", "a", "b"}, {"nope"}, {"status", "--bogus"}} {
		if _, _, code := run(args...); code != 2 {
			t.Errorf("%q: exit %d, want 2", args, code)
		}
	}
	if out, _, code := run("model", "refresh", "--json"); code != 0 || !strings.Contains(out, `"models":1`) {
		t.Errorf("model refresh --json: %d %q", code, out)
	}
	if out, _, code := run("model", "refresh", "--account", "kept"); code != 0 || !strings.Contains(out, "kept previous list: boom") {
		t.Errorf("model refresh --account kept: %d %q", code, out)
	}
	if _, _, code := run("model", "refresh", "--account", "nobody"); code != 5 {
		t.Errorf("model refresh --account nobody: %d, want 5", code)
	}
	out, _, code := run("route", "m")
	soon := time.Date(2026, 11, 19, 13, 5, 0, 0, time.UTC).Local().Format("2006-01-02 15:04")
	spent := "used up until " + time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC).Local().Format(time.DateTime)
	if lines := strings.Split(out, "\n"); code != 0 || len(lines) < 4 || !strings.HasSuffix(strings.Join(strings.Fields(lines[0]), " "), "WHY QUOTA RESET") ||
		!strings.Contains(lines[1], "soonest reset") || !strings.Contains(lines[1], "63% of 5-hour limit left") || !strings.Contains(lines[1], soon) || strings.Contains(lines[1], "window)") || !strings.Contains(lines[2], "none known") || !strings.Contains(lines[3], spent) {
		t.Errorf("route m: %d %q, want each account's reset", code, out)
	}
	if out, errOut, code := run("account", "models", "a1"); code != 0 || !strings.Contains(out, "from: account") || !strings.Contains(out, "m1") || !strings.Contains(out, "200000") || !strings.Contains(out, "64000") || !strings.Contains(out, "m2") {
		t.Errorf("account models a1: %d %q %q", code, out, errOut)
	}
	if out, errOut, code := run("account", "models", "a/b", "--json"); code != 0 || out != `{"models":[{"id":"m1","names":["m1"]}],"from":"extension"}`+"\n" {
		t.Errorf("account models a/b --json: %d %q %q", code, out, errOut)
	}
	if out, _, code := run("help"); code != 0 || !strings.Contains(out, "account enable <id>") {
		t.Errorf("help: %d %q", code, out)
	}
}

func TestFindCore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := `{"listen": "0.0.0.0:8499", "client_keys": ["fake-client-key-1"], "management_key": "from-config"}`
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := findCore(where{configFlag: path, getenv: noEnv})
	if err != nil || got.url != "http://127.0.0.1:8499" || got.key != "from-config" {
		t.Errorf("from the config: %+v %v", got, err)
	}
	if got, err := findCore(where{configFlag: path, keyFlag: "given", getenv: noEnv}); err != nil || got.key != "given" || got.url != "http://127.0.0.1:8499" {
		t.Errorf("with a key: %+v %v", got, err)
	}
	if got, err := findCore(where{configFlag: filepath.Join(t.TempDir(), "none.json"), urlFlag: "http://h:1", keyFlag: "k", getenv: noEnv}); err != nil || got.url != "http://h:1" {
		t.Errorf("with both and no config: %+v %v", got, err)
	}
	if _, err := findCore(where{configFlag: filepath.Join(t.TempDir(), "none.json"), getenv: noEnv}); err == nil || !strings.Contains(err.Error(), "Check the --config path") || strings.Contains(err.Error(), "pass --config") {
		t.Errorf("explicit missing config: %v", err)
	}
}

func TestCLISetupImportsTable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"first_run":false,"scanning":false,"scanned_at":"2026-11-19T12:00:00Z","found":{"clients":[],"sign_ins":[],"imports":[{"kind":"cliproxyapi","config":"~/.cli-proxy-api/config.yaml","auth_dir":"~/.cli-proxy-api","accounts":3,"address":"127.0.0.1:8317","last_import":{"at":"2026-11-20T08:30:05Z","brought":4,"changed":2,"not_brought":2},"switched":{"at":"2026-11-20T08:31:00Z","address":"127.0.0.1:8317","before":"127.0.0.1:8400"}},{"kind":"cliproxyapi","config":"~/other/config.yaml","auth_dir":"~/other","accounts":1,"address":":8318","running":{"pid":42,"unit":"cliproxyapi.service"}}],"core":{"listen":"127.0.0.1:8317","reachable_from_network":false}},"picks":[]}`))
	}))
	defer srv.Close()
	env := func(k string) string {
		return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "mgmt-secret"}[k]
	}
	var out, errOut bytes.Buffer
	if code := runCLI([]string{"setup"}, &out, &errOut, env); code != 0 {
		t.Fatalf("setup: code=%d err=%q", code, errOut.String())
	}
	want := "Imports:\n" +
		"KIND         CONFIG                        AUTH DIR          ACCOUNTS  ADDRESS         RUNNING                       BROUGHT ACROSS        SWITCHED\n" +
		"cliproxyapi  ~/.cli-proxy-api/config.yaml  ~/.cli-proxy-api  3         127.0.0.1:8317  no                            2026-11-20T08:30:05Z  2026-11-20T08:31:00Z\n" +
		"cliproxyapi  ~/other/config.yaml           ~/other           1         :8318           PID 42 (cliproxyapi.service)  no                    no\n"
	if !strings.Contains(out.String(), want) {
		t.Fatalf("setup printed:\n%s\nwant it to hold:\n%s", out.String(), want)
	}
}

func TestCLISetupAndClientShow(t *testing.T) {
	var applied [][]string
	var doneCalled bool
	var pasteMu sync.Mutex
	var pasteCalls []string
	takePasteCalls := func() []string {
		pasteMu.Lock()
		defer pasteMu.Unlock()
		calls := pasteCalls
		pasteCalls = nil
		return calls
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer mgmt-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error":{"code":"unauthorized","message":"invalid management key"}}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/paste") {
			pasteMu.Lock()
			pasteCalls = append(pasteCalls, r.Method+" "+r.URL.RequestURI())
			pasteMu.Unlock()
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v0/management/setup":
			w.Write([]byte(`{"first_run":true,"scanning":false,"scanned_at":"2026-11-19T12:00:00Z","found":{"clients":[{"id":"claude-code","name":"Claude Code","installed":true,"version":"2.4.1","config":"~/.claude/settings.json","state":"not-configured"}],"sign_ins":[],"imports":[],"core":{"listen":"127.0.0.1:8317","reachable_from_network":false}},"picks":[{"id":"pluxy/claude","kind":"provider","title":"Claude","summary":"Claude","installed":false,"suggested":true,"because":"Claude Code is installed"},{"id":"pluxy/openai-compatible","kind":"provider","title":"OpenAI","summary":"OpenAI","installed":false,"suggested":false}],"update_check_asked":true}`))
		case "POST /v0/management/setup/scan":
			w.Write([]byte(`{"first_run":true,"scanning":true,"found":{"clients":[],"sign_ins":[],"imports":[],"core":{"listen":"127.0.0.1:8317","reachable_from_network":false}},"picks":[]}`))
		case "POST /v0/management/setup/apply":
			var req struct {
				Picks []string `json:"picks"`
			}
			json.NewDecoder(r.Body).Decode(&req)
			applied = append(applied, req.Picks)
			if slices.Contains(req.Picks, "bad/pkg") {
				w.Write([]byte(`{"results":[{"id":"pluxy/claude","status":"done","package":{"id":"pluxy/claude","version":"0.1.0","registry":"bundled","url":"","sha256":"","fingerprint":"","enabled":true,"installed_at":"2026-11-19T12:00:00Z","state":"active"}},{"id":"bad/pkg","status":"error","error":"not found"}]}`))
				return
			}
			w.Write([]byte(`{"results":[{"id":"pluxy/claude","status":"done","package":{"id":"pluxy/claude","version":"0.1.0","registry":"bundled","url":"","sha256":"","fingerprint":"","enabled":true,"installed_at":"2026-11-19T12:00:00Z","state":"active"}}]}`))
		case "POST /v0/management/setup/done":
			doneCalled = true
			w.Write([]byte(`{"first_run":false}`))
		case "GET /v0/management/client-keys":
			w.Write([]byte(`{"keys":[{"id":"k1","masked":"sk******ab"}]}`))
		case "GET /v0/management/setup/clients/claude-code/paste", "GET /v0/management/setup/clients/claude/paste", "GET /v0/management/setup/clients/codex/paste",
			"GET /v0/management/setup/clients/opencode/paste", "GET /v0/management/setup/clients/pi/paste",
			"GET /v0/management/setup/clients/omp/paste", "GET /v0/management/setup/clients/claude-desktop/paste",
			"GET /v0/management/setup/clients/grok-build/paste", "GET /v0/management/setup/clients/hermes/paste",
			"GET /v0/management/setup/clients/gemini-cli/paste", "GET /v0/management/setup/clients/gemini/paste",
			"GET /v0/management/setup/clients/aider/paste", "GET /v0/management/setup/clients/crush/paste",
			"GET /v0/management/setup/clients/kilo/paste":
			key := "<client-key>"
			switch r.URL.Query().Get("key_id") {
			case "":
			case "k1":
				key = "<client-key:k1 (sk******ab)>"
			default:
				w.WriteHeader(http.StatusNotFound)
				w.Write([]byte(`{"error":{"code":"not_found","message":"no client key with that id"}}`))
				return
			}
			tool := strings.Split(strings.TrimPrefix(r.URL.Path, "/v0/management/setup/clients/"), "/")[0]
			snip, _ := core.ClientSnippetFor(tool, "http://"+r.Host, key, r.URL.Query().Get("model"))
			reply := management.ClientPaste{Tool: snip.Tool, Name: snip.Name, BaseURL: "http://" + r.Host, Key: key, Note: snip.Note}
			for _, f := range snip.Files {
				reply.Files = append(reply.Files, management.ClientPasteFile{Path: f.Path, Content: f.Content})
			}
			json.NewEncoder(w).Encode(reply)
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":{"code":"not_found","message":"nope"}}`))
		}
	}))
	defer srv.Close()

	env := func(k string) string {
		return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "mgmt-secret"}[k]
	}
	runWith := func(stdin string, tty bool, args ...string) (string, string, int) {
		var out, errOut bytes.Buffer
		code := runCLIWithInput(args, strings.NewReader(stdin), &out, &errOut, env, tty)
		return out.String(), errOut.String(), code
	}

	if out, errOut, code := runWith("", false, "setup"); code != 0 || errOut != "Next: pluxy setup apply --yes installs what core suggests (pluxy/claude).\n" || !strings.Contains(out, "pluxy/claude") || len(applied) != 0 {
		t.Fatalf("setup non-tty: code=%d out=%q err=%q applied=%v", code, out, errOut, applied)
	}
	if _, errOut, code := runWith("n\n", true, "setup"); code != 0 || !strings.Contains(errOut, "Apply suggested picks") || len(applied) != 0 {
		t.Fatalf("setup tty n: code=%d err=%q applied=%v", code, errOut, applied)
	}
	if out, _, code := runWith("y\n", true, "setup"); code != 0 || !strings.Contains(out, "done") || len(applied) != 1 || !slices.Equal(applied[0], []string{"pluxy/claude"}) {
		t.Fatalf("setup tty y: code=%d out=%q applied=%v", code, out, applied)
	}
	applied = nil
	if _, _, code := runWith("", false, "setup", "apply", "--yes"); code != 0 || len(applied) != 1 || !slices.Equal(applied[0], []string{"pluxy/claude"}) {
		t.Fatalf("setup apply --yes: code=%d applied=%v", code, applied)
	}
	if out, _, code := runWith("", false, "setup", "scan", "--json"); code != 0 || !strings.Contains(out, `"scanning":true`) {
		t.Fatalf("setup scan --json: %d %q", code, out)
	}
	applied = nil
	if out, _, code := runWith("", false, "setup", "apply", "--yes", "--json"); code != 0 || len(applied) != 1 || !json.Valid([]byte(out)) || !strings.HasPrefix(out, `{"results":`) {
		t.Fatalf("setup apply --yes --json: code=%d out=%q applied=%v", code, out, applied)
	}
	if out, errOut, code := runWith("", false, "setup", "apply", "--pick", "pluxy/claude", "--pick", "bad/pkg", "--json"); code != 1 || !strings.Contains(out, `"bad/pkg"`) || !strings.HasPrefix(errOut, `{"error":{"code":"failed"`) {
		t.Fatalf("setup apply partial failure: code=%d out=%q err=%q", code, out, errOut)
	}
	applied = nil
	if _, errOut, code := runWith("", false, "setup", "apply"); code != 2 || len(applied) != 0 || !strings.Contains(errOut, "--yes") {
		t.Fatalf("setup apply without a terminal: code=%d err=%q applied=%v", code, errOut, applied)
	}
	if out, errOut, code := runWith("", false, "setup", "apply", "--json"); code != 2 || out != "" || !strings.HasPrefix(errOut, `{"error":{"code":"invalid_request"`) {
		t.Fatalf("setup apply --json without a terminal: code=%d out=%q err=%q", code, out, errOut)
	}
	if _, errOut, code := runWith("", false, "logs", "--json"); code != 5 || errOut != "{\"error\":{\"code\":\"not_found\",\"message\":\"nope\"}}\n" {
		t.Fatalf("logs --json against a 404: code=%d err=%q", code, errOut)
	}
	if out, _, code := runWith("", false, "setup", "done"); code != 0 || !doneCalled || !strings.Contains(out, "complete") {
		t.Fatalf("setup done: code=%d doneCalled=%v out=%q", code, doneCalled, out)
	}

	const placeholderHint = "Replace <client-key> with a client key: core's config file holds them, and \"pluxy key add\" makes another.\n"
	const modelHint = "Replace <model-id> with the name of a model your accounts serve: \"pluxy model list\" lists them.\n"
	for _, tool := range []string{"claude-code", "codex", "opencode", "pi", "omp", "claude-desktop", "grok-build", "hermes", "gemini-cli", "aider", "crush", "kilo"} {
		want := placeholderHint + modelHint
		out, errOut, code := runWith("", false, "tool", "show", tool)
		if code != 0 || errOut != want || !strings.Contains(out, srv.URL) || strings.Contains(out, "mgmt-secret") || strings.Contains(out, "Replace") {
			t.Errorf("tool show %s: code=%d err=%q out=%q", tool, code, errOut, out)
		}
		if got, want := takePasteCalls(), []string{"GET /v0/management/setup/clients/" + tool + "/paste"}; !slices.Equal(got, want) {
			t.Errorf("tool show %s called the paste route as %q, want %q", tool, got, want)
		}
	}
	for _, alias := range []string{"claude", "gemini"} {
		if out, errOut, code := runWith("", false, "tool", "show", alias); code != 0 || !strings.Contains(out, srv.URL) {
			t.Errorf("tool show %s: code=%d err=%q out=%q", alias, code, errOut, out)
		}
	}
	takePasteCalls()
	if out, errOut, code := runWith("", false, "tool", "show"); code != 2 || out != "" ||
		!strings.Contains(errOut, "usage: pluxy tool show <tool>") || !strings.Contains(errOut, "claude-code") || !strings.Contains(errOut, "Claude Code") || !strings.Contains(errOut, "omp") {
		t.Errorf("tool show with no tool: code=%d err=%q out=%q", code, errOut, out)
	}
	out, errOut, _ := runWith("", false, "tool", "show", "pi", "--json")
	if got, want := takePasteCalls(), []string{"GET /v0/management/setup/clients/pi/paste"}; !slices.Equal(got, want) {
		t.Errorf("tool show pi --json called the paste route as %q, want %q", got, want)
	}
	if errOut != "" {
		t.Errorf("tool show pi --json: stderr=%q, want none", errOut)
	}
	var pi struct {
		Files []struct{ Path, Content string }
	}
	if err := json.Unmarshal([]byte(out), &pi); err != nil || len(pi.Files) != 2 {
		t.Fatalf("tool show pi --json: %v: %s", err, out)
	}
	for _, f := range pi.Files {
		if !json.Valid([]byte(f.Content)) || strings.Contains(f.Content, "#") {
			t.Errorf("tool show pi: %s is not plain JSON: %q", f.Path, f.Content)
		}
	}
	if out, errOut, code := runWith("", false, "tool", "show", "claude-code", "--model", "gpt-demo"); code != 0 ||
		errOut != placeholderHint || !strings.Contains(out, `"model": "gpt-demo"`) || strings.Contains(out, "<model-id>") {
		t.Errorf("tool show --model: code=%d err=%q out=%q", code, errOut, out)
	}
	if got, want := takePasteCalls(), []string{"GET /v0/management/setup/clients/claude-code/paste?model=gpt-demo"}; !slices.Equal(got, want) {
		t.Errorf("tool show --model called the paste route as %q, want %q", got, want)
	}
	const storedHint = "Replace <client-key:k1 (sk******ab)> with that key's full value from core's config file: pluxy never prints a stored key.\n"
	if out, errOut, code := runWith("", false, "tool", "show", "claude-code", "--key-id", "k1"); code != 0 || errOut != storedHint+modelHint || !strings.Contains(out, "k1") || !strings.Contains(out, "sk******ab") || strings.Contains(out, "mgmt-secret") {
		t.Errorf("tool show --key-id k1: code=%d err=%q out=%q", code, errOut, out)
	}
	if got, want := takePasteCalls(), []string{"GET /v0/management/setup/clients/claude-code/paste?key_id=k1"}; !slices.Equal(got, want) {
		t.Errorf("tool show --key-id k1 called the paste route as %q, want %q", got, want)
	}
	if out, errOut, code := runWith("", false, "tool", "show", "claude-code", "--key-id", "k1", "--json"); code != 0 || errOut != "" || !json.Valid([]byte(out)) {
		t.Errorf("tool show --key-id k1 --json: code=%d err=%q out=%q", code, errOut, out)
	}
	if _, _, code := runWith("", false, "tool", "show", "claude-code", "--key-id", "missing"); code != 5 {
		t.Errorf("tool show --key-id missing: code=%d, want 5", code)
	}
	if _, errOut, code := runWith("", false, "tool", "show", "unknown-tool"); code != exitNotFound || !strings.Contains(errOut, `unknown coding tool "unknown-tool" (supported: `) {
		t.Errorf("tool show unknown: code=%d err=%q, want %d naming the supported tools", code, errOut, exitNotFound)
	}
	if _, errOut, code := runWith("", false, "tool", "show", "unknown-tool", "--json"); code != exitNotFound || !strings.Contains(errOut, `"code":"not_found"`) {
		t.Errorf("tool show unknown --json: code=%d err=%q, want %d with code not_found", code, errOut, exitNotFound)
	}
}

func TestCLISetupNextStep(t *testing.T) {
	const (
		claude  = `{"id":"pluxy/claude","kind":"provider","title":"Claude","summary":"Claude","installed":%v,"suggested":%v}`
		client  = `{"id":"claude-code","name":"Claude Code","installed":true,"version":"2.4.1","config":"~/.claude/settings.json","state":"%s"}`
		absent  = `{"id":"codex","name":"Codex","installed":false,"config":"~/.codex/config.toml","state":"not-configured"}`
		account = `{"id":"a1","public_id":"p1","source":"login","extension":"pluxy/claude","state":"ok"}`
		method  = `{"extension":"%s","methods":[{"method":"api_key","label":"API key"}]}`
	)
	type state struct {
		firstRun, scanning bool
		clients, picks     string
		accounts, methods  string
		pools              string
	}
	var cur, afterApply state
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+strings.TrimPrefix(r.URL.Path, "/v0/management"))
		switch r.Method + " " + r.URL.Path {
		case "GET /v0/management/setup":
			fmt.Fprintf(w, `{"first_run":%v,"scanning":%v,"scanned_at":"2026-11-19T12:00:00Z","found":{"clients":[%s],"sign_ins":[],"imports":[],"core":{"listen":"127.0.0.1:8317","reachable_from_network":false}},"picks":[%s],"pools":[%s],"update_check_asked":true}`,
				cur.firstRun, cur.scanning, cur.clients, cur.picks, cur.pools)
		case "GET /v0/management/accounts":
			fmt.Fprintf(w, `{"accounts":[%s]}`, cur.accounts)
		case "GET /v0/management/login-methods":
			fmt.Fprintf(w, `{"extensions":[%s]}`, cur.methods)
		case "POST /v0/management/setup/apply":
			cur = afterApply
			w.Write([]byte(`{"results":[{"id":"pluxy/claude","status":"done","package":{"id":"pluxy/claude","version":"0.1.0","enabled":true,"state":"active"}}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":{"code":"not_found","message":"nope"}}`))
		}
	}))
	defer srv.Close()
	env := func(k string) string {
		return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
	}
	run := func(stdin string, tty bool, args ...string) (string, string, int) {
		var out, errOut bytes.Buffer
		calls = nil
		code := runCLIWithInput(args, strings.NewReader(stdin), &out, &errOut, env, tty)
		return out.String(), errOut.String(), code
	}

	suggested := state{firstRun: true, clients: fmt.Sprintf(client, "not-configured"), picks: fmt.Sprintf(claude, false, true)}
	noAccount := state{firstRun: true, clients: fmt.Sprintf(client, "not-configured"), picks: fmt.Sprintf(claude, true, true), methods: fmt.Sprintf(method, "pluxy/claude")}
	withAccount := noAccount
	withAccount.accounts = account
	const (
		lonePool = `{"provider":"pluxy/claude","kind":"oauth","accounts":["a1"]}`
		pairPool = `{"provider":"pluxy/claude","kind":"oauth","accounts":["a1","a2"]}`
		keyPool  = `{"provider":"pluxy/codex","kind":"api_key","accounts":["k1"]}`
	)
	lone, pair, mixed := withAccount, withAccount, withAccount
	lone.pools, pair.pools, mixed.pools = lonePool, pairPool, pairPool+","+keyPool
	declined := state{firstRun: true, picks: `{"id":"pluxy/claude","kind":"provider","title":"Claude","summary":"Claude","installed":false,"suggested":false,"declined":true}`}
	const (
		secondLine  = "Also: pluxy account add pluxy/claude adds a second claude sign-in: pluxy then shares the work between them and moves on when one runs out.\n"
		secondKey   = "Also: pluxy account add pluxy/codex adds a second codex API key: pluxy then shares the work between them and moves on when one runs out.\n"
		applyLine   = "Next: pluxy setup apply --yes installs what core suggests (pluxy/claude).\n"
		accountLine = "Next: add an account with pluxy account add pluxy/claude (pluxy account methods lists the ways to sign in).\n"
		clientLine  = "Next: pluxy tool show claude-code prints what to paste into Claude Code's config; then pluxy setup done ends first-run setup.\n"
	)
	for _, c := range []struct {
		name string
		s    state
		want string
	}{
		{"suggested picks not installed", suggested, applyLine},
		{"still scanning", state{firstRun: true, scanning: true, picks: fmt.Sprintf(claude, false, false)},
			"Next: core is still looking at this machine: run pluxy setup again in a moment.\n"},
		{"providers offered, none suggested", state{firstRun: true, picks: fmt.Sprintf(claude, false, false)},
			"Next: install a provider with pluxy setup apply --pick <id>, an ID from the picks pluxy setup lists.\n"},
		{"no provider offered or running", state{firstRun: true},
			"Next: no provider is running, so no account can be added yet: pluxy ext list shows what is installed, and pluxy ext available what can be installed.\n"},
		{"a provider installed and not running", state{firstRun: true, picks: fmt.Sprintf(claude, true, true)},
			"Next: no provider is running, so no account can be added yet: pluxy ext list shows what is installed, and pluxy ext available what can be installed.\n"},
		{"a provider running, no account", noAccount, accountLine},
		{"two providers running, no account", state{firstRun: true, picks: fmt.Sprintf(claude, true, true), methods: fmt.Sprintf(method, "pluxy/claude") + "," + fmt.Sprintf(method, "pluxy/codex")},
			"Next: add an account with pluxy account add <provider> (pluxy account methods lists the providers and their ways to sign in).\n"},
		{"an account, a client to point at core", withAccount, clientLine},
		{"an account alone in its pool", lone, clientLine + secondLine},
		{"two accounts in the pool", pair, clientLine},
		{"a pool of two beside a lone key pool", mixed, clientLine + secondKey},
		{"a passed-over provider is not pushed", declined,
			"Next: install a provider with pluxy setup apply --pick <id>, an ID from the picks pluxy setup lists.\n"},
		{"an account, the found client configured", state{firstRun: true, clients: fmt.Sprintf(client, "configured") + "," + absent, picks: fmt.Sprintf(claude, true, true), accounts: account},
			"Next: pluxy setup done ends first-run setup.\n"},
		{"setup ended", state{firstRun: false, clients: fmt.Sprintf(client, "not-configured"), picks: fmt.Sprintf(claude, false, true)}, ""},
	} {
		cur = c.s
		out, errOut, code := run("", false, "setup")
		if code != 0 || errOut != c.want || strings.Contains(out, "Next:") {
			t.Errorf("setup, %s: code=%d stderr=%q, want %q; stdout=%q", c.name, code, errOut, c.want, out)
		}
		cur = c.s
		out, errOut, code = run("", false, "setup", "--json")
		if code != 0 || errOut != "" || !json.Valid([]byte(out)) || !slices.Equal(calls, []string{"GET /setup"}) {
			t.Errorf("setup --json, %s: code=%d stderr=%q calls=%v out=%q", c.name, code, errOut, calls, out)
		}
	}

	for _, c := range []struct {
		name  string
		stdin string
		tty   bool
		args  []string
	}{
		{"setup on a terminal, answering y", "y\n", true, []string{"setup"}},
		{"setup apply --yes", "", false, []string{"setup", "apply", "--yes"}},
		{"setup apply --pick", "", false, []string{"setup", "apply", "--pick", "pluxy/claude"}},
		{"setup apply on a terminal, answering y", "y\n", true, []string{"setup", "apply"}},
	} {
		cur, afterApply = suggested, noAccount
		out, errOut, code := run(c.stdin, c.tty, c.args...)
		if code != 0 || !strings.HasSuffix(errOut, accountLine) || strings.Count(errOut, "Next:") != 1 || !strings.Contains(out, "pluxy/claude  done") {
			t.Errorf("%s: code=%d stderr=%q, want it to end %q; stdout=%q", c.name, code, errOut, accountLine, out)
		}
	}
	for _, args := range [][]string{{"setup"}, {"setup", "apply"}} {
		cur = suggested
		if _, errOut, code := run("n\n", true, args...); code != 0 || !strings.HasSuffix(errOut, applyLine) || slices.Contains(calls, "POST /setup/apply") {
			t.Errorf("%v on a terminal, answering n: code=%d stderr=%q calls=%v", args, code, errOut, calls)
		}
	}
	cur = withAccount
	if out, errOut, code := run("", false, "setup", "apply", "--yes"); code != 0 || out != "no suggested picks to apply\n" || errOut != clientLine {
		t.Errorf("setup apply --yes with nothing to apply: code=%d out=%q stderr=%q", code, out, errOut)
	}
	cur, afterApply = suggested, noAccount
	if out, errOut, code := run("", false, "setup", "apply", "--yes", "--json"); code != 0 || errOut != "" || !strings.HasPrefix(out, `{"results":`) {
		t.Errorf("setup apply --yes --json: code=%d out=%q stderr=%q", code, out, errOut)
	}
	cur = state{firstRun: true}
	old := srv.Config.Handler
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/accounts") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		old.ServeHTTP(w, r)
	})
	if _, errOut, code := run("", false, "setup"); code != 0 || errOut != "" {
		t.Errorf("setup against a core without GET /accounts: code=%d stderr=%q, want no line", code, errOut)
	}
}

func TestCLISetupClientsTable(t *testing.T) {
	const body = `{"first_run":false,"scanning":false,"scanned_at":"2026-11-19T12:00:00Z","found":{"clients":[` +
		`{"id":"codex","name":"Codex","installed":false,"config":"~/.codex/config.toml","state":"not-configured"},` +
		`{"id":"claude-code","name":"Claude Code","installed":true,"version":"2.4.1","config":"~/.claude/settings.json","state":"not-configured"},` +
		`{"id":"opencode","name":"OpenCode","installed":false,"config":"~/.config/opencode/opencode.json","state":"configured"},` +
		`{"id":"pi","name":"Pi","installed":false,"config":"~/.pi/agent/models.json","state":"refused"}` +
		`],"sign_ins":[],"imports":[],"core":{"listen":"127.0.0.1:8317","reachable_from_network":false}},"picks":[]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v0/management/setup" {
			w.Write([]byte(body))
			return
		}
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"error":{"code":"not_found","message":"nope"}}`))
	}))
	defer srv.Close()
	env := func(k string) string {
		return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
	}
	run := func(args ...string) (string, string, int) {
		var out, errOut bytes.Buffer
		code := runCLIWithInput(args, strings.NewReader(""), &out, &errOut, env, false)
		return out.String(), errOut.String(), code
	}

	out, errOut, code := run("setup")
	if code != 0 || errOut != "" {
		t.Fatalf("setup: code=%d stderr=%q stdout=%q", code, errOut, out)
	}
	wantRows := [][]string{
		{"CLIENT", "INSTALLED", "VERSION", "STATE", "CONFIG"},
		{"codex", "no", "-", "-", "~/.codex/config.toml"},
		{"claude-code", "yes", "2.4.1", "not-configured", "~/.claude/settings.json"},
		{"opencode", "no", "-", "configured", "~/.config/opencode/opencode.json"},
		{"pi", "no", "-", "refused", "~/.pi/agent/models.json"},
	}
	_, after, ok := strings.Cut(out, "\nClients:\n")
	if !ok {
		t.Fatalf("setup output missing Clients section:\n%s", out)
	}
	lines := strings.Split(strings.TrimRight(after, "\n"), "\n")
	if len(lines) != len(wantRows) {
		t.Fatalf("Clients table has %d rows, want %d:\n%s", len(lines), len(wantRows), after)
	}
	for i, want := range wantRows {
		if got := strings.Fields(lines[i]); !slices.Equal(got, want) {
			t.Errorf("Clients row %d = %v, want %v (line: %q)", i, got, want, lines[i])
		}
	}

	jsonOut, jsonErr, jsonCode := run("setup", "--json")
	if jsonCode != 0 || jsonErr != "" {
		t.Fatalf("setup --json: code=%d stderr=%q", jsonCode, jsonErr)
	}
	if jsonOut != body {
		t.Errorf("setup --json changed:\ngot:  %q\nwant: %q", jsonOut, body)
	}
}

func TestCLIImportCPAUnreadable(t *testing.T) {
	const body = `{"error":{"code":"invalid_request","message":"there is no file at /srv/cpa/config.yaml"}}`
	status := http.StatusBadRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method+" "+r.URL.Path != "POST /v0/management/setup/import" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	defer srv.Close()
	run := func(args ...string) (string, string, int) {
		var out, errOut bytes.Buffer
		env := func(k string) string {
			return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
		}
		code := runCLI(args, &out, &errOut, env)
		return out.String(), errOut.String(), code
	}
	if out, errOut, code := run("import", "cpa", "/srv/cpa/config.yaml"); code != exitUsage || out != "" || errOut != "pluxy: there is no file at /srv/cpa/config.yaml\n" {
		t.Errorf("import cpa: code=%d out=%q stderr=%q", code, out, errOut)
	}
	if out, errOut, code := run("import", "cpa", "/srv/cpa/config.yaml", "--json"); code != exitUsage || out != "" || errOut != body+"\n" {
		t.Errorf("import cpa --json: code=%d out=%q stderr=%q, want the reply's body", code, out, errOut)
	}
	status = http.StatusUnprocessableEntity
	if _, errOut, code := run("import", "cpa", "/srv/cpa/config.yaml"); code != 6 || errOut != "pluxy: there is no file at /srv/cpa/config.yaml\n" {
		t.Errorf("import cpa refused with 422: code=%d stderr=%q", code, errOut)
	}
}

func TestStatusShowsEachExtensionsPIDAndRestarts(t *testing.T) {
	var out bytes.Buffer
	printStatus(&invocation{stdout: &out}, management.Status{Version: "1.2.3", Extensions: []management.ExtensionStatus{
		{Status: host.Status{ID: "pluxy/claude", Version: "0.1.0", Generation: 2, State: "active", PID: 4242, Restarts: 3, ActiveRequests: 1}, Current: true},
		{Status: host.Status{ID: "pluxy/codex", Version: "0.2.0", Generation: 1, State: "idle", Restarts: 5}, Current: true},
		{Status: host.Status{ID: "pluxy/gemini", Version: "0.3.0", Generation: 1, State: "crashed", Restarts: 2, LastError: "exit 1"}, Current: true},
		{Status: host.Status{ID: "pluxy/xai", Version: "0.4.0", Generation: 3, State: "active", PID: 77, Restarts: 1, LastError: "exited: exit status 1"}, Current: true},
		{Status: host.Status{ID: "pluxy/kimi", Version: "0.5.0", Generation: 2, State: "idle", Restarts: 1, LastError: "exited: exit status 1"}, Current: true},
		{Status: host.Status{ID: "pluxy/qwen", Version: "0.6.0", Generation: 1, State: "quarantined", Restarts: 4, LastError: "exit 2"}, Current: true},
		{Status: host.Status{ID: "pluxy/glm", Version: "0.7.0", Generation: 1, State: "stopped", Restarts: 0, LastError: "exit 3"}, Current: true},
	}})
	var rows [][]string
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n")[2:] {
		rows = append(rows, strings.Fields(line))
	}
	want := [][]string{
		{"EXTENSION", "VERSION", "STATE", "GENERATION", "CURRENT", "ACTIVE", "REQUESTS", "PID", "RESTARTS"},
		{"pluxy/claude", "0.1.0", "active", "2", "yes", "1", "4242", "3"},
		{"pluxy/codex", "0.2.0", "idle", "1", "yes", "0", "-", "5"},
		{"pluxy/gemini", "0.3.0", "crashed:", "exit", "1", "1", "yes", "0", "-", "2"},
		{"pluxy/xai", "0.4.0", "active", "3", "yes", "0", "77", "1"},
		{"pluxy/kimi", "0.5.0", "idle", "2", "yes", "0", "-", "1"},
		{"pluxy/qwen", "0.6.0", "quarantined:", "exit", "2", "1", "yes", "0", "-", "4"},
		{"pluxy/glm", "0.7.0", "stopped:", "exit", "3", "1", "yes", "0", "-", "0"},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("status extension rows %q, want %q", rows, want)
	}
}

func TestStatusBuildLine(t *testing.T) {
	for _, c := range []struct{ version, commit, built, want string }{
		{"1.2.3", "0123abc", "2026-11-10T08:00:00Z", "pluxy 1.2.3 (0123abc, 2026-11-10T08:00:00Z)\n"},
		{"dev", "unknown", "unknown", "pluxy dev (no commit or build date recorded)\n"},
	} {
		var out bytes.Buffer
		printStatus(&invocation{stdout: &out}, management.Status{Version: c.version, Commit: c.commit, Built: c.built})
		if line, _, _ := strings.Cut(out.String(), "\n"); line+"\n" != c.want {
			t.Errorf("status of %s (%s, %s) starts %q, want %q", c.version, c.commit, c.built, line, c.want)
		}
	}
}

func TestStatusShowsConfigNotices(t *testing.T) {
	var out bytes.Buffer
	printStatus(&invocation{stdout: &out}, management.Status{
		Version:  "1.2.3",
		Active:   management.Revision{Revision: 4},
		Desired:  management.Revision{Revision: 4},
		FirstRun: true,
		Notices: []string{
			"client_keys entry 1 is shorter than 16 characters: replace it",
			"warning: config /srv/config.json: unknown keys, ignored: bogus",
		},
	})
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) < 5 {
		t.Fatalf("status lines = %q, want at least 5", lines)
	}
	if lines[1] != "config revision 4 active" {
		t.Errorf("line 1 = %q, want config revision line", lines[1])
	}
	if lines[2] != "warning: client_keys entry 1 is shorter than 16 characters: replace it" {
		t.Errorf("line 2 = %q", lines[2])
	}
	if lines[3] != "warning: config /srv/config.json: unknown keys, ignored: bogus" {
		t.Errorf("line 3 = %q", lines[3])
	}
	if !strings.HasPrefix(lines[4], "first run:") {
		t.Errorf("line 4 = %q, want first run after warnings", lines[4])
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v0/management/status" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"version":"1.2.3","active":{"revision":2},"desired":{"revision":2},"notices":["client_keys entry 1 is shorter than 16 characters"],"extensions":[]}` + "\n"))
	}))
	defer srv.Close()

	run := func(args ...string) (string, string, int) {
		var out, errOut bytes.Buffer
		env := func(k string) string {
			return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
		}
		code := runCLI(args, &out, &errOut, env)
		return out.String(), errOut.String(), code
	}

	plain, errOut, code := run("status")
	if code != 0 || errOut != "" || !strings.Contains(plain, "config revision 2 active\nwarning: client_keys entry 1 is shorter than 16 characters\n") {
		t.Errorf("status: code=%d out=%q err=%q", code, plain, errOut)
	}
	asJSON, errOut, code := run("status", "--json")
	if code != 0 || errOut != "" || !strings.Contains(asJSON, `"notices":["client_keys entry 1 is shorter than 16 characters"]`) {
		t.Errorf("status --json: code=%d out=%q err=%q", code, asJSON, errOut)
	}
}

func TestSetupStartLine(t *testing.T) {
	for _, c := range []struct {
		panel      bool
		url        string
		configPath string
		listen     string
		want       string
	}{
		{true, "http://127.0.0.1:8317", "", "127.0.0.1:8317",
			"first-run setup is not finished. Next, in another terminal: run pluxy panel to finish it in your browser, or pluxy setup to finish it in the terminal"},
		{false, "http://127.0.0.1:8317", "", "127.0.0.1:8317",
			"first-run setup is not finished. Next: run pluxy setup"},
		{true, "https://127.0.0.1:9000", "/etc/pluxy/config.json", "0.0.0.0:9000",
			"first-run setup is not finished. Next, in another terminal: run pluxy panel --config /etc/pluxy/config.json to finish it in your browser, or pluxy setup --config /etc/pluxy/config.json to finish it in the terminal"},
		{false, "http://127.0.0.1:40123", "/tmp/x/config.json", "127.0.0.1:0",
			"first-run setup is not finished. Next: run pluxy setup --config /tmp/x/config.json --url http://127.0.0.1:40123"},
		{false, "http://127.0.0.1:8317", "/tmp/my files/config.json", "127.0.0.1:8317",
			`first-run setup is not finished. Next: run pluxy setup --config "/tmp/my files/config.json"`},
	} {
		if got := setupStartLine(c.panel, c.url, c.configPath, c.listen, false); got != c.want {
			t.Errorf("setupStartLine(%v, %q, %q, %q) =\n%q, want\n%q", c.panel, c.url, c.configPath, c.listen, got, c.want)
		}
	}
}

func TestPrintSetupScanLine(t *testing.T) {
	var out bytes.Buffer
	x := &invocation{stdout: &out}
	for _, tc := range []struct {
		name string
		s    management.Setup
		want string
	}{
		{"no scan yet", management.Setup{}, "scan: not scanned"},
		{"scanning", management.Setup{Scanning: true}, "scan: scanning"},
	} {
		out.Reset()
		printSetup(x, tc.s)
		if !strings.Contains(out.String(), tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, out.String(), tc.want)
		}
	}
}

func TestUsageCLI(t *testing.T) {
	var seenQueries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer k" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/v0/management/client-keys" {
			seenQueries = append(seenQueries, r.URL.Path+"?"+r.URL.RawQuery)
		}
		switch r.URL.Path {
		case "/v0/management/usage":
			w.Write([]byte(`{"enabled":true,"total_requests":42,"success_count":40,"failure_count":2,"success_rate":0.95,"average_latency_ms":120,"tokens":{"input_tokens":1000,"output_tokens":500,"total_tokens":1500},"by":"account","breakdown":[{"name":"acct-1","provider":"p/openai","total_requests":30,"success_count":29,"failure_count":1,"tokens":{"input_tokens":700,"output_tokens":300,"total_tokens":1000}}],"models":[{"name":"gpt-4o","total_requests":42,"success_count":40,"failure_count":2,"tokens":{"input_tokens":1000,"output_tokens":500,"total_tokens":1500}}],"providers":[],"accounts":[],"keys":[],"bucket_seconds":86400,"series":[]}` + "\n"))
		case "/v0/management/usage/events":
			w.Write([]byte(`{"enabled":true,"events":[{"seq":9,"timestamp":"2026-11-19T12:00:00Z","endpoint":"/v1/chat/completions","model":"gpt-4o","account":"acct-1","key_id":"k1","failed":false,"status":200,"latency_ms":50,"tokens":{"total_tokens":15}}],"next":9,"more":false,"lost":false}` + "\n"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	run := func(args ...string) (string, string, int) {
		var out, errOut bytes.Buffer
		env := func(k string) string {
			return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
		}
		code := runCLI(args, &out, &errOut, env)
		return out.String(), errOut.String(), code
	}

	out, errOut, code := run("usage", "--since", "30d", "--by", "account", "--client-key", "k1")
	if code != 0 || !strings.Contains(out, "acct-1") || !strings.Contains(out, "ACCOUNT") {
		t.Fatalf("pluxy usage --since 30d --by account: code=%d out=%q err=%q", code, out, errOut)
	}
	outJSON, errOut, code := run("usage", "--since", "30d", "--by", "account", "--json")
	if code != 0 || !strings.Contains(outJSON, `"by":"account"`) || !strings.Contains(outJSON, `"acct-1"`) {
		t.Fatalf("pluxy usage --json: code=%d out=%q err=%q", code, outJSON, errOut)
	}
	outEv, errOut, code := run("usage", "events", "--before", "--limit", "5", "--client-key", "k1")
	if code != 0 || !strings.Contains(outEv, "gpt-4o") || !strings.Contains(outEv, "acct-1") {
		t.Fatalf("pluxy usage events --before: code=%d out=%q err=%q", code, outEv, errOut)
	}
	if !strings.Contains(seenQueries[0], "since=30d") || !strings.Contains(seenQueries[0], "by=account") || !strings.Contains(seenQueries[0], "key=k1") {
		t.Errorf("usage query = %q, want since=30d, by=account, key=k1", seenQueries[0])
	}
	if !strings.Contains(seenQueries[2], "before=0") || !strings.Contains(seenQueries[2], "limit=5") || !strings.Contains(seenQueries[2], "key=k1") {
		t.Errorf("usage events query = %q, want before=0, limit=5, key=k1", seenQueries[2])
	}
}

func TestUsageEventsNameThePackageThatMadeARequest(t *testing.T) {
	const ev = `{"seq":3,"timestamp":"2026-11-19T12:02:00Z","endpoint":"package","model":"claude-haiku","account":"acct-1","package":"pluxy/cache-keeper","failed":false,"status":200,"latency_ms":50,"tokens":{"total_tokens":3}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"enabled":true,"events":[` + ev + `],"next":3,"more":false,"lost":false}` + "\n"))
	}))
	defer srv.Close()
	var out, errOut bytes.Buffer
	env := func(k string) string {
		return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
	}
	if code := runCLI([]string{"usage", "events"}, &out, &errOut, env); code != 0 || !strings.Contains(out.String(), "package pluxy/cache-keeper") {
		t.Fatalf("pluxy usage events: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
}

func TestUsageEventsFailedFilter(t *testing.T) {
	const (
		failedEv = `{"seq":1,"timestamp":"2026-11-19T12:00:00Z","endpoint":"/v1/chat/completions","model":"gpt-failed","account":"acct-1","key_id":"k1","failed":true,"status":502,"error_code":"upstream_error","latency_ms":40,"tokens":{"total_tokens":0}}`
		okEv     = `{"seq":2,"timestamp":"2026-11-19T12:01:00Z","endpoint":"/v1/chat/completions","model":"gpt-ok","account":"acct-1","key_id":"k1","failed":false,"status":200,"latency_ms":50,"tokens":{"total_tokens":15}}`
	)
	var seenQueries []url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer k" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/v0/management/usage/events" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		q := r.URL.Query()
		seenQueries = append(seenQueries, q)
		var events string
		switch q.Get("failed") {
		case "":
			events = failedEv + "," + okEv
		case "true":
			events = failedEv
		case "false":
			events = okEv
		default:
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Write([]byte(`{"enabled":true,"events":[` + events + `],"next":2,"more":false,"lost":false}` + "\n"))
	}))
	defer srv.Close()

	run := func(args ...string) (string, string, int) {
		var out, errOut bytes.Buffer
		env := func(k string) string {
			return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
		}
		code := runCLI(args, &out, &errOut, env)
		return out.String(), errOut.String(), code
	}

	out, errOut, code := run("usage", "events")
	if code != 0 || !strings.Contains(out, "gpt-failed") || !strings.Contains(out, "gpt-ok") {
		t.Fatalf("pluxy usage events: code=%d out=%q err=%q", code, out, errOut)
	}
	if seenQueries[0].Has("failed") {
		t.Errorf("without --failed, query had failed=%q", seenQueries[0].Get("failed"))
	}

	out, errOut, code = run("usage", "events", "--failed", "true")
	if code != 0 || !strings.Contains(out, "gpt-failed") || strings.Contains(out, "gpt-ok") {
		t.Fatalf("pluxy usage events --failed true: code=%d out=%q err=%q", code, out, errOut)
	}
	if got := seenQueries[1].Get("failed"); got != "true" {
		t.Errorf("with --failed true, query failed=%q, want true", got)
	}

	out, errOut, code = run("usage", "events", "--failed", "false")
	if code != 0 || !strings.Contains(out, "gpt-ok") || strings.Contains(out, "gpt-failed") {
		t.Fatalf("pluxy usage events --failed false: code=%d out=%q err=%q", code, out, errOut)
	}
	if got := seenQueries[2].Get("failed"); got != "false" {
		t.Errorf("with --failed false, query failed=%q, want false", got)
	}

	helpOut, helpErr, code := run("usage", "events", "--help")
	if code != 0 || helpErr != "" || !strings.Contains(helpOut, "-failed true|false") || !strings.Contains(helpOut, "only failed ones (true) or only successful ones (false)") {
		t.Errorf("pluxy usage events --help: code=%d out=%q err=%q", code, helpOut, helpErr)
	}
}

func TestThemeAddSaysItIsNotOn(t *testing.T) {
	var mu sync.Mutex
	var requests []string
	list := func(w http.ResponseWriter) { w.Write([]byte(`{"current":"","themes":[]}`)) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		if r.Method == http.MethodGet {
			list(w)
			return
		}
		w.Write([]byte(`{"id":"t3/f","name":"F","bytes":12}` + "\n"))
	}))
	defer srv.Close()
	file := filepath.Join(t.TempDir(), "f.json")
	if err := os.WriteFile(file, []byte(`{"name":"F"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (string, string, int, []string) {
		mu.Lock()
		requests = nil
		mu.Unlock()
		var out, errOut bytes.Buffer
		code := runCLI(append(args, "--url", srv.URL, "--key", "k"), &out, &errOut, func(string) string { return "" })
		mu.Lock()
		defer mu.Unlock()
		return out.String(), errOut.String(), code, slices.Clone(requests)
	}
	const notOn = "Stored but not turned on. To turn it on, run: pluxy theme set t3/f\n"
	for _, c := range []struct {
		name    string
		list    func(http.ResponseWriter)
		wantErr string
	}{
		{"nothing selected", func(w http.ResponseWriter) { w.Write([]byte(`{"current":"","themes":[]}`)) }, notOn},
		{"another selected", func(w http.ResponseWriter) { w.Write([]byte(`{"current":"pluxy/paper","themes":[]}`)) }, notOn},
		{"already selected", func(w http.ResponseWriter) { w.Write([]byte(`{"current":"t3/f","themes":[]}`)) }, ""},
		{"a field of a newer core", func(w http.ResponseWriter) { w.Write([]byte(`{"current":"t3/f","themes":7}`)) }, ""},
		{"list fails", func(w http.ResponseWriter) { w.WriteHeader(http.StatusInternalServerError) }, ""},
		{"list is not JSON", func(w http.ResponseWriter) { w.Write([]byte("not json")) }, ""},
	} {
		mu.Lock()
		list = c.list
		mu.Unlock()
		out, errOut, code, _ := run("theme", "add", file)
		if code != 0 || out != "t3/f\n" || errOut != c.wantErr {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want 0, the ID alone, %q", c.name, code, out, errOut, c.wantErr)
		}
	}
	out, errOut, code, sent := run("theme", "add", file, "--json")
	if code != 0 || out != `{"id":"t3/f","name":"F","bytes":12}`+"\n" || errOut != "" || len(sent) != 1 {
		t.Errorf("--json: exit %d, stdout %q, stderr %q, requests %q", code, out, errOut, sent)
	}

	const shape = `write it as publisher/name, such as my/paper, with each part 1 to 64 characters from a-z, 0-9 and -`
	for id, want := range map[string]string{
		"Bad Id":                        `theme ID "Bad Id" is not valid: ` + shape,
		"nopublisher":                   `theme ID "nopublisher" is not valid: ` + shape,
		"a/b/c":                         `theme ID "a/b/c" is not valid: ` + shape,
		"my/" + strings.Repeat("a", 65): `theme ID "my/` + strings.Repeat("a", 65) + `" is not valid: ` + shape,
		"current/paper":                 `theme ID "current/paper" is not valid: "current" cannot be the publisher, so use another, such as my/paper`,
	} {
		out, errOut, code, sent := run("theme", "add", file, "--id", id)
		if code != exitUsage || out != "" || errOut != "pluxy: "+want+"\n" || len(sent) != 0 {
			t.Errorf("--id %q: exit %d, stdout %q, stderr %q, requests %q; want exit 2 and %q", id, code, out, errOut, sent, want)
		}
	}
	noName := filepath.Join(t.TempDir(), ".json")
	if err := os.WriteFile(noName, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code, sent := run("theme", "add", noName); code != exitUsage || !strings.Contains(errOut, shape) || len(sent) != 0 {
		t.Errorf("a file named .json: exit %d, stderr %q, requests %q", code, errOut, sent)
	}
}

func TestGroupHelp(t *testing.T) {
	run := func(args ...string) (string, string, int) {
		var out, errOut bytes.Buffer
		code := runCLI(args, &out, &errOut, func(string) string { return "" })
		return out.String(), errOut.String(), code
	}
	groups := map[string]bool{}
	for _, c := range commands {
		words := strings.Fields(c.words)
		for i := 1; i < len(words); i++ {
			prefix := strings.Join(words[:i], " ")
			if !slices.ContainsFunc(commands, func(o command) bool { return o.words == prefix }) {
				groups[prefix] = true
			}
		}
	}
	if !groups["theme"] || !groups["key quota"] || len(groups) < 3 {
		t.Fatalf("groups = %v", groups)
	}
	for group := range groups {
		in := func(more ...string) []string { return append(strings.Fields(group), more...) }
		for _, flag := range []string{"--help", "-h", "-help", "--h"} {
			out, errOut, code := run(in(flag)...)
			if code != exitOK || errOut != "" || !strings.HasPrefix(out, "usage: pluxy "+group+" <command> [flags]\n") {
				t.Errorf("%s %s: exit %d, stdout %q, stderr %q", group, flag, code, out, errOut)
			}
			for _, c := range commands {
				if strings.HasPrefix(c.words, group+" ") && !strings.Contains(out, c.words) {
					t.Errorf("%s %s does not list %q", group, flag, c.words)
				}
			}
		}
		if out, errOut, code := run(in()...); code != exitOK || errOut != "" || !strings.HasPrefix(out, "usage: pluxy "+group+" <command> [flags]\n") {
			t.Errorf("bare %s: exit %d, stdout %q, stderr %q, want the group's help and exit 0", group, code, out, errOut)
		}
		if out, errOut, code := run(in("--json")...); code != exitOK || errOut != "" || !strings.Contains(out, `"command":"`+group+` `) {
			t.Errorf("%s --json: exit %d, stdout %.200q, stderr %q, want the group's commands as JSON", group, code, out, errOut)
		}
		if out, errOut, code := run(in("frobnicate", "--help")...); code != exitUsage || out != "" || !strings.Contains(errOut, "unknown "+group+" command") {
			t.Errorf("%s frobnicate --help: exit %d, stdout %q, stderr %q", group, code, out, errOut)
		}
	}
}

func TestResolveThemeID(t *testing.T) {
	tests := []struct {
		name     string
		flagID   string
		path     string
		raw      string
		expected string
	}{
		{"flag wins", "acme/custom", "/tmp/Foo.json", `{"id":"other/id"}`, "acme/custom"},
		{"pluxy file id", "", "/tmp/Foo.json", `{"theme_version":0,"id":"acme/from-file"}`, "acme/from-file"},
		{"pluxy file invalid id", "", "/tmp/Foo.json", `{"theme_version":0,"id":"ok-id","name":"X Y"}`, "t3/foo"},
		{"T3 file id without name", "", "/tmp/Foo.json", `{"id":"ok-id","name":""}`, "t3/ok-id"},
		{"T3 file name", "", "/tmp/Foo.json", `{"name":"Nightfall"}`, "t3/nightfall"},
		{"T3 file name trimmed", "", "/tmp/Foo.json", `{"name":"  My Theme!! "}`, "t3/my-theme"},
		{"T3 file long name", "", "/tmp/Foo.json", `{"name":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}`, "t3/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		{"T3 file hashed name", "", "/tmp/Foo.json", `{"name":"日本語"}`, "t3/theme-nbamha"},
		{"T3 file hashed UTF-16 name", "", "/tmp/Foo.json", `{"name":"😀"}`, "t3/theme-1kdnhdk"},
		{"T3 file invalid id", "", "/tmp/Foo.json", `{"id":"Bad_ID","name":"X Y"}`, "t3/x-y"},
		{"T3 file publisher id", "", "/tmp/Foo.json", `{"id":"acme/from-file","name":"X Y"}`, "t3/x-y"},
		{"T3 file no id or name", "", "/tmp/My Theme_v2.JSON", `{}`, "t3/my-theme-v2"},
		{"T3 file empty name", "", "/tmp/Fallback Name.json", `{"name":""}`, "t3/fallback-name"},
		{"non-ascii filename", "", "/tmp/Café.json", `{}`, "t3/caf-"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolveThemeID(tt.flagID, tt.path, []byte(tt.raw)); got != tt.expected {
				t.Errorf("resolveThemeID(%q, %q, %s) = %q, want %q", tt.flagID, tt.path, tt.raw, got, tt.expected)
			}
		})
	}
	if got := themeIDFromName(""); got != "custom-theme" {
		t.Errorf("themeIDFromName(%q) = %q, want %q", "", got, "custom-theme")
	}
}

func TestCLIExtAvailableNoRegistry(t *testing.T) {
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v0/management/registries" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Write([]byte(body))
	}))
	defer srv.Close()

	env := func(k string) string {
		return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
	}
	run := func(args ...string) (string, string, int) {
		var out, errOut bytes.Buffer
		code := runCLI(args, &out, &errOut, env)
		return out.String(), errOut.String(), code
	}

	body = `{"registries":[]}`
	out, errOut, code := run("ext", "available")
	if code != exitOK || errOut != "" {
		t.Fatalf("ext available (no registries): exit=%d stderr=%q stdout=%q", code, errOut, out)
	}
	for _, want := range []string{"This build has no extension registry.", "pluxy-pack", "-bundled"} {
		if !strings.Contains(out, want) {
			t.Errorf("ext available (no registries) stdout = %q, want %q", out, want)
		}
	}
	if strings.Contains(out, "REGISTRY") {
		t.Errorf("ext available (no registries) printed table header: %q", out)
	}

	out, errOut, code = run("ext", "available", "--json")
	if code != exitOK || errOut != "" || strings.TrimSpace(out) != `{"registries":[]}` {
		t.Errorf("ext available --json: exit=%d stderr=%q stdout=%q", code, errOut, out)
	}

	body = `{"registries":[{"name":"bundled","url":"/tmp/bundled/index.json","packages":[{"id":"pluxy/claude","title":"Claude","kind":"provider","tier":"pick","releases":[{"version":"0.1.0","protocol":[0],"platforms":["linux/amd64"]}]}]}]}`
	out, errOut, code = run("ext", "available")
	if code != exitOK || errOut != "" {
		t.Fatalf("ext available (with registry): exit=%d stderr=%q stdout=%q", code, errOut, out)
	}
	if !strings.Contains(out, "pluxy/claude") || strings.Contains(out, "no extension registry") {
		t.Errorf("ext available (with registry) stdout = %q", out)
	}
}

func TestCLIMessages(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if auth == "" {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error":{"code":"unauthorized","message":"missing management key"}}`))
			return
		}
		if auth != "Bearer k" {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error":{"code":"unauthorized","message":"invalid management key"}}`))
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "PATCH /v0/management/accounts/alpha-1":
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			if off, ok := body["disabled"].(bool); ok && len(body) == 1 {
				fmt.Fprintf(w, `{"account":{"id":"alpha-1","source":"config","state":"active","disabled":%v}}`, off)
				return
			}
			w.WriteHeader(http.StatusConflict)
			w.Write([]byte(`{"error":{"code":"in_config","message":"account \"alpha-1\" is set in core's config; pluxy runs on a config.yaml, whose accounts are CLIProxyAPI's key entries, so they change only in config.yaml"}}`))
		case "DELETE /v0/management/client-keys/nope":
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":{"code":"not_found","message":"no client key \"nope\""}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":{"code":"not_found","message":"nothing here"}}`))
		}
	}))
	defer srv.Close()

	run := func(env map[string]string, args ...string) (string, string, int) {
		var out, errOut bytes.Buffer
		code := runCLI(args, &out, &errOut, func(k string) string { return env[k] })
		return out.String(), errOut.String(), code
	}

	out, errOut, code := run(nil, "help")
	if code != exitOK || errOut != "" || !strings.Contains(out, "pluxy version") || !strings.Contains(out, "examples:") {
		t.Errorf("help: code=%d err=%q out=%q", code, errOut, out)
	}

	out, errOut, code = run(nil, "status", "-h")
	if code != exitOK || errOut != "" || !strings.HasPrefix(out, "usage: pluxy status [flags]\n  what needs you,") || strings.Contains(out, "Usage of") {
		t.Errorf("status -h: code=%d out=%q err=%q", code, out, errOut)
	}
	out, errOut, code = run(nil, "account", "import", "-h")
	if code != exitOK || errOut != "" || !strings.Contains(out, "any other file as a CLIProxyAPI credential file") || strings.Contains(out, "today's core") {
		t.Errorf("account import -h: code=%d out=%q err=%q", code, out, errOut)
	}

	_, errOut, code = run(nil, "logs", "--limit", "abc")
	if code != exitUsage || strings.Count(strings.TrimSpace(errOut), "\n") != 0 || !strings.Contains(errOut, "pluxy help log show") {
		t.Errorf("logs --limit abc: code=%d err=%q", code, errOut)
	}

	_, errOut, code = run(nil, "account", "--url", srv.URL, "--key", "k")
	if code != exitUsage || !strings.Contains(errOut, "account needs a command before flags") || strings.Contains(errOut, `unknown account command "--url"`) {
		t.Errorf("account --url: code=%d err=%q", code, errOut)
	}

	_, errOut, code = run(nil, "status", "--url", srv.URL)
	if code != exitRefused || !strings.Contains(errOut, "PLUXY_MANAGEMENT_KEY") || !strings.Contains(errOut, "--key") {
		t.Errorf("missing key: code=%d err=%q", code, errOut)
	}
	_, errOut, code = run(nil, "status", "--url", srv.URL, "--key", "wrong")
	if code != exitRefused || !strings.Contains(errOut, "wrong management key") || !strings.Contains(errOut, "PLUXY_MANAGEMENT_KEY") {
		t.Errorf("wrong key: code=%d err=%q", code, errOut)
	}
	_, errOut, code = run(nil, "status", "--url", srv.URL, "--key", "wrong", "--json")
	if code != exitRefused || strings.TrimSpace(errOut) != `{"error":{"code":"unauthorized","message":"invalid management key"}}` {
		t.Errorf("wrong key --json: code=%d err=%q", code, errOut)
	}

	_, errOut, code = run(map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}, "account", "set", "alpha-1", "priority=2")
	if code != exitChange || !strings.Contains(errOut, `account "alpha-1" is defined in core's config file. Edit its entry there, then run pluxy reload`) {
		t.Errorf("account set on a config.yaml account: code=%d err=%q", code, errOut)
	}
	for _, verb := range []string{"disable", "enable"} {
		out, errOut, code = run(map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}, "account", verb, "alpha-1")
		if code != exitOK || errOut != "" || out != "account alpha-1 "+verb+"d\n" {
			t.Errorf("account %s on a config-set account: code=%d out=%q err=%q", verb, code, out, errOut)
		}
	}

	_, errOut, code = run(map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}, "key", "remove", "nope")
	if code != exitNotFound || !strings.Contains(errOut, `"nope"`) || !strings.Contains(errOut, "pluxy key list") {
		t.Errorf("key remove missing: code=%d err=%q", code, errOut)
	}

	var initOut, initErr bytes.Buffer
	if code := initConfig([]string{"-h"}, &initOut, &initErr, noEnv); code != exitOK || initErr.Len() != 0 || !strings.Contains(initOut.String(), "pluxy init") || strings.Contains(initOut.String(), "(default -1)") {
		t.Errorf("init -h: code=%d out=%q err=%q", code, initOut.String(), initErr.String())
	}
	existing := filepath.Join(t.TempDir(), "my config.json")
	if err := os.WriteFile(existing, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	initOut.Reset()
	initErr.Reset()
	if code := initConfig([]string{"-config", existing, "-port", "0"}, &initOut, &initErr, noEnv); code != exitChange || !strings.Contains(initErr.String(), `pluxy serve -config "`+existing+`"`) {
		t.Errorf("init existing: code=%d err=%q", code, initErr.String())
	}
}

func noEnv(string) string { return "" }

func TestCLIExitCodesAndStreams(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /v0/management/usage":
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"error":{"code":"invalid_request","message":"since \"nonsense\" must be an RFC 3339 time or a duration"}}`))
		case "GET /v0/management/route":
			if r.URL.Query().Get("model") == "nosuch" {
				w.Write([]byte(`{"model":"nosuch","order":[],"left_out":[]}`))
				return
			}
			w.Write([]byte(`{"model":"leftout","order":[],"left_out":[{"id":"a1","account":"acc_1","state":"disabled"}]}`))
		case "DELETE /v0/management/themes/t3/x":
			w.WriteHeader(http.StatusNoContent)
		case "DELETE /v0/management/chains/c1":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":{"code":"not_found","message":"nothing here"}}`))
		}
	}))
	defer srv.Close()

	run := func(args ...string) (string, string, int) {
		var out, errOut bytes.Buffer
		env := func(k string) string {
			return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
		}
		code := runCLI(args, &out, &errOut, env)
		return out.String(), errOut.String(), code
	}

	var out, errOut bytes.Buffer
	if code := runCLI([]string{"status", "--url", "127.0.0.1:8317", "--key", "k"}, &out, &errOut, func(string) string { return "" }); code != exitUsage || !strings.Contains(errOut.String(), "http://") {
		t.Errorf("malformed --url: code=%d err=%q", code, errOut.String())
	}

	if _, _, code := run("usage", "--since", "nonsense"); code != exitUsage {
		t.Errorf("usage --since nonsense: code=%d, want 2", code)
	}

	if o, e, code := run("route", "nosuch"); code != exitNotFound || o != "" || !strings.Contains(e, "no account serves nosuch") {
		t.Errorf("route nosuch: code=%d out=%q err=%q", code, o, e)
	}
	if o, e, code := run("route", "nosuch", "--json"); code != exitNotFound || !strings.Contains(e, `"code":"not_found"`) || !strings.Contains(e, "no account serves nosuch") || !strings.Contains(o, `"order":[]`) {
		t.Errorf("route nosuch --json: code=%d out=%q err=%q", code, o, e)
	}
	if o, e, code := run("route", "leftout"); code != exitOK || e != "" || !strings.Contains(o, "left out:") {
		t.Errorf("route leftout: code=%d out=%q err=%q", code, o, e)
	}

	if o, e, code := run("help", "nosuch"); code != exitUsage || o != "" || strings.Count(strings.TrimSpace(e), "\n") != 0 || !strings.Contains(e, `no command "nosuch"`) {
		t.Errorf("help nosuch: code=%d out=%q err=%q", code, o, e)
	}
	for _, sub := range []string{"serve", "init", "status"} {
		if o, e, code := run("help", sub); code != exitOK || e != "" || o == "" {
			t.Errorf("help %s: code=%d out=%q err=%q", sub, code, o, e)
		}
	}

	if o, e, code := run("status", "-h"); code != exitOK || e != "" || !strings.Contains(o, "-config") {
		t.Errorf("status -h: code=%d out=%q err=%q", code, o, e)
	}
	out.Reset()
	errOut.Reset()
	if code := initConfig([]string{"-h"}, &out, &errOut, noEnv); code != exitOK || errOut.Len() != 0 || !strings.Contains(out.String(), "pluxy init") {
		t.Errorf("init -h: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}

	for _, args := range [][]string{
		{"status", "--bogus", "--json"},
		{"status", "--json", "--bogus"},
		{"theme", "add", "--json"},
	} {
		o, e, code := run(args...)
		var eb struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if code != exitUsage || o != "" || json.Unmarshal([]byte(e), &eb) != nil || eb.Error.Code != "invalid_request" || eb.Error.Message == "" {
			t.Errorf("%v: code=%d out=%q err=%q, want exit 2 and JSON error", args, code, o, e)
		}
	}

	for _, args := range [][]string{
		{"theme", "remove", "t3/x", "--json"},
		{"chain", "remove", "c1", "--json"},
	} {
		if o, e, code := run(args...); code != exitOK || e != "" || o != "{}\n" {
			t.Errorf("%v: code=%d out=%q err=%q, want {}\n", args, code, o, e)
		}
	}
}

func TestOtherComputerLine(t *testing.T) {
	for _, c := range []struct {
		name   string
		listen string
		allow  bool
		secure bool
		want   string
	}{
		{"loopback", "127.0.0.1:8317", false, false,
			`that address works only on this computer. To open the panel from another computer, set "listen" to "0.0.0.0:8317" and "management_allow_remote" to true in /etc/pluxy/config.json (Settings in the panel sets both), restart pluxy, then open http://<this computer's address>:8317/panel/ there`},
		{"loopback name over https", "localhost:9000", true, true,
			`that address works only on this computer. To open the panel from another computer, set "listen" to "0.0.0.0:9000" and "management_allow_remote" to true in /etc/pluxy/config.json (Settings in the panel sets both), restart pluxy, then open https://<this computer's address>:9000/panel/ there`},
		{"every interface, remote management off", "[::]:8317", false, false,
			`another computer opens the panel at http://<this computer's address>:8317/panel/, using this computer's address in place of the one above, after "management_allow_remote" is set to true in /etc/pluxy/config.json (Settings in the panel sets it), or its sign-in is refused`},
		{"every interface, remote management on", "0.0.0.0:8317", true, false,
			`another computer opens the panel at http://<this computer's address>:8317/panel/, using this computer's address in place of the one above`},
		{"a network address, remote management off", "10.0.0.2:8317", false, false,
			`another computer opens the panel at the address above after "management_allow_remote" is set to true in /etc/pluxy/config.json (Settings in the panel sets it), or its sign-in is refused`},
		{"a network address, remote management on", "10.0.0.2:8317", true, false, ""},
	} {
		if got := otherComputerLine(c.listen, c.allow, "/etc/pluxy/config.json", c.secure); got != c.want {
			t.Errorf("%s: otherComputerLine(%q, %v) =\n%q, want\n%q", c.name, c.listen, c.allow, got, c.want)
		}
	}
}

func TestListeningAndOpenLines(t *testing.T) {
	t.Run("listening line", func(t *testing.T) {
		for _, c := range []struct {
			name       string
			scheme     string
			configured string
			bound      string
			want       string
		}{
			{"unspecified IPv4 bound as IPv6 dual-stack", "http", "0.0.0.0:18417", "[::]:18417",
				"listening on http://0.0.0.0:18417"},
			{"unspecified IPv4 with port 0", "http", "0.0.0.0:0", "[::]:41234",
				"listening on http://0.0.0.0:41234"},
			{"empty host", "http", ":18417", "[::]:18417",
				"listening on http://0.0.0.0:18417"},
			{"unspecified IPv6", "http", "[::]:18417", "[::]:18417",
				"listening on http://[::]:18417"},
			{"unspecified IPv4 over https", "https", "0.0.0.0:8443", "[::]:8443",
				"listening on https://0.0.0.0:8443"},
			{"inherited unspecified IPv4 socket", "http", "", "0.0.0.0:18417",
				"listening on http://0.0.0.0:18417"},
			{"inherited unspecified IPv6 socket", "http", "", "[::]:18417",
				"listening on http://[::]:18417"},
			{"specific loopback IPv4", "http", "127.0.0.1:8317", "127.0.0.1:8317",
				"listening on http://127.0.0.1:8317"},
			{"specific loopback IPv6", "http", "[::1]:8317", "[::1]:8317",
				"listening on http://[::1]:8317"},
			{"specific LAN address", "http", "10.0.0.2:18417", "10.0.0.2:18417",
				"listening on http://10.0.0.2:18417"},
		} {
			if got := listeningLine(c.scheme, c.configured, c.bound); got != c.want {
				t.Errorf("%s: listeningLine(%q, %q, %q) =\n%q, want\n%q", c.name, c.scheme, c.configured, c.bound, got, c.want)
			}
		}
	})

	t.Run("every-address plain line", func(t *testing.T) {
		for _, c := range []struct {
			name   string
			scheme string
			bound  string
			want   string
		}{
			{"unspecified IPv4", "http", "0.0.0.0:18417",
				"that is every address of this computer; on this computer open http://127.0.0.1:18417"},
			{"unspecified IPv6", "http", "[::]:18417",
				"that is every address of this computer; on this computer open http://127.0.0.1:18417"},
			{"empty host", "http", ":18417",
				"that is every address of this computer; on this computer open http://127.0.0.1:18417"},
			{"unspecified over https", "https", "[::]:8443",
				"that is every address of this computer; on this computer open https://127.0.0.1:8443"},
			{"specific loopback IPv4", "http", "127.0.0.1:8317", ""},
			{"specific loopback IPv6", "http", "[::1]:8317", ""},
			{"specific LAN address", "http", "10.0.0.2:18417", ""},
		} {
			if got := everyAddressLine(c.scheme, c.bound); got != c.want {
				t.Errorf("%s: everyAddressLine(%q, %q) =\n%q, want\n%q", c.name, c.scheme, c.bound, got, c.want)
			}
		}
	})

	t.Run("extension pages line", func(t *testing.T) {
		for _, c := range []struct {
			name       string
			configured string
			bound      string
			want       string
		}{
			{"unspecified IPv4", "0.0.0.0:0", "[::]:41235",
				"extension pages on http://0.0.0.0:41235"},
			{"unspecified IPv6", "[::]:0", "[::]:41235",
				"extension pages on http://[::]:41235"},
			{"specific loopback", "127.0.0.1:0", "127.0.0.1:41235",
				"extension pages on http://127.0.0.1:41235"},
		} {
			if got := extensionPagesLine(c.configured, c.bound); got != c.want {
				t.Errorf("%s: extensionPagesLine(%q, %q) =\n%q, want\n%q", c.name, c.configured, c.bound, got, c.want)
			}
		}
	})

	t.Run("open line", func(t *testing.T) {
		for _, c := range []struct {
			name       string
			configured string
			bound      string
			tls        bool
			wantURL    string
		}{
			{"unspecified IPv4 bound as [::]", "0.0.0.0:18417", "[::]:18417", false, "http://127.0.0.1:18417"},
			{"unspecified IPv6", "[::]:18417", "[::]:18417", false, "http://127.0.0.1:18417"},
			{"empty host", ":18417", "[::]:18417", false, "http://127.0.0.1:18417"},
			{"specific IPv4", "10.0.0.2:18417", "10.0.0.2:18417", false, "http://10.0.0.2:18417"},
			{"specific IPv6 loopback", "[::1]:18417", "[::1]:18417", false, "http://[::1]:18417"},
		} {
			local, err := server.LocalURL(c.bound, c.tls)
			if err != nil {
				t.Fatalf("%s: LocalURL(%q): %v", c.name, c.bound, err)
			}
			if local != c.wantURL {
				t.Errorf("%s: LocalURL(%q) = %q, want %q", c.name, c.bound, local, c.wantURL)
			}
		}
	})
}

func TestCLISetupShowsPassedOverPicksAndPools(t *testing.T) {
	const body = `{"first_run":false,"scanning":false,"scanned_at":"2026-11-19T12:00:00Z","found":{"clients":[],"sign_ins":[],"imports":[],"core":{"listen":"127.0.0.1:8317","reachable_from_network":false}},` +
		`"picks":[` +
		`{"id":"pluxy/codex","kind":"provider","title":"Codex","summary":"Codex","installed":false,"suggested":false,"declined":true},` +
		`{"id":"pluxy/gemini","kind":"provider","title":"Gemini","summary":"Gemini","installed":true,"suggested":false},` +
		`{"id":"pluxy/claude","kind":"provider","title":"Claude","summary":"Claude","installed":false,"suggested":true,"because":"Claude Code is installed on this computer"}` +
		`],"pools":[` +
		`{"provider":"pluxy/claude","kind":"api_key","accounts":["k1"]},` +
		`{"provider":"pluxy/claude","kind":"oauth","accounts":["a1","a2"]}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v0/management/setup" {
			w.Write([]byte(body))
			return
		}
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"error":{"code":"not_found","message":"nope"}}`))
	}))
	defer srv.Close()
	env := func(k string) string {
		return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
	}
	var out, errOut bytes.Buffer
	if code := runCLIWithInput([]string{"setup"}, strings.NewReader(""), &out, &errOut, env, false); code != 0 || errOut.Len() != 0 {
		t.Fatalf("setup: code=%d stderr=%q stdout=%q", code, errOut.String(), out.String())
	}
	_, picks, _ := strings.Cut(out.String(), "\nPicks:\n")
	picks, pools, ok := strings.Cut(picks, "\nPools:\n")
	if !ok {
		t.Fatalf("setup output has no Pools section after the picks:\n%s", out.String())
	}
	rows := func(section string) [][]string {
		var rows [][]string
		for _, line := range strings.Split(strings.TrimRight(section, "\n"), "\n") {
			rows = append(rows, strings.Fields(line))
		}
		return rows
	}
	wantPicks := [][]string{
		{"ID", "KIND", "TITLE", "INSTALLED", "SUGGESTED", "BECAUSE"},
		{"pluxy/codex", "provider", "Codex", "no", "no", "(passed", "over)", "-"},
		{"pluxy/gemini", "provider", "Gemini", "yes", "no", "-"},
		{"pluxy/claude", "provider", "Claude", "no", "yes", "Claude", "Code", "is", "installed", "on", "this", "computer"},
	}
	if got := rows(picks); !reflect.DeepEqual(got, wantPicks) {
		t.Errorf("picks table = %q, want %q", got, wantPicks)
	}
	wantPools := [][]string{
		{"PROVIDER", "KIND", "ACCOUNTS"},
		{"pluxy/claude", "api_key", "1"},
		{"pluxy/claude", "oauth", "2"},
	}
	if got := rows(pools); !reflect.DeepEqual(got, wantPools) {
		t.Errorf("pools table = %q, want %q", got, wantPools)
	}

	out.Reset()
	if code := runCLIWithInput([]string{"setup", "--json"}, strings.NewReader(""), &out, &errOut, env, false); code != 0 {
		t.Fatalf("setup --json: code=%d stderr=%q", code, errOut.String())
	}
	var got management.Setup
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || len(got.Pools) != 2 || !got.Picks[0].Declined {
		t.Errorf("setup --json = %+v (%v)", got, err)
	}
}

func TestCLIClientList(t *testing.T) {
	old := walkScanEvery
	walkScanEvery = time.Millisecond
	t.Cleanup(func() { walkScanEvery = old })
	var pastes []string
	scans := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /v0/management/setup/scan":
			scans++
			w.Write([]byte(`{"scanning":true,"found":{"clients":[],"sign_ins":[],"imports":[],"core":{"listen":"127.0.0.1:8317"}},"picks":[]}`))
		case "GET /v0/management/setup":
			w.Write([]byte(`{"scanning":false,"found":{"clients":[` +
				`{"id":"claude-code","name":"Claude Code","installed":true,"config":"~/.claude/settings.json","state":"configured","can_connect":true,"connected_by_pluxy":true,"agent_tools":"on"},` +
				`{"id":"codex","name":"Codex","installed":true,"config":"~/.codex/config.toml","state":"needs-update","can_connect":true,"agent_tools":"off"},` +
				`{"id":"opencode","name":"OpenCode","installed":true,"config":"~/.config/opencode/opencode.jsonc","state":"configured","model":"from-file","agent_tools":"unsupported"},` +
				`{"id":"aider","name":"Aider","installed":false,"config":"~/.aider.conf.yml","state":"not-configured","can_connect":true}` +
				`],"sign_ins":[],"imports":[],"core":{"listen":"127.0.0.1:8317"}},"picks":[]}`))
		case "GET /v0/management/setup/clients/claude-code/paste":
			pastes = append(pastes, r.URL.Path)
			w.Write([]byte(`{"tool":"claude-code","name":"Claude Code","base_url":"http://127.0.0.1:8317","key":"<client-key>","files":[],"model":"claude-sonnet-5-5"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":{"code":"not_found","message":"nope"}}`))
		}
	}))
	defer srv.Close()
	env := func(k string) string {
		return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "mgmt-secret"}[k]
	}
	var out, errOut bytes.Buffer
	if code := runCLIWithInput([]string{"tool", "list"}, strings.NewReader(""), &out, &errOut, env, false); code != 0 || errOut.Len() != 0 {
		t.Fatalf("tool list: code=%d err=%q", code, errOut.String())
	}
	for _, want := range []string{
		"TOOL         NAME         FOUND  CONNECTED            MODEL              AGENT TOOLS  CONFIG\n",
		"claude-code  Claude Code  yes    yes                  claude-sonnet-5-5  on           ~/.claude/settings.json\n",
		"codex        Codex        yes    partly or elsewhere  -                  off          ~/.codex/config.toml\n",
		"opencode     OpenCode     yes    yes, set up by hand  from-file          -            ~/.config/opencode/opencode.jsonc\n",
		"aider        Aider        no     no                   -                  -            ~/.aider.conf.yml\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("tool list printed:\n%s\nwant a line %q", out.String(), want)
		}
	}
	if scans != 1 {
		t.Errorf("tool list started %d scans, want one", scans)
	}
	if !slices.Equal(pastes, []string{"/v0/management/setup/clients/claude-code/paste"}) {
		t.Errorf("tool list read the models of %v, want only the tool pluxy connected", pastes)
	}
	out.Reset()
	if code := runCLIWithInput([]string{"tool", "list", "--json"}, strings.NewReader(""), &out, &errOut, env, false); code != 0 {
		t.Fatalf("tool list --json: code=%d err=%q", code, errOut.String())
	}
	var reply struct {
		Clients []map[string]any `json:"clients"`
	}
	if err := json.Unmarshal(out.Bytes(), &reply); err != nil || len(reply.Clients) != 4 {
		t.Fatalf("tool list --json = %s (%v)", out.String(), err)
	}
	if c := reply.Clients[0]; c["id"] != "claude-code" || c["found"] != true || c["connected"] != true || c["connected_by_pluxy"] != true ||
		c["model"] != "claude-sonnet-5-5" || c["config"] != "~/.claude/settings.json" || c["state"] != "configured" || c["agent_tools"] != "on" {
		t.Errorf("tool list --json's first tool = %v", c)
	}
	if c := reply.Clients[1]; c["agent_tools"] != "off" {
		t.Errorf("tool list --json's tool with agent tools off = %v", c)
	}
	if c := reply.Clients[2]; c["model"] != "from-file" || c["connected_by_pluxy"] != false {
		t.Errorf("tool list --json's externally configured tool = %v", c)
	}
	if c := reply.Clients[3]; c["found"] != false || c["connected"] != false || c["model"] != nil || c["agent_tools"] != "unsupported" {
		t.Errorf("tool list --json's tool that is not found = %v", c)
	}
}

func TestStatusSaysARevisionIsBeingAppliedUntilCoreRefusesIt(t *testing.T) {
	for _, c := range []struct {
		desired management.Revision
		want    string
	}{
		{management.Revision{Revision: 2}, "config revision 1 active; revision 2 is being applied"},
		{management.Revision{Revision: 2, Error: "bad route"}, "config revision 1 active; revision 2 refused: bad route"},
	} {
		var out bytes.Buffer
		printStatus(&invocation{stdout: &out}, management.Status{Version: "1.2.3", Active: management.Revision{Revision: 1}, Desired: c.desired})
		if lines := strings.Split(out.String(), "\n"); len(lines) < 2 || lines[1] != c.want {
			t.Errorf("status with desired %+v printed %q, want the line %q", c.desired, out.String(), c.want)
		}
	}
}
