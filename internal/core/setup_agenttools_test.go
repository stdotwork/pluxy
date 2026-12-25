package core

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/agenttools"
	"github.com/stdotwork/pluxy/management"
)

var agentProgram = programAt("/opt/pluxy/bin/pluxy")

func programAt(slashPath string) string {
	if runtime.GOOS == "windows" {
		return "C:" + slashPath
	}
	return slashPath
}

func tomlString(s string) string {
	if strings.Contains(s, `\`) && !strings.Contains(s, "'") {
		return "'" + s + "'"
	}
	return string(mustMarshal(s))
}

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

const twoAddonsReadTwice = 2 * 2 * inspectTimeout

func finishedScan(t *testing.T, read func() management.Setup) management.Setup {
	t.Helper()
	for deadline := time.Now().Add(twoAddonsReadTwice); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if s := read(); !s.Scanning && s.ScannedAt != nil {
			return s
		}
	}
	t.Fatalf("the scan did not end in %s", twoAddonsReadTwice)
	return management.Setup{}
}

func setupClientNamed(t *testing.T, h http.Handler, id string) management.SetupClient {
	t.Helper()
	if rec := manageCall(t, h, http.MethodPost, "/setup/scan", ""); rec.Code != http.StatusOK && rec.Code != http.StatusAccepted {
		t.Fatalf("POST /setup/scan = %d %s", rec.Code, rec.Body)
	}
	s := finishedScan(t, func() (s management.Setup) {
		if err := json.Unmarshal(manageCall(t, h, http.MethodGet, "/setup", "").Body.Bytes(), &s); err != nil {
			t.Fatal(err)
		}
		return s
	})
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
	if c := setupClientNamed(t, h, "aider"); c.AgentTools != management.AgentToolsUnsupported {
		t.Errorf("GET /setup's aider: agent_tools %q", c.AgentTools)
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
	if code, _, body := agentToolsCall(t, h, "aider", `{"on":true}`); code != http.StatusUnprocessableEntity || !strings.Contains(body, `"unsupported"`) {
		t.Errorf("agent tools on for aider = %d %s", code, body)
	}
	if code, _, body := connectWith(t, h, "aider", `{"agent_tools":true}`); code != http.StatusUnprocessableEntity || !strings.Contains(body, `"unsupported"`) {
		t.Errorf("connect aider with agent tools = %d %s", code, body)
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
	want := "[mcp_servers.pluxy]\ncommand = " + tomlString(agentProgram) + "\nargs = [\"mcp\", \"--config\", " + tomlString(abs) + "]\ndefault_tools_approval_mode = \"prompt\"\n"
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

func TestConnectAddsAgentToolsToOpenCodeKiloPiAndGeminiCLIAndDisconnectPutsTheFilesBack(t *testing.T) {
	cases := []struct {
		id, crate, file, original string
		want                      []string
		wantNot                   []string
		rules                     string
	}{
		{
			id: "opencode", crate: "opencode", file: ".config/opencode/opencode.json",
			original: "{\n  // mine\n  \"theme\": \"dark\",\n  \"permission\": {\n    \"bash\": \"ask\"\n  }\n}\n",
			want: []string{
				`"mcp": {`, `"type": "local"`, `"` + agentProgram + `", "mcp", "--config"`, `"pluxy_*": "ask"`, `"pluxy_status": "allow"`, `"pluxy_recent_requests": "allow"`, `"bash": "ask"`,
			},
			wantNot: []string{`"pluxy_set_client_model"`},
		},
		{
			id: "kilo", crate: "kilo-setup", file: ".config/kilo/kilo.json",
			original: "{\n  \"theme\": \"dark\"\n}\n",
			want: []string{
				`"mcp": {`, `"type": "local"`, `"` + agentProgram + `", "mcp", "--config"`, `"pluxy_*": "ask"`, `"pluxy_status": "allow"`, `"pluxy_recent_requests": "allow"`,
			},
			wantNot: []string{`"pluxy_set_client_model"`},
		},
		{
			id: "pi", crate: "pi-setup", file: ".pi/agent/mcp.json",
			want:    []string{`"mcpServers"`, `"command": "` + agentProgram + `"`, `"exposure": "direct"`},
			wantNot: []string{"set_client_model"},
		},
		{
			id: "gemini-cli", crate: "gemini-setup", file: ".gemini/settings.json",
			original: "{\n  \"theme\": \"dark\",\n  \"tools\": {\n    \"allowed\": [\"read_file\"]\n  }\n}\n",
			want: []string{
				`"mcpServers"`, `"command": "` + agentProgram + `"`, `"read_file"`,
			},
			wantNot: []string{"set_client_model", `"trust"`, "mcp_pluxy"},
			rules:   ".gemini/policies/pluxy-agent-tools.toml",
		},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			home := connectHome(t)
			h, _ := startAgentToolsCore(t, servingCore)
			installClientTools(t, h, tc.crate)
			path := filepath.Join(home, filepath.FromSlash(tc.file))
			if tc.original != "" {
				writeTestFile(t, path, tc.original)
			}
			if c := setupClientNamed(t, h, tc.id); c.AgentTools != management.AgentToolsOff {
				t.Errorf("GET /setup's %s before connect: agent_tools %q", tc.id, c.AgentTools)
			}
			code, reply, body := connectCall(t, h, "connect", tc.id)
			if code != http.StatusOK || reply.Client.AgentTools != management.AgentToolsOn || reply.AgentToolsProblem != "" {
				t.Fatalf("connect = %d %s", code, body)
			}
			got := readFileOr(path)
			for _, s := range tc.want {
				if !strings.Contains(got, s) {
					t.Errorf("%s after connect lacks %s:\n%s", tc.file, s, got)
				}
			}
			for _, s := range tc.wantNot {
				if strings.Contains(got, s) {
					t.Errorf("%s after connect has %s:\n%s", tc.file, s, got)
				}
			}
			if tc.rules != "" {
				policy := readFileOr(filepath.Join(home, filepath.FromSlash(tc.rules)))
				for _, tool := range agenttools.Tools {
					allowed := strings.Contains(policy, "mcpName = \"pluxy\"\ntoolName = \""+tool.Name+"\"\ndecision = \"allow\"")
					if allowed != tool.ReadOnly {
						t.Errorf("%s allows %s: %v\n%s", tc.rules, tool.Name, allowed, policy)
					}
				}
			}
			if tc.id == "opencode" && !strings.Contains(got, "// mine") {
				t.Errorf("%s lost the person's comment:\n%s", tc.file, got)
			}

			code, off, body := agentToolsCall(t, h, tc.id, `{"on":false}`)
			if code != http.StatusOK || off.Client.AgentTools != management.AgentToolsOff || !off.Client.ConnectedByPluxy {
				t.Fatalf("agent tools off = %d %s", code, body)
			}
			if s := readFileOr(path); strings.Contains(s, "pluxy_status") || strings.Contains(s, "mcp_pluxy") || strings.Contains(s, agentProgram) {
				t.Errorf("%s after agent tools off:\n%s", tc.file, s)
			}
			if tc.rules != "" {
				if got := readFileOr(filepath.Join(home, filepath.FromSlash(tc.rules))); !strings.HasPrefix(got, "<") {
					t.Errorf("%s after agent tools off:\n%s", tc.rules, got)
				}
			}
			if code, _, body := agentToolsCall(t, h, tc.id, `{"on":true}`); code != http.StatusOK {
				t.Fatalf("agent tools on = %d %s", code, body)
			}
			if again := readFileOr(path); !strings.Contains(again, agentProgram) {
				t.Errorf("%s after agent tools on:\n%s", tc.file, again)
			}

			code, gone, body := connectCall(t, h, "disconnect", tc.id)
			if code != http.StatusOK || gone.Client.AgentTools != management.AgentToolsOff {
				t.Fatalf("disconnect = %d %s", code, body)
			}
			if tc.original != "" {
				if got := readFileOr(path); got != tc.original {
					t.Errorf("%s after disconnect = %q, want %q", tc.file, got, tc.original)
				}
			} else if got := readFileOr(path); !strings.HasPrefix(got, "<") {
				t.Errorf("%s after disconnect is still there:\n%s", tc.file, got)
			}
			if tc.rules != "" {
				if _, err := os.Stat(filepath.Dir(filepath.Join(home, filepath.FromSlash(tc.rules)))); !os.IsNotExist(err) {
					t.Errorf("the policies folder is still there after disconnect: %v", err)
				}
			}
		})
	}
}

func startAgentToolsCoreAt(t *testing.T, path, program string) *Core {
	t.Helper()
	c, err := Start(Options{ConfigPath: path, SafeMode: true, Program: program})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	return c
}

func waitForFile(t *testing.T, logs *logLines, path, want string) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for !strings.Contains(readFileOr(path), want) {
		if time.Now().After(deadline) {
			t.Fatalf("%s never held %q:\n%s\nthe log:\n%s", path, want, readFileOr(path), logs)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestAgentToolsFollowTheProgramCoreRunsFromAndLeaveAMatchingEntryAlone(t *testing.T) {
	home := connectHome(t)
	path := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, path, codexServingCore)
	old, moved := programAt("/opt/pluxy/versions/1.0.0/pluxy"), programAt("/opt/pluxy/versions/1.1.0/pluxy")
	user := filepath.Join(home, ".claude", ".claude.json")
	settings := filepath.Join(home, ".claude", "settings.json")
	codex := filepath.Join(home, ".codex", "config.toml")

	first := startAgentToolsCoreAt(t, path, old)
	installClientTools(t, first.Management())
	for _, tool := range []string{"claude-code", "codex"} {
		if code, r, body := connectCall(t, first.Management(), "connect", tool); code != http.StatusOK || r.Client.AgentTools != management.AgentToolsOn {
			t.Fatalf("connect %s = %d %s", tool, code, body)
		}
	}
	first.Stop()
	if !strings.Contains(readFileOr(user), old) || !strings.Contains(readFileOr(codex), old) {
		t.Fatalf("connect did not name %s:\n%s\n%s", old, readFileOr(user), readFileOr(codex))
	}
	logs := captureLog(t)

	second := startAgentToolsCoreAt(t, path, moved)
	waitForFile(t, logs, user, moved)
	waitForFile(t, logs, codex, moved)
	for _, f := range []string{user, codex} {
		if got := readFileOr(f); strings.Contains(got, old) {
			t.Errorf("%s still names %s:\n%s", f, old, got)
		}
	}
	if got := readFileOr(settings); strings.Count(got, "mcp__pluxy__status") != 1 {
		t.Errorf("settings lists the status tool again:\n%s", got)
	}
	rec := readFileOr(filepath.Join(filepath.Dir(path), "state", "tools", "claude-code.json"))
	if !strings.Contains(rec, moved) || strings.Contains(rec, old) {
		t.Errorf("the record = %s", rec)
	}
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(logs.String(), "migrate: pluxy's agent tools in Codex now start "+moved) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	for _, name := range []string{"Claude Code", "Codex"} {
		if want := "migrate: pluxy's agent tools in " + name + " now start " + moved; !strings.Contains(logs.String(), want) {
			t.Errorf("the log lacks %q:\n%s", want, logs.String())
		}
	}
	if code, off, body := agentToolsCall(t, second.Management(), "claude-code", `{"on":false}`); code != http.StatusOK || off.Client.AgentTools != management.AgentToolsOff {
		t.Fatalf("agent tools off after the move = %d %s", code, body)
	}
	if _, err := os.Lstat(user); !os.IsNotExist(err) {
		t.Errorf("expected the user file created by Connect to be removed after agent tools were turned off, got %v", err)
	}
	if code, _, body := agentToolsCall(t, second.Management(), "claude-code", `{"on":true}`); code != http.StatusOK {
		t.Fatalf("agent tools on after the move = %d %s", code, body)
	}
	second.Stop()

	third := startAgentToolsCoreAt(t, path, moved)
	files := []string{user, settings, codex, filepath.Join(filepath.Dir(path), "state", "tools", "claude-code.json"), filepath.Join(filepath.Dir(path), "state", "tools", "codex.json")}
	before := make([]os.FileInfo, len(files))
	for i, f := range files {
		info, err := os.Stat(f)
		if err != nil {
			t.Fatal(err)
		}
		before[i] = info
	}
	mark := len(logs.String())
	third.followAgentTools(context.Background())
	if got := logs.String()[mark:]; strings.Contains(got, "migrate:") {
		t.Errorf("a core already naming its own program logged %q", got)
	}
	for i, f := range files {
		info, err := os.Stat(f)
		if err != nil || !info.ModTime().Equal(before[i].ModTime()) || info.Size() != before[i].Size() {
			t.Errorf("%s changed when the entry already matched: %v %v", f, info, err)
		}
	}
}

func TestAgentToolsFollowSaysWhyWhenTheAddonIsGone(t *testing.T) {
	home := connectHome(t)
	path := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, path, servingCore)
	user := filepath.Join(home, ".claude", ".claude.json")
	first := startAgentToolsCoreAt(t, path, programAt("/opt/pluxy/versions/1.0.0/pluxy"))
	installClientTools(t, first.Management())
	if code, _, body := connectCall(t, first.Management(), "connect", "claude-code"); code != http.StatusOK {
		t.Fatalf("connect = %d %s", code, body)
	}
	first.removeAddon("claude-code")
	first.Stop()
	logs := captureLog(t)
	second := startAgentToolsCoreAt(t, path, programAt("/opt/pluxy/versions/1.1.0/pluxy"))
	deadline := time.Now().Add(30 * time.Second)
	for !strings.Contains(logs.String(), "agent tools in claude-code keep naming") && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	second.Stop()
	if got := logs.String(); !strings.Contains(got, "migrate: pluxy's agent tools in claude-code keep naming the pluxy program they were added with") {
		t.Errorf("the log = %s", got)
	}
	if got := readFileOr(user); !strings.Contains(got, "versions/1.0.0") {
		t.Errorf("the user file changed:\n%s", got)
	}
}

func TestAgentToolsOfAPortZeroCoreFollowOnceItsAddressIsKnown(t *testing.T) {
	home := connectHome(t)
	path := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, path, strings.Replace(servingCore, `"listen":"127.0.0.1:8317"`, `"listen":"127.0.0.1:0"`, 1))
	user := filepath.Join(home, ".claude", ".claude.json")
	first := startAgentToolsCoreAt(t, path, programAt("/opt/pluxy/versions/1.0.0/pluxy"))
	first.SetListenAddr("127.0.0.1:41999")
	installClientTools(t, first.Management())
	if code, _, body := connectCall(t, first.Management(), "connect", "claude-code"); code != http.StatusOK {
		t.Fatalf("connect = %d %s", code, body)
	}
	first.Stop()
	if got := readFileOr(user); !strings.Contains(got, "http://127.0.0.1:41999") {
		t.Fatalf("connect did not name core's address:\n%s", got)
	}

	logs := captureLog(t)
	second := startAgentToolsCoreAt(t, path, programAt("/opt/pluxy/versions/1.1.0/pluxy"))
	time.Sleep(500 * time.Millisecond)
	if got := readFileOr(user); !strings.Contains(got, "versions/1.0.0") {
		t.Errorf("the entry moved before core knew its address:\n%s", got)
	}
	second.SetListenAddr("127.0.0.1:42000")
	waitForFile(t, logs, user, "http://127.0.0.1:42000")
	if got := readFileOr(user); !strings.Contains(got, "versions/1.1.0") || strings.Contains(got, "41999") {
		t.Errorf("the entry after the address was known:\n%s", got)
	}
}

func TestClaudeCodesUserFileMayBeLarge(t *testing.T) {
	home := connectHome(t)
	h, _ := startAgentToolsCore(t, servingCore)
	installClientTools(t, h)
	user := filepath.Join(home, ".claude", ".claude.json")
	grow := func(s string) string {
		return strings.Replace(s, "\"numStartups\": 3", "\"numStartups\": 3,\n  \"more\": \""+strings.Repeat("y", 1<<20)+"\"", 1)
	}
	original := "{\n  \"numStartups\": 3,\n  \"history\": \"" + strings.Repeat("x", 2<<20) + "\"\n}\n"
	writeTestFile(t, user, original)
	for _, when := range []string{"at first", "again"} {
		if code, r, body := connectCall(t, h, "connect", "claude-code"); code != http.StatusOK || r.AgentToolsProblem != "" || r.Client.AgentTools != management.AgentToolsOn {
			t.Fatalf("connect %s = %d %.400s", when, code, body)
		}
	}
	if got := readFileOr(user); !strings.Contains(got, `"pluxy"`) {
		t.Fatalf("connect did not add the server to a file of %d bytes", len(got))
	}
	if code, r, body := connectCall(t, h, "disconnect", "claude-code"); code != http.StatusOK || r.AgentToolsProblem != "" {
		t.Fatalf("disconnect = %d %.400s", code, body)
	}
	if got := readFileOr(user); got != original {
		t.Fatalf("the file after the disconnect has %d bytes, want the %d it had", len(got), len(original))
	}

	if code, _, body := connectCall(t, h, "connect", "claude-code"); code != http.StatusOK {
		t.Fatalf("connect = %d %.400s", code, body)
	}
	writeTestFile(t, user, grow(readFileOr(user)))
	if code, r, body := connectCall(t, h, "disconnect", "claude-code"); code != http.StatusOK || r.AgentToolsProblem != "" {
		t.Fatalf("disconnect after it grew = %d %.400s", code, body)
	}
	if got := readFileOr(user); got != grow(original) {
		t.Fatalf("the file that grew has %d bytes after the disconnect, want %d", len(got), len(grow(original)))
	}
}
