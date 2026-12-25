package core

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/management"
)

func recordOf(cfgPath, tool string) string {
	return readFileOr(filepath.Join(filepath.Dir(cfgPath), "state", "tools", tool+".json"))
}

func blames(problem, file string) bool {
	why, _, _ := strings.Cut(problem, ", so ")
	return strings.Contains(why, filepath.Base(file))
}

func TestAnUnreadableAgentToolsFileStopsNeitherConnectNorDisconnect(t *testing.T) {
	cutOff := func(string) string { return `{"numStartups": 3, "mcpS` }
	tooLarge := func(s string) string {
		return strings.Replace(s, "\"numStartups\": 3", "\"numStartups\": 3,\n  \"history\": \""+strings.Repeat("x", 5<<20)+"\"", 1)
	}
	for _, tc := range []struct {
		name, tool, crate, settings, agentFile string
		spoil                                  func(string) string
	}{
		{"claude-code, cut off", "claude-code", "", ".claude/settings.json", ".claude/.claude.json", cutOff},
		{"claude-code, too large", "claude-code", "", ".claude/settings.json", ".claude/.claude.json", tooLarge},
		{"pi, cut off", "pi", "pi-setup", ".pi/agent/settings.json", ".pi/agent/mcp.json", cutOff},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := connectHome(t)
			cfgPath := filepath.Join(t.TempDir(), "config.json")
			writeTestFile(t, cfgPath, servingCore)
			first := startAgentToolsCoreAt(t, cfgPath, agentProgram)
			var crates []string
			if tc.crate != "" {
				crates = []string{tc.crate}
			}
			installClientTools(t, first.Management(), crates...)
			settings, agentFile := filepath.Join(home, filepath.FromSlash(tc.settings)), filepath.Join(home, filepath.FromSlash(tc.agentFile))
			original, originalAgentFile := "{\n  \"theme\": \"dark\"\n}\n", "{\n  \"numStartups\": 3\n}\n"
			writeTestFile(t, settings, original)
			writeTestFile(t, agentFile, originalAgentFile)
			if code, r, body := connectCall(t, first.Management(), "connect", tc.tool); code != http.StatusOK || r.AgentToolsProblem != "" {
				t.Fatalf("connect = %d %s", code, body)
			}
			first.Stop()
			connected := readFileOr(agentFile)
			spoiled := tc.spoil(connected)
			writeTestFile(t, agentFile, spoiled)
			untouched := func(when string) {
				t.Helper()
				if readFileOr(agentFile) != spoiled {
					t.Fatalf("%s changed %s, which it cannot read", when, tc.agentFile)
				}
			}

			writeTestFile(t, cfgPath, strings.Replace(readFileOr(cfgPath), "127.0.0.1:8317", "127.0.0.1:8399", 1))
			h := startAgentToolsCoreAt(t, cfgPath, agentProgram).Management()
			code, again, body := connectCall(t, h, "connect", tc.tool)
			if code != http.StatusOK || !again.Client.ConnectedByPluxy || again.Client.State != management.ClientStateConfigured || again.Client.AgentTools != management.AgentToolsOn {
				t.Fatalf("connect at the new address = %d %s", code, body)
			}
			if !blames(again.AgentToolsProblem, agentFile) || !strings.Contains(again.AgentToolsProblem, "stay in ") || !strings.Contains(again.AgentToolsProblem, "connect again") {
				t.Errorf("connect at the new address says %q", again.AgentToolsProblem)
			}
			untouched("the connect")

			code, off, body := connectCall(t, h, "disconnect", tc.tool)
			if code != http.StatusOK || !off.KeyRemoved || off.Client.ConnectedByPluxy || off.Client.State == management.ClientStateConfigured || off.Client.AgentTools != management.AgentToolsOn {
				t.Fatalf("disconnect = %d %s", code, body)
			}
			if p := off.AgentToolsProblem; !blames(p, agentFile) || !strings.Contains(p, "pluxy tool agent-tools "+tc.tool+" off") || !strings.Contains(p, `the MCP server "pluxy" out by hand`) {
				t.Errorf("disconnect says %q", p)
			}
			untouched("the disconnect")
			if got := readFileOr(settings); strings.Contains(got, "127.0.0.1") || !strings.Contains(got, `"theme": "dark"`) {
				t.Errorf("settings after the disconnect = %s", got)
			}
			if keys := clientKeys(t, h); len(keys) != 1 {
				t.Errorf("client keys after the disconnect = %+v", keys)
			}
			if rec := recordOf(cfgPath, tc.tool); !strings.Contains(rec, `"agent_tools_only": true`) || strings.Contains(rec, "key_id") {
				t.Errorf("the record after the disconnect = %s", rec)
			}
			if code, _, body := connectCall(t, h, "disconnect", tc.tool); code != http.StatusUnprocessableEntity || !strings.Contains(body, "out by hand") {
				t.Errorf("disconnect again = %d %s", code, body)
			}
			untouched("the second disconnect")

			writeTestFile(t, agentFile, connected)
			if code, r, body := agentToolsCall(t, h, tc.tool, `{"on":false}`); code != http.StatusOK || r.Client.AgentTools != management.AgentToolsOff {
				t.Fatalf("agent tools off with the file readable again = %d %s", code, body)
			}
			if got := readFileOr(agentFile); got != originalAgentFile {
				t.Errorf("%s in the end = %q, want %q", tc.agentFile, got, originalAgentFile)
			}
			if got := readFileOr(settings); got != original {
				t.Errorf("%s in the end = %q, want %q", tc.settings, got, original)
			}
			if rec := recordOf(cfgPath, tc.tool); !strings.HasPrefix(rec, "<") {
				t.Errorf("the record in the end = %s", rec)
			}
		})
	}
}

func TestConnectWithoutAgentToolsSaysWhenTheyStay(t *testing.T) {
	home := connectHome(t)
	h, cfgPath := startAgentToolsCore(t, servingCore)
	installClientTools(t, h)
	user := filepath.Join(home, ".claude", ".claude.json")
	if code, _, body := connectCall(t, h, "connect", "claude-code"); code != http.StatusOK {
		t.Fatalf("connect = %d %s", code, body)
	}
	connected := readFileOr(user)
	writeTestFile(t, user, "{")
	code, r, body := connectWith(t, h, "claude-code", `{"agent_tools":false}`)
	if code != http.StatusOK || r.Client.AgentTools != management.AgentToolsOn || !strings.Contains(r.AgentToolsProblem, "out by hand") {
		t.Fatalf("connect without agent tools = %d %s", code, body)
	}
	writeTestFile(t, user, connected)
	code, r, body = connectWith(t, h, "claude-code", `{"agent_tools":false}`)
	if code != http.StatusOK || r.Client.AgentTools != management.AgentToolsOff || r.AgentToolsProblem != "" {
		t.Fatalf("connect without agent tools, the file readable = %d %s", code, body)
	}
	if _, err := os.Stat(user); !os.IsNotExist(err) {
		t.Errorf("the user file connect made is still there: %v", err)
	}
	if rec := recordOf(cfgPath, "claude-code"); strings.Contains(rec, "agent_tools") {
		t.Errorf("the record = %s", rec)
	}
}
