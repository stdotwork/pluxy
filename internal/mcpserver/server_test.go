package mcpserver

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stdotwork/pluxy/internal/agenttools"
	"github.com/stdotwork/pluxy/management"
)

const workAccount = `{"id":"work","public_id":"acc_1","source":"login","extension":"pluxy/claude","kind":"oauth","state":"active","name":"work@example.com","label":"Work","refreshable":true,"health":{"state":"ok"},` +
	`"quota":{"fetched_at":"2027-01-15T07:00:00Z","quota":{"plan":"Max","limits":[{"id":"five_hour","label":"5-hour limit","used_percent":73,"resets_at":1800000000},{"id":"review","label":"Code review","used_percent":10,"feature":true}]}}}`

func fakeCore(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer k" {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error":{"code":"unauthorized","message":"invalid management key"}}`))
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v0/management/glance":
			w.Write([]byte(`{"needs_you":1,"alerts":["A quota limit is used up."],"pools":[{"extension":"pluxy/claude","title":"Claude","accounts":2,"limits":[{"id":"five_hour","label":"5-hour limit","left_percent":27,"resets_at":1800000000}]}]}`))
		case "GET /v0/management/accounts":
			if r.URL.Query().Get("extension") == "pluxy/none" {
				w.Write([]byte(`{"accounts":[]}`))
				return
			}
			w.Write([]byte(`{"accounts":[` + workAccount + `,` +
				`{"id":"home","public_id":"acc_2","source":"login","extension":"pluxy/claude","kind":"oauth","state":"active","name":"home@example.com","refreshable":true,"health":{"state":"needs_login","why":"the sign-in was revoked","action":"sign_in"}},` +
				`{"id":"spare","public_id":"acc_3","source":"login","extension":"pluxy/claude","kind":"oauth","state":"active","name":"spare","disabled":true,"refreshable":true,"health":{"state":"disabled"}}]}`))
		case "GET /v0/management/accounts/work":
			w.Write([]byte(`{"account":` + workAccount + `}`))
		case "GET /v0/management/accounts/work/quota":
			w.Write([]byte(`{"fetched_at":"2027-01-15T07:30:00Z","quota":{"plan":"Max","limits":[{"id":"five_hour","label":"5-hour limit","used_percent":50,"resets_at":1800000000}]}}`))
		case "GET /v0/management/accounts/keyed/quota":
			w.WriteHeader(http.StatusUnprocessableEntity)
			w.Write([]byte(`{"error":{"code":"unsupported","message":"this account reports no usage"}}`))
		case "GET /v0/management/accounts/keyed":
			w.Write([]byte(`{"account":{"id":"keyed","public_id":"acc_4","source":"login","extension":"pluxy/openai","kind":"api_key","state":"active","name":"keyed","refreshable":false,"health":{"state":"ok"}}}`))
		case "GET /v0/management/models":
			w.Write([]byte(`{"models":[{"id":"m1","extension":"pluxy/claude","accounts":["work"],"chat":true},{"id":"m2","extension":"pluxy/codex","accounts":["x"],"chat":false}]}`))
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
			if r.URL.Query().Get("format") != "json" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Write([]byte(`{"content":"=== REQUEST INFO ===\nURL: /v1/messages\nClient IP: 203.0.113.9\nTrace ID: t9\n\n=== HEADERS ===\nAuthorization: Bearer [redacted]\nUser-Agent: agent-secret/1.0\n\n=== REQUEST BODY ===\n{\"messages\":[{\"content\":\"my private prompt\"}]}\n\n=== UPSTREAM REQUEST ===\nAccount: work\nURL: https://up\n\n{\"prompt\":\"my private prompt\"}\n\n=== UPSTREAM RESPONSE ===\nStatus: 429\nRetry-After: 60\n\n{\"error\":\"usage limit reached upstream\"}\n\n=== RESPONSE ===\nStatus: 429\nContent-Type: application/json\n\n{\"error\":{\"message\":\"usage limit reached for you\"}}\n"}`))
		case "POST /v0/management/setup/scan":
			w.Write([]byte(`{"scanning":false,"found":{"clients":[` +
				`{"id":"claude-code","name":"Claude Code","installed":true,"config":"/home/u/.claude/settings.json","state":"configured","connected_by_pluxy":true,"agent_tools":"on"},` +
				`{"id":"codex","installed":false,"config":"","state":"not_installed"}]}}`))
		case "GET /v0/management/setup/clients/claude-code/paste":
			w.Write([]byte(`{"tool":"claude-code","model":"m1","models":[]}`))
		case "POST /v0/management/setup/clients/claude-code/connect":
			var body map[string]string
			json.NewDecoder(r.Body).Decode(&body)
			if body["model"] != "m1" {
				w.WriteHeader(http.StatusBadRequest)
				w.Write([]byte(`{"error":{"code":"invalid_request","message":"unexpected body"}}`))
				return
			}
			w.Write([]byte(`{"client":{"id":"claude-code","name":"Claude Code","installed":true,"config":"/x","state":"configured"},"files":[],"model":"m1"}`))
		case "POST /v0/management/setup/clients/nope/connect":
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":{"code":"not_found","message":"no coding tool nope"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error":{"code":"not_found","message":"no route ` + r.Method + ` ` + r.URL.Path + `"}}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

type testReply struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

func logOf(t *testing.T, text string) string {
	t.Helper()
	var detail struct{ Log string }
	if err := json.Unmarshal([]byte(text), &detail); err != nil {
		t.Fatalf("request_detail is not JSON: %q", text)
	}
	return detail.Log
}

func serverFor(srv *httptest.Server, key string) *Server {
	return &Server{
		Management: &management.Client{URL: srv.URL, Key: key},
		Now:        func() time.Time { return time.Unix(1800000000-2*3600, 0) },
	}
}

func exchangeWith(t *testing.T, s *Server, lines ...string) []testReply {
	t.Helper()
	var out strings.Builder
	s.Serve(context.Background(), strings.NewReader(strings.Join(lines, "\n")+"\n"), &out)
	var replies []testReply
	sc := bufio.NewScanner(strings.NewReader(out.String()))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var r testReply
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatalf("reply %q is not JSON: %v", sc.Text(), err)
		}
		replies = append(replies, r)
	}
	return replies
}

func exchange(t *testing.T, key string, srv *httptest.Server, lines ...string) []testReply {
	t.Helper()
	return exchangeWith(t, serverFor(srv, key), lines...)
}

const modernMeta = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`

func callLine(id int, tool, args string) string {
	return `{"jsonrpc":"2.0","id":` + strconv.Itoa(id) + `,"method":"tools/call","params":{"name":"` + tool + `","arguments":` + args + `,` + modernMeta + `}}`
}

type toolResult struct {
	Content []struct {
		Type, Text string
	} `json:"content"`
	Structured json.RawMessage `json:"structuredContent"`
	IsError    bool            `json:"isError"`
	ResultType string          `json:"resultType"`
}

func resultOf(t *testing.T, r testReply) toolResult {
	t.Helper()
	if r.Error != nil {
		t.Fatalf("JSON-RPC error %+v", r.Error)
	}
	var res toolResult
	if err := json.Unmarshal(r.Result, &res); err != nil || len(res.Content) != 1 || res.Content[0].Type != "text" {
		t.Fatalf("result %s: %v", r.Result, err)
	}
	return res
}

func TestServesBothProtocolEras(t *testing.T) {
	srv := fakeCore(t)
	got := exchange(t, "k", srv,
		`{"jsonrpc":"2.0","id":"probe","method":"server/discover","params":{`+modernMeta+`}}`,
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
		if !names.MatchString(tool.Name) || tool.InputSchema["type"] != "object" || tool.Annotations.Destructive != (tool.Name == "pause_account") {
			t.Errorf("tool %+v", tool)
		}
		if !tool.Annotations.ReadOnly {
			writes = append(writes, tool.Name)
		}
	}
	if len(list.Tools) != len(tools) || strings.Join(writes, ",") != "set_client_model,pin_session,unpin_session,pause_account" {
		t.Errorf("%d tools, writes %v", len(list.Tools), writes)
	}
	if e := got[5].Error; e == nil || e.Code != -32601 {
		t.Errorf("resources/list: %+v", e)
	}
	if e := got[6].Error; e == nil || e.Code != -32700 {
		t.Errorf("not json: %+v", e)
	}
}

func TestToolsAreTheAgentTools(t *testing.T) {
	var served, listed []string
	for _, tool := range tools {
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

func TestToolsAnswerFromCore(t *testing.T) {
	srv := fakeCore(t)
	got := exchange(t, "k", srv,
		callLine(1, "status", `{}`),
		callLine(2, "quota", `{}`),
		callLine(3, "quota", `{"provider":"pluxy/none"}`),
		callLine(4, "route", `{"model":"m"}`),
		callLine(5, "route", `{"model":"nope"}`),
		callLine(6, "recent_requests", `{"failed":true,"limit":2}`),
		callLine(7, "request_detail", `{"id":"t9"}`),
		callLine(8, "request_detail", `{"id":"t9","include_bodies":true}`),
		callLine(9, "route", `{}`),
		`{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"nope","arguments":{}}}`,
	)
	if len(got) != 10 {
		t.Fatalf("%d replies", len(got))
	}
	status := resultOf(t, got[0])
	if status.IsError || status.ResultType != "complete" || string(status.Structured) != status.Content[0].Text {
		t.Fatalf("status: %+v", status)
	}
	for _, want := range []string{`"alerts":["A quota limit is used up."]`, `"resets_at":"2027-01-15T08:00:00Z"`, `"resets_in":"2h0m0s"`, `"left_percent":27`, `"id":"home"`, `"fix":"sign in again: pluxy account login home"`} {
		if !strings.Contains(status.Content[0].Text, want) {
			t.Errorf("status lacks %s: %s", want, status.Content[0].Text)
		}
	}
	if strings.Contains(status.Content[0].Text, `"spare"`) {
		t.Errorf("a turned-off account is not something that needs the person: %s", status.Content[0].Text)
	}
	quota := resultOf(t, got[1]).Content[0].Text
	for _, want := range []string{`"plan":"Max"`, `"left_percent":27`, `"read_at":"2027-01-15T07:00:00Z"`, `"state":"turned_off"`, `"access":"subscription"`} {
		if !strings.Contains(quota, want) {
			t.Errorf("quota lacks %s: %s", want, quota)
		}
	}
	if strings.Contains(quota, "Code review") {
		t.Errorf("a feature limit is not the account's quota: %s", quota)
	}
	if empty := resultOf(t, got[2]); empty.IsError || empty.Content[0].Text != `{"accounts":[]}` {
		t.Errorf("no accounts: %+v", empty)
	}
	route := resultOf(t, got[3]).Content[0].Text
	if !strings.Contains(route, `"reason":"needs_login"`) || strings.Contains(route, "not_offered") || !strings.Contains(route, `"accounts_not_offering_it":1`) || strings.Contains(route, `"served"`) {
		t.Errorf("route: %s", route)
	}
	unserved := resultOf(t, got[4])
	if unserved.IsError || !strings.Contains(unserved.Content[0].Text, `"served":false`) {
		t.Errorf("an unserved model is an answer, not a failure: %+v", unserved)
	}
	recent := resultOf(t, got[5]).Content[0].Text
	if !strings.Contains(recent, `"error":"usage limit reached"`) || !strings.Contains(recent, `"retry_at":"2027-01-15T08:00:00Z"`) || strings.Contains(recent, "key_id") || strings.Contains(recent, "client_ip") {
		t.Errorf("recent_requests: %s", recent)
	}
	detail := logOf(t, resultOf(t, got[6]).Content[0].Text)
	if strings.Contains(detail, "my private prompt") || !strings.Contains(detail, "usage limit reached upstream") || !strings.Contains(detail, "usage limit reached for you") || !strings.Contains(detail, "include_bodies=true") ||
		!strings.Contains(detail, "Client IP: 203.0.113.9") || !strings.Contains(detail, "=== HEADERS ===\n") || !strings.Contains(detail, "User-Agent: agent-secret/1.0") {
		t.Errorf("request_detail without bodies: %s", detail)
	}
	if full := resultOf(t, got[7]).Content[0].Text; !strings.Contains(full, "my private prompt") {
		t.Errorf("request_detail with bodies: %s", full)
	}
	if missing := resultOf(t, got[8]); !missing.IsError || missing.Content[0].Text != "model is required" {
		t.Errorf("route without a model: %+v", missing)
	}
	if e := got[9].Error; e == nil || e.Code != -32602 {
		t.Errorf("unknown tool: %+v", e)
	}
}

func TestRequestDetailCutsAtWholeCharacters(t *testing.T) {
	const start = `{"id":"t9","log":"`
	for _, char := range []string{"€", "🦊"} {
		t.Run(char, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				json.NewEncoder(w).Encode(map[string]string{"content": "abc" + strings.Repeat(char, maxText) + "end"})
			}))
			defer srv.Close()
			got := exchange(t, "k", srv, callLine(1, "request_detail", `{"id":"t9"}`), callLine(2, "request_detail", `{"id":"t9","include_bodies":true}`))
			short, full := resultOf(t, got[0]), resultOf(t, got[1])
			log := logOf(t, short.Content[0].Text)
			if log != "abc"+strings.Repeat(char, (maxLogBody*4-3)/len(char))+"\n[cut]\n" || len(short.Structured) == 0 {
				t.Errorf("short log ends with %q, structured length %d", log[max(0, len(log)-20):], len(short.Structured))
			}
			text := full.Content[0].Text
			want := start + "abc" + strings.Repeat(char, (maxText-len(start)-3)/len(char))
			if !strings.HasPrefix(text, want+" [cut:") || len(full.Structured) != 0 {
				t.Errorf("full log ends with %q, structured length %d", text[max(0, len(text)-80):], len(full.Structured))
			}
		})
	}
}

func TestToolsThatAskForMore(t *testing.T) {
	srv := fakeCore(t)
	got := exchange(t, "k", srv,
		callLine(1, "refresh_quota", `{"account":"work"}`),
		callLine(2, "refresh_quota", `{"account":"keyed"}`),
		callLine(3, "models", `{"provider":"pluxy/claude"}`),
		callLine(4, "clients", `{}`),
		callLine(5, "set_client_model", `{"tool":"claude-code","model":"m1"}`),
	)
	if len(got) != 5 {
		t.Fatalf("%d replies", len(got))
	}
	refreshed := resultOf(t, got[0])
	for _, want := range []string{`"read_at":"2027-01-15T07:30:00Z"`, `"left_percent":50`, `"name":"Work"`} {
		if refreshed.IsError || !strings.Contains(refreshed.Content[0].Text, want) {
			t.Errorf("refresh_quota lacks %s: %+v", want, refreshed)
		}
	}
	keyed := resultOf(t, got[1])
	if keyed.IsError || !strings.Contains(keyed.Content[0].Text, `"limits":[]`) || !strings.Contains(keyed.Content[0].Text, `"access":"key"`) {
		t.Errorf("an account that reports no usage still answers: %+v", keyed)
	}
	if models := resultOf(t, got[2]).Content[0].Text; models != `{"models":[{"id":"m1","provider":"pluxy/claude","accounts":["work"],"chat":true}]}` {
		t.Errorf("models: %s", models)
	}
	if clients := resultOf(t, got[3]).Content[0].Text; clients !=
		`{"clients":[{"config":"/home/u/.claude/settings.json","connected":true,"found":true,"id":"claude-code","model":"m1","name":"Claude Code","state":"configured"},`+
			`{"config":"","connected":false,"found":false,"id":"codex","name":"codex","state":"not_installed"}]}` {
		t.Errorf("clients: %s", clients)
	}
	if set := resultOf(t, got[4]); set.IsError || !strings.Contains(set.Content[0].Text, `"model":"m1"`) {
		t.Errorf("set_client_model: %+v", set)
	}
}

func TestToolFailureIsAToolError(t *testing.T) {
	srv := fakeCore(t)
	got := exchange(t, "wrong", srv, callLine(1, "status", `{}`))
	if res := resultOf(t, got[0]); !res.IsError || res.Content[0].Text != "pluxy glance failed: invalid management key" {
		t.Errorf("a refused key: %+v", res)
	}

	var commands []string
	s := serverFor(srv, "k")
	s.Failure = func(c Command, err error) string {
		commands = append(commands, c.String())
		return "failed: " + err.Error()
	}
	got = exchangeWith(t, s, callLine(1, "set_client_model", `{"tool":"nope","model":"m1"}`), callLine(2, "refresh_quota", `{"account":"missing"}`))
	if res := resultOf(t, got[0]); !res.IsError || res.Content[0].Text != "failed: no coding tool nope" {
		t.Errorf("a failure the server words itself: %+v", res)
	}
	if res := resultOf(t, got[1]); !res.IsError {
		t.Errorf("an account core does not know: %+v", res)
	}
	if len(commands) != 2 || commands[0] != "tool connect nope --model m1" || commands[1] != "account quota missing" {
		t.Errorf("the commands that failed: %q", commands)
	}
}

func TestOfferChoosesTheTools(t *testing.T) {
	srv := fakeCore(t)
	s := serverFor(srv, "k")
	s.Offer = agenttools.IsReadOnly
	got := exchangeWith(t, s,
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		callLine(2, "set_client_model", `{"tool":"claude-code","model":"m1"}`),
		callLine(3, "models", `{}`),
	)
	var list struct {
		Tools []struct{ Name string } `json:"tools"`
	}
	json.Unmarshal(got[0].Result, &list)
	if len(list.Tools) != len(agenttools.ReadOnly()) {
		t.Errorf("offered %+v, want the read-only tools %v", list.Tools, agenttools.ReadOnly())
	}
	for _, tool := range list.Tools {
		if tool.Name == "set_client_model" {
			t.Errorf("a tool that changes things was offered: %+v", list.Tools)
		}
	}
	if e := got[1].Error; e == nil || e.Code != -32602 {
		t.Errorf("a tool that is not offered is unknown: %+v", e)
	}
	if res := resultOf(t, got[2]); res.IsError {
		t.Errorf("an offered tool: %+v", res)
	}
}

func TestAnswerOneMessage(t *testing.T) {
	s := serverFor(fakeCore(t), "k")
	if b := s.Answer(context.Background(), []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)); b != nil {
		t.Errorf("a notification gets no reply: %s", b)
	}
	if b := s.Answer(context.Background(), []byte("  \n")); b != nil {
		t.Errorf("a blank line gets no reply: %s", b)
	}
	b := s.Answer(context.Background(), []byte(`{"jsonrpc":"2.0","id":7,"method":"ping"}`))
	if string(b) != `{"jsonrpc":"2.0","id":7,"result":{}}` {
		t.Errorf("ping: %s", b)
	}
	var null testReply
	if err := json.Unmarshal(s.Answer(context.Background(), []byte("{")), &null); err != nil || string(null.ID) != "null" || null.Error == nil || null.Error.Code != -32700 {
		t.Errorf("a message that is not JSON: %+v, %v", null, err)
	}
}

func TestServeEndsWhenInputCloses(t *testing.T) {
	s := serverFor(fakeCore(t), "k")
	var out strings.Builder
	s.Serve(context.Background(), io.NopCloser(strings.NewReader("")), &out)
	if out.Len() != 0 {
		t.Errorf("closed input should end the server quietly: %q", out.String())
	}
}

func TestLocalAlertsFollowTheClientsLogLevel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		in, send := io.Pipe()
		defer send.Close()
		var out strings.Builder
		emit := make(chan string)
		s := Server{FollowAlerts: func(ctx context.Context, show func(string)) {
			for {
				select {
				case msg := <-emit:
					show(msg)
				case <-ctx.Done():
					return
				}
			}
		}}
		go s.Serve(t.Context(), in, &out)
		put := func(line string) {
			t.Helper()
			if _, err := io.WriteString(send, line+"\n"); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
		}
		put(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`)
		if !strings.Contains(out.String(), `"logging":{}`) {
			t.Fatal(out.String())
		}
		put(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
		put(`{"jsonrpc":"2.0","id":2,"method":"logging/setLevel","params":{"level":"error"}}`)
		emit <- "quiet"
		synctest.Wait()
		put(`{"jsonrpc":"2.0","id":3,"method":"logging/setLevel","params":{"level":"warning"}}`)
		emit <- "Quota is low"
		synctest.Wait()
		send.Close()
		synctest.Wait()
		if strings.Contains(out.String(), "quiet") || strings.Count(out.String(), "notifications/message") != 1 || !strings.Contains(out.String(), "Quota is low") {
			t.Fatal(out.String())
		}
	})
}
