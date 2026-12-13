package route

import (
	"context"
	"net/http"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestOnceRequestsAreNotSentToASecondAccountAfterTheFirstMayHaveRun(t *testing.T) {
	timeout := llm.Error{Code: llm.CodeExtensionTimeout, Status: http.StatusGatewayTimeout, Retryable: true, Scope: llm.ScopeEndpoint, Message: "timed out"}
	refused := llm.Error{Code: llm.CodeUnavailable, Retryable: true, Scope: llm.ScopeEndpoint, Message: "upstream unreachable: dial tcp: connection refused"}
	cut := llm.Error{Code: llm.CodeUnavailable, Scope: llm.ScopeEndpoint, Message: "upstream unreachable: connection reset"}
	limited := llm.Error{Code: llm.CodeRateLimit, Status: http.StatusTooManyRequests, Retryable: true, Scope: llm.ScopeCredential, Message: "slow down"}
	overloaded := llm.Error{Code: llm.CodeUnavailable, Status: http.StatusServiceUnavailable, Retryable: true, Scope: llm.ScopeEndpoint, Message: "overloaded"}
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
		{"once and a dial the extension marks retry-safe", true, refused, []string{"a", "b"}, ""},
		{"once and a cut the extension does not mark retry-safe", true, cut, []string{"a"}, llm.CodeUnavailable},
		{"once and an upstream 503, which a gateway may answer after making the job", true, overloaded, []string{"a"}, llm.CodeUnavailable},
		{"not once and an upstream 503", false, overloaded, []string{"a", "b"}, ""},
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
			if last.Error == nil || last.Error.Code != tc.wantCode || last.Error.Status != tc.first.Status {
				t.Errorf("got %+v, want the first account's timeout", last)
			}
		})
	}
}

func lastEvent(evs []llm.Event) llm.Event { return evs[len(evs)-1] }

type refusingCredentials struct{ fakeCredentials }

func (f *refusingCredentials) Credential(_ context.Context, _ string, id string) (*protocol.Credential, uint64, *llm.Error) {
	if id == "b" {
		return nil, 0, &llm.Error{Code: llm.CodeExtensionTimeout, Status: http.StatusGatewayTimeout, Retryable: true, Scope: llm.ScopeEndpoint, Message: "the refresh did not finish"}
	}
	return f.fakeCredentials.Credential(context.Background(), "", id)
}

func TestOnceGoesOnPastACredentialThatFailedBeforeSending(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, Account{ID: "a"}, Account{ID: "b", Managed: true}, Account{ID: "c"})
	h.r.UseCredentials(&refusingCredentials{})
	h.on("a", fail(llm.Error{Code: llm.CodeRateLimit, Status: http.StatusTooManyRequests, Retryable: true, Scope: llm.ScopeCredential}))
	req := h.req("m")
	req.Once = true
	if last := lastEvent(h.run(req)); last.Type != llm.EventFinish {
		t.Errorf("got %+v, want c's reply", last)
	}
	h.wantAttempts("a", "c")
}
