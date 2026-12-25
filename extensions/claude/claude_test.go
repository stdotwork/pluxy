package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/wirecase/wirecasetest"
)

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func jsonEqual(a, b json.RawMessage) bool {
	var x, y any
	_ = json.Unmarshal(a, &x)
	_ = json.Unmarshal(b, &y)
	ja, _ := json.Marshal(x)
	jb, _ := json.Marshal(y)
	return string(ja) == string(jb)
}

func TestBuildBodyTranslatesEffort(t *testing.T) {
	req := llm.Request{
		Model:   "claude-opus-4-6",
		Items:   []llm.Item{{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "Hi"}}}},
		Options: llm.Options{ReasoningEffort: "medium"},
		Native:  &llm.Native{Format: llm.FormatOpenAIChat, Body: json.RawMessage(`{}`)},
	}
	body, tr, err := buildBody(req)
	if err != nil {
		t.Fatal(err)
	}
	if tr.Passthrough || tr.From != llm.FormatOpenAIChat || len(tr.Losses) != 0 {
		t.Errorf("translation = %+v, want a translation from Chat with no losses", tr)
	}
	if !strings.Contains(string(body), `"output_config":{"effort":"medium"}`) {
		t.Errorf("body %s has no effort", body)
	}
}

func TestBuildBodyPassesMessagesThrough(t *testing.T) {
	in := `{"model":"claude-test","max_tokens":10,"messages":[{"role":"assistant","content":[{"type":"thinking","thinking":"x","signature":"Esig"}]},{"role":"user","content":[{"type":"text","text":"go on","cache_control":{"type":"ephemeral","ttl":"1h"}}]}]}`
	body, tr, err := buildBody(llm.Request{Model: "claude-test", Native: &llm.Native{Format: llm.FormatAnthropicMessages, Body: json.RawMessage(in)}})
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != in || !tr.Passthrough {
		t.Errorf("passthrough %v, body %s; want the client's body unchanged", tr.Passthrough, body)
	}
}

func response(status int, headers map[string]string, body string) *http.Response {
	h := http.Header{}
	for k, v := range headers {
		h.Set(k, v)
	}
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Header: h, Body: io.NopCloser(strings.NewReader(body))}
}

func TestUpstreamError(t *testing.T) {
	reset := time.Now().Add(90 * time.Minute).Unix()
	for _, c := range []struct {
		name      string
		resp      *http.Response
		code      string
		scope     string
		retryable bool
		minWaitMS int64
	}{
		{"overloaded", response(529, nil, `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`), llm.CodeUnavailable, llm.ScopeEndpoint, true, 0},
		{"rate limit", response(429, map[string]string{"Retry-After": "20"}, `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`), llm.CodeRateLimit, llm.ScopeModel, true, 20000},
		{"subscription window used up", response(429, map[string]string{
			"Anthropic-Ratelimit-Unified-Status": "rejected", "Anthropic-Ratelimit-Unified-Reset": itoa(int(reset)),
		}, `{"type":"error","error":{"type":"rate_limit_error","message":"limit reached"}}`), llm.CodeQuota, llm.ScopeCredential, true, 80 * 60 * 1000},
		{"bad key", response(401, nil, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`), llm.CodeAuth, llm.ScopeCredential, true, 0},
		{"another resource whose ID holds the model's name", response(404, nil, `{"type":"error","error":{"type":"not_found_error","message":"file: file_claude-nope"}}`), llm.CodeNotFound, llm.ScopeModel, false, 0},
		{"unknown model", response(404, nil, `{"type":"error","error":{"type":"not_found_error","message":"model: claude-nope"}}`), llm.CodeNotFound, llm.ScopeModel, true, 0},
		{"server error", response(500, nil, `{"type":"error","error":{"type":"api_error","message":"boom"}}`), llm.CodeUpstream, llm.ScopeEndpoint, false, 0},
		{"bad request", response(400, nil, `{"type":"error","error":{"type":"invalid_request_error","message":"bad"}}`), llm.CodeInvalidRequest, llm.ScopeRequest, false, 0},
	} {
		e := replyError(c.resp, "claude-nope", false)
		if e.Code != c.code || e.Scope != c.scope || e.Retryable != c.retryable || e.RetryAfterMS < c.minWaitMS || e.ProviderCode == "" {
			t.Errorf("%s: got %+v; want code %s, scope %s, retryable %v, wait at least %d ms", c.name, e, c.code, c.scope, c.retryable, c.minWaitMS)
		}
	}
}

func TestUpstreamErrorSharedWindow(t *testing.T) {
	reset := time.Now().Add(5 * time.Hour).Unix()
	resp := func() *http.Response {
		return response(429, map[string]string{"Anthropic-Ratelimit-Unified-5h-Status": "rejected", "Anthropic-Ratelimit-Unified-5h-Reset": itoa(int(reset))},
			`{"type":"error","error":{"type":"rate_limit_error","message":"limit reached"}}`)
	}
	e := replyError(resp(), "claude-x", false)
	if e.Code != llm.CodeQuota || e.Scope != llm.ScopeCredential || e.QuotaWindowMinutes != 300 || e.RetryAfterMS < 4*60*60*1000 {
		t.Errorf("got %+v; want the account's quota with the 5-hour window and its reset", e)
	}
	if e := replyError(resp(), "claude-x", true); e.Code != llm.CodeQuota || e.Scope != llm.ScopeModel || e.QuotaWindowMinutes != 300 {
		t.Errorf("model-level cooling: got %+v; want the quota kept on the model", e)
	}
}

func TestWithBeta(t *testing.T) {
	for in, want := range map[string]string{
		"":               oauthBeta,
		"a, b":           "a,b," + oauthBeta,
		"a," + oauthBeta: "a," + oauthBeta,
	} {
		if got := withBeta(in, oauthBeta); got != want {
			t.Errorf("withBeta(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAPIKeyLoginErrorHidesTrimmedKey(t *testing.T) {
	const key = "sk-ant-api-echoed"
	srv := httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"bad key `+r.Header.Get("X-Api-Key")+`"}}`)
	})))
	defer srv.Close()
	_, err := apiKeyLogin(context.Background(), settings{BaseURL: srv.URL}, "  "+key+"\n")
	var e *llm.Error
	if !errors.As(err, &e) {
		t.Fatalf("err = %v, want an *llm.Error", err)
	}
	if strings.Contains(e.Message, key) || strings.Contains(string(e.Raw), key) {
		t.Errorf("error shows the key: message %q, raw %s", e.Message, e.Raw)
	}
}

func TestCacheBreakpoints(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"system and last message",
			`{"system":[{"type":"text","text":"S"}],"messages":[{"role":"user","content":[{"type":"text","text":"a"}]},{"role":"assistant","content":[{"type":"text","text":"b"},{"type":"thinking","thinking":"t","signature":"E"}]}]}`,
			`{"system":[{"type":"text","text":"S","cache_control":{"type":"ephemeral"}}],"messages":[{"role":"user","content":[{"type":"text","text":"a"}]},{"role":"assistant","content":[{"type":"text","text":"b","cache_control":{"type":"ephemeral"}},{"type":"thinking","thinking":"t","signature":"E"}]}]}`},
		{"last tool without system, property named cache_control",
			`{"tools":[{"name":"f","input_schema":{"type":"object","properties":{"cache_control":{"type":"string"}}}}],"messages":[{"role":"user","content":[{"type":"text","text":"a"}]}]}`,
			`{"tools":[{"name":"f","input_schema":{"type":"object","properties":{"cache_control":{"type":"string"}}},"cache_control":{"type":"ephemeral"}}],"messages":[{"role":"user","content":[{"type":"text","text":"a","cache_control":{"type":"ephemeral"}}]}]}`},
		{"already marked",
			`{"system":[{"type":"text","text":"S","cache_control":{"type":"ephemeral"}}],"messages":[{"role":"user","content":[{"type":"text","text":"a"}]}]}`,
			`{"system":[{"type":"text","text":"S","cache_control":{"type":"ephemeral"}}],"messages":[{"role":"user","content":[{"type":"text","text":"a"}]}]}`},
	} {
		out, err := addCacheBreakpointsTTL([]byte(c.in), cacheTTL5m)
		if err != nil {
			t.Fatal(err)
		}
		if !jsonEqual(out, json.RawMessage(c.want)) {
			t.Errorf("%s:\n got %s\nwant %s", c.name, out, c.want)
		}
	}
}

func TestAccountClosedMapping(t *testing.T) {
	for _, c := range []struct {
		name      string
		status    int
		body      string
		code      string
		scope     string
		retryable bool
	}{
		{"400 org disabled (captured, CLIProxyAPI #2442)", 400, `{"type":"error","error":{"type":"invalid_request_error","message":"This organization has been disabled."},"request_id":"req_011CZam6yhqAXwtsQmHZ4Yuc"}`, llm.CodeAccountClosed, llm.ScopeCredential, true},
		{"403 org disabled (from OmniRoute's classifier tests)", 403, `{"type":"error","error":{"type":"permission_error","message":"Your organization has been disabled."}}`, llm.CodeAccountClosed, llm.ScopeCredential, true},
		{"400 account disabled (CLIProxyAPI PR #3268 tests)", 400, `{"type":"error","error":{"type":"invalid_request_error","message":"Account has been disabled"}}`, llm.CodeAccountClosed, llm.ScopeCredential, true},
		{"403 request not allowed guard", 403, `{"type":"error","error":{"type":"permission_error","message":"Request not allowed"}}`, llm.CodePermission, llm.ScopeCredential, true},
		{"400 plain invalid request guard", 400, `{"type":"error","error":{"type":"invalid_request_error","message":"bad"}}`, llm.CodeInvalidRequest, llm.ScopeRequest, false},
		{"401 bad key guard", 401, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`, llm.CodeAuth, llm.ScopeCredential, true},
	} {
		e := replyError(response(c.status, nil, c.body), "claude-sonnet-4-5", false)
		if e.Code != c.code || e.Scope != c.scope || e.Retryable != c.retryable {
			t.Errorf("%s: got code=%s scope=%s retryable=%v, want code=%s scope=%s retryable=%v",
				c.name, e.Code, e.Scope, e.Retryable, c.code, c.scope, c.retryable)
		}
	}
}

func TestOutOfCreditMapping(t *testing.T) {
	for _, c := range []struct {
		name      string
		status    int
		body      string
		code      string
		scope     string
		retryable bool
	}{
		{"400 credit balance too low", 400, `{"type":"error","error":{"type":"invalid_request_error","message":"Your credit balance is too low to access the Anthropic API. Please go to Plans & Billing to upgrade or purchase credits."}}`, llm.CodePermission, llm.ScopeCredential, true},
		{"400 credit balance, case and spaces", 400, `{"type":"error","error":{"type":"invalid_request_error","message":"  YOUR CREDIT BALANCE IS TOO LOW "}}`, llm.CodePermission, llm.ScopeCredential, true},
		{"400 credit balance named later in the message", 400, `{"type":"error","error":{"type":"invalid_request_error","message":"bad request: your credit balance is too low"}}`, llm.CodeInvalidRequest, llm.ScopeRequest, false},
		{"402", 402, `{"type":"error","error":{"type":"billing_error","message":"Payment required"}}`, llm.CodePermission, llm.ScopeCredential, true},
		{"402 without a body", 402, ``, llm.CodePermission, llm.ScopeCredential, true},
		{"401 credit balance wording stays an auth failure", 401, `{"type":"error","error":{"type":"authentication_error","message":"Your credit balance is too low"}}`, llm.CodeAuth, llm.ScopeCredential, true},
		{"400 org disabled still closes the account", 400, `{"type":"error","error":{"type":"invalid_request_error","message":"This organization has been disabled."}}`, llm.CodeAccountClosed, llm.ScopeCredential, true},
		{"402 account_deactivated type still closes the account", 402, `{"type":"error","error":{"type":"account_deactivated","message":"closed"}}`, llm.CodeAccountClosed, llm.ScopeCredential, true},
		{"429 account_deactivated type still closes the account", 429, `{"type":"error","error":{"type":"account_deactivated","message":"closed"}}`, llm.CodeAccountClosed, llm.ScopeCredential, true},
		{"429 long context without extra usage", 429, `{"type":"error","error":{"type":"rate_limit_error","message":"Extra usage is required for long context requests."}}`, llm.CodeUnsupported, llm.ScopeCredential, true},
		{"429 long context without usage credits", 429, `{"type":"error","error":{"type":"rate_limit_error","message":"Usage credits are required for long context requests."}}`, llm.CodeUnsupported, llm.ScopeCredential, true},
		{"400 prompt too long is not out of credit", 400, `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 210000 tokens > 200000 maximum"}}`, llm.CodeInvalidRequest, llm.ScopeRequest, false},
	} {
		e := replyError(response(c.status, nil, c.body), "claude-sonnet-4-5", false)
		if e.Code != c.code || e.Scope != c.scope || e.Retryable != c.retryable {
			t.Errorf("%s: got code=%s scope=%s retryable=%v, want code=%s scope=%s retryable=%v",
				c.name, e.Code, e.Scope, e.Retryable, c.code, c.scope, c.retryable)
		}
	}
	e := replyError(response(400, nil, `{"type":"error","error":{"type":"invalid_request_error","message":"Your credit balance is too low to access the Anthropic API."}}`), "claude-sonnet-4-5", false)
	if e.Status != 400 || e.Message != "Your credit balance is too low to access the Anthropic API." || e.ProviderCode != "invalid_request_error" {
		t.Errorf("the upstream's status, message and type are kept: %+v", e)
	}
}

func TestCloudflareChallenge(t *testing.T) {
	for _, c := range []struct {
		name    string
		status  int
		headers map[string]string
		body    string
		want    bool
	}{
		{"header on 403", 403, map[string]string{"Cf-Mitigated": "challenge"}, `<html></html>`, true},
		{"header on 401", 401, map[string]string{"Cf-Mitigated": " Challenge "}, ``, true},
		{"challenge platform script on 403", 403, nil, `<script src="/cdn-cgi/challenge-platform/h/b/orchestrate/jsch/v1"></script>`, true},
		{"cf-mitigated in an HTML body on 429", 429, nil, `<html><meta name="cf-mitigated" content="challenge"></html>`, true},
		{"challenge words inside a JSON error", 400, nil, `{"error":{"type":"invalid_request_error","message":"unknown field challenge-platform"}}`, false},
		{"just a moment and cloudflare inside a JSON error", 403, nil, `{"error":{"message":"Just a moment: cloudflare is slow"}}`, false},
		{"cloudflare challenge words on 400", 400, nil, `Attention: Cloudflare Challenge`, true},
		{"just a moment page", 403, nil, `<title>Just a moment...</title><body>Cloudflare</body>`, true},
		{"just a moment without cloudflare", 403, nil, `Just a moment, please`, false},
		{"cloudflare without just a moment", 403, nil, `{"error":{"message":"blocked by cloudflare"}}`, false},
		{"marker on a 5xx", 503, map[string]string{"Cf-Mitigated": "challenge"}, `challenge-platform`, false},
		{"other mitigation", 403, map[string]string{"Cf-Mitigated": "block"}, ``, false},
		{"plain 403", 403, nil, `{"type":"error","error":{"type":"permission_error","message":"Request not allowed"}}`, false},
	} {
		e := replyError(response(c.status, c.headers, c.body), "claude-sonnet-4-5", false)
		got := e.Code == llm.CodeUnavailable && e.Scope == llm.ScopeCredential && e.Retryable &&
			e.Message == "the provider's site answered with a Cloudflare challenge"
		if got != c.want {
			t.Errorf("%s: %+v; want a challenge: %v", c.name, e, c.want)
		}
	}
}

func TestReplyErrorReadsAnthropicsTypeNotAGatewaysCode(t *testing.T) {
	body := `{"type":"error","error":{"type":"not_found_error","code":"model_not_found","message":"no such thing"}}`
	e := replyError(response(404, nil, body), "claude-sonnet-4-5", false)
	if e.ProviderCode != "not_found_error" || e.Retryable {
		t.Errorf("404 with a gateway code: provider code %q retryable %v, want not_found_error and not retryable", e.ProviderCode, e.Retryable)
	}
	e = replyError(response(400, nil, `{"type":"error","error":{"type":"invalid_request_error","code":"model_cooldown","message":"bad"}}`), "claude-sonnet-4-5", false)
	if e.ProviderCode != "invalid_request_error" {
		t.Errorf("400 with a gateway code: provider code %q, want invalid_request_error", e.ProviderCode)
	}
	e = replyError(response(400, nil, `{"type":"error","error":{"message":"bad"}}`), "claude-sonnet-4-5", false)
	if e.ProviderCode != "" {
		t.Errorf("400 with no error type: provider code %q, want none", e.ProviderCode)
	}
}
