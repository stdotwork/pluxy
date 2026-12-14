package main

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/agenttools"
)

func mcpFakeCore(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer k" {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error":{"code":"unauthorized","message":"invalid management key"}}`))
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v0/management/glance":
			w.Write([]byte(`{"needs_you":1,"pools":[{"extension":"pluxy/claude","title":"Claude","accounts":2,"limits":[{"id":"five_hour","label":"5-hour limit","left_percent":27,"resets_at":1800000000}]}]}`))
		case "GET /v0/management/accounts":
			if r.URL.Query().Get("extension") == "pluxy/none" {
				w.Write([]byte(`{"accounts":[]}`))
				return
			}
			w.Write([]byte(`{"accounts":[` +
				`{"id":"work","public_id":"acc_1","source":"login","extension":"pluxy/claude","kind":"oauth","state":"active","name":"work@example.com","label":"Work","refreshable":true,"health":{"state":"ok"},` +
				`"quota":{"fetched_at":"2027-01-15T07:00:00Z","quota":{"plan":"Max","limits":[{"id":"five_hour","label":"5-hour limit","used_percent":73,"resets_at":1800000000},{"id":"review","label":"Code review","used_percent":10,"feature":true}]}}},` +
				`{"id":"home","public_id":"acc_2","source":"login","extension":"pluxy/claude","kind":"oauth","state":"active","name":"home@example.com","refreshable":true,"health":{"state":"needs_login","why":"the sign-in was revoked","action":"sign_in"}},` +
				`{"id":"spare","public_id":"acc_3","source":"login","extension":"pluxy/claude","kind":"oauth","state":"active","name":"spare","disabled":true,"refreshable":true,"health":{"state":"disabled"}}]}`))
		case "GET /v0/management/route":
			if r.URL.Query().Get("model") == "nope" {
				w.Write([]byte(`{"model":"nope","order":[],"left_out":[{"id":"work","reason":"not_offered","why":"does not offer this model"}]}`))
				return
			}
			w.Write([]byte(`{"model":"m","order":[{"id":"work","account":"acc_1","provider":"pluxy/claude","model":"m","pick":"first"}],"left_out":[` +
				`{"id":"home","reason":"needs_login","why":"needs sign-in"},{"id":"x","reason":"not_offered","why":"does not offer this model"}]}`))
		case "GET /v0/management/usage/events":
			if r.URL.Query().Get("before") != "0" || r.URL.Query().Get("limit") != "2" || r.URL.Query().Get("failed") != "true" {
				w.WriteHeader(http.StatusBadRequest)
				w.Write([]byte(`{"error":{"code":"invalid_request","message":"unexpected query ` + r.URL.RawQuery + `"}}`))
				return
			}
			w.Write([]byte(`{"enabled":true,"events":[{"seq":9,"id":"t9","timestamp":"2027-01-15T07:00:00Z","model":"m","provider":"pluxy/claude","failed":true,"status":429,"error_code":"quota","error":"usage limit reached","retry_at":"2027-01-15T08:00:00Z","key_id":"secret-ish","client_ip":"127.0.0.1","tokens":{}}],"next":0,"more":false}`))
		case "GET /v0/management/request-log-by-id/t9":
			w.Write([]byte(`{"content":"=== REQUEST INFO ===\nURL: /v1/messages\n\n=== HEADERS ===\nAuthorization: Bearer [redacted]\n\n=== REQUEST BODY ===\n{\"messages\":[{\"content\":\"my private prompt\"}]}\n\n=== UPSTREAM REQUEST ===\nAccount: work\nURL: https://up\n\n{\"prompt\":\"my private prompt\"}\n\n=== UPSTREAM RESPONSE ===\nStatus: 429\n\n{\"error\":\"usage limit reached\"}\n\n=== RESPONSE ===\nStatus: 429\n\n{\"error\":{\"message\":\"usage limit reached\"}}\n"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":{"code":"not_found","message":"no route ` + r.Method + ` ` + r.URL.Path + `"}}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

type mcpTestReply struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *mcpError       `json:"error"`
}

func mcpExchange(t *testing.T, key string, srv *httptest.Server, lines ...string) []mcpTestReply {
	t.Helper()
	env := map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": key, "PLUXY_HOME": t.TempDir()}
	c := &mcpCaller{getenv: func(k string) string { return env[k] }, now: func() time.Time { return time.Unix(1800000000-2*3600, 0) }}
	var out strings.Builder
	serveMCP(c, strings.NewReader(strings.Join(lines, "\n")+"\n"), &out)
	var replies []mcpTestReply
	sc := bufio.NewScanner(strings.NewReader(out.String()))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var r mcpTestReply
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatalf("reply %q is not JSON: %v", sc.Text(), err)
		}
		replies = append(replies, r)
	}
	return replies
}

const mcpModernMeta = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`

func mcpCall(id int, tool, args string) string {
	return `{"jsonrpc":"2.0","id":` + strconv.Itoa(id) + `,"method":"tools/call","params":{"name":"` + tool + `","arguments":` + args + `,` + mcpModernMeta + `}}`
}

type mcpToolResult struct {
	Content []struct {
		Type, Text string
	} `json:"content"`
	Structured json.RawMessage `json:"structuredContent"`
	IsError    bool            `json:"isError"`
	ResultType string          `json:"resultType"`
}

func toolResult(t *testing.T, r mcpTestReply) mcpToolResult {
	t.Helper()
	if r.Error != nil {
		t.Fatalf("JSON-RPC error %+v", r.Error)
	}
	var res mcpToolResult
	if err := json.Unmarshal(r.Result, &res); err != nil || len(res.Content) != 1 || res.Content[0].Type != "text" {
		t.Fatalf("result %s: %v", r.Result, err)
	}
	return res
}

func TestMCPServesBothProtocolEras(t *testing.T) {
	srv := mcpFakeCore(t)
	got := mcpExchange(t, "k", srv,
		`{"jsonrpc":"2.0","id":"probe","method":"server/discover","params":{`+mcpModernMeta+`}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"1900-01-01"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":4,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":6,"method":"resources/list"}`,
		`not json`,
	)
	if len(got) != 7 {
		t.Fatalf("%d replies, want 7 (the notification gets none)", len(got))
	}
	var discover struct {
		SupportedVersions []string `json:"supportedVersions"`
		ResultType        string   `json:"resultType"`
		Instructions      string   `json:"instructions"`
		Meta              map[string]struct {
			Name string `json:"name"`
		} `json:"_meta"`
	}
	json.Unmarshal(got[0].Result, &discover)
	if discover.ResultType != "complete" || discover.SupportedVersions[0] != "2026-07-28" || discover.Meta["io.modelcontextprotocol/serverInfo"].Name != "pluxy" || discover.Instructions == "" {
		t.Errorf("server/discover: %s", got[0].Result)
	}
	if e := got[1].Error; e == nil || e.Code != -32022 || !strings.Contains(string(mustJSON(e.Data)), `"2026-07-28"`) {
		t.Errorf("unsupported modern version: %+v", e)
	}
	var init struct {
		ProtocolVersion string `json:"protocolVersion"`
		ResultType      string `json:"resultType"`
	}
	json.Unmarshal(got[2].Result, &init)
	if init.ProtocolVersion != "2025-06-18" || init.ResultType != "" {
		t.Errorf("initialize 2025-06-18: %s", got[2].Result)
	}
	json.Unmarshal(got[3].Result, &init)
	if init.ProtocolVersion != "2025-11-25" {
		t.Errorf("initialize with an unknown version should offer the newest legacy one: %s", got[3].Result)
	}
	var list struct {
		Tools []struct {
			Name        string `json:"name"`
			Annotations struct {
				ReadOnly    bool `json:"readOnlyHint"`
				Destructive bool `json:"destructiveHint"`
			} `json:"annotations"`
			InputSchema map[string]any `json:"inputSchema"`
		} `json:"tools"`
	}
	json.Unmarshal(got[4].Result, &list)
	names := regexp.MustCompile(`^[a-z_]{1,32}$`)
	writes := []string{}
	for _, tool := range list.Tools {
		if !names.MatchString(tool.Name) || tool.InputSchema["type"] != "object" || tool.Annotations.Destructive {
			t.Errorf("tool %+v", tool)
		}
		if !tool.Annotations.ReadOnly {
			writes = append(writes, tool.Name)
		}
	}
	if len(list.Tools) != len(mcpTools) || strings.Join(writes, ",") != "set_client_model" {
		t.Errorf("%d tools, writes %v", len(list.Tools), writes)
	}
	if e := got[5].Error; e == nil || e.Code != -32601 {
		t.Errorf("resources/list: %+v", e)
	}
	if e := got[6].Error; e == nil || e.Code != -32700 {
		t.Errorf("not json: %+v", e)
	}
}

func TestMCPToolsAreTheAgentTools(t *testing.T) {
	var served, listed []string
	for _, tool := range mcpTools {
		served = append(served, tool.name)
	}
	for _, tool := range agenttools.Tools {
		listed = append(listed, tool.Name)
	}
	if strings.Join(served, ",") != strings.Join(listed, ",") {
		t.Errorf("pluxy mcp serves %v; agenttools lists %v", served, listed)
	}
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

func TestMCPToolsAnswerFromCore(t *testing.T) {
	srv := mcpFakeCore(t)
	got := mcpExchange(t, "k", srv,
		mcpCall(1, "status", `{}`),
		mcpCall(2, "quota", `{}`),
		mcpCall(3, "quota", `{"provider":"pluxy/none"}`),
		mcpCall(4, "route", `{"model":"m"}`),
		mcpCall(5, "route", `{"model":"nope"}`),
		mcpCall(6, "recent_requests", `{"failed":true,"limit":2}`),
		mcpCall(7, "request_detail", `{"id":"t9"}`),
		mcpCall(8, "request_detail", `{"id":"t9","include_bodies":true}`),
		mcpCall(9, "route", `{}`),
		`{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"nope","arguments":{}}}`,
	)
	if len(got) != 10 {
		t.Fatalf("%d replies", len(got))
	}
	status := toolResult(t, got[0])
	if status.IsError || status.ResultType != "complete" || string(status.Structured) != status.Content[0].Text {
		t.Fatalf("status: %+v", status)
	}
	for _, want := range []string{`"resets_at":"2027-01-15T08:00:00Z"`, `"resets_in":"2h0m0s"`, `"left_percent":27`, `"id":"home"`, `"fix":"sign in again: pluxy account login home"`} {
		if !strings.Contains(status.Content[0].Text, want) {
			t.Errorf("status lacks %s: %s", want, status.Content[0].Text)
		}
	}
	if strings.Contains(status.Content[0].Text, `"spare"`) {
		t.Errorf("a turned-off account is not something that needs the person: %s", status.Content[0].Text)
	}
	quota := toolResult(t, got[1]).Content[0].Text
	for _, want := range []string{`"plan":"Max"`, `"left_percent":27`, `"read_at":"2027-01-15T07:00:00Z"`, `"state":"turned_off"`, `"access":"subscription"`} {
		if !strings.Contains(quota, want) {
			t.Errorf("quota lacks %s: %s", want, quota)
		}
	}
	if strings.Contains(quota, "Code review") {
		t.Errorf("a feature limit is not the account's quota: %s", quota)
	}
	if empty := toolResult(t, got[2]); empty.IsError || empty.Content[0].Text != `{"accounts":[]}` {
		t.Errorf("no accounts: %+v", empty)
	}
	route := toolResult(t, got[3]).Content[0].Text
	if !strings.Contains(route, `"reason":"needs_login"`) || strings.Contains(route, "not_offered") || !strings.Contains(route, `"accounts_not_offering_it":1`) {
		t.Errorf("route: %s", route)
	}
	unserved := toolResult(t, got[4])
	if unserved.IsError || !strings.Contains(unserved.Content[0].Text, `"served":false`) {
		t.Errorf("an unserved model is an answer, not a failure: %+v", unserved)
	}
	recent := toolResult(t, got[5]).Content[0].Text
	if !strings.Contains(recent, `"error":"usage limit reached"`) || !strings.Contains(recent, `"retry_at":"2027-01-15T08:00:00Z"`) || strings.Contains(recent, "key_id") || strings.Contains(recent, "client_ip") {
		t.Errorf("recent_requests: %s", recent)
	}
	detail := toolResult(t, got[6]).Content[0].Text
	if strings.Contains(detail, "my private prompt") || !strings.Contains(detail, "usage limit reached") || !strings.Contains(detail, "include_bodies=true") {
		t.Errorf("request_detail without bodies: %s", detail)
	}
	if full := toolResult(t, got[7]).Content[0].Text; !strings.Contains(full, "my private prompt") {
		t.Errorf("request_detail with bodies: %s", full)
	}
	if missing := toolResult(t, got[8]); !missing.IsError || missing.Content[0].Text != "model is required" {
		t.Errorf("route without a model: %+v", missing)
	}
	if e := got[9].Error; e == nil || e.Code != -32602 {
		t.Errorf("unknown tool: %+v", e)
	}
}

func TestMCPToolFailureIsAToolError(t *testing.T) {
	srv := mcpFakeCore(t)
	got := mcpExchange(t, "wrong", srv, mcpCall(1, "status", `{}`))
	res := toolResult(t, got[0])
	if !res.IsError || !strings.Contains(res.Content[0].Text, "pluxy glance failed (exit 4): invalid management key") {
		t.Errorf("a refused key: %+v", res)
	}
}

func TestMCPFlags(t *testing.T) {
	var out, errOut strings.Builder
	if code := runMCP([]string{"-h"}, strings.NewReader(""), &out, &errOut, func(string) string { return "" }); code != exitOK || !strings.Contains(out.String(), "--url") {
		t.Errorf("-h: exit %d, %q", code, out.String())
	}
	if code := runMCP([]string{"extra"}, strings.NewReader(""), &out, &errOut, func(string) string { return "" }); code != exitUsage {
		t.Errorf("an argument: exit %d", code)
	}
	out.Reset()
	if code := runMCP([]string{"--url", "http://127.0.0.1:1"}, strings.NewReader(""), &out, &errOut, func(string) string { return "" }); code != exitOK || out.Len() != 0 {
		t.Errorf("closed input should end the server quietly: exit %d, %q", code, out.String())
	}
}
