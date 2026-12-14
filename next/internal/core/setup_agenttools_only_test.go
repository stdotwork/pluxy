package core

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/events"
	"github.com/stdotwork/pluxy/next/management"
)

func startAgentToolsEventsCore(t *testing.T) (*Core, http.Handler, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, path, servingCore)
	c, err := Start(Options{ConfigPath: path, SafeMode: true, Program: agentProgram})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	return c, c.Management(), path
}

func nextClientChanged(t *testing.T, sub *events.Subscription, when string) management.ClientChanged {
	t.Helper()
	select {
	case ev, ok := <-sub.Events():
		if !ok {
			t.Fatalf("%s: the event stream closed", when)
		}
		if ev.Type != management.EventClientChanged {
			t.Fatalf("%s: event %q, want client.changed", when, ev.Type)
		}
		var c management.ClientChanged
		if err := json.Unmarshal(ev.Data, &c); err != nil {
			t.Fatal(err)
		}
		return c
	case <-time.After(10 * time.Second):
		t.Fatalf("%s: no client.changed event", when)
	}
	return management.ClientChanged{}
}

func noClientChanged(t *testing.T, sub *events.Subscription, when string) {
	t.Helper()
	select {
	case ev := <-sub.Events():
		t.Errorf("%s: an event %s %s, want none", when, ev.Type, ev.Data)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestConnectDisconnectAndAgentToolsPublishClientChanged(t *testing.T) {
	home := connectHome(t)
	c, h, _ := startAgentToolsEventsCore(t)
	installClientTools(t, h)
	writeTestFile(t, filepath.Join(home, ".claude", "settings.json"), "{}\n")
	sub := c.Events().Subscribe([]string{management.EventClientChanged}, "")
	defer sub.Close()

	if code, _, body := connectCall(t, h, "connect", "claude-code"); code != http.StatusOK {
		t.Fatalf("connect = %d %s", code, body)
	}
	want := management.ClientChanged{ID: "claude-code", Name: "Claude Code", State: stateConfigured, ConnectedByPluxy: true, AgentTools: management.AgentToolsOn}
	if got := nextClientChanged(t, sub, "connect"); got != want {
		t.Errorf("connect: %+v, want %+v", got, want)
	}
	if code, _, body := agentToolsCall(t, h, "claude-code", `{"on":false}`); code != http.StatusOK {
		t.Fatalf("agent tools off = %d %s", code, body)
	}
	want.AgentTools = management.AgentToolsOff
	if got := nextClientChanged(t, sub, "agent tools off"); got != want {
		t.Errorf("agent tools off: %+v, want %+v", got, want)
	}
	if code, _, body := agentToolsCall(t, h, "claude-code", `{"on":true}`); code != http.StatusOK {
		t.Fatalf("agent tools on = %d %s", code, body)
	}
	want.AgentTools = management.AgentToolsOn
	if got := nextClientChanged(t, sub, "agent tools on"); got != want {
		t.Errorf("agent tools on: %+v, want %+v", got, want)
	}
	if code, _, body := connectCall(t, h, "disconnect", "claude-code"); code != http.StatusOK {
		t.Fatalf("disconnect = %d %s", code, body)
	}
	if got := nextClientChanged(t, sub, "disconnect"); got.ID != "claude-code" || got.ConnectedByPluxy || got.AgentTools != management.AgentToolsOff || got.State == stateConfigured {
		t.Errorf("disconnect: %+v", got)
	}
	if code, _, _ := agentToolsCall(t, h, "claude-code", `{"on":false}`); code != http.StatusConflict {
		t.Errorf("agent tools off for a tool pluxy did not connect = %d", code)
	}
	noClientChanged(t, sub, "a refused change")
}

func TestAgentToolsTurnOnAndOffForAToolTheDesktopAppConnected(t *testing.T) {
	home := connectHome(t)
	c, h, cfgPath := startAgentToolsEventsCore(t)
	installClientTools(t, h)
	settings := filepath.Join(home, ".claude", "settings.json")
	user := filepath.Join(home, ".claude", ".claude.json")
	byTheApp := `{"env": {"ANTHROPIC_BASE_URL": "` + connectURL + `", "ANTHROPIC_AUTH_TOKEN": "sk-from-the-app", "CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY": "1", "CLAUDE_CODE_AUTO_MODE_SERVER": "0"}}` + "\n"
	originalUser := "{\n  \"numStartups\": 2\n}"
	writeTestFile(t, settings, byTheApp)
	writeTestFile(t, user, originalUser)
	sub := c.Events().Subscribe([]string{management.EventClientChanged}, "")
	defer sub.Close()

	if got := setupClientNamed(t, h, "claude-code"); got.State != stateConfigured || got.ConnectedByPluxy || got.AgentTools != management.AgentToolsOff {
		t.Fatalf("GET /setup before: %+v", got)
	}
	code, on, body := agentToolsCall(t, h, "claude-code", `{"on":true}`)
	if code != http.StatusOK || on.Client.AgentTools != management.AgentToolsOn || on.Client.ConnectedByPluxy || on.Client.State != stateConfigured {
		t.Fatalf("agent tools on = %d %s", code, body)
	}
	if got := nextClientChanged(t, sub, "agent tools on"); got.AgentTools != management.AgentToolsOn || got.ConnectedByPluxy {
		t.Errorf("agent tools on: %+v", got)
	}
	u := readJSONFile(t, user)
	servers, _ := u["mcpServers"].(map[string]any)
	if pluxy, _ := servers["pluxy"].(map[string]any); pluxy["command"] != agentProgram {
		t.Errorf("Claude Code's user file after agent tools on = %v", u)
	}
	withTools := readFileOr(settings)
	if !strings.Contains(withTools, "mcp__pluxy__") || !strings.Contains(withTools, "sk-from-the-app") {
		t.Errorf("settings after agent tools on = %s", withTools)
	}
	recPath := filepath.Join(filepath.Dir(cfgPath), "state", "tools", "claude-code.json")
	if b := readFileOr(recPath); !strings.Contains(b, `"agent_tools_only": true`) || strings.Contains(b, "key_id") || strings.Contains(b, "sk-") {
		t.Errorf("the record = %s", b)
	}
	if got := setupClientNamed(t, h, "claude-code"); got.ConnectedByPluxy || got.AgentTools != management.AgentToolsOn {
		t.Errorf("GET /setup after agent tools on: %+v", got)
	}
	if code, again, body := agentToolsCall(t, h, "claude-code", `{"on":true}`); code != http.StatusOK || len(again.Files) != 0 {
		t.Errorf("agent tools on again = %d %s", code, body)
	}
	nextClientChanged(t, sub, "agent tools on again")

	code, off, body := agentToolsCall(t, h, "claude-code", `{"on":false}`)
	if code != http.StatusOK || off.Client.AgentTools != management.AgentToolsOff || off.Client.ConnectedByPluxy {
		t.Fatalf("agent tools off = %d %s", code, body)
	}
	if got := nextClientChanged(t, sub, "agent tools off"); got.AgentTools != management.AgentToolsOff {
		t.Errorf("agent tools off: %+v", got)
	}
	if got := readFileOr(settings); got != byTheApp {
		t.Errorf("settings after agent tools off = %q, want them as the app wrote them, %q", got, byTheApp)
	}
	if got := readFileOr(user); got != originalUser {
		t.Errorf("the user file after agent tools off = %q, want %q", got, originalUser)
	}
	if b := readFileOr(recPath); !strings.HasPrefix(b, "<") {
		t.Errorf("the record stays after agent tools off: %s", b)
	}

	if code, _, body := agentToolsCall(t, h, "claude-code", `{"on":true}`); code != http.StatusOK {
		t.Fatalf("agent tools on before disconnect = %d %s", code, body)
	}
	nextClientChanged(t, sub, "agent tools on before disconnect")
	code, gone, body := connectCall(t, h, "disconnect", "claude-code")
	if code != http.StatusOK || gone.Client.AgentTools != management.AgentToolsOff || gone.Client.State != stateConfigured || gone.Client.ConnectedByPluxy || len(gone.Files) == 0 {
		t.Fatalf("disconnect = %d %s", code, body)
	}
	nextClientChanged(t, sub, "disconnect")
	if got := readFileOr(settings); got != byTheApp {
		t.Errorf("settings after disconnect = %q, want them as the app wrote them, %q", got, byTheApp)
	}
	if got := readFileOr(user); got != originalUser {
		t.Errorf("the user file after disconnect = %q", got)
	}
	if code, _, body := connectCall(t, h, "disconnect", "claude-code"); code != http.StatusConflict || !strings.Contains(body, "nothing to undo") {
		t.Errorf("disconnect again = %d %s", code, body)
	}

	if code, _, body := agentToolsCall(t, h, "claude-code", `{"on":true}`); code != http.StatusOK {
		t.Fatalf("agent tools on before a connect = %d %s", code, body)
	}
	nextClientChanged(t, sub, "agent tools on before a connect")
	code, connected, body := connectCall(t, h, "connect", "claude-code")
	if code != http.StatusOK || !connected.Client.ConnectedByPluxy || connected.Client.AgentTools != management.AgentToolsOn {
		t.Fatalf("connect over agent tools alone = %d %s", code, body)
	}
	if b := readFileOr(recPath); strings.Contains(b, "agent_tools_only") || !strings.Contains(b, "key_id") {
		t.Errorf("the record after connect = %s", b)
	}
	if code, _, body := connectCall(t, h, "disconnect", "claude-code"); code != http.StatusOK {
		t.Fatalf("disconnect after connect = %d %s", code, body)
	}
	if got := readFileOr(user); got != originalUser {
		t.Errorf("the user file after connect and disconnect = %q", got)
	}
	if got := readFileOr(settings); strings.Contains(got, "mcp__pluxy") {
		t.Errorf("settings after connect and disconnect = %s", got)
	}
}

func TestAgentToolsStayOffForAToolThatDoesNotPointAtThisPluxy(t *testing.T) {
	home := connectHome(t)
	_, h, cfgPath := startAgentToolsEventsCore(t)
	installClientTools(t, h)
	elsewhere := `{"env": {"ANTHROPIC_BASE_URL": "http://127.0.0.1:9999", "ANTHROPIC_AUTH_TOKEN": "sk-other", "CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY": "1", "CLAUDE_CODE_AUTO_MODE_SERVER": "0"}}` + "\n"
	settings := filepath.Join(home, ".claude", "settings.json")
	writeTestFile(t, settings, elsewhere)
	if code, _, body := agentToolsCall(t, h, "claude-code", `{"on":true}`); code != http.StatusConflict || !strings.Contains(body, "do not point at this pluxy") {
		t.Errorf("agent tools on for a tool pointing elsewhere = %d %s", code, body)
	}
	if got := readFileOr(settings); got != elsewhere {
		t.Errorf("settings = %q", got)
	}
	if b := readFileOr(filepath.Join(home, ".claude", ".claude.json")); !strings.HasPrefix(b, "<") {
		t.Errorf("Claude Code's user file was written: %s", b)
	}
	if b := readFileOr(filepath.Join(filepath.Dir(cfgPath), "state", "tools", "claude-code.json")); !strings.HasPrefix(b, "<") {
		t.Errorf("a record was kept: %s", b)
	}
}
