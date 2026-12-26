package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestRefusalSaysWhatToDo(t *testing.T) {
	const disabled = `,"details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"SERVICE_DISABLED","domain":"googleapis.com"}]`
	for _, c := range []struct {
		name, state, message, details, code, scope, says string
		status                                           int
	}{
		{"not in the free tier", "RESOURCE_EXHAUSTED", "You exceeded your current quota. * Quota exceeded for metric: generativelanguage.googleapis.com/generate_content_free_tier_requests, limit: 0, model: gemini-x", "", llm.CodePermission, llm.ScopeModel, "free tier does not include gemini-x", 429},
		{"free tier used up", "RESOURCE_EXHAUSTED", "You exceeded your current quota. * Quota exceeded for metric: generativelanguage.googleapis.com/generate_content_free_tier_requests, limit: 20, model: gemini-x", "", llm.CodeQuota, llm.ScopeModel, "limit: 20", 429},
		{"prepaid credit gone", "RESOURCE_EXHAUSTED", "Your prepayment credits are depleted. Please go to AI Studio.", "", llm.CodeQuota, llm.ScopeCredential, "AI Studio", 429},
		{"prepaid credit gone, 402", "", "Your prepayment credits are depleted.", "", llm.CodeQuota, llm.ScopeCredential, "depleted", 402},
		{"location", "FAILED_PRECONDITION", "User location is not supported for the API use.", "", llm.CodePermission, llm.ScopeCredential, "Vertex AI", 400},
		{"leaked key", "PERMISSION_DENIED", "Your API key was reported as leaked. Please use another API key.", "", llm.CodeAuth, llm.ScopeCredential, "another API key", 403},
		{"API off", "PERMISSION_DENIED", "Generative Language API has not been used in project 123 before or it is disabled.", disabled, llm.CodePermission, llm.ScopeCredential, "Testing the account in pluxy", 403},
	} {
		t.Run(c.name, func(t *testing.T) {
			body := fmt.Sprintf(`{"error":{"code":%d,"message":%q,"status":%q%s}}`, c.status, c.message, c.state, c.details)
			e := statusError(context.Background(), c.status, http.Header{}, []byte(body), "gemini-x", "")
			if e.Code != c.code || e.Scope != c.scope || !e.Retryable || !strings.Contains(e.Message, c.says) {
				t.Errorf("got %s/%s retryable %v: %q", e.Code, e.Scope, e.Retryable, e.Message)
			}
		})
	}
}
