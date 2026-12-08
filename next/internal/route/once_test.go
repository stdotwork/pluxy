package route

import (
	"net/http"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestOnceRequestsAreNotSentToASecondAccountAfterTheFirstMayHaveRun(t *testing.T) {
	timeout := llm.Error{Code: llm.CodeExtensionTimeout, Status: http.StatusGatewayTimeout, Retryable: true, Scope: llm.ScopeEndpoint, Message: "timed out"}
	limited := llm.Error{Code: llm.CodeRateLimit, Status: http.StatusTooManyRequests, Retryable: true, Scope: llm.ScopeCredential, Message: "slow down"}
	for _, tc := range []struct {
		name         string
		once         bool
		first        llm.Error
		wantAttempts []string
		wantCode     string
	}{
		{"once and timeout", true, timeout, []string{"a"}, llm.CodeExtensionTimeout},
		{"once and rate limit", true, limited, []string{"a", "b"}, ""},
		{"not once and timeout", false, timeout, []string{"a", "b"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, Config{}, accts("a", "b")...)
			h.on("a", fail(tc.first))
			req := h.req("m")
			req.Once = tc.once
			last := lastEvent(h.run(req))
			h.wantAttempts(tc.wantAttempts...)
			if tc.wantCode == "" {
				if last.Type != llm.EventFinish {
					t.Errorf("got %+v, want the second account's reply", last)
				}
				return
			}
			if last.Error == nil || last.Error.Code != tc.wantCode || last.Error.Status != http.StatusGatewayTimeout {
				t.Errorf("got %+v, want the first account's timeout", last)
			}
		})
	}
}

func lastEvent(evs []llm.Event) llm.Event { return evs[len(evs)-1] }
