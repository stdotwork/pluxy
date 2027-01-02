package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/management"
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

func TestAConfigJSONInTheFolderNeverHijacksTheCommand(t *testing.T) {
	h := newTestHome(t)
	writeConfig(t, h.homeCfg, 18431, "fake-home-key")
	dir := emptyFolder(t)
	folderCfg := filepath.Join(dir, "config.json")
	for name, body := range map[string]string{
		"a web app's":             `{"name":"my-web-app","version":"1.0.0"}`,
		"a pluxy key only":        `{"listen":"127.0.0.1:18432"}`,
		"a complete pluxy config": `{"listen":"127.0.0.1:18433","client_keys":["fake-client-key-1"],"management_key":"fake-folder-key"}`,
		"one that does not parse": `{`,
	} {
		if err := os.WriteFile(folderCfg, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := findCore(where{getenv: h.getenv})
		if err != nil || got.url != "http://127.0.0.1:18431" || got.key != "fake-home-key" || got.configFrom != fromHome || got.config != h.homeCfg {
			t.Errorf("%s config.json hijacked the command: %+v, %v", name, got, err)
		}
		if path, src, err := defaultConfig(h.getenv); err != nil || path != h.homeCfg || src != fromHome {
			t.Errorf("%s config.json: defaultConfig = %q %v %v, want pluxy's home", name, path, src, err)
		}
	}

	if err := os.WriteFile(folderCfg, []byte(`{"name":"my-web-app"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ignoredFolderConfig(h.homeCfg); got != "" {
		t.Errorf("a web app's config.json was named as a pluxy config that was not read: %q", got)
	}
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
	for _, name := range []string{"serve", "init", "version", "completion", "account show", "glance", "pieces", "config apply", "key set", "key quota set", "request list", "log show", "device list"} {
		if _, ok := names[name]; !ok {
			t.Errorf("help --json lacks %q", name)
		}
	}
	if !slices.Equal(names["request list"].Aliases, []string{"requests"}) || !slices.Contains(names["events"].EventTypes, "request.finished") {
		t.Error("missing alias or event name")
	}
	if serve := names["serve"]; serve.GlobalFlags == nil || *serve.GlobalFlags || !slices.ContainsFunc(serve.Flags, func(f helpFlag) bool { return f.Name == "config" }) {
		t.Errorf("serve = %+v, want its own flags and global_flags false", serve)
	}
	if out.Len() > 120_000 {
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
	_, _, _, got := runRecording(t, `{"accounts":[]}`, "account", "list", "--provider", "pluxy/claude", "--health", "needs_login", "--kind", "subscription", "--tag", "Work")
	if len(got) != 1 || got[0].query.Get("extension") != "pluxy/claude" || got[0].query.Get("health") != "needs_login" || got[0].query.Get("kind") != "subscription" || got[0].query.Get("tag") != "Work" {
		t.Errorf("account list sent %+v", got)
	}
}

func TestAccountTagFilterRefusesUnfilteredResults(t *testing.T) {
	for _, tag := range []string{"Work", ""} {
		out, _, code, _ := runRecording(t, `{"accounts":[{"id":"other"}]}`, "account", "list", "--tag", tag, "--json")
		if code == exitOK || strings.Contains(out, "other") {
			t.Errorf("tag %q returned an unfiltered list: %d %s", tag, code, out)
		}
	}
}

func TestGlanceReportsOnlyTheAccountsThatReadEachLimit(t *testing.T) {
	for _, tc := range []struct{ fields, count string }{
		{`,"reporting_accounts":1`, "1 of 3"},
		{"", "? of 3"},
	} {
		out, errOut, code, _ := runRecording(t, `{"needs_you":0,"pools":[{"extension":"acme/custom","title":"Custom","accounts":3,"limits":[
			{"id":"window_18000","label":"5 hours","left_percent":30`+tc.fields+`}
		]}]}`, "glance")
		if code != exitOK || errOut != "" || strings.Contains(out, "average") || strings.Contains(out, "model group") {
			t.Fatalf("glance %q: exit %d, stdout %q, stderr %q", tc.fields, code, out, errOut)
		}
		mustContain(t, "glance", out, tc.count, "5 hours", "30% left")
	}
}

func TestAccountShowAndGlance(t *testing.T) {
	out, errOut, code, got := runRecording(t, `{"account":{"id":"acc_1","name":"work","extension":"pluxy/claude","kind":"oauth","state":"active","public_id":"acc_9","health":{"state":"healthy"}}}`, "account", "show", "acc_1")
	if code != exitOK || errOut != "" || len(got) != 1 || got[0].method != http.MethodGet || got[0].path != "/accounts/acc_1" {
		t.Fatalf("account show: exit %d, stderr %q, calls %+v", code, errOut, got)
	}
	mustContain(t, "account show", out, "acc_1", "work", "pluxy/claude", "subscription", "healthy")
	out, errOut, code, got = runRecording(t, `{"needs_you":2,"pools":[
		{"extension":"pluxy/claude","title":"Claude","accounts":3,"limits":[{"id":"five_hour","label":"5 hours","left_percent":27,"reporting_accounts":3,"resets_at":1900000000}]},
		{"extension":"pluxy/antigravity","title":"Antigravity","accounts":1,"limits":[{"id":"window_18000","label":"5-hour limit","left_percent":38,"reporting_accounts":1,"model_group_accounts":1}]}
	]}`, "glance")
	if code != exitOK || errOut != "" || len(got) != 1 || got[0].path != "/glance" {
		t.Fatalf("glance: exit %d, stderr %q, calls %+v", code, errOut, got)
	}
	mustContain(t, "glance", out, "2 accounts need you", "Claude", "5 hours", "27% left", "counts equally in the average", "NEXT RESET", "5-hour limit*", "model group with the least left")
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
	_, _, _, got := runRecording(t, `{}`, "tool", "connect", "claude-code", "--label", "laptop", "--model", "m")
	if len(got) != 1 || got[0].path != "/setup/clients/claude-code/connect" {
		t.Fatalf("tool connect sent %+v", got)
	}
	var body map[string]string
	if err := json.Unmarshal([]byte(got[0].body), &body); err != nil || body["label"] != "laptop" || body["model"] != "m" {
		t.Errorf("tool connect body = %q", got[0].body)
	}
}

func TestAgentToolsReachCoreOnlyWhenAsked(t *testing.T) {
	_, _, _, got := runRecording(t, `{}`, "tool", "connect", "claude-code")
	if len(got) != 1 || got[0].body != "" {
		t.Errorf("tool connect with no --agent-tools sent %+v", got)
	}
	for flag, want := range map[string]string{"--agent-tools": `{"agent_tools":true}`, "--agent-tools=false": `{"agent_tools":false}`} {
		_, _, _, got = runRecording(t, `{}`, "tool", "connect", "codex", flag)
		if len(got) != 1 || got[0].path != "/setup/clients/codex/connect" || got[0].body != want {
			t.Errorf("tool connect codex %s sent %+v", flag, got)
		}
		_, errOut, code, calls := runRecording(t, `{"stale_clients":[{"id":"codex","can_connect":true}]}`, "tool", "connect", "--all", flag)
		if code != exitUsage || !strings.Contains(errOut, "--agent-tools") || len(calls) != 0 {
			t.Errorf("tool connect --all %s: exit %d, stderr %q, calls %+v", flag, code, errOut, calls)
		}
	}
	reply := `{"client":{"id":"claude-code","name":"Claude Code","agent_tools":"off"},"files":[{"path":"~/.claude.json","change":"removed"}]}`
	out, errOut, code, got := runRecording(t, reply, "tool", "agent-tools", "claude-code", "off")
	if code != exitOK || errOut != "" || len(got) != 1 || got[0].method != http.MethodPost || got[0].path != "/setup/clients/claude-code/agent-tools" || got[0].body != `{"on":false}` {
		t.Fatalf("tool agent-tools off: exit %d, stderr %q, calls %+v", code, errOut, got)
	}
	mustContain(t, "tool agent-tools off", out, "~/.claude.json: removed", "out of Claude Code")
	reply = `{"client":{"id":"codex","name":"Codex","agent_tools":"on"},"files":[{"path":"~/.codex/config.toml","change":"changed"}]}`
	out, _, code, got = runRecording(t, reply, "tool", "agent-tools", "codex", "on")
	if code != exitOK || len(got) != 1 || got[0].body != `{"on":true}` {
		t.Fatalf("tool agent-tools on: exit %d, calls %+v", code, got)
	}
	mustContain(t, "tool agent-tools on", out, "Codex can use pluxy's agent tools", "Start Codex again")
	reply = `{"client":{"id":"claude-code","name":"Claude Code","state":"configured","agent_tools":"off"},"files":[{"path":"~/.claude.json","change":"removed"}]}`
	out, _, code, _ = runRecording(t, reply, "tool", "disconnect", "claude-code")
	if code != exitOK || strings.Contains(out, "Disconnected") {
		t.Fatalf("tool disconnect of a tool pluxy added only agent tools to: exit %d, out %q", code, out)
	}
	mustContain(t, "tool disconnect of agent tools alone", out, "~/.claude.json: removed", "agent tools are out of Claude Code", "still point at pluxy")
	reply = `{"client":{"id":"claude-code","name":"Claude Code","state":"not-configured","agent_tools":"off"},"files":[]}`
	out, _, _, _ = runRecording(t, reply, "tool", "disconnect", "claude-code")
	mustContain(t, "tool disconnect", out, "Disconnected Claude Code.", "are gone, so there was nothing to put back")
	problem := `~/.claude.json is larger than 4 MiB, so pluxy's agent tools stay in ~/.claude.json`
	reply = `{"client":{"id":"claude-code","name":"Claude Code","state":"not-configured","agent_tools":"on"},"files":[{"path":"~/.claude/settings.json","change":"merged"}],"agent_tools_problem":"` + problem + `"}`
	out, errOut, code, _ = runRecording(t, reply, "tool", "disconnect", "claude-code")
	if code != exitOK {
		t.Errorf("tool disconnect with agent tools left: exit %d", code)
	}
	mustContain(t, "tool disconnect with agent tools left", out, "~/.claude/settings.json: merged", "Disconnected Claude Code.")
	mustContain(t, "tool disconnect with agent tools left, on stderr", errOut, "pluxy could not take its agent tools out of Claude Code: "+problem)
	reply = `{"stale_clients":[{"id":"claude-code","name":"Claude Code","can_connect":true}],"agent_tools_problem":"` + problem + `"}`
	out, errOut, code, _ = runRecording(t, reply, "tool", "connect", "--all")
	if code != exitOK {
		t.Errorf("tool connect --all with agent tools left: exit %d", code)
	}
	mustContain(t, "tool connect --all with agent tools left", out, "Updated Claude Code.")
	mustContain(t, "tool connect --all with agent tools left, on stderr", errOut, "Claude Code is updated, but pluxy could not add its agent tools: "+problem)
	_, errOut, code, got = runRecording(t, `{}`, "tool", "agent-tools", "codex", "maybe")
	if code != exitUsage || len(got) != 0 || !strings.Contains(errOut, "on or off") {
		t.Errorf("tool agent-tools maybe: exit %d, stderr %q, calls %+v", code, errOut, got)
	}
}

func TestConnectAndDisconnectSayHowToRestartCodexsServer(t *testing.T) {
	const command = "codex app-server daemon restart"
	reply := func(id, name, state string) string {
		return fmt.Sprintf(`{"client":{"id":%q,"name":%q,"state":%q,"agent_tools":"on"},"files":[],"model":"m"}`, id, name, state)
	}
	codex, claude := reply("codex", "Codex", ""), reply("claude-code", "Claude Code", "")
	for _, c := range []struct {
		reply string
		args  []string
		want  bool
	}{
		{codex, []string{"tool", "connect", "codex"}, true},
		{codex, []string{"tool", "disconnect", "codex"}, true},
		{`{"stale_clients":[{"id":"codex","name":"Codex","can_connect":true}]}`, []string{"tool", "connect", "--all"}, true},
		{claude, []string{"tool", "connect", "claude-code"}, false},
		{claude, []string{"tool", "disconnect", "claude-code"}, false},
		{codex, []string{"tool", "agent-tools", "codex", "on"}, false},
		{reply("codex", "Codex", management.ClientStateConfigured), []string{"tool", "disconnect", "codex"}, false},
	} {
		out, _, code, _ := runRecording(t, c.reply, c.args...)
		if code != exitOK || strings.Contains(out, command) != c.want {
			t.Errorf("%v: exit %d, names %q: want %v\n%s", c.args, code, command, c.want, out)
		}
	}

	f := freshWalk(t)
	f.pick("pluxy/claude")["installed"] = true
	f.accounts = []map[string]any{{"id": "a1", "name": "Work", "extension": "pluxy/claude", "state": "active", "health": map[string]any{"state": "ok"}}}
	f.clients = []map[string]any{walkClient("codex", "Codex", "1.0.0", "not-configured", true)}
	rep, _, _, _ := f.yes()
	mustContain(t, "setup --yes --json", stepOf(t, rep, "tools").Text, "connected Codex", command)
	f.firstRun = true
	out, _, _ := f.walk("\n\n\n")
	mustContain(t, "setup", out, "Start Codex again", command)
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
	if got := completions("pluxy log"); !slices.Equal(got, []string{"log", "logs"}) {
		t.Errorf("completions of log = %v", got)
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

func TestCompletionFollowsHelpTopics(t *testing.T) {
	topics := completions("pluxy help ")
	for _, cmd := range standaloneCommands() {
		if !slices.Contains(topics, cmd.Command) {
			t.Errorf("help topics lack %q", cmd.Command)
		}
	}
	for line, want := range map[string][]string{
		"pluxy help account l":          {"list", "login"},
		"pluxy help key quota se":       {"set"},
		"pluxy help client conn":        {"connect"},
		"pluxy --help account li":       {"list"},
		"pluxy --json help account li":  {"list"},
		"pluxy help --json account li":  {"list"},
		"pluxy help account --json li":  {"list"},
		"pluxy help account list --":    {"--json"},
		"pluxy help --json account --j": nil,
		"pluxy help account -- --j":     nil,
		"pluxy help completion ":        nil,
		"pluxy help help":               nil,
		"pluxy help client":             nil,
	} {
		if got := completions(line); !slices.Equal(got, want) {
			t.Errorf("completions(%q) = %v, want %v", line, got, want)
		}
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

func TestQuotaSourceDisconnectSaysTheSettingsFileChangedNotRemoved(t *testing.T) {
	out, errOut, code, got := runRecording(t, `{"tool":{"id":"t3code","name":"T3 Code","settings":"~/.t3/userdata/settings.json"},"change":"removed","key_removed":true}`, "outside-tool", "disconnect", "t3code")
	if code != exitOK || errOut != "" || len(got) != 1 || got[0].path != "/setup/quota-source/t3code/disconnect" {
		t.Fatalf("outside-tool disconnect: exit %d, stderr %q, calls %+v", code, errOut, got)
	}
	if !strings.Contains(out, "~/.t3/userdata/settings.json: changed\n") || strings.Contains(out, "settings.json: removed") {
		t.Errorf("outside-tool disconnect said %q, want the settings file named as changed, not removed", out)
	}
	if !strings.Contains(out, "T3 Code no longer reads pluxy's quota.") || !strings.Contains(out, "The quota key pluxy made for it is removed.") {
		t.Errorf("outside-tool disconnect said %q", out)
	}
	if strings.Contains(out, "agent tools") {
		t.Errorf("outside-tool disconnect said %q, but core took no agent tools out", out)
	}
	out, _, code, _ = runRecording(t, `{"tool":{"id":"t3code","name":"T3 Code"},"change":"removed","agent_tools_removed":true}`, "outside-tool", "disconnect", "t3code")
	if code != exitOK || !strings.Contains(out, "pluxy's agent tools are out of its MCP servers.") {
		t.Errorf("outside-tool disconnect with agent tools removed: exit %d, %q", code, out)
	}
}

func TestQuotaSourceConnectSendsWhetherToAddAgentToolsAndSaysWhatCameOfIt(t *testing.T) {
	const tool = `"tool":{"id":"t3code","name":"T3 Code","settings":"~/.t3/userdata/settings.json","agent_tools":"on"}`
	out, errOut, code, got := runRecording(t, `{`+tool+`,"change":"changed","key_made":true}`, "quota-source", "connect", "t3code")
	if code != exitOK || errOut != "" || len(got) != 1 || got[0].path != "/setup/quota-source/t3code/connect" || got[0].body != "" {
		t.Fatalf("connect: exit %d, stderr %q, calls %+v", code, errOut, got)
	}
	if !strings.Contains(out, "T3 Code's agents can ask pluxy about quota, models, routes and failed requests") {
		t.Errorf("connect said %q", out)
	}
	_, _, code, got = runRecording(t, `{`+tool+`,"change":"changed"}`, "quota-source", "connect", "t3code", "--agent-tools=false")
	if code != exitOK || len(got) != 1 || got[0].body != `{"agent_tools":false}` {
		t.Errorf("--agent-tools=false: exit %d, calls %+v", code, got)
	}
	out, errOut, code, _ = runRecording(t, `{"tool":{"id":"t3code","name":"T3 Code","agent_tools":"off"},"change":"changed","agent_tools_problem":"this pluxy runs from Go's build cache"}`, "quota-source", "connect", "t3code")
	if code != exitOK || !strings.Contains(errOut, "could not add its agent tools: this pluxy runs from Go's build cache") || strings.Contains(out, "agents can ask") {
		t.Errorf("a problem: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestQuotaSourceAgentToolsOnAndOff(t *testing.T) {
	const tool = `"tool":{"id":"t3code","name":"T3 Code","settings":"~/.t3/userdata/settings.json","agent_tools":"on"}`
	out, errOut, code, got := runRecording(t, `{`+tool+`,"change":"changed"}`, "quota-source", "agent-tools", "t3code", "on")
	if code != exitOK || errOut != "" || len(got) != 1 || got[0].method != http.MethodPost || got[0].path != "/setup/quota-source/t3code/agent-tools" || got[0].body != `{"on":true}` {
		t.Fatalf("on: exit %d, stderr %q, calls %+v", code, errOut, got)
	}
	if !strings.Contains(out, "~/.t3/userdata/settings.json: changed\n") || !strings.Contains(out, "T3 Code's agents can ask pluxy") {
		t.Errorf("on said %q", out)
	}
	out, _, code, got = runRecording(t, `{"tool":{"id":"t3code","name":"T3 Code","connected":true,"settings":"~/.t3/userdata/settings.json","agent_tools":"off"},"change":"removed"}`, "quota-source", "agent-tools", "t3code", "off")
	if code != exitOK || len(got) != 1 || got[0].body != `{"on":false}` {
		t.Fatalf("off: exit %d, calls %+v", code, got)
	}
	if !strings.Contains(out, "settings.json: changed\n") || !strings.Contains(out, "pluxy's agent tools are out of T3 Code's MCP servers; its quota source stays.") {
		t.Errorf("off said %q", out)
	}
	out, _, _, _ = runRecording(t, `{"tool":{"id":"t3code","name":"T3 Code","agent_tools":"off"},"change":"unchanged"}`, "quota-source", "agent-tools", "t3code", "off")
	if !strings.Contains(out, "pluxy's agent tools are out of T3 Code's MCP servers.") || strings.Contains(out, "quota source") {
		t.Errorf("off with no quota source said %q", out)
	}
	_, errOut, code, got = runRecording(t, `{}`, "quota-source", "agent-tools", "t3code", "maybe")
	if code != exitUsage || len(got) != 0 || !strings.Contains(errOut, "on or off") {
		t.Errorf("maybe: exit %d, stderr %q, calls %+v", code, errOut, got)
	}
}

func TestQuotaSourceShowsWhetherT3CodesAgentsHavePluxysTools(t *testing.T) {
	out, _, code, _ := runRecording(t, `{"url":"http://127.0.0.1:8317/v0/quota","tools":[{"id":"t3code","name":"T3 Code","installed":true,"connected":true,"settings":"~/s.json","agent_tools":"on"}]}`, "quota-source")
	if code != exitOK || !strings.Contains(out, "pluxy outside-tool agent-tools t3code off takes them out") {
		t.Errorf("on: exit %d, %q", code, out)
	}
	out, _, _, _ = runRecording(t, `{"url":"http://127.0.0.1:8317/v0/quota","tools":[{"id":"t3code","name":"T3 Code","installed":true,"connected":false,"agent_tools":"off"}]}`, "quota-source")
	if !strings.Contains(out, "pluxy outside-tool agent-tools t3code on adds them") {
		t.Errorf("off: %q", out)
	}
}

func TestQuotaKeySetAndIfMatch(t *testing.T) {
	out, errOut, code, got := runRecording(t, `{"id":"qk1","masked":"pq-***xx","label":"T3 Code"}`, "key", "quota", "set", "qk1", "label=T3 Code", "--if-match", "sha256:abc")
	if code != exitOK || errOut != "" || !strings.Contains(out, "qk1") || len(got) != 1 || got[0].method != http.MethodPatch || got[0].path != "/quota-keys/qk1" || got[0].ifMatch != `"sha256:abc"` || got[0].body != `{"label":"T3 Code"}` {
		t.Errorf("key quota set: exit %d, stdout %q, stderr %q, calls %+v", code, out, errOut, got)
	}
	_, _, _, got = runRecording(t, `{"id":"qk1","masked":"pq-***xx"}`, "key", "quota", "set", "qk1", "label=null")
	if len(got) != 1 || got[0].body != `{"label":null}` {
		t.Errorf("label=null sent %+v", got)
	}
	_, errOut, code, got = runRecording(t, `{}`, "key", "quota", "set", "qk1", "colour=red")
	if code != exitUsage || len(got) != 0 || !strings.Contains(errOut, "label=") {
		t.Errorf("bad key quota set field: exit %d, stderr %q, calls %v", code, errOut, got)
	}
	_, _, _, got = runRecording(t, `{"key":{"id":"qk1","masked":"pq-***xx"},"value":"pq-new"}`, "key", "quota", "add", "--label", "t3", "--if-match", "sha256:abc")
	if len(got) != 1 || got[0].path != "/quota-keys" || got[0].ifMatch != `"sha256:abc"` {
		t.Errorf("key quota add --if-match sent %+v", got)
	}
	_, _, _, got = runRecording(t, `{}`, "key", "quota", "remove", "qk1", "--if-match", "sha256:abc")
	if len(got) != 1 || got[0].path != "/quota-keys/qk1" || got[0].ifMatch != `"sha256:abc"` {
		t.Errorf("key quota remove --if-match sent %+v", got)
	}

	notFound := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(apiError("not_found", `no quota key "qk-missing"`)))
	}))
	t.Cleanup(notFound.Close)
	_, errOut, code = runWithTerminals(notFound, false, false, nil, "key", "quota", "set", "qk-missing", "label=x")
	if code != exitNotFound || !strings.Contains(errOut, "pluxy key quota list") {
		t.Errorf("missing quota key: exit %d, stderr %q", code, errOut)
	}
}

func TestAccountShowQuotaOnlyAndNextCheck(t *testing.T) {
	reply := `{"account":{"id":"acc_1","name":"watch","extension":"pluxy/claude","kind":"oauth","state":"active","quota_only":true,"health":{"state":"cooling","next_check":"2026-12-14T12:00:00Z"}}}`
	out, errOut, code, _ := runRecording(t, reply, "account", "show", "acc_1")
	if code != exitOK || errOut != "" {
		t.Fatalf("account show: exit %d, stderr %q", code, errOut)
	}
	mustContain(t, "account show", out, "cooling (quota only)", "tries again ")
}

func TestUsageFlagsAndEventsKeyLabel(t *testing.T) {
	_, errOut, code, got := runRecording(t, `{"enabled":true,"by":"model","total_requests":0,"breakdown":[]}`,
		"usage", "--bucket", "1h", "--buckets", "6", "--failed", "false")
	if code != exitOK || errOut != "" || len(got) != 1 {
		t.Fatalf("usage flags: exit %d, stderr %q, calls %+v", code, errOut, got)
	}
	if got[0].query.Get("bucket") != "1h" || got[0].query.Get("buckets") != "6" || got[0].query.Get("failed") != "false" {
		t.Errorf("usage query = %v", got[0].query)
	}
	if _, errOut, code, got = runRecording(t, `{}`, "usage", "--buckets", "-1"); code != exitUsage || len(got) != 0 || !strings.Contains(errOut, "--buckets") {
		t.Errorf("negative --buckets: exit %d, stderr %q, calls %v", code, errOut, got)
	}

	evReply := `{"enabled":true,"events":[` +
		`{"seq":1,"timestamp":"2026-12-14T10:00:00Z","model":"m","account":"a","key_id":"0123456789abcdef","label":"claude-code","status":200,"latency_ms":10,"tokens":{"input_tokens":1,"output_tokens":2}},` +
		`{"seq":2,"timestamp":"2026-12-14T10:01:00Z","model":"m","account":"a","package":"pluxy/router","status":200,"latency_ms":10,"tokens":{"input_tokens":1,"output_tokens":2}}]}`
	out, errOut, code, _ := runRecording(t, evReply, "usage", "events")
	if code != exitOK || errOut != "" {
		t.Fatalf("usage events: exit %d, stderr %q", code, errOut)
	}
	mustContain(t, "usage events", out, "claude-code (0123456789abcdef)", "package pluxy/router")
}

func TestAccountQuotaMaxAge(t *testing.T) {
	_, errOut, code, got := runRecording(t, `{"quota":{"plan":"Pro","limits":[]}}`, "account", "quota", "acc_1", "--max-age", "2m")
	if code != exitOK || errOut != "" || len(got) != 1 || got[0].query.Get("max_age") != "2m" {
		t.Errorf("account quota --max-age: exit %d, stderr %q, calls %+v", code, errOut, got)
	}
}

func TestAccountAddQuotaOnlyAndDefaultID(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case mgmt + "/login-methods":
			w.Write([]byte(`{"extensions":[{"extension":"pluxy/claude","methods":[{"method":"api_key","kind":"api_key","inputs":[{"name":"api_key","secret":true}]}]}]}`))
		case mgmt + "/accounts":
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &body)
			w.WriteHeader(http.StatusAccepted)
			w.Write([]byte(`{"login":{"id":"login-1","account":"` + body["id"].(string) + `","state":"done"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	out, errOut, code := runWithTerminals(srv, false, false, strings.NewReader("sk-fake\n"), "account", "add", "pluxy/claude", "--quota-only")
	if code != exitOK || errOut != "" {
		t.Fatalf("account add --quota-only: exit %d, out %q, err %q", code, out, errOut)
	}
	id, _ := body["id"].(string)
	if !strings.HasPrefix(id, "acc_") || len(id) != len("acc_")+8 {
		t.Errorf("default account ID = %q, want acc_ and 8 hex digits", id)
	}
	if qo, _ := body["quota_only"].(bool); !qo {
		t.Errorf("quota_only = %v, want true (body %v)", body["quota_only"], body)
	}
}

func TestAccountFinishCancel(t *testing.T) {
	var calls []string
	status := http.StatusNoContent
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+strings.TrimPrefix(r.URL.Path, mgmt))
		w.WriteHeader(status)
		if status == http.StatusNotFound {
			w.Write([]byte(apiError("not_found", `no sign-in "login-9"`)))
		}
	}))
	t.Cleanup(srv.Close)

	out, errOut, code := runWithTerminals(srv, false, false, nil, "account", "finish", "login-3", "--cancel")
	if code != exitOK || errOut != "" || !strings.Contains(out, "sign-in login-3 cancelled") {
		t.Fatalf("account finish --cancel: exit %d, out %q, err %q", code, out, errOut)
	}
	if !slices.Equal(calls, []string{"DELETE /logins/login-3"}) {
		t.Errorf("calls = %v, want [DELETE /logins/login-3]", calls)
	}

	out, errOut, code = runWithTerminals(srv, false, false, nil, "account", "finish", "login-3", "--cancel", "--json")
	if code != exitOK || errOut != "" || strings.TrimSpace(out) != "{}" {
		t.Errorf("account finish --cancel --json: exit %d, out %q, err %q", code, out, errOut)
	}

	n := len(calls)
	for _, args := range [][]string{
		{"account", "finish", "login-3", "--cancel", "--no-wait"},
		{"account", "finish", "login-3", "--cancel", "--update-existing"},
		{"account", "finish", "login-3", "--cancel", "--input", "code=123"},
	} {
		if _, errOut, code := runWithTerminals(srv, false, false, nil, args...); code != exitUsage || !strings.Contains(errOut, "--cancel") {
			t.Errorf("%v: exit %d, err %q, want exit 2", args, code, errOut)
		}
	}
	if len(calls) != n {
		t.Errorf("conflicting --cancel flags still called core: %v", calls[n:])
	}

	status = http.StatusNotFound
	if _, errOut, code := runWithTerminals(srv, false, false, nil, "account", "finish", "login-9", "--cancel"); code != exitNotFound || !strings.Contains(errOut, "pluxy account list") {
		t.Errorf("missing sign-in cancel: exit %d, err %q", code, errOut)
	}
}

func TestAccountSetAPIKey(t *testing.T) {
	var patched []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		patched = append(patched, string(b))
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"account":{"id":"acc_1","name":"work"}}`))
	}))
	t.Cleanup(srv.Close)

	out, errOut, code := runWithTerminals(srv, false, false, strings.NewReader("sk-rotated\n"), "account", "set", "acc_1", "api_key=-", "label=work")
	if code != exitOK || errOut != "" || !strings.Contains(out, "account work (acc_1) changed") {
		t.Fatalf("account set api_key=-: exit %d, out %q, err %q", code, out, errOut)
	}
	if len(patched) != 1 {
		t.Fatalf("patched = %v", patched)
	}
	var got map[string]string
	if err := json.Unmarshal([]byte(patched[0]), &got); err != nil || got["api_key"] != "sk-rotated" || got["label"] != "work" {
		t.Errorf("patch body = %q, %v", patched[0], err)
	}

	n := len(patched)
	if _, errOut, code := runWithTerminals(srv, false, false, nil, "account", "set", "acc_1", "api_key=sk-leaked"); code != exitUsage || !strings.Contains(errOut, "api_key=-") {
		t.Errorf("literal api_key: exit %d, err %q, want exit 2", code, errOut)
	}
	if _, errOut, code := runWithTerminals(srv, false, false, strings.NewReader(""), "account", "set", "acc_1", "api_key=-"); code != exitUsage || !strings.Contains(errOut, "standard input") {
		t.Errorf("empty stdin: exit %d, err %q, want exit 2", code, errOut)
	}
	if _, errOut, code := runWithTerminals(srv, false, false, strings.NewReader("\n"), "account", "set", "acc_1", "api_key=-"); code != exitUsage || !strings.Contains(errOut, "empty") {
		t.Errorf("blank line: exit %d, err %q, want exit 2", code, errOut)
	}
	if _, errOut, code := runWithTerminalsTTY(srv, false, false, true, strings.NewReader("sk-x\n"), "account", "set", "acc_1", "api_key=-", "--json"); code != exitUsage || !strings.Contains(errOut, "--json") {
		t.Errorf("--json on tty: exit %d, err %q, want exit 2", code, errOut)
	}
	if _, errOut, code := runWithTerminals(srv, false, false, nil, "account", "set", "acc_1", "name=Work key"); code != exitUsage || errOut != "pluxy: an account's name is its label: write label=\"Work key\"\n" {
		t.Errorf("name=: exit %d, err %q, want exit 2 naming label", code, errOut)
	}
	if len(patched) != n {
		t.Errorf("refused calls sent patches: %v", patched[n:])
	}
}

func TestAccountImportLocation(t *testing.T) {
	var gotLoc string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == mgmt+"/vertex/import" {
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Errorf("multipart: %v", err)
			}
			gotLoc = r.FormValue("location")
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"account":"acc_v1","project_id":"proj","location":"` + gotLoc + `","email":"sa@proj.iam.gserviceaccount.com"}`))
			return
		}
		t.Errorf("unexpected call %s %s", r.Method, r.URL.Path)
	}))
	t.Cleanup(srv.Close)

	sa := `{"type":"service_account","project_id":"proj","private_key":"-----BEGIN PRIVATE KEY-----\nabc\n-----END PRIVATE KEY-----\n"}`
	out, errOut, code := runWithTerminals(srv, false, false, strings.NewReader(sa), "account", "import", "-", "--location", "us-central1")
	if code != exitOK || errOut != "" || gotLoc != "us-central1" || !strings.Contains(out, "location us-central1") {
		t.Fatalf("vertex import --location: exit %d, loc %q, out %q, err %q", code, gotLoc, out, errOut)
	}

	codex := `{"auth_mode":"chatgpt","tokens":{"access_token":"a"}}`
	if _, errOut, code := runWithTerminals(srv, false, false, strings.NewReader(codex), "account", "import", "-", "--location", "us-central1"); code != exitUsage || !strings.Contains(errOut, "--location") {
		t.Errorf("codex import --location: exit %d, err %q, want exit 2", code, errOut)
	}
}

func TestAccountShowSaysItIsKeptFromAKeyThatIsGone(t *testing.T) {
	for rule, fix := range map[string]string{
		`"not_for":["0a1b"],"gone_keys":["0a1b"]`:         "pluxy account set acc_1 not_for=null",
		`"not_for":["codex","0a1b"],"gone_keys":["0a1b"]`: "pluxy account set acc_1 not_for=codex",
	} {
		out, errOut, code, _ := runRecording(t, `{"account":{"id":"acc_1","name":"work",`+rule+`,"health":{"state":"healthy"}}}`, "account", "show", "acc_1")
		if code != exitOK {
			t.Fatalf("account show: exit %d, stderr %q", code, errOut)
		}
		mustContain(t, "account show", out, "kept from a key that no longer exists here", "check who may use it", fix)
	}
}

func TestScopedHelpArguments(t *testing.T) {
	names := map[string]helpCommand{}
	for _, prefix := range []string{"settings list", "account set", "events"} {
		var out bytes.Buffer
		helpJSON(&out, prefix)
		var reply struct{ Commands []helpCommand }
		if err := json.Unmarshal(out.Bytes(), &reply); err != nil {
			t.Fatal(err)
		}
		for _, c := range reply.Commands {
			names[c.Command] = c
		}
	}
	if !slices.Equal(names["events"].Routes, []string{"GET /events"}) {
		t.Error("missing event route")
	}
	if args := names["settings list"].Arguments; len(args) != 1 || !args[0].Optional || args[0].Repeatable {
		t.Errorf("settings list arguments: %+v", args)
	}
	if args := names["account set"].Arguments; len(args) != 2 || args[0].Name != "id" || args[0].Repeatable || !args[1].Repeatable {
		t.Errorf("account set arguments: %+v", args)
	}
}
