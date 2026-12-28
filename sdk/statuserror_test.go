package sdk

import (
	"encoding/json"
	"math/rand/v2"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/internal/secretshapes"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestStatusError(t *testing.T) {
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	retryAfter := func(v string) http.Header { return http.Header{"Retry-After": {v}} }
	type want struct {
		code, scope, provider, message string
		status                         int
		retryable                      bool
		retryAfterMS                   int64
		raw                            bool
	}
	for _, tc := range []struct {
		name   string
		status int
		header http.Header
		body   string
		opts   StatusOptions
		want   want
	}{
		{
			name: "claude 529 overloaded", status: 529, header: retryAfter("30"),
			body: `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"},"request_id":"req_123"}`,
			want: want{code: llm.CodeUnavailable, scope: llm.ScopeEndpoint, provider: "overloaded_error", message: "Overloaded", status: 529, retryable: true, retryAfterMS: 30000, raw: true},
		},
		{
			name: "503 with an HTTP date", status: 503, header: retryAfter(now.Add(2 * time.Minute).Format(http.TimeFormat)),
			body: `{"error":{"message":"The model is overloaded","type":"server_error"}}`,
			want: want{code: llm.CodeUnavailable, scope: llm.ScopeEndpoint, provider: "server_error", message: "The model is overloaded", status: 503, retryable: true, retryAfterMS: 120000, raw: true},
		},
		{
			name: "500 is not unavailable", status: 500, header: retryAfter("30"),
			body: `{"error":{"message":"boom"}}`,
			want: want{code: llm.CodeUpstream, scope: llm.ScopeEndpoint, message: "boom", status: 500, raw: true},
		},
		{
			name: "claude 400 prompt too long", status: 400,
			body: `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 210000 tokens > 200000 maximum"}}`,
			want: want{code: llm.CodeInvalidRequest, scope: llm.ScopeRequest, provider: llm.ProviderContextLengthExceeded, message: "prompt is too long: 210000 tokens > 200000 maximum", status: 400, raw: true},
		},
		{
			name: "413 that says the prompt is too long", status: 413,
			body: `{"type":"error","error":{"type":"request_too_large","message":"prompt is too long: 210000 tokens > 200000 maximum"}}`,
			want: want{code: llm.CodeInvalidRequest, scope: llm.ScopeRequest, provider: llm.ProviderContextLengthExceeded, message: "prompt is too long: 210000 tokens > 200000 maximum", status: 400, raw: true},
		},
		{
			name: "413 with the context code", status: 413,
			body: `{"error":{"code":"context_length_exceeded","message":"Your input exceeds the context window of this model."}}`,
			want: want{code: llm.CodeInvalidRequest, scope: llm.ScopeRequest, provider: llm.ProviderContextLengthExceeded, message: "Your input exceeds the context window of this model.", status: 400, raw: true},
		},
		{
			name: "413 about the body size stays 413", status: 413,
			body: `{"type":"error","error":{"type":"request_too_large","message":"Request exceeds the maximum allowed number of bytes."}}`,
			want: want{code: llm.CodeInvalidRequest, scope: llm.ScopeRequest, provider: "request_too_large", message: "Request exceeds the maximum allowed number of bytes.", status: 413, raw: true},
		},
		{
			name: "codex 400 context code", status: 400,
			body: `{"error":{"type":"invalid_request_error","code":"context_length_exceeded","message":"Your input exceeds the context window of this model. Please adjust your input and try again."}}`,
			want: want{code: llm.CodeInvalidRequest, scope: llm.ScopeRequest, provider: llm.ProviderContextLengthExceeded, message: "Your input exceeds the context window of this model. Please adjust your input and try again.", status: 400, raw: true},
		},
		{
			name: "gemini 500 input context too long", status: 500,
			body: `{"error":{"code":500,"message":"The input context is too long.","status":"INTERNAL"}}`,
			want: want{code: llm.CodeInvalidRequest, scope: llm.ScopeRequest, provider: llm.ProviderContextLengthExceeded, message: "The input context is too long.", status: 400, raw: true},
		},
		{
			name: "gemini array body", status: 429, header: retryAfter("7"),
			body: `[{"error":{"code":429,"message":"Quota exceeded for project 738291456021.","status":"RESOURCE_EXHAUSTED","details":[{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"34s"}]}}]`,
			opts: StatusOptions{Model: "gemini-2.5-pro"},
			want: want{code: llm.CodeRateLimit, scope: llm.ScopeModel, provider: "RESOURCE_EXHAUSTED", message: "Quota exceeded for project 738291456021.", status: 429, retryable: true, retryAfterMS: 7000, raw: true},
		},
		{
			name: "gemini array body without Retry-After waits for its RetryInfo", status: 429,
			body: `[{"error":{"code":429,"message":"Resource exhausted.","status":"RESOURCE_EXHAUSTED","details":[{"@type":"type.googleapis.com/google.rpc.Help"},{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"34.0009s"}]}}]`,
			opts: StatusOptions{Model: "gemini-2.5-pro"},
			want: want{code: llm.CodeRateLimit, scope: llm.ScopeModel, provider: "RESOURCE_EXHAUSTED", message: "Resource exhausted.", status: 429, retryable: true, retryAfterMS: 34000, raw: true},
		},
		{
			name: "a retryDelay outside a RetryInfo is not a wait", status: 429,
			body: `{"error":{"code":429,"message":"Resource exhausted.","status":"RESOURCE_EXHAUSTED","details":[{"@type":"type.googleapis.com/google.rpc.QuotaFailure","retryDelay":"34s"}]}}`,
			opts: StatusOptions{Model: "gemini-2.5-pro"},
			want: want{code: llm.CodeRateLimit, scope: llm.ScopeModel, provider: "RESOURCE_EXHAUSTED", message: "Resource exhausted.", status: 429, retryable: true, raw: true},
		},
		{
			name: "gemini numeric code under a status", status: 403,
			body: `{"error":{"code":403,"message":"The consumer 'projects/123' is suspended.","status":"PERMISSION_DENIED"}}`,
			want: want{code: llm.CodePermission, scope: llm.ScopeCredential, provider: "PERMISSION_DENIED", message: "The consumer 'projects/123' is suspended.", status: 403, retryable: true, raw: true},
		},
		{
			name: "numeric code alone", status: 400,
			body: `{"error":{"code":1001,"message":"bad"}}`,
			want: want{code: llm.CodeInvalidRequest, scope: llm.ScopeRequest, provider: "1001", message: "bad", status: 400, raw: true},
		},
		{
			name: "top-level string", status: 400,
			body: `"Reduce the number of images."`,
			want: want{code: llm.CodeInvalidRequest, scope: llm.ScopeRequest, message: "Reduce the number of images.", status: 400, raw: true},
		},
		{
			name: "array under error", status: 404,
			body: `{"error":[{"code":"model_not_found","message":"No such model"},{"message":"More details"}]}`,
			opts: StatusOptions{Model: "gpt-6.1-sol"},
			want: want{code: llm.CodeNotFound, scope: llm.ScopeModel, provider: "model_not_found", message: "No such model", status: 404, retryable: true, raw: true},
		},
		{
			name: "array under response.error", status: 400,
			body: `{"type":"response.failed","response":{"error":["Reduce the number of images."]}}`,
			want: want{code: llm.CodeInvalidRequest, scope: llm.ScopeRequest, provider: "response.failed", message: "Reduce the number of images.", status: 400, raw: true},
		},
		{
			name: "retry delay in an array under response.error", status: 429,
			body: `{"response":{"error":[{"code":429,"message":"Slow down.","status":"RESOURCE_EXHAUSTED","details":[{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"34s"}]}]}}`,
			want: want{code: llm.CodeRateLimit, scope: llm.ScopeCredential, provider: "RESOURCE_EXHAUSTED", message: "Slow down.", status: 429, retryable: true, retryAfterMS: 34000, raw: true},
		},
		{
			name: "array of one string error", status: 400,
			body: `[{"error":"plain text failure"}]`,
			want: want{code: llm.CodeInvalidRequest, scope: llm.ScopeRequest, message: "plain text failure", status: 400, raw: true},
		},
		{
			name: "empty array", status: 502, body: `[]`,
			want: want{code: llm.CodeUpstream, scope: llm.ScopeEndpoint, message: "upstream returned 502 Bad Gateway", status: 502, raw: true},
		},
		{
			name: "string error with a top-level code", status: 429,
			body: `{"code":"subscription:free-usage-exhausted","error":"included free usage used"}`,
			opts: StatusOptions{Model: "grok-4"},
			want: want{code: llm.CodeRateLimit, scope: llm.ScopeModel, provider: "subscription:free-usage-exhausted", message: "included free usage used", status: 429, retryable: true, raw: true},
		},
		{
			name: "top-level message and type", status: 429,
			body: `{"type":"usage_limit_reached","message":"limit","resets_in_seconds":3600}`,
			want: want{code: llm.CodeRateLimit, scope: llm.ScopeCredential, provider: "usage_limit_reached", message: "limit", status: 429, retryable: true, raw: true},
		},
		{
			name: "codex response.failed account closed", status: 400,
			body: `{"type":"response.failed","response":{"status":"failed","error":{"type":"invalid_request_error","code":"account_deactivated","message":"Your account has been deactivated."}}}`,
			want: want{code: llm.CodeAccountClosed, scope: llm.ScopeCredential, provider: "account_deactivated", message: "Your account has been deactivated.", status: 400, retryable: true, raw: true},
		},
		{
			name: "account_deactivated code on a 500", status: 500,
			body: `{"error":{"code":"account_deactivated","message":"gone"}}`,
			want: want{code: llm.CodeAccountClosed, scope: llm.ScopeCredential, provider: "account_deactivated", message: "gone", status: 500, retryable: true, raw: true},
		},
		{
			name: "organization disabled on a 403", status: 403,
			body: `{"type":"error","error":{"type":"permission_error","message":"This organization has been disabled."}}`,
			want: want{code: llm.CodeAccountClosed, scope: llm.ScopeCredential, provider: "permission_error", message: "This organization has been disabled.", status: 403, retryable: true, raw: true},
		},
		{
			name: "credential disabled on a 401", status: 401,
			body: `{"error":{"message":"The credential has been disabled by an admin."}}`,
			want: want{code: llm.CodeAccountClosed, scope: llm.ScopeCredential, message: "The credential has been disabled by an admin.", status: 401, retryable: true, raw: true},
		},
		{
			name: "account phrase on a 500 is not a closed account", status: 500,
			body: `{"error":{"message":"your account has been suspended"}}`,
			want: want{code: llm.CodeUpstream, scope: llm.ScopeEndpoint, message: "your account has been suspended", status: 500, raw: true},
		},
		{
			name: "401", status: 401,
			body: `{"error":{"message":"Incorrect API key provided","type":"invalid_request_error","code":"invalid_api_key"}}`,
			want: want{code: llm.CodeAuth, scope: llm.ScopeCredential, provider: "invalid_api_key", message: "Incorrect API key provided", status: 401, retryable: true, raw: true},
		},
		{
			name: "403", status: 403,
			body: `{"error":{"message":"not allowed"}}`,
			want: want{code: llm.CodePermission, scope: llm.ScopeCredential, message: "not allowed", status: 403, retryable: true, raw: true},
		},
		{
			name: "403 refusing every model", status: 403,
			body: `{"error":{"message":"Your organization has no access to models"}}`,
			want: want{code: llm.CodePermission, scope: llm.ScopeCredential, message: "Your organization has no access to models", status: 403, retryable: true, raw: true},
		},
		{
			name: "403 policy code overrides model access wording", status: 403,
			body: `{"error":{"code":"content_policy_violation","message":"Your project does not have access to this model"}}`,
			want: want{code: llm.CodeInvalidRequest, scope: llm.ScopeRequest, provider: "content_policy_violation", message: "Your project does not have access to this model", status: 403, raw: true},
		},
		{
			name: "403 refusing one model", status: 403,
			body: `{"error":{"message":"Project proj_1 does not have access to model gpt-5-pro","type":"invalid_request_error","code":"model_not_found"}}`,
			want: want{code: llm.CodePermission, scope: llm.ScopeModel, provider: "model_not_found", message: "Project proj_1 does not have access to model gpt-5-pro", status: 403, retryable: true, raw: true},
		},
		{
			name: "404 names the model", status: 404,
			body: `{"type":"error","error":{"type":"not_found_error","message":"model: claude-3-5-sonnet-20241022"}}`,
			opts: StatusOptions{Model: "claude-3-5-sonnet-20241022"},
			want: want{code: llm.CodeNotFound, scope: llm.ScopeModel, provider: "not_found_error", message: "model: claude-3-5-sonnet-20241022", status: 404, retryable: true, raw: true},
		},
		{
			name: "404 model_not_found code", status: 404,
			body: `{"error":{"message":"The model does not exist","type":"invalid_request_error","code":"model_not_found"}}`,
			opts: StatusOptions{Model: "gpt-6.1-sol"},
			want: want{code: llm.CodeNotFound, scope: llm.ScopeModel, provider: "model_not_found", message: "The model does not exist", status: 404, retryable: true, raw: true},
		},
		{
			name: "404 about something else", status: 404,
			body: `{"error":{"message":"no such route"}}`,
			opts: StatusOptions{Model: "gpt-6.1-sol"},
			want: want{code: llm.CodeNotFound, scope: llm.ScopeModel, message: "no such route", status: 404, raw: true},
		},
		{
			name: "429 insufficient_quota", status: 429, header: retryAfter(" 12 "),
			body: `{"error":{"message":"You exceeded your current quota","type":"insufficient_quota","code":"insufficient_quota"}}`,
			opts: StatusOptions{Model: "gpt-6.1-sol"},
			want: want{code: llm.CodeQuota, scope: llm.ScopeCredential, provider: "insufficient_quota", message: "You exceeded your current quota", status: 429, retryable: true, retryAfterMS: 12000, raw: true},
		},
		{
			name: "429 without a model is credential-wide", status: 429,
			body: `{"error":{"message":"slow down","type":"rate_limit_error"}}`,
			want: want{code: llm.CodeRateLimit, scope: llm.ScopeCredential, provider: "rate_limit_error", message: "slow down", status: 429, retryable: true, raw: true},
		},
		{
			name: "429 with a fractional Retry-After", status: 429, header: retryAfter("1.5"),
			body: `{"error":{"message":"slow down"}}`,
			opts: StatusOptions{Model: "m"},
			want: want{code: llm.CodeRateLimit, scope: llm.ScopeModel, message: "slow down", status: 429, retryable: true, retryAfterMS: 1500, raw: true},
		},
		{
			name: "429 with an overflowing Retry-After", status: 429, header: retryAfter("9223372036854776"),
			body: `{"error":{"message":"slow down"}}`,
			opts: StatusOptions{Model: "m"},
			want: want{code: llm.CodeRateLimit, scope: llm.ScopeModel, message: "slow down", status: 429, retryable: true, retryAfterMS: MaxRetryAfter.Milliseconds(), raw: true},
		},
		{
			name: "302", status: 302, header: retryAfter("5"),
			body: `<a href="https://elsewhere.example">Found</a>`,
			want: want{code: llm.CodeUpstream, scope: llm.ScopeEndpoint, message: "upstream redirected (302 Found) to another host; not followed", status: 502},
		},
		{
			name: "not JSON", status: 502,
			body: `<html>bad gateway</html>`,
			want: want{code: llm.CodeUpstream, scope: llm.ScopeEndpoint, message: "upstream returned 502 Bad Gateway", status: 502},
		},
		{
			name: "empty body", status: 400,
			want: want{code: llm.CodeInvalidRequest, scope: llm.ScopeRequest, message: "upstream returned 400 Bad Request", status: 400},
		},
		{
			name: "422", status: 422,
			body: `{"error":{"message":"bad field","type":"invalid_request_error"}}`,
			want: want{code: llm.CodeInvalidRequest, scope: llm.ScopeRequest, provider: "invalid_request_error", message: "bad field", status: 422, raw: true},
		},
		{
			name: "429 whose text says the quota is spent", status: 429,
			body: `{"error":{"message":"You exceeded your current quota, please check your plan and billing details.","type":"requests","code":null}}`,
			opts: StatusOptions{Model: "m"},
			want: want{code: llm.CodeQuota, scope: llm.ScopeModel, provider: "requests", message: "You exceeded your current quota, please check your plan and billing details.", status: 429, retryable: true, raw: true},
		},
		{
			name: "429 whose text says tokens per minute", status: 429,
			body: `{"error":{"message":"Rate limit reached for gpt-4o in organization org-1 on tokens per min (TPM): Limit 30000","type":"tokens","code":"rate_limit_exceeded"}}`,
			opts: StatusOptions{Model: "m"},
			want: want{code: llm.CodeRateLimit, scope: llm.ScopeModel, provider: "rate_limit_exceeded", message: "Rate limit reached for gpt-4o in organization org-1 on tokens per min (TPM): Limit 30000", status: 429, retryable: true, raw: true},
		},
		{
			name: "429 whose text says neither keeps the rate limit", status: 429,
			body: `{"error":{"message":"Resource has been exhausted (e.g. check quota).","status":"RESOURCE_EXHAUSTED"}}`,
			opts: StatusOptions{Model: "m"},
			want: want{code: llm.CodeRateLimit, scope: llm.ScopeModel, provider: "RESOURCE_EXHAUSTED", message: "Resource has been exhausted (e.g. check quota).", status: 429, retryable: true, raw: true},
		},
		{
			name: "429 insufficient_quota code beats a rate limit sentence", status: 429,
			body: `{"error":{"message":"Rate limit reached","code":"insufficient_quota"}}`,
			opts: StatusOptions{Model: "m"},
			want: want{code: llm.CodeQuota, scope: llm.ScopeCredential, provider: "insufficient_quota", message: "Rate limit reached", status: 429, retryable: true, raw: true},
		},
		{
			name: "402 is the account's", status: 402,
			body: `{"error":{"message":"Payment required","type":"billing_error"}}`,
			want: want{code: llm.CodePermission, scope: llm.ScopeCredential, provider: "billing_error", message: "Payment required", status: 402, retryable: true, raw: true},
		},
		{
			name: "400 that mentions billing is the request's", status: 400,
			body: `{"error":{"message":"Invalid billing address","type":"invalid_request_error"}}`,
			want: want{code: llm.CodeInvalidRequest, scope: llm.ScopeRequest, provider: "invalid_request_error", message: "Invalid billing address", status: 400, raw: true},
		},
		{
			name: "message from the options", status: 429, header: retryAfter("20"),
			body: `{"code":"resource_exhausted"}`,
			opts: StatusOptions{Model: "m", Message: "daily quota exhausted"},
			want: want{code: llm.CodeQuota, scope: llm.ScopeModel, provider: "resource_exhausted", message: "daily quota exhausted", status: 429, retryable: true, retryAfterMS: 20000, raw: true},
		},
		{
			name: "429 without Retry-After waits for the exhausted limit's reset", status: 429,
			header: http.Header{
				"X-Ratelimit-Remaining-Requests": {"59"},
				"X-Ratelimit-Reset-Requests":     {"1s"},
				"X-Ratelimit-Remaining-Tokens":   {"0"},
				"X-Ratelimit-Reset-Tokens":       {"20s"},
			},
			body: `{"error":{"message":"Rate limit reached on tokens per min (TPM)","type":"tokens","code":"rate_limit_exceeded"}}`,
			opts: StatusOptions{Model: "gpt-4o"},
			want: want{code: llm.CodeRateLimit, scope: llm.ScopeModel, provider: "rate_limit_exceeded", message: "Rate limit reached on tokens per min (TPM)", status: 429, retryable: true, retryAfterMS: 20000, raw: true},
		},
		{
			name: "429 insufficient_quota ignores reset headers", status: 429,
			header: http.Header{
				"X-Ratelimit-Remaining-Tokens": {"0"},
				"X-Ratelimit-Reset-Tokens":     {"20s"},
			},
			body: `{"error":{"message":"You exceeded your current quota","code":"insufficient_quota"}}`,
			opts: StatusOptions{Model: "gpt-4o"},
			want: want{code: llm.CodeQuota, scope: llm.ScopeCredential, provider: "insufficient_quota", message: "You exceeded your current quota", status: 429, retryable: true, raw: true},
		},
		{
			name: "503 ignores rate-limit reset headers", status: 503,
			header: http.Header{
				"X-Ratelimit-Remaining-Tokens": {"0"},
				"X-Ratelimit-Reset-Tokens":     {"20s"},
			},
			body: `{"error":{"message":"overloaded","type":"server_error"}}`,
			want: want{code: llm.CodeUnavailable, scope: llm.ScopeEndpoint, provider: "server_error", message: "overloaded", status: 503, retryable: true, raw: true},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.opts.Now = now
			e := StatusError(tc.status, tc.header, []byte(tc.body), tc.opts)
			got := want{e.Code, e.Scope, e.ProviderCode, e.Message, e.Status, e.Retryable, e.RetryAfterMS, len(e.Raw) > 0}
			if got != tc.want {
				t.Errorf("StatusError =\n %+v\nwant\n %+v", got, tc.want)
			}
		})
	}
}

func TestA404NamesTheModelOnlyByItsWholeName(t *testing.T) {
	for _, tc := range []struct {
		model, message string
		want           bool
	}{
		{"gpt-5", "The model `gpt-5` does not exist", true},
		{"gpt-5", "No such model: gpt-5.", true},
		{"gpt-5", "gpt-5-codex runs on gpt-5, which does not exist", true},
		{"openai/gpt-5", "openai/gpt-5: not found", true},
		{"gpt-5", "No endpoint serves openai/gpt-5", true},
		{"gemini-x", "models/gemini-x is not found for API version v1beta", true},
		{"gemini-x", "models/gemini-x:generateContent is not found", true},
		{"o3", "No such File object: file-Abo3XyZ", false},
		{"o3", "No such File object: file-o3", false},
		{"o3", "No such File object: file_o3", false},
		{"gpt-5", "The model `gpt-5-codex` does not exist", false},
		{"gpt-5", "The model `gpt-5.1` does not exist", false},
		{"", "No such File object: file-Abo3XyZ", false},
	} {
		body, _ := json.Marshal(map[string]any{"error": map[string]string{"message": tc.message}})
		if got := StatusError(http.StatusNotFound, nil, body, StatusOptions{Model: tc.model}).Retryable; got != tc.want {
			t.Errorf("model %q, %q: retryable = %v, want %v", tc.model, tc.message, got, tc.want)
		}
	}
}

func TestStatusErrorBoundsTheMessageAndKeepsRaw(t *testing.T) {
	const secret = "sk-test-0123456789"
	body := `{"error":{"message":"bad key ` + secret + ` ` + strings.Repeat("x ", 2000) + `"}}`
	e := StatusError(401, nil, []byte(body), StatusOptions{Secrets: []string{secret}})
	if n := len([]rune(e.Message)); n > MaxUpstreamText+1 || !strings.HasSuffix(e.Message, "…") {
		t.Errorf("message has %d characters and ends %q; want at most %d and an ellipsis", n, e.Message[len(e.Message)-4:], MaxUpstreamText)
	}
	if !strings.Contains(string(e.Raw), secret) {
		t.Errorf("Raw = %q, want the body unchanged", e.Raw)
	}
}

func TestStatusErrorNeverLeaksASecretAtTheBound(t *testing.T) {
	short := func(r *rand.Rand) string { return secretshapes.RandomRun(r, 8+r.IntN(24)) }
	secretshapes.NeverLeaks(t, secretshapes.Leaks{Seed: 13, Secrets: 3, Secret: short, Piece: 4, Edges: true}, func(c secretshapes.LeakCase) []string {
		at := c.Spans[c.Rand.IntN(len(c.Spans))]
		cut := max(0, utf8.RuneCountInString(c.Text[:at[0]])-6+c.Rand.IntN(at[1]-at[0]+10))
		message := strings.Repeat("x ", max(0, MaxUpstreamText-cut)/2) + c.Text
		body, err := json.Marshal(map[string]any{"error": map[string]string{"message": message}})
		if err != nil {
			t.Fatal(err)
		}
		return []string{StatusError(401, nil, body, StatusOptions{Secrets: c.Secrets}).Message}
	})
}

func TestStatusErrorMarksOverflowOnTheFullMessage(t *testing.T) {
	long := strings.Repeat("filler ", 300) + "prompt is too long"
	e := StatusError(400, nil, []byte(`{"error":{"message":"`+long+`"}}`), StatusOptions{})
	if e.ProviderCode != llm.ProviderContextLengthExceeded || e.Status != 400 {
		t.Errorf("error = %+v, want a context overflow though the message is cut", e)
	}
}

func TestStatusErrorRateLimitHeaders(t *testing.T) {
	h := http.Header{"X-Ratelimit-Remaining-Requests": {"0"}, "Set-Cookie": {"a=b"}}
	e := StatusError(429, h, []byte(`{"error":{"message":"slow"}}`), StatusOptions{Format: llm.FormatOpenAIResponses})
	if want := map[string]string{"x-ratelimit-remaining-requests": "0"}; !reflect.DeepEqual(e.Headers, want) {
		t.Errorf("Headers = %v, want %v", e.Headers, want)
	}
	if e := StatusError(429, h, nil, StatusOptions{}); e.Headers != nil {
		t.Errorf("Headers = %v without a format, want none", e.Headers)
	}
}

func TestStatusErrorRefine(t *testing.T) {
	var got StatusBody
	h := http.Header{"X-Id": {"1"}}
	raw := `{"error":{"message":"Your quota is used up","type":"exceeded_current_quota_error"}}`
	e := StatusError(429, h, []byte(raw), StatusOptions{Model: "m", Refine: func(e *llm.Error, b StatusBody) {
		got = b
		if strings.Contains(strings.ToLower(b.Message), "quota") {
			e.Code, e.Scope = llm.CodeQuota, llm.ScopeCredential
		}
	}})
	if e.Code != llm.CodeQuota || e.Scope != llm.ScopeCredential || !e.Retryable {
		t.Errorf("error = %+v, want the refined quota on the credential", e)
	}
	if got.Message != "Your quota is used up" || got.Type != "exceeded_current_quota_error" || string(got.Raw) != raw || got.Header.Get("X-Id") != "1" {
		t.Errorf("Refine got %+v", got)
	}
	e = StatusError(400, nil, []byte(`{"error":{"message":"x"}}`), StatusOptions{Refine: func(e *llm.Error, _ StatusBody) {
		e.Message = "prompt is too long"
	}})
	if e.ProviderCode != llm.ProviderContextLengthExceeded {
		t.Errorf("error = %+v, want an overflow marked after Refine", e)
	}
}
