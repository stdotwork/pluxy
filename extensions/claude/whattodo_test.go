package main

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestRefusalSaysWhatToDo(t *testing.T) {
	regain := time.Now().UTC().Add(72 * time.Hour)
	for _, c := range []struct {
		name, kind, message, code, scope, says string
		status                                 int
	}{
		{"spend limit", "invalid_request_error", "You have reached your specified API usage limits. You will regain access on " + regain.Format("2006-01-02 at 15:04 UTC") + ".", llm.CodeQuota, llm.ScopeCredential, "raise the limit in the Claude Console", 400},
		{"workspace spend limit", "invalid_request_error", "You have reached your specified workspace API usage limits. You will regain access on " + regain.Format("2006-01-02 at 15:04 UTC") + ".", llm.CodeQuota, llm.ScopeCredential, "raise the limit in the Claude Console", 400},
		{"tier cap", "rate_limit_error", "You have reached your API usage limits: your organization has crossed its monthly API usage threshold. You will regain access on " + regain.Format("2006-01-02 at 15:04 UTC") + ".", llm.CodeQuota, llm.ScopeCredential, "use another account", 429},
		{"zero data retention", "invalid_request_error", "In order to access this model, your organization or workspace must have data retention enabled.", llm.CodePermission, llm.ScopeModel, "claude-opus-5-5", 400},
		{"billing", "billing_error", "There is an issue with your organization's billing or payment information.", llm.CodePermission, llm.ScopeCredential, "payment details", 402},
		{"no such model", "not_found_error", "model: claude-opus-5-6", llm.CodeNotFound, llm.ScopeModel, "Anthropic does not offer claude-opus-5-6 to this account.", 404},
		{"overloaded", "overloaded_error", "Overloaded", llm.CodeUnavailable, llm.ScopeEndpoint, "Anthropic is overloaded right now.", 529},
	} {
		t.Run(c.name, func(t *testing.T) {
			resp := failedReply(c.status, fmt.Sprintf(`{"type":"error","error":{"type":%q,"message":%q}}`, c.kind, c.message))
			e := replyError(resp, "claude-opus-5-6", false)
			if e.Code != c.code || e.Scope != c.scope || !e.Retryable || !strings.Contains(e.Message, c.says) {
				t.Errorf("got %s/%s retryable %v: %q", e.Code, e.Scope, e.Retryable, e.Message)
			}
			if wait := time.Duration(e.RetryAfterMS) * time.Millisecond; strings.Contains(c.message, "regain") && (wait < 70*time.Hour || wait > 72*time.Hour) {
				t.Errorf("waits %v, want about 72h", wait)
			}
		})
	}
}

func failedReply(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}
