package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type t3Entry struct {
	Enabled   bool `json:"enabled"`
	Transport struct {
		Type    string   `json:"type"`
		Command string   `json:"command"`
		Args    []string `json:"args"`
	} `json:"transport"`
}

func TestAgentToolsForT3Code(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	settings := filepath.Join(home, ".t3", "userdata", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o700); err != nil {
		t.Fatal(err)
	}
	original := `{"theme":"dark","mcpServers":{"playwright":{"command":"npx","args":["@playwright/mcp@latest"]}}}`
	if err := os.WriteFile(settings, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg, _ := json.Marshal(map[string]any{"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash})
	if err := os.WriteFile(cfgPath, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(binDir, "pluxy")
	env := append(os.Environ(), testHomeEnv(home)...)
	base, _, _, err := startCoreEnv(t, env, program, "serve", "-config", cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	mg := func(want int, method, path string, body any) []byte {
		t.Helper()
		code, b := mcall(t, base, managementKey, method, path, body)
		if code != want {
			t.Fatalf("%s %s: %d, want %d: %s", method, path, code, want, b)
		}
		return b
	}
	state := func() string {
		var st struct {
			Tools []struct {
				AgentTools string `json:"agent_tools"`
			} `json:"tools"`
		}
		if err := json.Unmarshal(mg(http.StatusOK, http.MethodGet, "/setup/quota-source", nil), &st); err != nil || len(st.Tools) != 1 {
			t.Fatalf("quota source: %v %+v", err, st)
		}
		return st.Tools[0].AgentTools
	}
	entry := func() (t3Entry, bool) {
		t.Helper()
		var file struct {
			MCPServers map[string]json.RawMessage `json:"mcpServers"`
		}
		if err := json.Unmarshal([]byte(mustRead(t, settings)), &file); err != nil {
			t.Fatal(err)
		}
		raw, ok := file.MCPServers["pluxy"]
		var e t3Entry
		if ok {
			if err := json.Unmarshal(raw, &e); err != nil {
				t.Fatal(err)
			}
		}
		return e, ok
	}
	if state() != "off" {
		t.Fatalf("agent tools before: %s", state())
	}

	var conn struct {
		Change string `json:"change"`
		Tool   struct {
			Connected  bool   `json:"connected"`
			AgentTools string `json:"agent_tools"`
		} `json:"tool"`
		Problem string `json:"agent_tools_problem"`
	}
	if err := json.Unmarshal(mg(http.StatusOK, http.MethodPost, "/setup/quota-source/t3code/connect", nil), &conn); err != nil {
		t.Fatal(err)
	}
	if !conn.Tool.Connected || conn.Tool.AgentTools != "on" || conn.Problem != "" {
		t.Fatalf("connect = %+v", conn)
	}
	got, ok := entry()
	wantArgs := []string{"mcp", "--config", cfgPath, "--url", base}
	if !ok || got.Transport.Type != "stdio" || strings.TrimSuffix(got.Transport.Command, ".exe") != program || !got.Enabled || strings.Join(got.Transport.Args, "\x00") != strings.Join(wantArgs, "\x00") {
		t.Fatalf("pluxy's entry = %+v (%v), want %s %v", got, ok, program, wantArgs)
	}
	if strings.Contains(mustRead(t, filepath.Join(filepath.Dir(cfgPath), "state", "agent-tools", "t3code.json")), managementKey) {
		t.Error("the record holds the management key")
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, got.Transport.Command, got.Transport.Args...)
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH")}, testHomeEnv(home)...)
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	replies := bufio.NewScanner(stdout)
	replies.Buffer(nil, 1<<20)
	meta := `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`
	ask := func(method, params string) map[string]any {
		t.Helper()
		if _, err := io.WriteString(stdin, `{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":`+params+"}\n"); err != nil {
			t.Fatal(err)
		}
		if !replies.Scan() {
			t.Fatalf("%s: no reply: %v", method, replies.Err())
		}
		var r map[string]any
		if err := json.Unmarshal(replies.Bytes(), &r); err != nil {
			t.Fatalf("%s: %q is not JSON", method, replies.Text())
		}
		return r
	}
	tools := ask("tools/list", `{`+meta+`}`)["result"].(map[string]any)["tools"].([]any)
	if len(tools) < 8 {
		t.Errorf("the server T3 Code would start lists %d tools", len(tools))
	}
	res := ask("tools/call", `{"name":"status","arguments":{},`+meta+`}`)["result"].(map[string]any)
	if res["isError"] != false {
		t.Errorf("status through the entry's own command: %v", res)
	}
	stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Errorf("the server did not end cleanly: %v", err)
	}

	var asT3Wrote map[string]any
	if err := json.Unmarshal([]byte(mustRead(t, settings)), &asT3Wrote); err != nil {
		t.Fatal(err)
	}
	asT3Wrote["mcpServers"].(map[string]any)["pluxy"] = map[string]any{
		"enabled":   true,
		"transport": map[string]any{"type": "stdio", "command": got.Transport.Command, "args": got.Transport.Args, "env": []any{}},
	}
	asT3WroteBytes, _ := json.MarshalIndent(asT3Wrote, "", "  ")
	rewritten := string(asT3WroteBytes) + "\n"
	if err := os.WriteFile(settings, []byte(rewritten), 0o600); err != nil {
		t.Fatal(err)
	}
	if state() != "on" {
		t.Errorf("T3 Code's own form of the entry reads as %s", state())
	}
	if err := json.Unmarshal(mg(http.StatusOK, http.MethodPost, "/setup/quota-source/t3code/agent-tools", map[string]bool{"on": true}), &conn); err != nil || conn.Change != "unchanged" {
		t.Errorf("on over T3 Code's form: %+v (%v)", conn, err)
	}
	if mustRead(t, settings) != rewritten {
		t.Error("on again rewrote T3 Code's own form")
	}

	if err := json.Unmarshal(mg(http.StatusOK, http.MethodPost, "/setup/quota-source/t3code/agent-tools", map[string]bool{"on": false}), &conn); err != nil || conn.Change != "removed" || conn.Tool.AgentTools != "off" {
		t.Fatalf("off: %+v (%v)", conn, err)
	}
	if _, ok := entry(); ok || !strings.Contains(mustRead(t, settings), "playwright") {
		t.Errorf("after off:\n%s", mustRead(t, settings))
	}
	mg(http.StatusBadRequest, http.MethodPost, "/setup/quota-source/t3code/agent-tools", map[string]string{"x": "y"})

	foreign := `{"mcpServers":{"pluxy":{"command":"/usr/bin/mine","args":[]}}}`
	if err := os.WriteFile(settings, []byte(foreign), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, on := range []bool{true, false} {
		if errorCode(t, mg(http.StatusConflict, http.MethodPost, "/setup/quota-source/t3code/agent-tools", map[string]bool{"on": on})) != "conflict" {
			t.Errorf("on=%v over an entry pluxy did not add", on)
		}
	}
	if mustRead(t, settings) != foreign {
		t.Errorf("pluxy changed an entry it did not add: %s", mustRead(t, settings))
	}

	jsonc := "{\n  // T3 Code reads comments\n  \"theme\": \"dark\",\n}\n"
	if err := os.WriteFile(settings, []byte(jsonc), 0o600); err != nil {
		t.Fatal(err)
	}
	if errorCode(t, mg(http.StatusUnprocessableEntity, http.MethodPost, "/setup/quota-source/t3code/agent-tools", map[string]bool{"on": true})) != "refused" || mustRead(t, settings) != jsonc {
		t.Error("a commented settings file")
	}

	if err := os.WriteFile(settings, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	mg(http.StatusOK, http.MethodPost, "/setup/quota-source/t3code/connect", nil)
	if _, ok := entry(); ok {
		t.Fatal("a connect again added the agent tools the person had not asked for")
	}
	mg(http.StatusOK, http.MethodPost, "/setup/quota-source/t3code/connect", map[string]bool{"agent_tools": true})
	if _, ok := entry(); !ok {
		t.Fatal("connect again did not add the entry")
	}
	mg(http.StatusOK, http.MethodPost, "/setup/quota-source/t3code/disconnect", nil)
	var before, after any
	_ = json.Unmarshal([]byte(original), &before)
	if err := json.Unmarshal([]byte(mustRead(t, settings)), &after); err != nil {
		t.Fatal(err)
	}
	if string(compactJSON(t, mustMarshal(t, before))) != string(compactJSON(t, mustMarshal(t, after))) {
		t.Errorf("disconnect did not leave T3 Code's settings as they were:\n%s", mustRead(t, settings))
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(cfgPath), "state", "agent-tools", "t3code.json")); !os.IsNotExist(err) {
		t.Errorf("the record stayed: %v", err)
	}
}

func mustMarshal(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
