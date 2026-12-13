package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type seen struct {
	method, path, ifMatch, body string
	query                       url.Values
}

func runRecording(t *testing.T, reply string, args ...string) (stdout, stderr string, code int, got []seen) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, seen{r.Method, strings.TrimPrefix(r.URL.Path, "/v0/management"), r.Header.Get("If-Match"), string(b), r.URL.Query()})
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(reply))
	}))
	t.Cleanup(srv.Close)
	var out, errOut bytes.Buffer
	code = runCLI(args, &out, &errOut, func(k string) string {
		return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
	})
	return out.String(), errOut.String(), code, got
}

func TestAStrayConfigJSONInTheFolderIsNotACore(t *testing.T) {
	h := newTestHome(t)
	writeConfig(t, h.homeCfg, 18431, "fake-home-key")
	dir := emptyFolder(t)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"name":"my-web-app","version":"1.0.0"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := findCore(where{getenv: h.getenv})
	if err != nil || got.url != "http://127.0.0.1:18431" || got.configFrom != fromHome || got.config != h.homeCfg {
		t.Fatalf("a web app's config.json hijacked the command: %+v, %v", got, err)
	}
	mustContain(t, "describe", got.describe(), "config.json is not a pluxy config", "so it was skipped")
	if path, src, err := defaultConfig(h.getenv); err != nil || path != h.homeCfg || src != fromHome {
		t.Errorf("defaultConfig = %q %v %v, want pluxy's home", path, src, err)
	}

	empty := newTestHome(t)
	_, err = findCore(where{getenv: empty.getenv})
	if err == nil {
		t.Fatal("found a core with no pluxy config anywhere")
	}
	mustContain(t, "no config", err.Error(), "config.json is not a pluxy config", "so pluxy skipped it", "pluxy serve")

	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"listen":"127.0.0.1:18432"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = findCore(where{getenv: h.getenv})
	if err == nil {
		t.Fatal("a config.json with a pluxy key but no client key was taken for a core")
	}
	mustContain(t, "broken pluxy config", err.Error(), "config.json", "client_keys is empty")
}

func TestFieldsKeepsTheNamesAsked(t *testing.T) {
	reply := `{"accounts":[{"id":"a","health":{"state":"healthy","why":"x"},"label":"one"},{"id":"b","health":{"state":"needs_login"}}],"other":1}`
	out, errOut, code, _ := runRecording(t, reply, "account", "list", "--json", "--fields", "accounts.id,accounts.health.state")
	if code != exitOK || errOut != "" {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	want := `{"accounts":[{"health":{"state":"healthy"},"id":"a"},{"health":{"state":"needs_login"},"id":"b"}]}` + "\n"
	if out != want {
		t.Errorf("--fields printed\n%s\nwant\n%s", out, want)
	}

	out, errOut, code, _ = runRecording(t, reply, "account", "list", "--json", "--fields", "accounts.nope")
	if code != exitUsage || out != "" || !strings.Contains(errOut, "no accounts.nope in the reply") {
		t.Errorf("a name the reply lacks: exit %d, stdout %q, stderr %q, want exit 2 naming it", code, out, errOut)
	}
	_, errOut, code, _ = runRecording(t, reply, "account", "list", "--fields", "accounts.id")
	if code != exitUsage || !strings.Contains(errOut, "add --json") {
		t.Errorf("--fields without --json: exit %d, stderr %q", code, errOut)
	}
	_, errOut, code, _ = runRecording(t, reply, "account", "list", "--json", "--fields", "accounts..id")
	if code != exitUsage || !strings.Contains(errOut, "empty part") {
		t.Errorf("a name with an empty part: exit %d, stderr %q", code, errOut)
	}
}

func TestHelpJSONStatesTheGlobalFlagsOnce(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := runHelp([]string{"--json"}, &out, &errOut, func(string) string { return "" }); code != exitOK {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	var got struct {
		GlobalFlags []helpFlag `json:"global_flags"`
		Commands    []helpCommand
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	var global []string
	for _, f := range got.GlobalFlags {
		global = append(global, f.Name)
	}
	slices.Sort(global)
	if want := []string{"config", "fields", "json", "key", "url", "verbose"}; !slices.Equal(global, want) {
		t.Errorf("global flags = %v, want %v", global, want)
	}
	names := map[string]helpCommand{}
	for _, c := range got.Commands {
		names[c.Command] = c
		if c.GlobalFlags != nil {
			continue
		}
		for _, f := range c.Flags {
			if slices.Contains(global, f.Name) && f.Name != "json" && f.Name != "config" {
				t.Errorf("%s repeats the global flag --%s", c.Command, f.Name)
			}
		}
		if slices.ContainsFunc(c.Flags, func(f helpFlag) bool { return f.Name == "verbose" }) {
			t.Errorf("%s repeats --verbose", c.Command)
		}
	}
	for _, name := range []string{"serve", "init", "version", "completion", "account show", "glance", "key set", "request list", "log show", "device list"} {
		if _, ok := names[name]; !ok {
			t.Errorf("help --json lacks %q", name)
		}
	}
	if serve := names["serve"]; serve.GlobalFlags == nil || *serve.GlobalFlags || !slices.ContainsFunc(serve.Flags, func(f helpFlag) bool { return f.Name == "config" }) {
		t.Errorf("serve = %+v, want its own flags and global_flags false", serve)
	}
	if out.Len() > 70_000 {
		t.Errorf("help --json is %d bytes: it repeated something", out.Len())
	}
}

func TestOldCommandSpellingsStillWork(t *testing.T) {
	for _, tc := range []struct{ old, new []string }{
		{[]string{"requests"}, []string{"request", "list"}},
		{[]string{"logs", "--limit", "5"}, []string{"log", "show", "--limit", "5"}},
		{[]string{"logs", "errors"}, []string{"log", "errors"}},
		{[]string{"logs", "clear"}, []string{"log", "clear"}},
		{[]string{"devices"}, []string{"device", "list"}},
		{[]string{"devices", "add", "--for", "5m"}, []string{"device", "add", "--for", "5m"}},
	} {
		_, _, oldCode, oldSeen := runRecording(t, `{}`, tc.old...)
		_, _, newCode, newSeen := runRecording(t, `{}`, tc.new...)
		if oldCode != newCode || len(oldSeen) == 0 || len(oldSeen) != len(newSeen) {
			t.Errorf("%v and %v: exits %d and %d, calls %v and %v", tc.old, tc.new, oldCode, newCode, oldSeen, newSeen)
			continue
		}
		for i := range oldSeen {
			if oldSeen[i].method != newSeen[i].method || oldSeen[i].path != newSeen[i].path {
				t.Errorf("%v calls %s %s, %v calls %s %s", tc.old, oldSeen[i].method, oldSeen[i].path, tc.new, newSeen[i].method, newSeen[i].path)
			}
		}
	}
	var out bytes.Buffer
	if code := runHelp([]string{"logs"}, &out, io.Discard, func(string) string { return "" }); code != exitOK || !strings.Contains(out.String(), "log show") {
		t.Errorf("pluxy help logs: exit %d, %q", code, out.String())
	}
}

func TestIfMatchIsSentWithAConfigChange(t *testing.T) {
	_, errOut, code, got := runRecording(t, `{"key":{"id":"k1","masked":"sk******xx","label":"ci"},"value":"sk-new"}`,
		"key", "add", "--label", "ci", "--if-match", "sha256:abc")
	if code != exitOK || len(got) != 1 {
		t.Fatalf("exit %d, stderr %q, calls %v", code, errOut, got)
	}
	if got[0].method != http.MethodPost || got[0].path != "/client-keys" || got[0].ifMatch != `"sha256:abc"` || got[0].body != `{"label":"ci"}` {
		t.Errorf("key add sent %+v", got[0])
	}
	_, _, _, got = runRecording(t, `{}`, "key", "remove", "k1", "--if-match", `"sha256:abc"`)
	if len(got) != 1 || got[0].ifMatch != `"sha256:abc"` {
		t.Errorf("a quoted hash was sent as %+v", got)
	}
	_, _, _, got = runRecording(t, `{}`, "chain", "set", "m", "m@pluxy/x", "--if-match", "*")
	if len(got) != 1 || got[0].ifMatch != "*" {
		t.Errorf("chain set sent %+v", got)
	}
	_, _, _, got = runRecording(t, `{}`, "key", "add")
	if len(got) != 1 || got[0].ifMatch != "" || got[0].body != "" {
		t.Errorf("key add with no flags sent %+v", got)
	}
}

func TestKeySetLabelsAKey(t *testing.T) {
	out, errOut, code, got := runRecording(t, `{"id":"k1","masked":"sk******xx","label":"ci"}`, "key", "set", "k1", "label=ci")
	if code != exitOK || errOut != "" || !strings.Contains(out, "k1") || len(got) != 1 || got[0].method != http.MethodPatch || got[0].path != "/client-keys/k1" || got[0].body != `{"label":"ci"}` {
		t.Errorf("key set: exit %d, stdout %q, stderr %q, calls %+v", code, out, errOut, got)
	}
	_, _, _, got = runRecording(t, `{"id":"k1","masked":"x"}`, "key", "set", "k1", "label=null")
	if len(got) != 1 || got[0].body != `{"label":null}` {
		t.Errorf("label=null sent %+v", got)
	}
	_, errOut, code, got = runRecording(t, `{}`, "key", "set", "k1", "colour=red")
	if code != exitUsage || len(got) != 0 || !strings.Contains(errOut, "label=") {
		t.Errorf("a name that is not label: exit %d, stderr %q, calls %v", code, errOut, got)
	}
}

func TestAccountListFiltersAreAskedOfCore(t *testing.T) {
	_, _, _, got := runRecording(t, `{"accounts":[]}`, "account", "list", "--provider", "pluxy/claude", "--health", "needs_login", "--kind", "subscription")
	if len(got) != 1 || got[0].query.Get("extension") != "pluxy/claude" || got[0].query.Get("health") != "needs_login" || got[0].query.Get("kind") != "subscription" {
		t.Errorf("account list sent %+v", got)
	}
}

func TestAccountShowAndGlance(t *testing.T) {
	out, errOut, code, got := runRecording(t, `{"account":{"id":"acc_1","name":"work","extension":"pluxy/claude","kind":"oauth","state":"active","public_id":"acc_9","health":{"state":"healthy"}}}`, "account", "show", "acc_1")
	if code != exitOK || errOut != "" || len(got) != 1 || got[0].method != http.MethodGet || got[0].path != "/accounts/acc_1" {
		t.Fatalf("account show: exit %d, stderr %q, calls %+v", code, errOut, got)
	}
	mustContain(t, "account show", out, "acc_1", "work", "pluxy/claude", "subscription", "healthy")
	out, errOut, code, got = runRecording(t, `{"needs_you":2,"pools":[{"extension":"pluxy/claude","title":"Claude","accounts":3,"limits":[{"id":"five_hour","label":"5 hours","left_percent":40}]}]}`, "glance")
	if code != exitOK || errOut != "" || len(got) != 1 || got[0].path != "/glance" {
		t.Fatalf("glance: exit %d, stderr %q, calls %+v", code, errOut, got)
	}
	mustContain(t, "glance", out, "2 accounts need you", "Claude", "5 hours", "40% left")
	out, errOut, code, _ = runRecording(t, `{"needs_you":0,"pools":[]}`, "glance")
	if code != exitOK || errOut != "" || !strings.Contains(out, "Nothing needs you") {
		t.Fatalf("glance zero: exit %d, out %q, stderr %q", code, out, errOut)
	}
	out, errOut, code, _ = runRecording(t, `{"needs_you":1,"pools":[]}`, "glance")
	if code != exitOK || errOut != "" || !strings.Contains(out, "1 account needs you") {
		t.Fatalf("glance one: exit %d, out %q, stderr %q", code, out, errOut)
	}
}

func TestLabelsReachCoreFromAddAndConnect(t *testing.T) {
	_, _, _, got := runRecording(t, `{}`, "client", "connect", "claude-code", "--label", "laptop", "--model", "m")
	if len(got) != 1 || got[0].path != "/setup/clients/claude-code/connect" {
		t.Fatalf("client connect sent %+v", got)
	}
	var body map[string]string
	if err := json.Unmarshal([]byte(got[0].body), &body); err != nil || body["label"] != "laptop" || body["model"] != "m" {
		t.Errorf("client connect body = %q", got[0].body)
	}
}

func TestUsageErrorCodeIsAskedOfCore(t *testing.T) {
	_, _, _, got := runRecording(t, `{"enabled":true,"events":[]}`, "usage", "events", "--error-code", "rate_limit")
	if len(got) != 1 || got[0].query.Get("error_code") != "rate_limit" {
		t.Errorf("usage events sent %+v", got)
	}
	_, _, _, got = runRecording(t, ``, "usage", "export", "--format", "jsonl", "--error-code", "rate_limit")
	if len(got) != 1 || got[0].query.Get("error_code") != "rate_limit" {
		t.Errorf("usage export sent %+v", got)
	}
}

func TestUsageByKeyShowsNamesAndRequestsWithNoKey(t *testing.T) {
	reply := `{"enabled":true,"by":"key","total_requests":411,"success_count":400,"failure_count":11,"tokens":{"input_tokens":100,"output_tokens":50},` +
		`"breakdown":[{"name":"0123456789abcdef01234567","label":"ci","total_requests":391,"failure_count":1,"tokens":{"input_tokens":90,"output_tokens":45}}]}`
	out, errOut, code, _ := runRecording(t, reply, "usage", "--by", "key")
	if code != exitOK || errOut != "" {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	mustContain(t, "usage --by key", out, "ci (0123456789abcdef01234567)", noClientKey)
	var lastRow []string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.HasPrefix(line, noClientKey) {
			lastRow = strings.Fields(strings.TrimPrefix(line, noClientKey))
		}
	}
	if len(lastRow) < 4 || lastRow[0] != "20" || lastRow[1] != "10" || lastRow[2] != "10" || lastRow[3] != "5" {
		t.Errorf("the no-key row = %v, want 20 requests, 10 failed, 10 input, 5 output:\n%s", lastRow, out)
	}
	acctReply := `{"enabled":true,"by":"account","total_requests":12,"success_count":10,"failure_count":2,"tokens":{"input_tokens":100,"output_tokens":50},` +
		`"breakdown":[{"name":"work","label":"Work","provider":"pluxy/claude","total_requests":10,"failure_count":0,"tokens":{"input_tokens":100,"output_tokens":50}}]}`
	out, errOut, code, _ = runRecording(t, acctReply, "usage", "--by", "account")
	if code != exitOK || errOut != "" {
		t.Fatalf("usage --by account: exit %d: %s", code, errOut)
	}
	mustContain(t, "usage --by account", out, "Work (work)", noAccount)
}

func TestCompletionOffersCommandsAndFlags(t *testing.T) {
	for line, want := range map[string][]string{
		"pluxy ":                   {"account", "log", "request", "version", "completion"},
		"pluxy acc":                {"account"},
		"pluxy account l":          {"list", "login"},
		"pluxy account show --j":   {"--json"},
		"pluxy completion ":        {"bash", "zsh", "fish", "powershell"},
		"pluxy key add --la":       {"--label"},
		"pluxy key add --if":       {"--if-match"},
		"pluxy account list --pro": {"--provider"},
		"pluxy usage events --err": {"--error-code"},
		"pluxy help acc":           {"account"},
		"pluxy serve --con":        {"--config"},
	} {
		got := completions(line)
		for _, w := range want {
			if !slices.Contains(got, w) {
				t.Errorf("completions(%q) = %v, want %q among them", line, got, w)
			}
		}
	}
	if got := completions("pluxy logs"); slices.Contains(got, "logs") {
		t.Errorf("a hidden alias is offered: %v", got)
	}
	for _, shell := range shells {
		var out, errOut bytes.Buffer
		if code := runCompletion([]string{shell}, &out, &errOut); code != exitOK || !strings.Contains(out.String(), completeWord) {
			t.Errorf("completion %s: exit %d, %q, %q", shell, code, out.String(), errOut.String())
		}
	}
	var out, errOut bytes.Buffer
	if code := runCompletion([]string{"tcsh"}, &out, &errOut); code != exitUsage || out.Len() != 0 {
		t.Errorf("completion tcsh: exit %d, stdout %q", code, out.String())
	}
}

func TestVersionCommand(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := runVersion(nil, &out, &errOut); code != exitOK || !strings.HasPrefix(out.String(), "pluxy ") {
		t.Errorf("version: exit %d, %q, %q", code, out.String(), errOut.String())
	}
	out.Reset()
	if code := runVersion([]string{"--json"}, &out, &errOut); code != exitOK {
		t.Fatalf("version --json: exit %d, %q", code, errOut.String())
	}
	var v struct{ Version, Commit, Built string }
	if err := json.Unmarshal(out.Bytes(), &v); err != nil {
		t.Errorf("version --json printed %q: %v", out.String(), err)
	}
	if code := runVersion([]string{"extra"}, &out, &errOut); code != exitUsage {
		t.Errorf("version extra: exit %d", code)
	}
}

func TestBareGroupHelpAsJSON(t *testing.T) {
	out, errOut, code, got := runRecording(t, `{}`, "account", "--json")
	if code != exitOK || errOut != "" || len(got) != 0 {
		t.Fatalf("account --json: exit %d, stderr %q, calls %v", code, errOut, got)
	}
	var doc struct{ Commands []helpCommand }
	if err := json.Unmarshal([]byte(out), &doc); err != nil || len(doc.Commands) < 10 {
		t.Errorf("account --json printed %q", out)
	}
	for _, c := range doc.Commands {
		if !strings.HasPrefix(c.Command, "account ") {
			t.Errorf("account --json lists %q", c.Command)
		}
	}
}

func TestAStaleIfMatchExitsAsARefusedChange(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusPreconditionFailed)
		w.Write([]byte(apiError("conflict", "the config file changed since it was read")))
	}))
	t.Cleanup(srv.Close)
	var out, errOut bytes.Buffer
	code := runCLI([]string{"key", "remove", "k1", "--if-match", "sha256:old"}, &out, &errOut, func(k string) string {
		return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
	})
	if code != exitChange || !strings.Contains(errOut.String(), "changed since it was read") {
		t.Errorf("a stale If-Match: exit %d, stderr %q, want exit %d", code, errOut.String(), exitChange)
	}
}
