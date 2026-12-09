package errstatus

import (
	"net/http"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestHTTP(t *testing.T) {
	for _, c := range []struct {
		name string
		err  *llm.Error
		want int
	}{
		{"explicit 4xx", &llm.Error{Status: 418, Code: llm.CodeInternal}, 418},
		{"explicit 5xx", &llm.Error{Status: 529, Code: llm.CodeInvalidRequest}, 529},
		{"status below 400 ignored", &llm.Error{Status: 200, Code: llm.CodeNotFound}, http.StatusNotFound},
		{"status above 599 ignored", &llm.Error{Status: 600, Code: llm.CodeAuth}, http.StatusUnauthorized},
		{"invalid request", &llm.Error{Code: llm.CodeInvalidRequest}, http.StatusBadRequest},
		{"unsupported", &llm.Error{Code: llm.CodeUnsupported}, http.StatusBadRequest},
		{"auth", &llm.Error{Code: llm.CodeAuth}, http.StatusUnauthorized},
		{"permission", &llm.Error{Code: llm.CodePermission}, http.StatusForbidden},
		{"account closed", &llm.Error{Code: llm.CodeAccountClosed}, http.StatusForbidden},
		{"not found", &llm.Error{Code: llm.CodeNotFound}, http.StatusNotFound},
		{"rate limit", &llm.Error{Code: llm.CodeRateLimit}, http.StatusTooManyRequests},
		{"quota", &llm.Error{Code: llm.CodeQuota}, http.StatusTooManyRequests},
		{"unavailable", &llm.Error{Code: llm.CodeUnavailable}, http.StatusServiceUnavailable},
		{"extension unavailable", &llm.Error{Code: llm.CodeExtensionUnavailable}, http.StatusServiceUnavailable},
		{"internal", &llm.Error{Code: llm.CodeInternal}, http.StatusInternalServerError},
		{"upstream fallback", &llm.Error{Code: llm.CodeUpstream}, http.StatusBadGateway},
		{"cancelled fallback", &llm.Error{Code: llm.CodeCancelled}, http.StatusBadGateway},
		{"unknown code", &llm.Error{Code: "other"}, http.StatusBadGateway},
	} {
		if got := HTTP(c.err); got != c.want {
			t.Errorf("%s: HTTP(%+v) = %d, want %d", c.name, c.err, got, c.want)
		}
	}
}
