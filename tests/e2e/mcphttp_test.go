package e2e

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type mcpHTTPReply struct {
	status int
	header http.Header
	body   string
	rpc    struct {
		ID     json.RawMessage `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
}

func mcpPost(t *testing.T, method, url, key, body string, headers map[string]string) mcpHTTPReply {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	out := mcpHTTPReply{status: resp.StatusCode, header: resp.Header, body: string(b)}
	if len(b) > 0 {
		if err := json.Unmarshal(b, &out.rpc); err != nil {
			t.Fatalf("%s %s: the reply is not JSON: %s", method, url, b)
		}
	}
	return out
}

func (r mcpHTTPReply) tool(t *testing.T) (string, bool) {
	t.Helper()
	var res struct {
		Content []struct{ Text string } `json:"content"`
		IsError bool                    `json:"isError"`
	}
	if r.status != http.StatusOK || r.rpc.Error != nil || json.Unmarshal(r.rpc.Result, &res) != nil || len(res.Content) != 1 {
		t.Fatalf("not a tool result: %d %s", r.status, r.body)
	}
	return res.Content[0].Text, res.IsError
}

func TestMCPOverHTTPWithAnAgentKey(t *testing.T) {
	t.Parallel()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/models" {
			io.WriteString(w, `{"object":"list","data":[{"id":"m-agent","object":"model"}]}`)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		io.WriteString(w, `{"error":{"message":"the upstream broke","type":"server_error"}}`)
	}))
	t.Cleanup(up.Close)
	base, cfgPath, _ := runCoreArgs(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id":         "upstream-1",
				"settings":   map[string]any{"base_url": up.URL + "/v1"},
				"credential": map[string]any{"kind": "api_key", "api_key": upstreamKey},
			}},
		},
	})
	env := []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}
	made := runCLI(t, env, "key", "agent", "add", "--label", "e2e agent")
	agentKey := strings.TrimSpace(made.stdout)
	if made.code != 0 || !strings.HasPrefix(agentKey, "pa-") || len(agentKey) != len("pa-")+26 || !strings.Contains(made.stderr, base+"/mcp") {
		t.Fatalf("pluxy key agent add: %s", made)
	}
	if listed := runCLI(t, env, "key", "agent", "list"); listed.code != 0 || !strings.Contains(listed.stdout, "e2e agent") || strings.Contains(listed.stdout, agentKey) {
		t.Errorf("pluxy key agent list: %s", listed)
	}
	endpoint := base + "/mcp"
	history, err := filepath.Glob(filepath.Join(filepath.Dir(cfgPath), "state", "config-history", "*"))
	if err != nil || len(history) < 2 {
		t.Fatalf("config history files: %v %v", history, err)
	}
	var whys []string
	for _, f := range history {
		b, err := os.ReadFile(f)
		var kept struct {
			Why     string `json:"why"`
			Content string `json:"content"`
		}
		if err != nil || json.Unmarshal(b, &kept) != nil || kept.Content == "" || strings.Contains(string(b), agentKey) || strings.Contains(kept.Content, "agent_keys") {
			t.Errorf("config history %s holds the agent key (%v): %s", f, err, b)
		}
		whys = append(whys, kept.Why)
	}
	if !slices.Contains(whys, "added an agent key") {
		t.Errorf("config history says %q", whys)
	}

	init := mcpPost(t, http.MethodPost, endpoint, agentKey, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"e2e","version":"0"}}}`, nil)
	if init.status != http.StatusOK || init.header.Get("Content-Type") != "application/json" || init.header.Get("Mcp-Session-Id") != "" || !strings.Contains(string(init.rpc.Result), `"protocolVersion":"2025-06-18"`) {
		t.Fatalf("initialize: %d %v %s", init.status, init.header, init.body)
	}
	legacy := map[string]string{"MCP-Protocol-Version": "2025-06-18"}
	if note := mcpPost(t, http.MethodPost, endpoint, agentKey, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, legacy); note.status != http.StatusAccepted || note.body != "" {
		t.Errorf("notifications/initialized: %d %q", note.status, note.body)
	}
	list := mcpPost(t, http.MethodPost, endpoint, agentKey, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, legacy)
	if list.status != http.StatusOK || strings.Contains(list.body, "set_client_model") || strings.Contains(list.body, `"name":"clients"`) || strings.Contains(list.body, "include_bodies") || !strings.Contains(list.body, `"name":"status"`) {
		t.Errorf("tools/list: %d %s", list.status, list.body)
	}
	if text, failed := mcpPost(t, http.MethodPost, endpoint, agentKey, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"status","arguments":{}}}`, legacy).tool(t); failed || !strings.Contains(text, `"providers"`) {
		t.Errorf("status: %s", text)
	}

	meta := `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"e2e","version":"0"},"io.modelcontextprotocol/clientCapabilities":{}}`
	modern := func(method, name string) map[string]string {
		h := map[string]string{"MCP-Protocol-Version": "2026-07-28", "Mcp-Method": method}
		if name != "" {
			h["Mcp-Name"] = name
		}
		return h
	}
	discover := mcpPost(t, http.MethodPost, endpoint, agentKey, `{"jsonrpc":"2.0","id":"d","method":"server/discover","params":{`+meta+`}}`, modern("server/discover", ""))
	if discover.status != http.StatusOK || !strings.Contains(string(discover.rpc.Result), `"resultType":"complete"`) || !strings.Contains(string(discover.rpc.Result), `"2026-07-28"`) {
		t.Errorf("server/discover: %d %s", discover.status, discover.body)
	}
	text, failed := mcpPost(t, http.MethodPost, endpoint, agentKey, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"route","arguments":{"model":"m-agent"},`+meta+`}}`, modern("tools/call", "route")).tool(t)
	if failed || !strings.Contains(text, `"id":"upstream-1"`) {
		t.Errorf("route over HTTP: %s", text)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	resp := post(t, ctx, base, clientKey, `{"model":"m-agent","messages":[{"role":"user","content":"a secret prompt"}]}`)
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	text, _ = mcpPost(t, http.MethodPost, endpoint, agentKey, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"recent_requests","arguments":{"failed":true},`+meta+`}}`, modern("tools/call", "recent_requests")).tool(t)
	var recent struct {
		Requests []struct {
			ID string `json:"id"`
		} `json:"requests"`
	}
	if json.Unmarshal([]byte(text), &recent) != nil || len(recent.Requests) != 1 {
		t.Fatalf("recent_requests: %s", text)
	}
	trace := recent.Requests[0].ID
	if text, failed := mcpPost(t, http.MethodPost, endpoint, agentKey, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"request_detail","arguments":{"id":"`+trace+`","include_bodies":true}}}`, nil).tool(t); !failed || strings.Contains(text, "a secret prompt") {
		t.Errorf("request_detail with include_bodies over HTTP: %s", text)
	}
	detail, failed := mcpPost(t, http.MethodPost, endpoint, agentKey, `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"request_detail","arguments":{"id":"`+trace+`"}}}`, nil).tool(t)
	if failed || !strings.Contains(detail, "=== RESPONSE ===") || !strings.Contains(detail, "Status: 500") || !strings.Contains(detail, "bytes left out]") {
		t.Errorf("request_detail over HTTP: %s", detail)
	}
	for _, leaked := range []string{"a secret prompt", "the upstream broke", "Client IP", "127.0.0.1", "=== HEADERS ===", "User-Agent", "Authorization"} {
		if strings.Contains(detail, leaked) {
			t.Errorf("request_detail over HTTP leaks %q: %s", leaked, detail)
		}
	}
	for _, name := range []string{"set_client_model", "clients", "pause_account"} {
		refused := mcpPost(t, http.MethodPost, endpoint, agentKey, `{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"`+name+`","arguments":{},`+meta+`}}`, modern("tools/call", name))
		if refused.rpc.Error == nil || refused.rpc.Error.Code != -32602 {
			t.Errorf("%s over HTTP: %d %s", name, refused.status, refused.body)
		}
	}

	if mismatch := mcpPost(t, http.MethodPost, endpoint, agentKey, `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"status","arguments":{},`+meta+`}}`, modern("tools/call", "models")); mismatch.status != http.StatusBadRequest || mismatch.rpc.Error == nil || mismatch.rpc.Error.Code != -32020 {
		t.Errorf("Mcp-Name that differs from the body: %d %s", mismatch.status, mismatch.body)
	}
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		if r := mcpPost(t, method, endpoint, agentKey, "", nil); r.status != http.StatusMethodNotAllowed || r.header.Get("Allow") != "POST" {
			t.Errorf("%s /mcp: %d %v %s", method, r.status, r.header, r.body)
		}
	}
	for _, origin := range []string{"http://attacker.example", base} {
		if r := mcpPost(t, http.MethodPost, endpoint, agentKey, `{"jsonrpc":"2.0","id":10,"method":"ping"}`, map[string]string{"Origin": origin}); r.status != http.StatusForbidden {
			t.Errorf("Origin %s: %d %s", origin, r.status, r.body)
		}
	}

	var quota struct {
		Value string `json:"value"`
	}
	if code, b := mcall(t, base, managementKey, http.MethodPost, "/quota-keys", nil); code != http.StatusCreated || json.Unmarshal(b, &quota) != nil {
		t.Fatalf("POST /quota-keys: %d %s", code, b)
	}
	for name, key := range map[string]string{"no key": "", "a wrong key": "pa-wrong-key-0000000000000000", "the client key": clientKey, "a quota key": quota.Value} {
		r := mcpPost(t, http.MethodPost, endpoint, key, `{"jsonrpc":"2.0","id":11,"method":"tools/list"}`, nil)
		if r.status != http.StatusUnauthorized || !strings.HasPrefix(r.header.Get("WWW-Authenticate"), "Bearer") || r.rpc.Error == nil {
			t.Errorf("%s on /mcp: %d %v %s", name, r.status, r.header, r.body)
		}
		if (key == clientKey || key == quota.Value) && !strings.Contains(r.rpc.Error.Message, "pluxy key agent add") {
			t.Errorf("%s on /mcp was told %q", name, r.rpc.Error.Message)
		}
	}
	if code := chatStatus(t, base, agentKey); code != http.StatusUnauthorized {
		t.Errorf("the agent key on /v1/chat/completions: %d", code)
	}
	if code, b := quotaGet(t, base, "/v0/quota", agentKey); code != http.StatusUnauthorized {
		t.Errorf("the agent key on /v0/quota: %d %s", code, b)
	}
	if code, b := mcall(t, base, agentKey, http.MethodGet, "/status", nil); code != http.StatusUnauthorized {
		t.Errorf("the agent key on the management API: %d %s", code, b)
	}

	var keys struct {
		Keys []struct{ ID string } `json:"keys"`
	}
	if code, b := mcall(t, base, managementKey, http.MethodGet, "/agent-keys", nil); code != http.StatusOK || json.Unmarshal(b, &keys) != nil || len(keys.Keys) != 1 {
		t.Fatalf("GET /agent-keys: %d %s", code, b)
	}
	if shown := runCLI(t, env, "key", "agent", "show", keys.Keys[0].ID); shown.code != 0 || strings.TrimSpace(shown.stdout) != agentKey {
		t.Errorf("pluxy key agent show: %s", shown)
	}
	if removed := runCLI(t, env, "key", "agent", "remove", keys.Keys[0].ID); removed.code != 0 {
		t.Fatalf("pluxy key agent remove: %s", removed)
	}
	if r := mcpPost(t, http.MethodPost, endpoint, agentKey, `{"jsonrpc":"2.0","id":12,"method":"tools/list"}`, nil); r.status != http.StatusUnauthorized {
		t.Errorf("the removed agent key: %d %s", r.status, r.body)
	}
	if gone := runCLI(t, env, "key", "agent", "show", keys.Keys[0].ID); gone.code != 5 || !strings.Contains(gone.stderr, "pluxy key agent list") {
		t.Errorf("pluxy key agent show of a removed key: %s", gone)
	}

	writer := runCLI(t, env, "key", "agent", "add", "--allow-pause")
	if writer.code != 0 {
		t.Fatal(writer)
	}
	key := strings.TrimSpace(writer.stdout)
	paused := mcpPost(t, http.MethodPost, endpoint, key, `{"jsonrpc":"2.0","id":15,"method":"tools/call","params":{"name":"pause_account","arguments":{"account":"upstream-1"}}}`, legacy)
	if text, failed := paused.tool(t); failed || !strings.Contains(text, `"paused":true`) {
		t.Fatalf("pause: %s", text)
	}
	if account := runCLI(t, env, "account", "show", "upstream-1", "--json"); account.code != 0 || !strings.Contains(account.stdout, `"disabled":true`) {
		t.Fatal(account)
	}
	if replay := mcpPost(t, http.MethodPost, endpoint, key, `{"jsonrpc":"2.0","id":16,"method":"tools/list"}`, legacy); strings.Contains(replay.body, "set_client_model") {
		t.Error("pause key can change models")
	}
}
