package mcpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/agenttools"
)

type httpReply struct {
	status int
	header http.Header
	body   string
	reply  testReply
}

func post(t *testing.T, s *Server, body string, headers map[string]string) httpReply {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	s.Post(rec, req)
	out := httpReply{status: rec.Code, header: rec.Header(), body: rec.Body.String()}
	if out.body != "" {
		if err := json.Unmarshal(rec.Body.Bytes(), &out.reply); err != nil {
			t.Fatalf("the reply is not JSON: %q", out.body)
		}
	}
	return out
}

func modern(method, name string) map[string]string {
	h := map[string]string{"MCP-Protocol-Version": "2026-07-28", "Mcp-Method": method}
	if name != "" {
		h["Mcp-Name"] = name
	}
	return h
}

func overHTTP(t *testing.T) *Server {
	s := serverFor(fakeCore(t), "k")
	s.Offer, s.Remote = agenttools.IsRemote, true
	return s
}

func TestPostAnswersEachEra(t *testing.T) {
	s := overHTTP(t)
	init := post(t, s, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`, nil)
	if init.status != http.StatusOK || init.header.Get("Content-Type") != "application/json" || init.reply.Error != nil {
		t.Fatalf("initialize without a version header: %d %v %s", init.status, init.header, init.body)
	}
	if init.header.Get("Mcp-Session-Id") != "" {
		t.Errorf("a session id was minted: %q", init.header.Get("Mcp-Session-Id"))
	}
	var result struct {
		ProtocolVersion string `json:"protocolVersion"`
		Instructions    string `json:"instructions"`
	}
	json.Unmarshal(init.reply.Result, &result)
	if result.ProtocolVersion != "2025-06-18" || strings.Contains(result.Instructions, "set_client_model") || strings.Contains(result.Instructions, "clients") {
		t.Errorf("initialize: %s", init.reply.Result)
	}
	note := post(t, s, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, map[string]string{"MCP-Protocol-Version": "2025-06-18", "Mcp-Session-Id": "from-another-server"})
	if note.status != http.StatusAccepted || note.body != "" {
		t.Errorf("a notification: %d %q", note.status, note.body)
	}
	legacy := post(t, s, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"status","arguments":{}}}`, map[string]string{"MCP-Protocol-Version": "2025-06-18"})
	if res := resultOf(t, legacy.reply); legacy.status != http.StatusOK || res.IsError || !strings.Contains(res.Content[0].Text, `"needs_you":1`) {
		t.Errorf("a legacy tools/call: %d %s", legacy.status, legacy.body)
	}
	if legacyUnknown := post(t, s, `{"jsonrpc":"2.0","id":3,"method":"resources/list"}`, map[string]string{"MCP-Protocol-Version": "2025-11-25"}); legacyUnknown.status != http.StatusOK || legacyUnknown.reply.Error.Code != -32601 {
		t.Errorf("a method a legacy client asks for that pluxy lacks: %d %s", legacyUnknown.status, legacyUnknown.body)
	}

	discover := post(t, s, `{"jsonrpc":"2.0","id":"d","method":"server/discover","params":{`+modernMeta+`}}`, modern("server/discover", ""))
	if discover.status != http.StatusOK || !strings.Contains(string(discover.reply.Result), `"resultType":"complete"`) {
		t.Errorf("server/discover: %d %s", discover.status, discover.body)
	}
	call := post(t, s, callLine(4, "models", `{}`), modern("tools/call", "models"))
	if res := resultOf(t, call.reply); call.status != http.StatusOK || res.IsError || res.ResultType != "complete" {
		t.Errorf("a modern tools/call: %d %s", call.status, call.body)
	}
	unknown := post(t, s, `{"jsonrpc":"2.0","id":5,"method":"resources/list","params":{`+modernMeta+`}}`, modern("resources/list", ""))
	if unknown.status != http.StatusNotFound || unknown.reply.Error == nil || unknown.reply.Error.Code != -32601 {
		t.Errorf("a method pluxy lacks: %d %s", unknown.status, unknown.body)
	}
}

func TestPostChecksTheHeadersAgainstTheBody(t *testing.T) {
	s := overHTTP(t)
	encoded := "=?base64?" + base64.StdEncoding.EncodeToString([]byte("models")) + "?="
	if ok := post(t, s, callLine(1, "models", `{}`), modern("tools/call", encoded)); ok.status != http.StatusOK || resultOf(t, ok.reply).IsError {
		t.Errorf("Mcp-Name in base64: %d %s", ok.status, ok.body)
	}
	for name, c := range map[string]struct {
		body    string
		headers map[string]string
	}{
		"version differs":     {callLine(1, "models", `{}`), map[string]string{"MCP-Protocol-Version": "2026-07-28", "Mcp-Method": "tools/call", "Mcp-Name": "models", "x": ""}},
		"no method header":    {callLine(1, "models", `{}`), map[string]string{"MCP-Protocol-Version": "2026-07-28", "Mcp-Name": "models"}},
		"method differs":      {callLine(1, "models", `{}`), modern("tools/list", "models")},
		"no name header":      {callLine(1, "models", `{}`), modern("tools/call", "")},
		"name differs":        {callLine(1, "models", `{}`), modern("tools/call", "status")},
		"bad base64":          {callLine(1, "models", `{}`), modern("tools/call", "=?base64?not base64?=")},
		"no _meta version":    {`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, modern("tools/list", "")},
		"legacy header":       {callLine(1, "models", `{}`), map[string]string{"MCP-Protocol-Version": "2025-11-25"}},
		"no header, _meta":    {callLine(1, "models", `{}`), nil},
		"non-ASCII in header": {callLine(1, "models", `{}`), modern("tools/call", "mödels")},
	} {
		if name == "version differs" {
			c.body = strings.Replace(c.body, "2026-07-28", "2025-11-25", 1)
		}
		got := post(t, s, c.body, c.headers)
		if got.status != http.StatusBadRequest || got.reply.Error == nil || got.reply.Error.Code != -32020 || string(got.reply.ID) != "1" {
			t.Errorf("%s: %d %s, want 400 with -32020 and the request's id", name, got.status, got.body)
		}
	}
	unsupported := post(t, s, callLine(1, "models", `{}`), map[string]string{"MCP-Protocol-Version": "1900-01-01"})
	if unsupported.status != http.StatusBadRequest || unsupported.reply.Error == nil || unsupported.reply.Error.Code != -32022 || !strings.Contains(string(mustJSON(unsupported.reply.Error.Data)), `"2026-07-28"`) {
		t.Errorf("an unsupported version: %d %s", unsupported.status, unsupported.body)
	}
}

func TestPostRefusesBadBodies(t *testing.T) {
	s := overHTTP(t)
	for name, c := range map[string]struct {
		body   string
		status int
		code   int
	}{
		"not JSON":   {`{"jsonrpc":`, http.StatusBadRequest, -32700},
		"a batch":    {`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`, http.StatusBadRequest, -32600},
		"a string":   {`"ping"`, http.StatusBadRequest, -32600},
		"too large":  {`{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":"` + strings.Repeat("a", MaxBody) + `"}}`, http.StatusRequestEntityTooLarge, -32600},
		"empty body": {``, http.StatusBadRequest, -32700},
	} {
		got := post(t, s, c.body, nil)
		if got.status != c.status || got.reply.Error == nil || got.reply.Error.Code != c.code {
			t.Errorf("%s: %d %s, want %d with %d", name, got.status, got.body, c.status, c.code)
		}
		if strings.Contains(got.body, `"id"`) {
			t.Errorf("%s: a transport error names an id: %s", name, got.body)
		}
	}
}

func TestOverHTTPToolsKeepThePromptsAndChangeNothing(t *testing.T) {
	s := overHTTP(t)
	list := post(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, nil)
	var tools struct {
		Tools []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			InputSchema struct {
				Properties map[string]any `json:"properties"`
			} `json:"inputSchema"`
		} `json:"tools"`
	}
	json.Unmarshal(list.reply.Result, &tools)
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
		if tool.Name == "request_detail" {
			if _, offered := tool.InputSchema.Properties["include_bodies"]; offered || strings.Contains(tool.Description, "include_bodies") {
				t.Errorf("request_detail offers the bodies over HTTP: %+v", tool)
			}
		}
	}
	if strings.Join(names, ",") != strings.Join(agenttools.Remote(), ",") {
		t.Errorf("tools over HTTP: %v, want %v", names, agenttools.Remote())
	}
	for _, name := range []string{"set_client_model", "clients"} {
		refused := post(t, s, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"`+name+`","arguments":{"tool":"claude-code","model":"m1"}}}`, nil)
		if refused.reply.Error == nil || refused.reply.Error.Code != -32602 {
			t.Errorf("%s over HTTP: %s", name, refused.body)
		}
	}
	for _, args := range []string{`{"id":"t9","include_bodies":true}`, `{"id":"t9","include_bodies":false}`} {
		got := post(t, s, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"request_detail","arguments":`+args+`}}`, nil)
		if res := resultOf(t, got.reply); !res.IsError || res.Content[0].Text != errBodiesHere.Error() {
			t.Errorf("request_detail %s over HTTP: %s", args, got.body)
		}
	}
	detail := post(t, s, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"request_detail","arguments":{"id":"t9"}}}`, nil)
	text := logOf(t, resultOf(t, detail.reply).Content[0].Text)
	for _, leaked := range []string{"my private prompt", "usage limit reached", "include_bodies", "203.0.113.9", "agent-secret", "=== HEADERS ===", "Authorization"} {
		if strings.Contains(text, leaked) {
			t.Errorf("request_detail over HTTP leaks %q: %s", leaked, text)
		}
	}
	for _, kept := range []string{"=== REQUEST INFO ===", "URL: /v1/messages", "=== UPSTREAM REQUEST ===", "Account: work", "=== UPSTREAM RESPONSE ===\nStatus: 429\nRetry-After: 60\n[43 bytes left out]\n", "=== RESPONSE ===\nStatus: 429\nContent-Type: application/json\n[53 bytes left out]\n", "bytes left out]"} {
		if !strings.Contains(text, kept) {
			t.Errorf("request_detail over HTTP lost %q: %s", kept, text)
		}
	}
	if n := strings.Count(text, "bytes left out]"); n != 4 {
		t.Errorf("request_detail over HTTP left out %d bodies, want the request, upstream request, upstream response and reply: %s", n, text)
	}
}

func TestRefreshQuotaOverHTTPReusesAMinuteOldReading(t *testing.T) {
	for _, remote := range []bool{true, false} {
		seen := &routes{}
		s := &Server{Management: seen, Remote: remote}
		if res := resultOf(t, exchangeWith(t, s, callLine(1, "refresh_quota", `{"account":"work"}`))[0]); res.IsError {
			t.Fatalf("remote %v: %+v", remote, res)
		}
		want := "GET /accounts/work/quota?"
		if remote {
			want += "max_age=60s"
		}
		if len(seen.paths) == 0 || seen.paths[0] != want {
			t.Errorf("remote %v: the quota route was called as %q, want %q", remote, seen.paths, want)
		}
	}
}

type routes struct{ paths []string }

func (r *routes) Call(_ context.Context, method, path string, query url.Values, _, _ any) ([]byte, error) {
	r.paths = append(r.paths, method+" "+path+"?"+query.Encode())
	return []byte(`{}`), nil
}

func TestToolArgumentsStayInTheirRoute(t *testing.T) {
	seen := &routes{}
	s := &Server{Management: seen}
	for i, c := range []string{
		callLine(1, "request_detail", `{"id":".."}`),
		callLine(2, "refresh_quota", `{"account":"."}`),
		callLine(3, "set_client_model", `{"tool":"..","model":"m"}`),
		callLine(4, "request_detail", `{"id":"../glance?x=1#y"}`),
		callLine(5, "route", `{"model":"m&model=other"}`),
		callLine(6, "quota", `{"provider":"p&extension=q"}`),
	} {
		res := resultOf(t, exchangeWith(t, s, c)[0])
		if i < 3 && (!res.IsError || !strings.Contains(res.Content[0].Text, "is not an id")) {
			t.Errorf("%s: %+v", c, res)
		}
	}
	want := []string{
		"GET /request-log-by-id/..%2Fglance%3Fx=1%23y?format=json",
		"GET /route?model=m%26model%3Dother",
		"GET /accounts?extension=p%26extension%3Dq",
	}
	if strings.Join(seen.paths, "\n") != strings.Join(want, "\n") {
		t.Errorf("the routes the tools called:\n%s\nwant:\n%s", strings.Join(seen.paths, "\n"), strings.Join(want, "\n"))
	}
}

func TestHasOrigin(t *testing.T) {
	for origin, want := range map[string]bool{
		"":                         false,
		"http://core.example:7589": true,
		"http://evil.example":      true,
		"null":                     true,
		"(empty)":                  true,
	} {
		r := httptest.NewRequest(http.MethodPost, "http://core.example:7589/mcp", nil)
		switch origin {
		case "":
		case "(empty)":
			r.Header["Origin"] = []string{""}
		default:
			r.Header.Set("Origin", origin)
		}
		if got := HasOrigin(r); got != want {
			t.Errorf("Origin %q: %v, want %v", origin, got, want)
		}
	}
}

func TestWriteErrorHasNoID(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteError(rec, http.StatusForbidden, CodeInvalidRequest, "no")
	b, _ := io.ReadAll(rec.Body)
	if rec.Code != http.StatusForbidden || string(b) != `{"jsonrpc":"2.0","error":{"code":-32600,"message":"no"}}` || rec.Header().Get("Content-Type") != "application/json" {
		t.Errorf("%d %s %v", rec.Code, b, rec.Header())
	}
}
