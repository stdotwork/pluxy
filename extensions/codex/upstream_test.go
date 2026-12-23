package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/extensions/codex/codextest"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/sdk/conformance"
	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/format/sse"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestServiceUnavailableIsRetrySafe(t *testing.T) {
	resp := &http.Response{StatusCode: http.StatusServiceUnavailable, Status: "503 Service Unavailable",
		Header: http.Header{"Retry-After": {"7"}}, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"overloaded"}}`))}
	e := replyError(resp, "gpt-6.1-sol", false)
	if !e.Retryable {
		t.Errorf("503 not marked retryable: %+v", e)
	}
	if e.RetryAfterMS != 7000 {
		t.Errorf("retry_after_ms = %d, want 7000", e.RetryAfterMS)
	}
}

func TestUsageLimitWindow(t *testing.T) {
	refusal := func(h http.Header, body string) *http.Response {
		return &http.Response{StatusCode: http.StatusTooManyRequests, Status: "429 Too Many Requests", Header: h,
			Body: io.NopCloser(strings.NewReader(body))}
	}
	h := http.Header{}
	h.Set("X-Codex-Primary-Used-Percent", "100")
	h.Set("X-Codex-Primary-Window-Minutes", "300")
	h.Set("X-Codex-Primary-Reset-After-Seconds", "600")
	h.Set("X-Codex-Secondary-Used-Percent", "100")
	h.Set("X-Codex-Secondary-Window-Minutes", "10080")
	h.Set("X-Codex-Secondary-Reset-After-Seconds", "86400")
	e := replyError(refusal(h, `{"error":{"type":"usage_limit_reached","message":"limit"}}`), "m", false)
	if e.QuotaWindowMinutes != 10080 {
		t.Errorf("both windows used up: window %d, want the weekly window", e.QuotaWindowMinutes)
	}
	e = replyError(refusal(h, `{"error":{"type":"usage_limit_reached","message":"limit","resets_in_seconds":60}}`), "m", false)
	if e.QuotaWindowMinutes != 10080 || e.RetryAfterMS != 60_000 {
		t.Errorf("with resets_in_seconds: window %d, retry after %d ms; want the body's reset", e.QuotaWindowMinutes, e.RetryAfterMS)
	}
	h.Set("X-Codex-Secondary-Used-Percent", "40")
	if e := replyError(refusal(h, `{"error":{"type":"usage_limit_reached"}}`), "m", false); e.QuotaWindowMinutes != 300 {
		t.Errorf("only the primary used up: window %d, want 300", e.QuotaWindowMinutes)
	}
	if e := replyError(refusal(http.Header{}, `{"error":{"type":"usage_limit_reached"}}`), "m", false); e.QuotaWindowMinutes != 0 || e.RetryAfterMS != 0 {
		t.Errorf("no headers: window %d, retry after %d", e.QuotaWindowMinutes, e.RetryAfterMS)
	}
}

func usageLimitRefusal(h http.Header, body string) *http.Response {
	return &http.Response{StatusCode: http.StatusTooManyRequests, Status: "429 Too Many Requests", Header: h,
		Body: io.NopCloser(strings.NewReader(body))}
}

func TestUsageLimitWaitsForTheWindowReset(t *testing.T) {
	h := http.Header{}
	h.Set("X-Codex-Primary-Used-Percent", "100")
	h.Set("X-Codex-Primary-Window-Minutes", "300")
	h.Set("X-Codex-Primary-Reset-After-Seconds", "600")
	h.Set("X-Codex-Secondary-Used-Percent", "100")
	h.Set("X-Codex-Secondary-Window-Minutes", "10080")
	h.Set("X-Codex-Secondary-Reset-After-Seconds", "86400")
	e := replyError(usageLimitRefusal(h, `{"error":{"type":"usage_limit_reached","message":"limit"}}`), "m", false)
	if e.RetryAfterMS < 86_399_000 || e.RetryAfterMS > 86_400_000 {
		t.Errorf("retry after %d ms, want the weekly window's reset (86400 s)", e.RetryAfterMS)
	}
	h = http.Header{}
	h.Set("X-Codex-Primary-Used-Percent", "100")
	h.Set("X-Codex-Primary-Window-Minutes", "300")
	if e := replyError(usageLimitRefusal(h, `{"error":{"type":"usage_limit_reached"}}`), "m", false); e.RetryAfterMS != 0 {
		t.Errorf("a window without a reset time gave retry after %d ms, want none", e.RetryAfterMS)
	}
}

func TestRateLimitResetHeaders(t *testing.T) {
	reset := func() http.Header {
		return http.Header{"X-Ratelimit-Remaining-Tokens": {"0"}, "X-Ratelimit-Reset-Tokens": {"20s"}}
	}
	const rateLimited = `{"error":{"type":"tokens","code":"rate_limit_exceeded","message":"Rate limit reached"}}`
	e := replyError(usageLimitRefusal(reset(), rateLimited), "gpt-4o", false)
	if e.Code != llm.CodeRateLimit || e.RetryAfterMS != 20_000 {
		t.Errorf("code=%q retry_after_ms=%d, want %q 20000", e.Code, e.RetryAfterMS, llm.CodeRateLimit)
	}
	h := reset()
	h.Set("Retry-After", "5")
	if e := replyError(usageLimitRefusal(h, rateLimited), "gpt-4o", false); e.RetryAfterMS != 5_000 {
		t.Errorf("with Retry-After: retry_after_ms=%d, want 5000", e.RetryAfterMS)
	}
	for name, body := range map[string]string{
		"insufficient_quota":       `{"error":{"code":"insufficient_quota","message":"You exceeded your current quota"}}`,
		"credit_balance_exhausted": `{"error":{"code":"credit_balance_exhausted","message":"no credits"}}`,
	} {
		if e := replyError(usageLimitRefusal(reset(), body), "gpt-4o", false); e.Code != llm.CodeQuota || e.RetryAfterMS != 0 {
			t.Errorf("%s: code=%q retry_after_ms=%d, want %q 0", name, e.Code, e.RetryAfterMS, llm.CodeQuota)
		}
	}
	capacity := `{"error":{"code":"model_at_capacity","message":"busy"}}`
	if e := replyError(usageLimitRefusal(reset(), capacity), "gpt-4o", false); e.Code != llm.CodeRateLimit || e.RetryAfterMS != 20_000 {
		t.Errorf("capacity: code=%q retry_after_ms=%d, want %q 20000", e.Code, e.RetryAfterMS, llm.CodeRateLimit)
	}
}

func TestUsageLimitIgnoresRequestResetHeaders(t *testing.T) {
	h := http.Header{"X-Ratelimit-Remaining-Requests": {"0"}, "X-Ratelimit-Reset-Requests": {"1s"}}
	h.Set("X-Codex-Primary-Used-Percent", "100")
	h.Set("X-Codex-Primary-Window-Minutes", "300")
	h.Set("X-Codex-Primary-Reset-After-Seconds", "600")
	e := replyError(usageLimitRefusal(h, `{"error":{"type":"usage_limit_reached","message":"limit"}}`), "m", false)
	if e.RetryAfterMS < 599_000 || e.RetryAfterMS > 600_000 {
		t.Errorf("retry after %d ms, want the usage window's reset (600 s), not the 1 s request reset", e.RetryAfterMS)
	}
}

func TestEndpointNotFoundBlocksNoModel(t *testing.T) {
	notFound := func(body string) *http.Response {
		return &http.Response{StatusCode: http.StatusNotFound, Status: "404 Not Found", Header: http.Header{},
			Body: io.NopCloser(strings.NewReader(body))}
	}
	if e := endpointStatusError(notFound(`{"detail":"Not Found"}`), "gpt-6.1-sol", false); e.Scope != "request" || e.Retryable {
		t.Errorf("missing endpoint: %+v", e)
	}
	for _, body := range []string{`{"detail":{"code":"model_not_found","message":"no such model"}}`, `{"error":{"code":404,"type":"model_not_found","message":"no such model"}}`} {
		if e := endpointStatusError(notFound(body), "gpt-6.1-sol", false); e.Code != llm.CodeNotFound || e.Scope != llm.ScopeModel || !e.Retryable {
			t.Errorf("%s: %s/%s retryable=%v, want a retryable not_found for the model", body, e.Code, e.Scope, e.Retryable)
		}
	}
	if e := endpointStatusError(notFound(`{"error":{"code":"model_not_found","message":"no such model"}}`), "gpt-6.1-sol", false); e.Scope != "model" || !e.Retryable {
		t.Errorf("missing model: %+v", e)
	}
}

func TestCapacityRefusal(t *testing.T) {
	for _, c := range []struct {
		name string
		body string
		want bool
	}{
		{"turn code", `{"error":{"type":"rate_limit_error","code":"turn_rate_limit_exceeded","message":"Codex is at capacity, please try again later"}}`, true},
		{"turn code alone", `{"error":{"code":"turn_rate_limit_exceeded"}}`, true},
		{"turn code at the top", `{"code":"turn_rate_limit_exceeded"}`, true},
		{"turn code in body.error", `{"body":{"error":{"code":"turn_rate_limit_exceeded"}}}`, true},
		{"turn code in response.error", `{"type":"response.failed","response":{"error":{"code":"turn_rate_limit_exceeded"}}}`, true},
		{"turn code, case and spaces", `{"error":{"code":" Turn_Rate_Limit_Exceeded "}}`, true},
		{"model_at_capacity", `{"error":{"code":"model_at_capacity","message":"busy"}}`, true},
		{"model_is_at_capacity", `{"error":{"code":"model_is_at_capacity","message":"busy"}}`, true},
		{"rate limit type, capacity message, no code", `{"error":{"type":"rate_limit_error","message":"Codex is at capacity, please try again later"}}`, true},
		{"model wording, no code", `{"error":{"message":"Selected model is at capacity. Please try a different model."}}`, true},
		{"model wording at the top", `{"message":"The model is at capacity"}`, true},
		{"model code named in the message", `{"error":{"message":"error: model_is_at_capacity"}}`, true},
		{"other code first, capacity code at the top", `{"error":{"code":"rate_limit_exceeded"},"code":"turn_rate_limit_exceeded"}`, false},
		{"other code first, capacity code in body.error", `{"error":{"code":"rate_limit_exceeded"},"body":{"error":{"code":"turn_rate_limit_exceeded"}}}`, false},
		{"capacity code first, other code at the top", `{"error":{"code":"turn_rate_limit_exceeded"},"code":"rate_limit_exceeded"}`, true},
		{"other code at the top hides a later capacity code", `{"code":"rate_limit_exceeded","body":{"error":{"code":"turn_rate_limit_exceeded"}}}`, false},
		{"code only in the message", `{"error":{"type":"server_error","message":"docs mention turn_rate_limit_exceeded"}}`, false},
		{"plain rate limit", `{"error":{"type":"rate_limit_error","code":"rate_limit_exceeded","message":"Too many requests"}}`, false},
		{"another code blocks the rate limit message", `{"error":{"type":"rate_limit_error","code":"rate_limit_exceeded","message":"Codex is at capacity"}}`, false},
		{"another code blocks the model wording", `{"error":{"code":"rate_limit_exceeded","message":"Selected model is at capacity"}}`, false},
		{"capacity message without the rate limit type", `{"error":{"type":"server_error","message":"Codex is at capacity"}}`, false},
		{"capacity in a field other than the message", `{"error":{"type":"rate_limit_error","param":"Codex is at capacity"}}`, false},
		{"rate limit type without a capacity message", `{"error":{"type":"rate_limit_error","message":"Too many requests"}}`, false},
		{"usage limit", `{"error":{"type":"usage_limit_reached","message":"limit"}}`, false},
		{"error is a string", `{"error":"model is at capacity"}`, false},
		{"not JSON", `model is at capacity`, false},
		{"empty", ``, false},
	} {
		if got := capacityRefusal([]byte(c.body)); got != c.want {
			t.Errorf("%s: capacityRefusal(%s) = %v, want %v", c.name, c.body, got, c.want)
		}
	}
}

func capacityReply(status int, h http.Header, body string) *http.Response {
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Header: h, Body: io.NopCloser(strings.NewReader(body))}
}

func TestCapacityRefusalIsAModelRateLimit(t *testing.T) {
	turn := `{"error":{"type":"rate_limit_error","code":"turn_rate_limit_exceeded","message":"Codex is at capacity"}}`
	for _, status := range []int{http.StatusTooManyRequests, http.StatusBadRequest, http.StatusServiceUnavailable} {
		e := replyError(capacityReply(status, http.Header{"Retry-After": {"20"}}, turn), "m", false)
		if e.Code != llm.CodeRateLimit || e.Scope != llm.ScopeModel || !e.Retryable || e.Status != http.StatusTooManyRequests ||
			e.RetryAfterMS != 20_000 || e.ProviderCode != "turn_rate_limit_exceeded" {
			t.Errorf("upstream status %d: %+v; want a retryable rate limit on the model, status 429, retry after 20000 ms", status, e)
		}
	}
	e := replyError(capacityReply(http.StatusBadRequest, nil, `{"error":{"message":"Selected model is at capacity. Please try a different model."}}`), "m", false)
	if e.Code != llm.CodeRateLimit || e.Scope != llm.ScopeModel || !e.Retryable || e.Status != http.StatusTooManyRequests || e.RetryAfterMS != 0 {
		t.Errorf("model wording: %+v; want a retryable rate limit on the model, status 429, no retry time", e)
	}
	e = replyError(capacityReply(http.StatusTooManyRequests, nil,
		`{"error":{"type":"usage_limit_reached","code":"turn_rate_limit_exceeded","resets_in_seconds":3600}}`), "m", false)
	if e.Code != llm.CodeQuota || e.Scope != llm.ScopeCredential || e.RetryAfterMS != 3_600_000 {
		t.Errorf("usage limit with the turn code: %+v; want quota on the credential, retry after 3600000 ms", e)
	}
	e = replyError(capacityReply(http.StatusTooManyRequests, nil,
		`{"error":{"type":"rate_limit_error","code":"rate_limit_exceeded","message":"Codex is at capacity"}}`), "m", false)
	if e.Code != llm.CodeRateLimit || e.Scope != llm.ScopeModel || !e.Retryable {
		t.Errorf("plain rate limit: %+v; want a retryable rate limit on the model", e)
	}
}

func TestCapacityRefusalInStream(t *testing.T) {
	raw := `{"type":"response.failed","response":{"status":"failed","error":{"type":"rate_limit_error","code":"turn_rate_limit_exceeded","message":"Codex is at capacity"}}}`
	err := classify(&llm.Error{Code: llm.CodeUpstream, Message: "Codex is at capacity", Raw: llm.RawJSON([]byte(raw))}, "", false, "")
	e, ok := err.(*llm.Error)
	if !ok || e.Code != llm.CodeRateLimit || e.Scope != llm.ScopeModel || e.Status != http.StatusTooManyRequests || e.Retryable {
		t.Errorf("classify = %+v; want a rate limit on the model, status 429, not retryable", err)
	}
}

func TestRateLimitInStreamBlocksTheModel(t *testing.T) {
	raw := `{"type":"response.failed","response":{"status":"failed","error":{"type":"rate_limit_error","code":"rate_limit_exceeded","message":"Rate limit reached"}}}`
	err := classify(&llm.Error{Code: llm.CodeUpstream, Message: "Rate limit reached", Raw: llm.RawJSON([]byte(raw))}, "", false, "")
	e, ok := err.(*llm.Error)
	if !ok || e.Code != llm.CodeRateLimit || e.Scope != llm.ScopeModel || e.Status != http.StatusTooManyRequests {
		t.Errorf("classify = %+v; want a rate limit on the model, status 429", err)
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
		{"401 account deactivated (from OmniRoute's classifier tests)", 401, `{"error":{"message":"Your account has been deactivated. Please contact support."}}`, llm.CodeAccountClosed, llm.ScopeCredential, true},
		{"401 code account_deactivated (from OmniRoute's classifier tests)", 401, `{"error":{"code":"account_deactivated","message":"account_deactivated: this account has been disabled"}}`, llm.CodeAccountClosed, llm.ScopeCredential, true},
		{"403 misalignment_policy_violation guard", 403, `{"error":{"message":"This request was blocked by our safety systems. Reason: Potentially unintended activity.","type":"invalid_request_error","code":"misalignment_policy_violation"}}`, llm.CodeInvalidRequest, llm.ScopeRequest, false},
		{"400 model not in the plan", 400, `{"detail":"The 'gpt-test' model is not supported when using Codex with a ChatGPT account."}`, llm.CodePermission, llm.ScopeModel, true},
		{"400 content_policy_violation guard", 400, `{"error":{"message":"blocked","type":"invalid_request_error","code":"content_policy_violation"}}`, llm.CodeInvalidRequest, llm.ScopeRequest, false},
		{"402 deactivated workspace", 402, `{"detail":{"code":"deactivated_workspace"}}`, llm.CodePermission, llm.ScopeCredential, true},
		{"402 account_deactivated code still closes the account", 402, `{"detail":{"code":"account_deactivated"}}`, llm.CodeAccountClosed, llm.ScopeCredential, true},
		{"403 account deactivated message", 403, `{"error":{"message":"Your account has been deactivated."}}`, llm.CodeAccountClosed, llm.ScopeCredential, true},
		{"401 invalid token guard", 401, `{"error":{"message":"Token invalid or revoked"}}`, llm.CodeAuth, llm.ScopeCredential, true},
	} {
		e := replyError(capacityReply(c.status, nil, c.body), "gpt-6.1-sol", false)
		if e.Code != c.code || e.Scope != c.scope || e.Retryable != c.retryable {
			t.Errorf("%s: got code=%s scope=%s retryable=%v, want code=%s scope=%s retryable=%v",
				c.name, e.Code, e.Scope, e.Retryable, c.code, c.scope, c.retryable)
		}
	}
	raw := `{"type":"response.failed","response":{"status":"failed","error":{"type":"invalid_request_error","code":"account_deactivated","message":"Your account has been deactivated."}}}`
	err := classify(&llm.Error{Code: llm.CodeUpstream, Message: "Your account has been deactivated.", Raw: llm.RawJSON([]byte(raw))}, "", false, "")
	e, ok := err.(*llm.Error)
	if !ok || e.Code != llm.CodeAccountClosed || e.Scope != llm.ScopeCredential || !e.Retryable {
		t.Errorf("classify(account_deactivated) = %+v, want account_closed on credential, retryable", err)
	}
}

func TestUsageLimitScope(t *testing.T) {
	resetAt := time.Now().Add(2 * time.Hour).Unix()
	family := func(prefix string, used, minutes int, reset int64) map[string]string {
		return map[string]string{
			prefix + "-Primary-Used-Percent":   strconv.Itoa(used),
			prefix + "-Primary-Window-Minutes": strconv.Itoa(minutes),
			prefix + "-Primary-Reset-At":       strconv.FormatInt(reset, 10),
		}
	}
	header := func(parts ...map[string]string) http.Header {
		h := http.Header{}
		for _, p := range parts {
			for k, v := range p {
				h.Set(k, v)
			}
		}
		return h
	}
	const body = `{"error":{"type":"usage_limit_reached","message":"limit"}}`
	for _, c := range []struct {
		name    string
		header  http.Header
		model   string
		cooling bool
		scope   string
		window  int64
		reset   time.Duration
	}{
		{"no active limit", header(family("X-Codex", 100, 300, resetAt)), "m", false, llm.ScopeCredential, 300, 2 * time.Hour},
		{"shared limit named", header(map[string]string{"X-Codex-Active-Limit": "codex"}, family("X-Codex", 100, 300, resetAt)), "m", false, llm.ScopeCredential, 300, 2 * time.Hour},
		{"shared limit with model level cooling", header(family("X-Codex", 100, 300, resetAt)), "m", true, llm.ScopeModel, 300, 2 * time.Hour},
		{"shared limit with model level cooling and no model", header(family("X-Codex", 100, 300, resetAt)), "", true, llm.ScopeCredential, 300, 2 * time.Hour},
		{"model's own limit", header(map[string]string{"X-Codex-Active-Limit": "codex_bengalfox"},
			family("X-Codex", 100, 10080, resetAt+86400), family("X-Codex-Bengalfox", 100, 300, resetAt)), "m", false, llm.ScopeModel, 300, 2 * time.Hour},
		{"model's own limit, case and spaces", header(map[string]string{"X-Codex-Active-Limit": " Codex_Bengalfox "},
			family("X-Codex", 100, 10080, resetAt+86400), family("X-Codex-Bengalfox", 100, 300, resetAt)), "m", false, llm.ScopeModel, 300, 2 * time.Hour},
		{"model's own limit reads nothing from the shared family", header(map[string]string{"X-Codex-Active-Limit": "codex_bengalfox"},
			family("X-Codex", 100, 10080, resetAt)), "m", false, llm.ScopeModel, 0, 0},
		{"model's own limit with no model", header(map[string]string{"X-Codex-Active-Limit": "codex_bengalfox"},
			family("X-Codex-Bengalfox", 100, 300, resetAt)), "", false, llm.ScopeCredential, 300, 2 * time.Hour},
	} {
		e := replyError(usageLimitRefusal(c.header, body), c.model, c.cooling)
		if e.Code != llm.CodeQuota || e.Scope != c.scope || !e.Retryable || e.Status != http.StatusTooManyRequests || e.QuotaWindowMinutes != c.window {
			t.Errorf("%s: code %s, scope %s, retryable %v, status %d, window %d; want quota, %s, true, 429, %d",
				c.name, e.Code, e.Scope, e.Retryable, e.Status, e.QuotaWindowMinutes, c.scope, c.window)
		}
		if got := time.Duration(e.RetryAfterMS) * time.Millisecond; got < c.reset-time.Minute || got > c.reset {
			t.Errorf("%s: retry after %v, want about %v", c.name, got, c.reset)
		}
	}
}

func TestUsageLimitScopeInStream(t *testing.T) {
	raw := `{"type":"response.failed","response":{"error":{"type":"usage_limit_reached","message":"limit"}}}`
	for _, c := range []struct {
		model   string
		cooling bool
		limit   string
		scope   string
	}{
		{"m", false, "", llm.ScopeCredential},
		{"m", false, "codex", llm.ScopeCredential},
		{"m", false, "codex_bengalfox", llm.ScopeModel},
		{"", false, "codex_bengalfox", llm.ScopeCredential},
		{"m", true, "", llm.ScopeModel},
		{"", true, "", llm.ScopeCredential},
	} {
		e, ok := classify(&llm.Error{Code: llm.CodeUpstream, Raw: llm.RawJSON([]byte(raw))}, c.model, c.cooling, c.limit).(*llm.Error)
		if !ok || e.Code != llm.CodeQuota || e.Scope != c.scope || !e.Retryable {
			t.Errorf("model %q, cooling %v, limit %q: %+v; want quota on %s, retryable", c.model, c.cooling, c.limit, e, c.scope)
		}
	}
}

func TestFrameErrorUsageLimitScope(t *testing.T) {
	data := []byte(`{"type":"error","status":429,"headers":{"x-codex-active-limit":"codex_bengalfox"},"error":{"type":"usage_limit_reached","message":"limit"}}`)
	var e *llm.Error
	if !errors.As(frameError(data, &llm.Error{Code: llm.CodeUpstream}, "m", false), &e) || e.Code != llm.CodeQuota || e.Scope != llm.ScopeModel {
		t.Errorf("a frame naming a model's limit: %+v; want quota on the model", e)
	}
}

func TestPaymentRequired(t *testing.T) {
	for _, c := range []struct {
		name     string
		body     string
		provider string
		message  string
	}{
		{"detail object", `{"detail":{"code":"deactivated_workspace"}}`, "deactivated_workspace", "deactivated_workspace"},
		{"detail object with message", `{"detail":{"code":"deactivated_workspace","message":"This workspace is deactivated"}}`, "deactivated_workspace", "This workspace is deactivated"},
		{"detail string", `{"detail":"Payment required"}`, "", "Payment required"},
		{"error object", `{"error":{"code":"payment_required","message":"Pay up"}}`, "payment_required", "Pay up"},
		{"no body", ``, "", "upstream returned 402 Payment Required"},
	} {
		resp := capacityReply(http.StatusPaymentRequired, nil, c.body)
		resp.Status = "402 Payment Required"
		e := replyError(resp, "m", false)
		if e.Code != llm.CodePermission || e.Scope != llm.ScopeCredential || !e.Retryable || e.Status != http.StatusPaymentRequired ||
			e.ProviderCode != c.provider || e.Message != c.message {
			t.Errorf("%s: %+v; want permission on the credential, retryable, status 402, provider code %q, message %q", c.name, e, c.provider, c.message)
		}
	}
}

func TestErrorObjectReadsDetail(t *testing.T) {
	for _, c := range []struct {
		name string
		body string
		want codexError
	}{
		{"object", `{"detail":{"code":"deactivated_workspace","message":"m"}}`, codexError{Code: "deactivated_workspace", Message: "m"}},
		{"string", `{"detail":"Not Found"}`, codexError{Message: "Not Found"}},
		{"list of validation errors", `{"detail":[{"loc":["body"],"msg":"bad"}]}`, codexError{}},
		{"error wins", `{"error":{"code":"a","message":"x"},"detail":{"code":"b","message":"y"}}`, codexError{Code: "a", Message: "x"}},
		{"top level fields win", `{"message":"top","detail":{"code":"b","message":"y"}}`, codexError{Code: "b", Message: "top"}},
	} {
		if got := errorObject([]byte(c.body)); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestCreditBalanceExhausted(t *testing.T) {
	body := `{"error":{"code":"credit_balance_exhausted","message":"Your credit balance is exhausted"}}`
	for _, status := range []int{http.StatusBadRequest, http.StatusPaymentRequired, http.StatusTooManyRequests} {
		e := replyError(capacityReply(status, nil, body), "m", false)
		if e.Code != llm.CodeQuota || e.Scope != llm.ScopeCredential || !e.Retryable || e.ProviderCode != "credit_balance_exhausted" {
			t.Errorf("status %d: %+v; want quota on the credential, retryable", status, e)
		}
	}
	raw := `{"type":"response.failed","response":{"error":{"code":"credit_balance_exhausted","message":"out"}}}`
	e, ok := classify(&llm.Error{Code: llm.CodeUpstream, Raw: llm.RawJSON([]byte(raw))}, "m", false, "").(*llm.Error)
	if !ok || e.Code != llm.CodeQuota || e.Scope != llm.ScopeCredential || !e.Retryable {
		t.Errorf("in a stream: %+v; want quota on the credential, retryable", e)
	}
}

func TestCloudflareChallenge(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int
		header http.Header
		body   string
		want   bool
	}{
		{"header on 403", 403, http.Header{"Cf-Mitigated": {"challenge"}}, `<html></html>`, true},
		{"header on 401", 401, http.Header{"Cf-Mitigated": {" Challenge "}}, ``, true},
		{"challenge platform script on 403", 403, nil, `<script src="/cdn-cgi/challenge-platform/h/b/orchestrate/jsch/v1"></script>`, true},
		{"cf-mitigated in an HTML body on 429", 429, nil, `<html><meta name="cf-mitigated" content="challenge"></html>`, true},
		{"challenge words inside a JSON error", 400, nil, `{"error":{"type":"invalid_request_error","message":"unknown field challenge-platform"}}`, false},
		{"just a moment and cloudflare inside a JSON error", 403, nil, `{"error":{"message":"Just a moment: cloudflare is slow"}}`, false},
		{"cloudflare challenge words", 403, nil, `Attention: Cloudflare Challenge`, true},
		{"just a moment page", 403, nil, `<title>Just a moment...</title><body>Cloudflare</body>`, true},
		{"just a moment without cloudflare", 403, nil, `Just a moment, please`, false},
		{"cloudflare without just a moment", 403, nil, `{"error":{"message":"blocked by cloudflare"}}`, false},
		{"marker on a 5xx", 503, http.Header{"Cf-Mitigated": {"challenge"}}, `challenge-platform`, false},
		{"other mitigation", 403, http.Header{"Cf-Mitigated": {"block"}}, ``, false},
		{"plain 403", 403, nil, `{"error":{"message":"forbidden"}}`, false},
	} {
		resp := capacityReply(c.status, c.header, c.body)
		e := replyError(resp, "m", false)
		got := e.Code == llm.CodeUnavailable && e.Scope == llm.ScopeCredential && e.Retryable &&
			e.Message == "the provider's site answered with a Cloudflare challenge"
		if got != c.want {
			t.Errorf("%s: %+v; want a challenge: %v", c.name, e, c.want)
		}
	}
}

func subAgentHeaders() map[string]string {
	return map[string]string{
		"x-openai-subagent":             "collab_spawn",
		"x-codex-parent-thread-id":      "0199a2b3-parent-thread",
		"x-codex-exclude":               "tools,usage.attribution",
		"x-codex-exclude-stream-fields": "delta.sequence_number,reasoning.added.encrypted_content",
	}
}

func TestSubAgentAndExclusionHeadersGoUpstream(t *testing.T) {
	req := responsesReq("gpt-6.1-sol", `{"model":"gpt-6.1-sol","input":"hi"}`, subAgentHeaders())
	for _, c := range []struct {
		name string
		a    account
		sent bool
	}{
		{"subscription", account{subscription: true}, true},
		{"API key", account{}, true},
		{"SIWC", account{siwc: true}, false},
	} {
		ur, err := buildRequest(req, "acct", settings{}, c.a, false)
		if err != nil {
			t.Fatal(err)
		}
		h := http.Header{}
		setHeaders(h, req, ur, settings{}, c.a)
		for name, value := range subAgentHeaders() {
			want := ""
			if c.sent {
				want = value
			}
			if got := h.Get(name); got != want {
				t.Errorf("%s: %s = %q, want %q", c.name, name, got, want)
			}
		}
	}
}

func TestRemoteCompactionThroughResponses(t *testing.T) {
	manifest := conformance.BuildExtension(t, "pluxy-extension.json", ".")
	srv := codextest.New(t)
	acct := testAccount(srv, subscription(srv.IssueToken("text"), ""))
	ext, err := host.Start(manifest, host.Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)

	turn := func(body string) (llm.Request, []llm.Event, []any) {
		t.Helper()
		req, err := openairesponses.ParseRequest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		before := len(srv.Requests())
		s := ext.Generate(context.Background(), acct, req)
		defer s.Close()
		var events []llm.Event
		for {
			ev := s.Next()
			if ev.Type == llm.EventError {
				t.Fatalf("the call failed: %+v", ev.Error)
			}
			events = append(events, ev)
			if ev.Terminal() {
				break
			}
		}
		all := srv.Requests()
		if len(all) != before+1 {
			t.Fatalf("%d requests reached the upstream after %d, want one more", len(all), before)
		}
		input, _ := all[before].Body["input"].([]any)
		return req, events, input
	}
	decoded := func(js string) any {
		t.Helper()
		var v any
		if err := json.Unmarshal([]byte(js), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}

	const user = `{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}`
	item := decoded(`{"id":"` + codextest.CompactionID + `","type":"compaction","encrypted_content":"` + codextest.CompactionContent + `"}`)
	for _, stream := range []bool{true, false} {
		req, events, input := turn(`{"model":"gpt-6.1-sol","stream":` + strconv.FormatBool(stream) + `,"input":[` + user + `,{"type":"compaction_trigger"}]}`)
		if want := []any{decoded(user), decoded(`{"type":"compaction_trigger"}`)}; !reflect.DeepEqual(input, want) {
			t.Errorf("stream %v: input upstream = %v, want %v", stream, input, want)
		}
		var got []any
		if stream {
			var out bytes.Buffer
			w := openairesponses.NewStreamWriter(&out, req)
			for _, ev := range events {
				if err := w.Write(ev); err != nil {
					t.Fatal(err)
				}
			}
			r := sse.NewReader(&out)
			for e, err := r.Next(); err == nil; e, err = r.Next() {
				var done struct {
					Type string `json:"type"`
					Item any    `json:"item"`
				}
				if json.Unmarshal([]byte(e.Data), &done) == nil && done.Type == "response.output_item.done" {
					got = append(got, done.Item)
				}
			}
		} else {
			a := openairesponses.NewAggregator(req)
			for _, ev := range events {
				a.Add(ev)
			}
			body, err := a.Response()
			if err != nil {
				t.Fatal(err)
			}
			var reply struct {
				Output []any `json:"output"`
			}
			if err := json.Unmarshal(body, &reply); err != nil {
				t.Fatal(err)
			}
			got = reply.Output
		}
		if !reflect.DeepEqual(got, []any{item}) {
			t.Errorf("stream %v: the client got %v, want the upstream's compaction item", stream, got)
		}
	}

	long := "cmp_" + strings.Repeat("a1", 40)
	for _, c := range []struct{ name, id, sent string }{
		{"the upstream's id", codextest.CompactionID, codextest.CompactionID},
		{"an id over 64 characters", long, shortItemID(long, 0)},
	} {
		_, _, input := turn(`{"model":"gpt-6.1-sol","input":[{"type":"compaction","id":"` + c.id + `","encrypted_content":"` + codextest.CompactionContent + `"},` + user + `]}`)
		want := decoded(`{"id":"` + c.sent + `","type":"compaction","encrypted_content":"` + codextest.CompactionContent + `"}`)
		if len(input) != 2 || !reflect.DeepEqual(input[0], want) {
			t.Errorf("%s: input upstream = %v, want %v first", c.name, input, want)
		}
	}
	if sent := shortItemID(long, 0); len(sent) != itemIDLimit || !strings.HasPrefix(sent, long[:47]+"_") {
		t.Errorf("shortened id = %q, want 47 characters of the id, an underscore and 16 of its hash", sent)
	}
}
