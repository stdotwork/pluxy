package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestRateLimitWaitsAsLongAsItsTextSays(t *testing.T) {
	const limit = "Rate limit reached for gpt-test in organization org-test on tokens per min (TPM): Limit 30000, Used 22999, Requested 12528. "
	for _, c := range []struct {
		message string
		waitMS  int64
	}{
		{limit + "Please try again in 11.054s. Visit https://platform.openai.com/account/rate-limits to learn more.", 11_054},
		{limit + "Please try again in 28ms.", 28},
		{limit + "Please try again in 6m0s.", 360_000},
		{limit + "Please try again in 1h2m3.5s.", 3_723_500},
		{"Try again in 35 seconds.", 35_000},
		{"Try again in 1 second", 1_000},
		{"Try again in 0s.", 0},
		{"Please try again in a few minutes.", 0},
		{"Please try again in 5 business days.", 0},
		{"Please try again in 99999999999999999999h.", 0},
		{"Please try again later.", 0},
	} {
		object, _ := json.Marshal(map[string]any{"type": "tokens", "code": "rate_limit_exceeded", "message": c.message})
		_, stream := sseRelay(createdFrame, failedFrame(string(object)))
		for name, err := range map[string]error{
			"in a stream": stream,
			"as a reply":  statusError(http.StatusTooManyRequests, http.Header{}, []byte(`{"error":`+string(object)+`}`), "gpt-test", false),
		} {
			var e *llm.Error
			if !errors.As(err, &e) || e.Code != llm.CodeRateLimit || e.Scope != llm.ScopeModel || !e.Retryable || e.RetryAfterMS != c.waitMS {
				t.Errorf("%q %s: %+v, want rate_limit for the model with a wait of %d ms", c.message, name, e, c.waitMS)
			}
		}
	}
}

func TestATextWaitGivesWayToAReplysOwnReset(t *testing.T) {
	for _, c := range []struct {
		name, body string
		header     http.Header
		waitMS     int64
	}{
		{"Retry-After", `{"error":{"code":"rate_limit_exceeded","message":"Please try again in 11.054s."}}`, http.Header{"Retry-After": {"7"}}, 7_000},
		{"resets_in_seconds", `{"error":{"code":"rate_limit_exceeded","message":"Please try again in 11.054s.","resets_in_seconds":9}}`, http.Header{}, 9_000},
		{"a used-up allowance", `{"error":{"type":"insufficient_quota","code":"insufficient_quota","message":"Please try again in 11.054s."}}`, http.Header{}, 0},
	} {
		if e := statusError(http.StatusTooManyRequests, c.header, []byte(c.body), "gpt-test", false); e.RetryAfterMS != c.waitMS {
			t.Errorf("%s: wait %d ms, want %d", c.name, e.RetryAfterMS, c.waitMS)
		}
	}
}
