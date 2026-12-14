package core

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/agenttools"
	"github.com/stdotwork/pluxy/next/management"
)

const agentProgram = "/opt/pluxy/bin/pluxy"

func startAgentToolsCore(t *testing.T, config string) (http.Handler, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, path, config)
	c, err := Start(Options{ConfigPath: path, SafeMode: true, Program: agentProgram})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	return c.Management(), path
}

func agentToolsCall(t *testing.T, h http.Handler, tool, body string) (int, management.ClientConnection, string) {
	t.Helper()
	rec := manageCall(t, h, http.MethodPost, "/setup/clients/"+tool+"/agent-tools", body)
	var reply management.ClientConnection
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
			t.Fatalf("agent-tools %s reply %s: %v", tool, rec.Body, err)
		}
	}
	return rec.Code, reply, rec.Body.String()
}

func connectWith(t *testing.T, h http.Handler, tool, body string) (int, management.ClientConnection, string) {
	t.Helper()
	rec := manageCall(t, h, http.MethodPost, "/setup/clients/"+tool+"/connect", body)
	var reply management.ClientConnection
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
			t.Fatalf("connect %s reply %s: %v", tool, rec.Body, err)
		}
	}
	return rec.Code, reply, rec.Body.String()
}

func readJSONFile(t *testing.T, path string) map[string]any {
	t.Helper()
	var v map[string]any
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("%s: %v\n%s", path, err, b)
	}
	return v
}

func readFileOr(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return "<" + err.Error() + ">"
	}
	return string(b)
}

func setupClientNamed(t *testing.T, h http.Handler, id string) management.SetupClient {
	t.Helper()
	if rec := manageCall(t, h, http.MethodPost, "/setup/scan", ""); rec.Code != http.StatusOK && rec.Code != http.StatusAccepted {
		t.Fatalf("POST /setup/scan = %d %s", rec.Code, rec.Body)
	}
	var s management.Setup
	for i := 0; i < 200; i++ {
		rec := manageCall(t, h, http.MethodGet, "/setup", "")
		if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
			t.Fatal(err)
		}
		if !s.Scanning && s.ScannedAt != nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	i := slices.IndexFunc(s.Found.Clients, func(c management.SetupClient) bool { return c.ID == id })
	if i < 0 {
		t.Fatalf("GET /setup lists no %s: %+v", id, s.Found.Clients)
	}
	return s.Found.Clients[i]
}

func TestConnectAddsAgentToolsToClaudeCodeAndTheyTurnOffAndOnAlone(t *testing.T) {
	home := connectHome(t)
	h, cfgPath := startAgentToolsCore(t, servingCore)
	installClientTools(t, h)
	settings := filepath.Join(home, ".claude", "settings.json")
	user := filepath.Join(home, ".claude", ".claude.json")
	originalSettings := "{\n  \"permissions\": {\n    \"allow\": [\"Bash(ls)\"]\n  },\n  \"theme\": \"dark\"\n}\n"
	originalUser := "{\n  \"numStartups\": 2\n}"
	writeTestFile(t, settings, originalSettings)
	writeTestFile(t, user, originalUser)

	if c := setupClientNamed(t, h, "claude-code"); c.AgentTools != management.AgentToolsOff {
		t.Errorf("GET /setup's claude-code before connect: agent_tools %q", c.AgentTools)
	}
	if c := setupClientNamed(t, h, "opencode"); c.AgentTools != management.AgentToolsUnsupported {
		t.Errorf("GET /setup's opencode: agent_tools %q", c.AgentTools)
	}
	code, reply, body := connectCall(t, h, "connect", "claude-code")
	if code != http.StatusOK || reply.Client.AgentTools != management.AgentToolsOn || reply.AgentToolsProblem != "" {
		t.Fatalf("connect = %d %s", code, body)
	}
	wantFiles := []management.ClientConnectionFile{
		{Path: displayPath("~/.claude/settings.json"), Change: management.ClientFileChanged},
		{Path: displayPath("~/.claude/.claude.json"), Change: management.ClientFileChanged},
	}
	if !slices.Equal(reply.Files, wantFiles) {
		t.Errorf("connect files = %+v, want %+v", reply.Files, wantFiles)
	}
	abs, _ := filepath.Abs(cfgPath)
	wantServer := map[string]any{"type": "stdio", "command": agentProgram, "args": []any{"mcp", "--config", abs}}
	checkOn := func(when string) {
		t.Helper()
		u := readJSONFile(t, user)
		servers, _ := u["mcpServers"].(map[string]any)
		if got, _ := json.Marshal(servers["pluxy"]); string(got) != string(mustMarshal(wantServer)) || u["numStartups"] != float64(2) {
			t.Errorf("%s: Claude Code's user file = %v", when, u)
		}
		s := readJSONFile(t, settings)
		perms, _ := s["permissions"].(map[string]any)
		allow, _ := perms["allow"].([]any)
		want := []any{"Bash(ls)"}
		for _, tool := range agenttools.ReadOnly() {
			want = append(want, "mcp__pluxy__"+tool)
		}
		if string(mustMarshal(allow)) != string(mustMarshal(want)) {
			t.Errorf("%s: permissions.allow = %v, want %v", when, allow, want)
		}
		if b := readFileOr(settings); strings.Contains(b, "set_client_model") || !strings.Contains(b, "ANTHROPIC_BASE_URL") {
			t.Errorf("%s: settings = %s", when, b)
		}
	}
	checkOn("after connect")
	recPath := filepath.Join(filepath.Dir(cfgPath), "state", "tools", "claude-code.json")
	if b := readFileOr(recPath); !strings.Contains(b, `"agent_tools"`) || !strings.Contains(b, agentProgram) || strings.Contains(b, "sk-") {
		t.Errorf("the record = %s", b)
	}
	if c := setupClientNamed(t, h, "claude-code"); c.AgentTools != management.AgentToolsOn {
		t.Errorf("GET /setup's claude-code after connect: agent_tools %q", c.AgentTools)
	}
	connected := readFileOr(settings)

	code, off, body := agentToolsCall(t, h, "claude-code", `{"on":false}`)
	if code != http.StatusOK || off.Client.AgentTools != management.AgentToolsOff || !off.Client.ConnectedByPluxy {
		t.Fatalf("agent tools off = %d %s", code, body)
	}
	if got := readFileOr(user); got != originalUser {
		t.Errorf("the user file after agent tools off = %q, want %q", got, originalUser)
	}
	if s := readFileOr(settings); strings.Contains(s, "mcp__pluxy") || !strings.Contains(s, "ANTHROPIC_AUTH_TOKEN") || !strings.Contains(s, "Bash(ls)") {
		t.Errorf("settings after agent tools off = %s", s)
	}
	if code, again, body := agentToolsCall(t, h, "claude-code", `{"on":false}`); code != http.StatusOK || len(again.Files) != 0 {
		t.Errorf("agent tools off again = %d %s", code, body)
	}
	if code, _, body := agentToolsCall(t, h, "claude-code", `{"on":true}`); code != http.StatusOK {
		t.Fatalf("agent tools on = %d %s", code, body)
	}
	checkOn("after agent tools on")
	if got := readFileOr(settings); got != connected {
		t.Errorf("settings after off and on = %s, want them as connect wrote them:\n%s", got, connected)
	}

	if code, again, body := connectCall(t, h, "connect", "claude-code"); code != http.StatusOK || again.Client.AgentTools != management.AgentToolsOn {
		t.Errorf("connect again = %d %s", code, body)
	}
	checkOn("after connect again")
	if code, r, body := connectWith(t, h, "claude-code", `{"agent_tools":false}`); code != http.StatusOK || r.Client.AgentTools != management.AgentToolsOff {
		t.Errorf("connect with agent_tools false = %d %s", code, body)
	}
	if got := readFileOr(user); got != originalUser {
		t.Errorf("the user file after a connect without agent tools = %q", got)
	}
	if code, r, body := connectCall(t, h, "connect", "claude-code"); code != http.StatusOK || r.Client.AgentTools != management.AgentToolsOff {
		t.Errorf("a connect that does not say keeps agent tools off: %d %s", code, body)
	}
	if code, r, body := connectWith(t, h, "claude-code", `{"agent_tools":true}`); code != http.StatusOK || r.Client.AgentTools != management.AgentToolsOn {
		t.Errorf("connect with agent_tools true = %d %s", code, body)
	}
	checkOn("after connect with agent_tools true")

	code, gone, body := connectCall(t, h, "disconnect", "claude-code")
	if code != http.StatusOK || gone.Client.AgentTools != management.AgentToolsOff {
		t.Fatalf("disconnect = %d %s", code, body)
	}
	if got := readFileOr(settings); got != originalSettings {
		t.Errorf("settings after disconnect = %q, want %q", got, originalSettings)
	}
	if got := readFileOr(user); got != originalUser {
		t.Errorf("the user file after disconnect = %q, want %q", got, originalUser)
	}
	if !slices.ContainsFunc(gone.Files, func(f management.ClientConnectionFile) bool {
		return f.Path == displayPath("~/.claude/.claude.json") && f.Change == management.ClientFileRestored
	}) {
		t.Errorf("disconnect files = %+v", gone.Files)
	}
	if code, _, body := agentToolsCall(t, h, "claude-code", `{"on":true}`); code != http.StatusConflict || !strings.Contains(body, "connect it first") {
		t.Errorf("agent tools on for a tool pluxy did not connect = %d %s", code, body)
	}
	if code, _, body := agentToolsCall(t, h, "opencode", `{"on":true}`); code != http.StatusUnprocessableEntity || !strings.Contains(body, `"unsupported"`) {
		t.Errorf("agent tools on for opencode = %d %s", code, body)
	}
	if code, _, body := connectWith(t, h, "opencode", `{"agent_tools":true}`); code != http.StatusUnprocessableEntity || !strings.Contains(body, `"unsupported"`) {
		t.Errorf("connect opencode with agent tools = %d %s", code, body)
	}
	if code, _, body := agentToolsCall(t, h, "claude-code", `{}`); code != http.StatusBadRequest {
		t.Errorf("agent tools with no on = %d %s", code, body)
	}
}

func mustMarshal(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func TestConnectAddsAgentToolsToCodexAndDisconnectPutsConfigTomlBack(t *testing.T) {
	home := connectHome(t)
	h, cfgPath := startAgentToolsCore(t, codexServingCore)
	installClientTools(t, h)
	config := filepath.Join(home, ".codex", "config.toml")
	original := "# mine\nmodel = \"gpt-6-luna\"\n\n[mcp_servers.docs]\ncommand = \"/bin/docs\"\n"
	writeTestFile(t, config, original)
	code, reply, body := connectCall(t, h, "connect", "codex")
	if code != http.StatusOK || reply.Client.AgentTools != management.AgentToolsOn {
		t.Fatalf("connect = %d %s", code, body)
	}
	abs, _ := filepath.Abs(cfgPath)
	got := readFileOr(config)
	want := "[mcp_servers.pluxy]\ncommand = \"" + agentProgram + "\"\nargs = [\"mcp\", \"--config\", \"" + abs + "\"]\ndefault_tools_approval_mode = \"prompt\"\n"
	if !strings.Contains(got, want) || !strings.Contains(got, "[mcp_servers.docs]") {
		t.Errorf("config.toml after connect lacks\n%s\n%s", want, got)
	}
	for _, tool := range agenttools.Tools {
		approved := strings.Contains(got, "[mcp_servers.pluxy.tools."+tool.Name+"]\napproval_mode = \"approve\"")
		if approved != tool.ReadOnly {
			t.Errorf("config.toml approves %s: %v\n%s", tool.Name, approved, got)
		}
	}
	code, off, body := connectCall(t, h, "disconnect", "codex")
	if code != http.StatusOK || off.Client.AgentTools != management.AgentToolsOff {
		t.Fatalf("disconnect = %d %s", code, body)
	}
	if got := readFileOr(config); got != original {
		t.Errorf("config.toml after disconnect = %q, want %q", got, original)
	}
}

func TestAConnectFromAProgramGoRemovesLeavesAgentToolsOutAndSaysWhy(t *testing.T) {
	home := connectHome(t)
	h, _ := startManagementCore(t, servingCore)
	installClientTools(t, h)
	writeTestFile(t, filepath.Join(home, ".claude", "settings.json"), "{}\n")
	code, reply, body := connectCall(t, h, "connect", "claude-code")
	if code != http.StatusOK || reply.Client.AgentTools != management.AgentToolsOff || !strings.Contains(reply.AgentToolsProblem, "Go's build cache") {
		t.Fatalf("connect = %d %s", code, body)
	}
	if b := readFileOr(filepath.Join(home, ".claude", ".claude.json")); !strings.HasPrefix(b, "<") {
		t.Errorf("connect wrote Claude Code's user file: %s", b)
	}
}
