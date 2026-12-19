package core

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/testenv"
	"github.com/stdotwork/pluxy/next/management"
)

type t3Env struct {
	c        *Core
	h        http.Handler
	cfg      string
	settings string
	record   string
}

func startT3CodeCore(t *testing.T, program, settings string) t3Env {
	t.Helper()
	home := connectHome(t)
	t3 := filepath.Join(home, "t3")
	t.Setenv("T3CODE_HOME", t3)
	userdata := filepath.Join(t3, "userdata")
	if err := os.MkdirAll(userdata, 0o700); err != nil {
		t.Fatal(err)
	}
	e := t3Env{settings: filepath.Join(userdata, "settings.json")}
	if settings != "" {
		if err := os.WriteFile(e.settings, []byte(settings), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	e.cfg = filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, e.cfg, servingCore)
	e.c = startAgentToolsCoreAt(t, e.cfg, program)
	e.h = e.c.Management()
	e.record = filepath.Join(filepath.Dir(e.cfg), "state", "agent-tools", "t3code.json")
	return e
}

func (e t3Env) agentTools(t *testing.T, body string) (int, management.QuotaSourceConnection, string) {
	t.Helper()
	rec := manageCall(t, e.h, http.MethodPost, "/setup/quota-source/t3code/agent-tools", body)
	var reply management.QuotaSourceConnection
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
			t.Fatalf("agent-tools reply %s: %v", rec.Body, err)
		}
	}
	return rec.Code, reply, rec.Body.String()
}

func (e t3Env) quota(t *testing.T, verb, body string) (int, management.QuotaSourceConnection, string) {
	t.Helper()
	rec := manageCall(t, e.h, http.MethodPost, "/setup/quota-source/t3code/"+verb, body)
	var reply management.QuotaSourceConnection
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
			t.Fatalf("%s reply %s: %v", verb, rec.Body, err)
		}
	}
	return rec.Code, reply, rec.Body.String()
}

func (e t3Env) tool(t *testing.T) management.QuotaSourceTool {
	t.Helper()
	rec := manageCall(t, e.h, http.MethodGet, "/setup/quota-source", "")
	var got management.QuotaSource
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || len(got.Tools) != 1 {
		t.Fatalf("GET /setup/quota-source = %d %s (%v)", rec.Code, rec.Body, err)
	}
	return got.Tools[0]
}

func (e t3Env) mcpServers(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	var file struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(readFileOr(e.settings)), &file); err != nil {
		t.Fatalf("settings.json: %v\n%s", err, readFileOr(e.settings))
	}
	return file.MCPServers
}

func TestT3MCPEntryReadsBothFormsAndRefusesWhatT3CodeWouldRefuse(t *testing.T) {
	args := []string{"mcp", "--config", "/c.json"}
	for _, tc := range []struct {
		name, raw string
		runs      bool
		enabled   bool
	}{
		{"flat", `{"command":"/p","args":["mcp","--config","/c.json"]}`, true, true},
		{"flat switched off", `{"command":"/p","args":["mcp","--config","/c.json"],"enabled":false}`, true, false},
		{"flat disabled as other agents' configs write it", `{"command":"/p","args":["mcp","--config","/c.json"],"disabled":true}`, true, false},
		{"flat disabled overridden by enabled", `{"command":"/p","args":["mcp","--config","/c.json"],"disabled":true,"enabled":true}`, true, true},
		{"T3 Code's own form", `{"enabled":true,"transport":{"type":"stdio","command":"/p","args":["mcp","--config","/c.json"],"env":[]}}`, true, true},
		{"T3 Code's form, switched off", `{"enabled":false,"transport":{"type":"stdio","command":"/p","args":["mcp","--config","/c.json"],"env":[]}}`, true, false},
		{"another program", `{"command":"/other","args":["mcp","--config","/c.json"]}`, false, true},
		{"another config", `{"command":"/p","args":["mcp","--config","/d.json"]}`, false, true},
		{"an http server", `{"url":"http://x"}`, false, true},
		{"T3 Code's http form", `{"enabled":true,"transport":{"type":"http","url":"http://x","command":"/p"}}`, false, true},
		{"args that are not text", `{"command":"/p","args":[1]}`, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := decodeT3MCP(json.RawMessage(tc.raw))
			if e == nil {
				if tc.runs {
					t.Fatal("not decoded")
				}
				return
			}
			if e.runs("/p", args) != tc.runs || e.enabled() != tc.enabled {
				t.Errorf("runs %v enabled %v, want %v %v", e.runs("/p", args), e.enabled(), tc.runs, tc.enabled)
			}
		})
	}
	if decodeT3MCP(json.RawMessage(`"x"`)) != nil {
		t.Error("a string decoded as an entry")
	}
	for _, command := range []string{"", " /p", "/p "} {
		if _, err := newT3MCPEntry(command, args, true); err == nil {
			t.Errorf("an entry for the command %q was written", command)
		}
	}
	raw, err := newT3MCPEntry("/p", nil, true)
	if err != nil || string(raw) != `{"enabled":true,"transport":{"type":"stdio","command":"/p","args":[],"env":[]}}` {
		t.Errorf("entry = %s, %v", raw, err)
	}
}

func TestT3CodeAgentToolsConnectAndDisconnectLeaveTheFileAsItWas(t *testing.T) {
	before := `{"theme":"dark","mcpServers":{"playwright":{"command":"npx","args":["@playwright/mcp@latest"]}},"usageLimitSources":{"other":{"kind":"http","url":"https://q.example"}}}`
	e := startT3CodeCore(t, agentProgram, before)
	if runtime.GOOS != "windows" {
		if err := os.Chmod(e.settings, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got := e.tool(t); got.AgentTools != management.AgentToolsOff || !got.Installed {
		t.Fatalf("before: %+v", got)
	}

	code, r, body := e.agentTools(t, `{"on":true}`)
	if code != http.StatusOK || r.Change != management.ClientFileChanged || r.Tool.AgentTools != management.AgentToolsOn || r.Tool.Connected {
		t.Fatalf("on = %d %s", code, body)
	}
	abs, _ := filepath.Abs(e.cfg)
	var entry struct {
		Enabled   bool `json:"enabled"`
		Transport struct {
			Type    string   `json:"type"`
			Command string   `json:"command"`
			Args    []string `json:"args"`
			Env     []any    `json:"env"`
		} `json:"transport"`
	}
	servers := e.mcpServers(t)
	if err := json.Unmarshal(servers["pluxy"], &entry); err != nil || entry.Transport.Type != "stdio" || entry.Transport.Command != agentProgram || !entry.Enabled ||
		entry.Transport.Env == nil || len(entry.Transport.Env) != 0 || strings.Join(entry.Transport.Args, " ") != "mcp --config "+abs {
		t.Fatalf("pluxy's entry = %s (%v)", servers["pluxy"], err)
	}
	if string(compact(t, servers["playwright"])) != `{"args":["@playwright/mcp@latest"],"command":"npx"}` {
		t.Errorf("another server changed: %s", servers["playwright"])
	}
	if got := readFileOr(e.settings); !strings.Contains(got, `"theme": "dark"`) || !strings.Contains(got, "https://q.example") {
		t.Errorf("other settings changed:\n%s", got)
	}
	if strings.Contains(readFileOr(e.settings), "pq-") || strings.Contains(readFileOr(e.record), "pq-") {
		t.Error("a key reached the file or the record")
	}
	if runtime.GOOS != "windows" {
		if st, err := os.Stat(e.settings); err != nil || st.Mode().Perm() != 0o644 {
			t.Errorf("an existing settings file's mode changed: %v %v", st, err)
		}
	}
	if rec := readFileOr(e.record); !strings.Contains(rec, `"tool":"t3code"`) || !strings.Contains(rec, agentProgram) {
		t.Errorf("record = %s", rec)
	}
	if got := e.tool(t); got.AgentTools != management.AgentToolsOn {
		t.Errorf("state after on: %+v", got)
	}

	written := readFileOr(e.settings)
	if code, r, body := e.agentTools(t, `{"on":true}`); code != http.StatusOK || r.Change != management.ClientFileUnchanged || readFileOr(e.settings) != written {
		t.Errorf("on again = %d %s", code, body)
	}

	var asT3Wrote map[string]any
	if err := json.Unmarshal([]byte(written), &asT3Wrote); err != nil {
		t.Fatal(err)
	}
	asT3Wrote["mcpServers"].(map[string]any)["pluxy"] = map[string]any{
		"enabled":   true,
		"transport": map[string]any{"type": "stdio", "command": agentProgram, "args": []string{"mcp", "--config", abs}, "env": []any{}},
	}
	b, _ := json.MarshalIndent(asT3Wrote, "", "  ")
	if err := os.WriteFile(e.settings, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := e.tool(t); got.AgentTools != management.AgentToolsOn {
		t.Errorf("T3 Code's own form of pluxy's entry reads as %+v, want on", got)
	}
	if code, r, body := e.agentTools(t, `{"on":true}`); code != http.StatusOK || r.Change != management.ClientFileUnchanged || readFileOr(e.settings) != string(b) {
		t.Errorf("on again over T3 Code's form = %d %s", code, body)
	}

	code, r, body = e.agentTools(t, `{"on":false}`)
	if code != http.StatusOK || r.Change != management.ClientFileRemoved || r.Tool.AgentTools != management.AgentToolsOff {
		t.Fatalf("off = %d %s", code, body)
	}
	if _, ok := e.mcpServers(t)["pluxy"]; ok {
		t.Error("pluxy's entry is still in the file")
	}
	if _, ok := e.mcpServers(t)["playwright"]; !ok {
		t.Error("another server went with it")
	}
	if _, err := os.Stat(e.record); !os.IsNotExist(err) {
		t.Errorf("the record stayed: %v", err)
	}
	if code, r, body := e.agentTools(t, `{"on":false}`); code != http.StatusOK || r.Change != management.ClientFileUnchanged {
		t.Errorf("off again = %d %s", code, body)
	}
}

func TestT3CodeAgentToolsRemoveTheSectionTheyMadeAndKeepAnEmptyOneTheUserHad(t *testing.T) {
	e := startT3CodeCore(t, agentProgram, `{"theme":"dark"}`)
	if code, _, body := e.agentTools(t, `{"on":true}`); code != http.StatusOK {
		t.Fatalf("on = %d %s", code, body)
	}
	if code, _, body := e.agentTools(t, `{"on":false}`); code != http.StatusOK {
		t.Fatalf("off = %d %s", code, body)
	}
	if got := readFileOr(e.settings); strings.Contains(got, "mcpServers") || !strings.Contains(got, `"theme": "dark"`) {
		t.Errorf("after off:\n%s", got)
	}
}

func TestT3CodeAgentToolsInANewFileAreReadableByTheUserAlone(t *testing.T) {
	e := startT3CodeCore(t, agentProgram, "")
	if code, r, body := e.agentTools(t, `{"on":true}`); code != http.StatusOK || r.Change != management.ClientFileCreated {
		t.Fatalf("on = %d %s", code, body)
	}
	if ok, err := testenv.PrivateFile(e.settings); err != nil || !ok {
		t.Errorf("a new settings file is not private (%v)", err)
	}
}

func TestT3CodeAgentToolsLeaveAnMCPServerPluxyDidNotAdd(t *testing.T) {
	for _, tc := range []struct {
		name, entry string
	}{
		{"another program", `{"command":"/usr/bin/mine","args":["mcp"]}`},
		{"pluxy's program with other arguments", `{"command":"` + agentProgram + `","args":["mcp","--config","/somewhere/else.json"]}`},
		{"a url", `{"url":"https://mcp.example"}`},
		{"not an object", `"x"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := `{"mcpServers":{"pluxy":` + tc.entry + `}}`
			e := startT3CodeCore(t, agentProgram, before)
			if got := e.tool(t); got.AgentTools != management.AgentToolsOff {
				t.Errorf("state = %+v", got)
			}
			for _, body := range []string{`{"on":true}`, `{"on":false}`} {
				code, _, reply := e.agentTools(t, body)
				if code != http.StatusConflict || !strings.Contains(reply, "pluxy leaves it as it is") {
					t.Errorf("%s = %d %s", body, code, reply)
				}
			}
			if got := readFileOr(e.settings); got != before {
				t.Errorf("pluxy changed an entry it did not add:\n%s", got)
			}
			if _, err := os.Stat(e.record); !os.IsNotExist(err) {
				t.Errorf("a refused call left a record: %v", err)
			}
			if code, r, body := e.quota(t, "disconnect", ""); code != http.StatusConflict || r.Change != "" || readFileOr(e.settings) != before {
				t.Errorf("quota disconnect = %d %s, file:\n%s", code, body, readFileOr(e.settings))
			}
		})
	}
}

func TestT3CodeAgentToolsRefuseASettingsFileT3CodeWouldReadDifferently(t *testing.T) {
	for _, tc := range []struct{ name, file string }{
		{"comment", "{\n  // mine\n  \"theme\": \"dark\"\n}"},
		{"trailing comma", `{"theme":"dark",}`},
		{"servers not an object", `{"mcpServers":[]}`},
		{"not an object", `[1]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := startT3CodeCore(t, agentProgram, tc.file)
			code, _, body := e.agentTools(t, `{"on":true}`)
			if code != http.StatusUnprocessableEntity || errorCodeFromBody(t, body) != "refused" {
				t.Errorf("on = %d %s", code, body)
			}
			if got := readFileOr(e.settings); got != tc.file {
				t.Errorf("a refused call changed the file:\n%s", got)
			}
			if tool := e.tool(t); tool.Problem == "" || tool.AgentTools != management.AgentToolsOff {
				t.Errorf("state = %+v, want a problem", tool)
			}
		})
	}
}

func errorCodeFromBody(t *testing.T, body string) string {
	t.Helper()
	var e struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &e); err != nil {
		t.Fatalf("%s: %v", body, err)
	}
	return e.Error.Code
}

func TestT3CodeAgentToolsNeedT3CodeAndAnAnswer(t *testing.T) {
	e := startT3CodeCore(t, agentProgram, "")
	if code, _, body := e.agentTools(t, `{}`); code != http.StatusBadRequest {
		t.Errorf("no on = %d %s", code, body)
	}
	rec := manageCall(t, e.h, http.MethodPost, "/setup/quota-source/cursor/agent-tools", `{"on":true}`)
	if rec.Code != http.StatusNotFound {
		t.Errorf("another tool = %d %s", rec.Code, rec.Body)
	}
	if err := os.RemoveAll(filepath.Dir(filepath.Dir(e.settings))); err != nil {
		t.Fatal(err)
	}
	code, _, body := e.agentTools(t, `{"on":true}`)
	if code != http.StatusUnprocessableEntity || errorCodeFromBody(t, body) != "refused" {
		t.Errorf("without T3 Code = %d %s", code, body)
	}
	if got := e.tool(t); got.Installed || got.AgentTools != management.AgentToolsOff {
		t.Errorf("state = %+v", got)
	}
}

func TestT3CodeConnectAddsAgentToolsOnTheFirstConnectAndDisconnectTakesThemOut(t *testing.T) {
	e := startT3CodeCore(t, agentProgram, `{"theme":"dark"}`)
	code, r, body := e.quota(t, "connect", "")
	if code != http.StatusOK || r.AgentToolsProblem != "" || r.Tool.AgentTools != management.AgentToolsOn || !r.Tool.Connected {
		t.Fatalf("connect = %d %s", code, body)
	}
	if _, ok := e.mcpServers(t)["pluxy"]; !ok {
		t.Fatalf("no MCP server after connect:\n%s", readFileOr(e.settings))
	}

	if code, _, body := e.agentTools(t, `{"on":false}`); code != http.StatusOK {
		t.Fatalf("off = %d %s", code, body)
	}
	if code, r, body := e.quota(t, "connect", ""); code != http.StatusOK || r.Tool.AgentTools != management.AgentToolsOff {
		t.Fatalf("connect again = %d %s, want the agent tools left off", code, body)
	}
	if code, r, body := e.quota(t, "connect", `{"agent_tools":true}`); code != http.StatusOK || r.Tool.AgentTools != management.AgentToolsOn {
		t.Fatalf("connect again with agent_tools = %d %s", code, body)
	}
	if code, r, body := e.quota(t, "connect", `{"agent_tools":false}`); code != http.StatusOK || r.Tool.AgentTools != management.AgentToolsOff {
		t.Fatalf("connect again with agent_tools false = %d %s", code, body)
	}
	if _, ok := e.mcpServers(t)["pluxy"]; ok {
		t.Error("agent_tools false left the entry")
	}
	if code, _, body := e.agentTools(t, `{"on":true}`); code != http.StatusOK {
		t.Fatalf("on = %d %s", code, body)
	}

	code, r, body = e.quota(t, "disconnect", "")
	if code != http.StatusOK || r.Tool.AgentTools != management.AgentToolsOff || r.Tool.Connected || !r.AgentToolsRemoved {
		t.Fatalf("disconnect = %d %s", code, body)
	}
	if got := readFileOr(e.settings); strings.Contains(got, "pluxy") || !strings.Contains(got, `"theme": "dark"`) {
		t.Errorf("after disconnect:\n%s", got)
	}
	if _, err := os.Stat(e.record); !os.IsNotExist(err) {
		t.Errorf("the record stayed: %v", err)
	}
	if code, _, body := e.quota(t, "disconnect", ""); code != http.StatusConflict {
		t.Errorf("disconnect with nothing of pluxy's = %d %s", code, body)
	}
}

func TestT3CodeDisconnectWithOnlyAgentToolsTakesThemOut(t *testing.T) {
	e := startT3CodeCore(t, agentProgram, `{}`)
	if code, _, body := e.agentTools(t, `{"on":true}`); code != http.StatusOK {
		t.Fatalf("on = %d %s", code, body)
	}
	code, r, body := e.quota(t, "disconnect", "")
	if code != http.StatusOK || r.Change != management.ClientFileRemoved || r.KeyRemoved || !r.AgentToolsRemoved {
		t.Fatalf("disconnect = %d %s", code, body)
	}
	if _, ok := e.mcpServers(t)["pluxy"]; ok {
		t.Error("the entry stayed")
	}
}

func TestT3CodeDisconnectSaysAnMCPServerPluxyDidNotAddStayed(t *testing.T) {
	const entry = `{"command":"/usr/bin/mine","args":["mcp"]}`
	e := startT3CodeCore(t, agentProgram, `{"mcpServers":{"pluxy":`+entry+`}}`)
	if code, r, body := e.quota(t, "connect", ""); code != http.StatusOK || !r.Tool.Connected {
		t.Fatalf("connect = %d %s", code, body)
	}
	code, r, body := e.quota(t, "disconnect", "")
	if code != http.StatusOK || r.AgentToolsRemoved || !r.KeyRemoved {
		t.Fatalf("disconnect = %d %s, want the quota source out and the user's server left", code, body)
	}
	var got bytes.Buffer
	if err := json.Compact(&got, e.mcpServers(t)["pluxy"]); err != nil || got.String() != entry {
		t.Errorf("the user's entry became %s (%v)", got.String(), err)
	}
}

func TestT3CodeConnectKeepsQuotaWhenAgentToolsCannotBeAdded(t *testing.T) {
	e := startT3CodeCore(t, filepath.Join(t.TempDir(), "go-build123", "b001", "exe", "pluxy"), `{}`)
	code, r, body := e.quota(t, "connect", "")
	if code != http.StatusOK || !r.Tool.Connected || r.Tool.AgentTools != management.AgentToolsOff || !strings.Contains(r.AgentToolsProblem, "Go's build cache") {
		t.Fatalf("connect = %d %s", code, body)
	}
	if _, ok := e.mcpServers(t)["pluxy"]; ok {
		t.Error("an entry that could not start was written")
	}
	if code, _, body := e.agentTools(t, `{"on":true}`); code != http.StatusConflict {
		t.Errorf("on = %d %s, want 409", code, body)
	}
}

func TestT3CodeAgentToolsFollowTheProgramCoreRunsFrom(t *testing.T) {
	old, moved := "/opt/pluxy/versions/1.0.0/pluxy", "/opt/pluxy/versions/1.1.0/pluxy"
	first := startT3CodeCore(t, old, `{"theme":"dark"}`)
	if code, _, body := first.agentTools(t, `{"on":true}`); code != http.StatusOK {
		t.Fatalf("on = %d %s", code, body)
	}
	first.c.Stop()
	if !strings.Contains(readFileOr(first.settings), old) {
		t.Fatalf("the entry does not name %s:\n%s", old, readFileOr(first.settings))
	}
	logs := captureLog(t)
	second := startAgentToolsCoreAt(t, first.cfg, moved)
	waitForFile(t, first.settings, moved)
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(readFileOr(first.record), moved) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	got := readFileOr(first.settings)
	if !strings.Contains(got, moved) || strings.Contains(got, old) || !strings.Contains(got, `"theme": "dark"`) {
		t.Errorf("after the move:\n%s", got)
	}
	if rec := readFileOr(first.record); !strings.Contains(rec, moved) || strings.Contains(rec, old) {
		t.Errorf("settings = %s\nrecord = %s", got, rec)
	}
	deadline = time.Now().Add(10 * time.Second)
	for !strings.Contains(logs.String(), "migrate: pluxy's agent tools in T3 Code now start "+moved) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if want := "migrate: pluxy's agent tools in T3 Code now start " + moved; !strings.Contains(logs.String(), want) {
		t.Errorf("the log lacks %q:\n%s", want, logs.String())
	}
	second.Stop()

	info, _ := os.Stat(first.settings)
	mark := len(logs.String())
	third := startAgentToolsCoreAt(t, first.cfg, moved)
	third.followAgentTools(t.Context())
	third.Stop()
	if after, err := os.Stat(first.settings); err != nil || !after.ModTime().Equal(info.ModTime()) {
		t.Errorf("a core already naming its program rewrote the file (%v)", err)
	}
	if strings.Contains(logs.String()[mark:], "migrate: pluxy's agent tools in T3 Code") {
		t.Errorf("a core already naming its program logged %q", logs.String()[mark:])
	}
}

func TestT3CodeAgentToolsFollowKeepWhatTheUserChanged(t *testing.T) {
	old, moved := "/opt/pluxy/versions/1.0.0/pluxy", "/opt/pluxy/versions/1.1.0/pluxy"
	for _, tc := range []struct {
		name   string
		change func(settings string) string
		want   func(t *testing.T, got string)
	}{
		{"switched off", func(s string) string { return strings.Replace(s, `"enabled": true`, `"enabled": false`, 1) },
			func(t *testing.T, got string) {
				if !strings.Contains(got, moved) || !strings.Contains(got, `"enabled": false`) {
					t.Errorf("a server switched off moved or came back on:\n%s", got)
				}
			}},
		{"replaced by their own", func(s string) string {
			return `{"mcpServers":{"pluxy":{"command":"/usr/bin/mine","args":[]}}}`
		}, func(t *testing.T, got string) {
			if strings.Contains(got, moved) || !strings.Contains(got, "/usr/bin/mine") {
				t.Errorf("their own server was replaced:\n%s", got)
			}
		}},
		{"removed", func(s string) string { return `{"theme":"dark"}` }, func(t *testing.T, got string) {
			if strings.Contains(got, "pluxy") {
				t.Errorf("a removed server came back:\n%s", got)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := startT3CodeCore(t, old, `{"theme":"dark"}`)
			if code, _, body := first.agentTools(t, `{"on":true}`); code != http.StatusOK {
				t.Fatalf("on = %d %s", code, body)
			}
			first.c.Stop()
			changed := tc.change(readFileOr(first.settings))
			if err := os.WriteFile(first.settings, []byte(changed), 0o644); err != nil {
				t.Fatal(err)
			}
			logs := captureLog(t)
			second := startAgentToolsCoreAt(t, first.cfg, moved)
			deadline := time.Now().Add(30 * time.Second)
			for !strings.Contains(logs.String(), "migrate: pluxy's agent tools in T3 Code") && time.Now().Before(deadline) {
				time.Sleep(50 * time.Millisecond)
			}
			second.Stop()
			if !strings.Contains(logs.String(), "migrate: pluxy's agent tools in T3 Code") {
				t.Fatal("core logged nothing about moving the entry")
			}
			tc.want(t, readFileOr(first.settings))
		})
	}
}
