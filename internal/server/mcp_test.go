package server

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/internal/mcpserver"
	"github.com/stdotwork/pluxy/internal/quotasource"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	mcpTestAgentKey = "pa-agent-key-for-mcp-tests-000"
	mcpTestList     = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	mcpTestStatus   = `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"status","arguments":{}}}`
)

type glanceOnly struct{}

func (g glanceOnly) Call(_ context.Context, method, path string, _ url.Values, _, _ any) ([]byte, error) {
	if path == "/glance" {
		return []byte(`{"needs_you":0,"pools":[]}`), nil
	}
	return []byte(`{"accounts":[]}`), nil
}

func mcpTestHandler(t *testing.T) (http.Handler, *[]*http.Request) {
	t.Helper()
	cfg := &Config{ClientKeys: []string{quotaTestClientKey}, QuotaKeys: []string{quotaTestQuotaKey}, AgentKeys: []string{mcpTestAgentKey}}
	cfg.prepareClientKeys()
	cfg.prepareQuotaKeys()
	cfg.prepareAgentKeys()
	attempt := func(_ context.Context, _ string, _ protocol.Account, req llm.Request) route.Stream {
		return &events{evs: hello(req)}
	}
	router, err := route.New(route.Config{}, []route.Account{{ID: "work"}}, attempt, nil)
	if err != nil {
		t.Fatal(err)
	}
	var callers []*http.Request
	g := &Generation{Config: cfg, Router: router, Attempt: attempt, Quota: quotasource.Empty, AgentTools: func(caller *http.Request) mcpserver.Management {
		callers = append(callers, caller)
		return glanceOnly{}
	}}
	return NewHandler(fixedSource{g}, nil), &callers
}

func mcpRequest(h http.Handler, method, from, key, body string, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://core.example:7589"+MCPPath, strings.NewReader(body))
	r.RemoteAddr = net.JoinHostPort(from, "4321")
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	return serveMCPRequest(h, r)
}

func serveMCPRequest(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestAgentKeyReachesTheToolsAndNothingElse(t *testing.T) {
	h, callers := mcpTestHandler(t)
	const from = "203.0.113.20"
	w := mcpRequest(h, http.MethodPost, from, mcpTestAgentKey, mcpTestStatus, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `\"needs_you\":0`) || w.Header().Get("Mcp-Session-Id") != "" {
		t.Fatalf("status with the agent key: %d %v %s", w.Code, w.Header(), w.Body)
	}
	if len(*callers) != 1 || (*callers)[0].RemoteAddr != net.JoinHostPort(from, "4321") {
		t.Errorf("the tools were not given the agent's own request: %v", *callers)
	}
	list := mcpRequest(h, http.MethodPost, from, "", mcpTestList, map[string]string{"X-Api-Key": mcpTestAgentKey})
	if list.Code != http.StatusOK || strings.Contains(list.Body.String(), "set_client_model") || strings.Contains(list.Body.String(), `"name":"clients"`) || !strings.Contains(list.Body.String(), `"name":"status"`) {
		t.Errorf("tools/list with the agent key in x-api-key: %d %s", list.Code, list.Body)
	}

	for _, c := range []struct{ method, path, body string }{
		{http.MethodPost, "/v1/chat/completions", chatBody},
		{http.MethodPost, "/v1/messages", `{"model":"m","max_tokens":5,"messages":[{"role":"user","content":"hi"}]}`},
		{http.MethodGet, "/v1/models", ""},
		{http.MethodGet, QuotaPath, ""},
	} {
		if rec := quotaRequest(h, c.method, c.path, mcpTestAgentKey, c.body, false); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s with the agent key: %d, want 401: %s", c.method, c.path, rec.Code, rec.Body)
		}
	}
}

func TestMCPRefusals(t *testing.T) {
	h, callers := mcpTestHandler(t)
	for name, c := range map[string]struct {
		method, key string
		headers     map[string]string
		status      int
		message     string
		auth        string
	}{
		"no key":       {http.MethodPost, "", nil, http.StatusUnauthorized, "missing agent key", `Bearer realm="pluxy"`},
		"wrong key":    {http.MethodPost, "pa-wrong", nil, http.StatusUnauthorized, "invalid agent key", `Bearer realm="pluxy", error="invalid_token"`},
		"client key":   {http.MethodPost, quotaTestClientKey, nil, http.StatusUnauthorized, "this route takes an agent key, not a client key or a quota key: make one with pluxy key agent add", `Bearer realm="pluxy", error="invalid_token"`},
		"quota key":    {http.MethodPost, quotaTestQuotaKey, nil, http.StatusUnauthorized, "this route takes an agent key", `Bearer realm="pluxy", error="invalid_token"`},
		"GET":          {http.MethodGet, mcpTestAgentKey, nil, http.StatusMethodNotAllowed, "/mcp takes POST, not GET", ""},
		"DELETE":       {http.MethodDelete, mcpTestAgentKey, nil, http.StatusMethodNotAllowed, "/mcp takes POST, not DELETE", ""},
		"other origin": {http.MethodPost, mcpTestAgentKey, map[string]string{"Origin": "http://evil.example"}, http.StatusForbidden, "a request with an Origin header", ""},
		"own origin":   {http.MethodPost, mcpTestAgentKey, map[string]string{"Origin": "http://core.example:7589"}, http.StatusForbidden, "a request with an Origin header", ""},
		"empty origin": {http.MethodPost, mcpTestAgentKey, map[string]string{"Origin": ""}, http.StatusForbidden, "a request with an Origin header", ""},
	} {
		w := mcpRequest(h, c.method, "127.0.0.1", c.key, mcpTestStatus, c.headers)
		if w.Code != c.status || w.Header().Get("Content-Type") != "application/json" || !strings.Contains(w.Body.String(), c.message) || !strings.HasPrefix(w.Body.String(), `{"jsonrpc":"2.0","error":{"code":-32600,`) {
			t.Errorf("%s: %d %s, want %d with %q", name, w.Code, w.Body, c.status, c.message)
		}
		if got := w.Header().Get("WWW-Authenticate"); got != c.auth {
			t.Errorf("%s: WWW-Authenticate %q, want %q", name, got, c.auth)
		}
		if c.status == http.StatusMethodNotAllowed && w.Header().Get("Allow") != http.MethodPost {
			t.Errorf("%s: Allow %q", name, w.Header().Get("Allow"))
		}
	}
	if len(*callers) != 0 {
		t.Errorf("a refused request reached the tools %d times", len(*callers))
	}
	rebound := httptest.NewRequest(http.MethodPost, "http://rebound.example:7589"+MCPPath, strings.NewReader(mcpTestStatus))
	rebound.RemoteAddr = "127.0.0.1:4321"
	rebound.Header.Set("Authorization", "Bearer "+mcpTestAgentKey)
	rebound.Header.Set("Origin", "http://rebound.example:7589")
	if w := serveMCPRequest(h, rebound); w.Code != http.StatusForbidden {
		t.Errorf("a page on a rebound name, whose Origin matches its Host: %d %s, want 403", w.Code, w.Body)
	}
	if w := mcpRequest(h, http.MethodPost, "127.0.0.1", mcpTestAgentKey, mcpTestStatus, nil); w.Code != http.StatusOK {
		t.Errorf("a request with no Origin: %d %s", w.Code, w.Body)
	}
}

func TestWrongAgentKeysAreBlockedOnTheirOwnCount(t *testing.T) {
	h, _ := mcpTestHandler(t)
	const from = "198.51.100.30"
	for range lockoutFailures {
		if w := mcpRequest(h, http.MethodPost, from, anotherWrongKey(), mcpTestStatus, nil); w.Code != http.StatusUnauthorized {
			t.Fatalf("a wrong agent key: %d %s", w.Code, w.Body)
		}
	}
	w := mcpRequest(h, http.MethodPost, from, mcpTestAgentKey, mcpTestStatus, nil)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" || !strings.Contains(w.Body.String(), "too many failed agent keys") {
		t.Errorf("the right agent key after %d wrong ones: %d %v %s, want 429", lockoutFailures, w.Code, w.Header(), w.Body)
	}
	if w := clientCall(h, from, quotaTestClientKey); w.Code != http.StatusOK {
		t.Errorf("a client key from the same address: %d %s, want 200", w.Code, w.Body)
	}
	if w := quotaCall(h, from, quotaTestQuotaKey); w.Code != http.StatusOK {
		t.Errorf("a quota key from the same address: %d, want 200", w.Code)
	}
	for range lockoutFailures + 1 {
		if w := mcpRequest(h, http.MethodPost, "127.0.0.1", anotherWrongKey(), mcpTestStatus, nil); w.Code != http.StatusUnauthorized {
			t.Fatalf("a wrong agent key from core's own computer: %d", w.Code)
		}
	}
	if w := mcpRequest(h, http.MethodPost, "127.0.0.1", mcpTestAgentKey, mcpTestStatus, nil); w.Code != http.StatusOK {
		t.Errorf("the right agent key from core's own computer, which is not counted: %d", w.Code)
	}
}

func TestAgentKeysInConfig(t *testing.T) {
	base := `{"listen":"127.0.0.1:0","client_keys":["` + quotaTestClientKey + `"],"quota_keys":["` + quotaTestQuotaKey + `"],"management_key":"m-key-long-enough-1234","agent_keys":%s}`
	for _, tc := range []struct {
		keys, refused, notice string
	}{
		{keys: `["` + mcpTestAgentKey + `"]`},
		{keys: `["pa-short"]`, notice: "agent_keys entry 1 is shorter than 16 characters: a short key is easier to guess; replace it with a random key (pluxy key agent add makes one)"},
		{keys: `["` + mcpTestAgentKey + `","` + mcpTestAgentKey + `"]`, notice: "agent_keys entry 1 is listed more than once (entries 1, 2)"},
		{keys: `["m-key-long-enough-1234"]`, notice: "agent_keys entry 1 is the same as management_key: anyone with this agent key also holds"},
		{keys: `["` + quotaTestClientKey + `"]`, refused: "agent_keys entry 1 is also a client key, which can do everything a client key does"},
		{keys: `["` + quotaTestQuotaKey + `"]`, refused: "agent_keys entry 1 is also a quota key"},
		{keys: `[""]`, refused: "agent_keys entry 1 is empty: remove it, or put a key there (pluxy key agent add makes one)"},
		{keys: `[" pa-padded-key-0123456789 "]`, refused: "agent_keys entry 1 has leading or trailing whitespace"},
	} {
		cfg, err := ParseConfig([]byte(strings.Replace(base, "%s", tc.keys, 1)), "config.json")
		switch {
		case tc.refused != "":
			if err == nil || !strings.Contains(err.Error(), tc.refused) {
				t.Errorf("%s: err = %v, want %q", tc.keys, err, tc.refused)
			}
			continue
		case err != nil:
			t.Errorf("%s: %v", tc.keys, err)
			continue
		}
		joined := strings.Join(cfg.Notices, "\n")
		if tc.notice != "" && !strings.Contains(joined, tc.notice) {
			t.Errorf("%s: notices %q, want %q", tc.keys, cfg.Notices, tc.notice)
		}
		if tc.notice == "" && strings.Contains(joined, "agent_keys") {
			t.Errorf("%s: notices %q", tc.keys, cfg.Notices)
		}
		if cfg.isClientKey(mcpTestAgentKey) || cfg.isQuotaKey(mcpTestAgentKey) {
			t.Errorf("%s: an agent key passes as a client key or a quota key", tc.keys)
		}
	}
	if _, err := ParseConfig([]byte(strings.Replace(base, "%s", `["`+mcpTestAgentKey+`"],"client_key_labels":{"x":"`+mcpTestAgentKey+`"}`, 1)), "config.json"); err == nil {
		t.Error("a label that is an agent key was taken")
	}
}

func TestWrongAgentKeysTailscaleHandsOverAreCountedTogether(t *testing.T) {
	fakeSocketOwner(t, false)
	fakeTailscaleHandOver(t, true)
	h, _ := mcpTestHandler(t)
	for i := range lockoutProxyFailures {
		if w := mcpRequest(h, http.MethodPost, "127.0.0.1", anotherWrongKey(), mcpTestStatus, nil); w.Code != http.StatusUnauthorized {
			t.Fatalf("wrong agent key %d Tailscale handed over: %d %s, want 401", i+1, w.Code, w.Body)
		}
	}
	w := mcpRequest(h, http.MethodPost, "127.0.0.1", mcpTestAgentKey, mcpTestStatus, nil)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "1800" {
		t.Errorf("the right agent key after %d wrong ones Tailscale handed over: %d %v %s, want 429 with Retry-After 1800", lockoutProxyFailures, w.Code, w.Header(), w.Body)
	}
	if w := clientCall(h, "127.0.0.1", quotaTestClientKey); w.Code != http.StatusOK {
		t.Errorf("a client key Tailscale handed over, on a count of its own: %d %s, want 200", w.Code, w.Body)
	}
	fakeTailscaleHandOver(t, false)
	if w := mcpRequest(h, http.MethodPost, "127.0.0.1", mcpTestAgentKey, mcpTestStatus, nil); w.Code != http.StatusOK {
		t.Errorf("the right agent key from this machine, not handed over: %d %s, want 200", w.Code, w.Body)
	}
}
