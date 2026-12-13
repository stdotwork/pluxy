package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func TestIsFast(t *testing.T) {
	for _, c := range []struct {
		body, betas string
		want        bool
	}{
		{`{"speed":"fast"}`, "", true},
		{`{"speed":" FAST "}`, "", true},
		{`{"speed":"standard"}`, "", false},
		{`{"speed":true}`, "", false},
		{`{}`, "a, fast-mode-2026-02-01", true},
		{`{}`, "fast-mode-2026-02-02", false},
		{`not json`, "", false},
	} {
		if got := isFast([]byte(c.body), c.betas); got != c.want {
			t.Errorf("isFast(%s, %q) = %v, want %v", c.body, c.betas, got, c.want)
		}
	}
}

func TestFastCredits429(t *testing.T) {
	for _, c := range []struct {
		body    string
		headers map[string]string
		cooling bool
		scope   string
	}{
		{`{"type":"error","error":{"type":"rate_limit_error","message":"Usage credits are required for fast mode."}}`, nil, false, llm.ScopeRequest},
		{`{"type":"error","error":{"type":"rate_limit_error","message":"Fast mode requires usage credits"}}`, nil, false, llm.ScopeRequest},
		{`Fast request rejected`, nil, false, llm.ScopeRequest},
		{`{"type":"error","error":{"type":"rate_limit_error","message":"Number of requests has exceeded your rate limit."}}`, nil, false, llm.ScopeModel},
		{`{"type":"error","error":{"type":"rate_limit_error","message":"This organization has exceeded its usage limit."}}`, nil, false, llm.ScopeModel},
		{`{"type":"error","error":{"type":"rate_limit_error","message":"Usage credits are required for fast mode."}}`,
			map[string]string{"Anthropic-Ratelimit-Unified-5h-Status": "rejected"}, false, llm.ScopeCredential},
		{`{"type":"error","error":{"type":"rate_limit_error","message":"Usage credits are required for fast mode."}}`,
			map[string]string{"Anthropic-Ratelimit-Unified-5h-Status": "rejected"}, true, llm.ScopeRequest},
	} {
		if e := replyError(response(429, c.headers, c.body), "claude-x", c.cooling); e.Scope != c.scope || e.Status != 429 {
			t.Errorf("%s (cooling %v): got %+v, want scope %s", c.body, c.cooling, e, c.scope)
		}
	}
	if e := replyError(response(500, nil, `{"error":{"message":"Usage credits are required for fast mode."}}`), "claude-x", false); e.Scope != llm.ScopeEndpoint {
		t.Errorf("500: got %+v, want scope endpoint", e)
	}
}

func TestAFastRequestsFailureIsTheAccountsUnlessItNeedsCredits(t *testing.T) {
	var status int
	var body string
	old := client.Transport
	client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	t.Cleanup(func() { client.Transport = old })
	s, err := readSettings(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name   string
		status int
		body   string
		code   string
		scope  string
	}{
		{"refused key", 401, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`, llm.CodeAuth, llm.ScopeCredential},
		{"rate limit", 429, `{"type":"error","error":{"type":"rate_limit_error","message":"Number of requests has exceeded your rate limit."}}`, llm.CodeRateLimit, llm.ScopeModel},
		{"overload", 529, `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`, llm.CodeUnavailable, llm.ScopeEndpoint},
		{"fast mode needs usage credits", 429, `{"type":"error","error":{"type":"rate_limit_error","message":"Usage credits are required for fast mode."}}`, llm.CodeRateLimit, llm.ScopeRequest},
		{"fast mode not offered to the organization", 403, `{"type":"error","error":{"type":"permission_error","message":"Fast mode is not available for your organization."}}`, llm.CodePermission, llm.ScopeRequest},
		{"fast mode credits used up", 402, `{"type":"error","error":{"type":"billing_error","message":"Fast mode requires usage credits."}}`, llm.CodePermission, llm.ScopeRequest},
		{"fast-mode beta refused", 403, `{"type":"error","error":{"type":"permission_error","message":"You do not have access to the fast-mode-2026-02-01 beta."}}`, llm.CodePermission, llm.ScopeRequest},
		{"account refused", 403, `{"type":"error","error":{"type":"permission_error","message":"Your API key does not have permission to use the specified resource."}}`, llm.CodePermission, llm.ScopeCredential},
		{"organization disabled", 400, `{"type":"error","error":{"type":"invalid_request_error","message":"This organization has been disabled."}}`, llm.CodeAccountClosed, llm.ScopeCredential},
	} {
		t.Run(c.name, func(t *testing.T) {
			status, body = c.status, c.body
			call := sdk.Call{
				Account: protocol.Account{ID: "a", Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-ant-api-test"}},
				Request: llm.Request{Model: "claude-test", Native: &llm.Native{Format: llm.FormatAnthropicMessages}},
			}
			_, err := post(context.Background(), call, s, "/v1/messages", []byte(`{"speed":"fast","messages":[]}`), true, false, &sdk.Stream{})
			if e := llmError(t, err); e.Code != c.code || e.Scope != c.scope {
				t.Errorf("got %s on %s, want %s on %s", e.Code, e.Scope, c.code, c.scope)
			}
		})
	}
}

func TestPostSeesFastModeBeforeBetasAreStripped(t *testing.T) {
	var sent http.Header
	old := client.Transport
	client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		sent = r.Header.Clone()
		return &http.Response{StatusCode: 500, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(`{"type":"error","error":{"type":"api_error","message":"boom"}}`)), Request: r}, nil
	})
	t.Cleanup(func() { client.Transport = old })
	s, err := readSettings(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, body, header string
		fast               bool
	}{
		{"speed in the body", `{"speed":"fast","messages":[]}`, "", true},
		{"betas list in the body", `{"betas":["fast-mode-2026-02-01"],"messages":[]}`, "", true},
		{"betas list with other betas", `{"betas":["b1"," fast-mode-2026-02-01 "],"messages":[]}`, "", true},
		{"anthropic-beta header", `{"messages":[]}`, "fast-mode-2026-02-01", true},
		{"both", `{"betas":["fast-mode-2026-02-01"],"messages":[]}`, "fast-mode-2026-02-01", true},
		{"not fast", `{"betas":["b1"],"messages":[]}`, "b2", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			headers := map[string]string{}
			if c.header != "" {
				headers["anthropic-beta"] = c.header
			}
			call := sdk.Call{
				Account: protocol.Account{ID: "a", Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-ant-api-test"}},
				Request: llm.Request{Model: "claude-test", Native: &llm.Native{Format: llm.FormatAnthropicMessages, Headers: headers}},
			}
			_, err := post(context.Background(), call, s, "/v1/messages", []byte(c.body), true, false, &sdk.Stream{})
			if e := llmError(t, err); e.Scope != llm.ScopeEndpoint {
				t.Errorf("scope = %s, want endpoint", e.Scope)
			}
			n := strings.Count(","+strings.ReplaceAll(sent.Get("Anthropic-Beta"), " ", "")+",", ",fast-mode-2026-02-01,")
			if (n == 1) != c.fast || n > 1 {
				t.Errorf("Anthropic-Beta = %q names the fast-mode beta %d times, want %v", sent.Get("Anthropic-Beta"), n, map[bool]string{true: "once", false: "none"}[c.fast])
			}
		})
	}
}

func TestServiceTierToFastMode(t *testing.T) {
	chat := func(extra string) llm.Request {
		r, err := openaichat.ParseRequest([]byte(`{"model":"claude-opus-4-8","messages":[{"role":"user","content":"hi"}]` + extra + `}`))
		if err != nil {
			t.Fatal(err)
		}
		return overProtocol(t, r)
	}
	responses := func(extra string) llm.Request {
		r, err := openairesponses.ParseRequest([]byte(`{"model":"claude-opus-4-8","input":"hi"` + extra + `}`))
		if err != nil {
			t.Fatal(err)
		}
		return overProtocol(t, r)
	}
	gemini := func(extra string) llm.Request {
		r, err := geminigenerate.ParseRequest("claude-opus-4-8", false, []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]`+extra+`}`))
		if err != nil {
			t.Fatal(err)
		}
		return overProtocol(t, r)
	}
	for _, c := range []struct {
		name     string
		req      llm.Request
		speed    string
		tier     string
		dropped  []string
		rejected bool
	}{
		{"chat priority", chat(`,"service_tier":"priority"`), "fast", "", nil, false},
		{"chat fast", chat(`,"service_tier":"fast"`), "fast", "", nil, false},
		{"responses priority", responses(`,"service_tier":"priority"`), "fast", "", nil, false},
		{"responses fast", responses(`,"service_tier":"fast"`), "fast", "", nil, false},
		{"gemini priority", gemini(`,"serviceTier":"priority"`), "fast", "", nil, false},
		{"chat auto", chat(`,"service_tier":"auto"`), "", "auto", nil, false},
		{"chat default", chat(`,"service_tier":"default"`), "", "standard_only", nil, false},
		{"gemini standard", gemini(`,"serviceTier":"standard"`), "", "standard_only", nil, false},
		{"gemini unspecified", gemini(`,"serviceTier":"unspecified"`), "", "", nil, false},
		{"chat flex", chat(`,"service_tier":"flex"`), "", "", []string{"service_tier"}, true},
		{"responses scale", responses(`,"service_tier":"scale"`), "", "", []string{"service_tier"}, true},
		{"responses ultrafast", responses(`,"service_tier":"ultrafast"`), "", "", []string{"service_tier"}, true},
		{"gemini flex", gemini(`,"serviceTier":"flex"`), "", "", []string{"serviceTier"}, true},
		{"chat unknown", chat(`,"service_tier":"turbo"`), "", "", []string{"service_tier"}, true},
		{"chat none", chat(``), "", "", nil, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			body, tr, err := buildBody(c.req)
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				Speed       string `json:"speed"`
				ServiceTier string `json:"service_tier"`
			}
			if err := json.Unmarshal(body, &got); err != nil {
				t.Fatal(err)
			}
			if got.Speed != c.speed || got.ServiceTier != c.tier {
				t.Errorf("body has speed %q and service_tier %q, want %q and %q: %s", got.Speed, got.ServiceTier, c.speed, c.tier, body)
			}
			if d := tr.DroppedPaths(); !slices.Equal(d, c.dropped) {
				t.Errorf("dropped %q, want %q", d, c.dropped)
			}
			rej := c.req
			rej.DropPolicy = llm.DropReject
			_, _, err = buildBody(rej)
			var le *llm.Error
			if got := errors.As(err, &le) && le.Code == llm.CodeUnsupported; got != c.rejected {
				t.Errorf("reject policy: error %v, want refused: %v", err, c.rejected)
			}
		})
	}
}

func TestServiceTierMessagesUnchanged(t *testing.T) {
	for _, in := range []string{
		`{"model":"claude-opus-4-8","max_tokens":5,"speed":"fast","messages":[{"role":"user","content":"hi"}]}`,
		`{"model":"claude-opus-4-8","max_tokens":5,"service_tier":"standard_only","messages":[{"role":"user","content":"hi"}]}`,
	} {
		req, err := anthropicmessages.ParseRequest([]byte(in))
		if err != nil {
			t.Fatal(err)
		}
		body, tr, err := buildBody(req)
		if err != nil {
			t.Fatal(err)
		}
		var sent, want map[string]json.RawMessage
		if json.Unmarshal(body, &sent) != nil || json.Unmarshal([]byte(in), &want) != nil {
			t.Fatal("not JSON")
		}
		for _, k := range []string{"speed", "service_tier"} {
			if string(sent[k]) != string(want[k]) {
				t.Errorf("%s = %s, want %s", k, sent[k], want[k])
			}
		}
		if !tr.Passthrough {
			t.Errorf("a Messages request was not passed through")
		}
	}
}

func TestServiceTierByBaseURL(t *testing.T) {
	chat := func(extra string) llm.Request {
		r, err := openaichat.ParseRequest([]byte(`{"model":"claude-opus-4-8","messages":[{"role":"user","content":"hi"}]` + extra + `}`))
		if err != nil {
			t.Fatal(err)
		}
		return overProtocol(t, r)
	}
	responses := func(extra string) llm.Request {
		r, err := openairesponses.ParseRequest([]byte(`{"model":"claude-opus-4-8","input":"hi"` + extra + `}`))
		if err != nil {
			t.Fatal(err)
		}
		return overProtocol(t, r)
	}
	gemini := func(extra string) llm.Request {
		r, err := geminigenerate.ParseRequest("claude-opus-4-8", false, []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]`+extra+`}`))
		if err != nil {
			t.Fatal(err)
		}
		return overProtocol(t, r)
	}
	const custom = "https://llm.example.com"
	for _, c := range []struct {
		name    string
		req     llm.Request
		base    string
		speed   string
		tier    string
		dropped []string
	}{
		{"chat priority at Anthropic", chat(`,"service_tier":"priority"`), defaultBaseURL, "fast", "", nil},
		{"chat auto at Anthropic", chat(`,"service_tier":"auto"`), defaultBaseURL, "", "auto", nil},
		{"chat priority at a custom host", chat(`,"service_tier":"priority"`), custom, "", "", []string{"service_tier"}},
		{"chat fast at a custom host", chat(`,"service_tier":"fast"`), custom, "", "", []string{"service_tier"}},
		{"chat auto at a custom host", chat(`,"service_tier":"auto"`), custom, "", "", []string{"service_tier"}},
		{"chat default at a custom host", chat(`,"service_tier":"default"`), custom, "", "", []string{"service_tier"}},
		{"chat verbosity at a custom host", chat(`,"verbosity":"low"`), custom, "", "", []string{"verbosity"}},
		{"gemini priority at a custom host", gemini(`,"serviceTier":"priority"`), custom, "", "", []string{"serviceTier"}},
		{"gemini standard at a custom host", gemini(`,"serviceTier":"standard"`), custom, "", "", []string{"serviceTier"}},
		{"responses priority at a custom host", responses(`,"service_tier":"priority"`), custom, "fast", "", nil},
		{"responses fast at a custom host", responses(`,"service_tier":"fast"`), custom, "fast", "", nil},
		{"responses auto at a custom host", responses(`,"service_tier":"auto"`), custom, "", "", []string{"service_tier"}},
		{"responses flex at a custom host", responses(`,"service_tier":"flex"`), custom, "", "", []string{"service_tier"}},
		{"chat none at a custom host", chat(``), custom, "", "", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			opts := serviceOptions(anthropicmessages.EncodeOptions{}, c.req, c.base)
			body, tr, err := buildBodyWith(c.req, cacheTTL5m, opts)
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				Speed       string `json:"speed"`
				ServiceTier string `json:"service_tier"`
			}
			if err := json.Unmarshal(body, &got); err != nil {
				t.Fatal(err)
			}
			if got.Speed != c.speed || got.ServiceTier != c.tier {
				t.Errorf("body has speed %q and service_tier %q, want %q and %q: %s", got.Speed, got.ServiceTier, c.speed, c.tier, body)
			}
			if d := tr.DroppedPaths(); !slices.Equal(d, c.dropped) {
				t.Errorf("dropped %q, want %q", d, c.dropped)
			}
			rej := c.req
			rej.DropPolicy = llm.DropReject
			_, _, err = buildBodyWith(rej, cacheTTL5m, serviceOptions(anthropicmessages.EncodeOptions{}, rej, c.base))
			var le *llm.Error
			if got := errors.As(err, &le) && le.Code == llm.CodeUnsupported; got != (len(c.dropped) > 0) {
				t.Errorf("reject policy: error %v, want refused: %v", err, len(c.dropped) > 0)
			}
		})
	}
}

func overProtocol(t *testing.T, r llm.Request) llm.Request {
	t.Helper()
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var out llm.Request
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}
