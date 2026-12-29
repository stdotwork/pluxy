package e2e

import (
	"context"
	"io"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/extensions/codex/codextest"
)

func TestCodexReplyHeadersReachResponsesClients(t *testing.T) {
	t.Parallel()
	srv := codextest.New(t)
	srv.ReplyHeaders = http.Header{}
	for k, v := range map[string]string{
		"X-Codex-Primary-Used-Percent":           "42",
		"X-Codex-Primary-Window-Minutes":         "300",
		"X-Codex-Primary-Reset-At":               "1796376573",
		"X-Codex-Secondary-Used-Percent":         "17.5",
		"X-Codex-Secondary-Window-Minutes":       "10080",
		"X-Codex-Secondary-Reset-At":             "sk-leaked-piece",
		"X-Codex-Bengalfox-Primary-Used-Percent": "64",
		"X-Codex-Credits-Has-Credits":            "true",
		"X-Codex-Credits-Unlimited":              "false",
		"X-Codex-Credits-Balance":                "12.50",
		"X-Codex-Rate-Limit-Reached-Type":        "not_a_reached_type",
		"X-Codex-Limit-Name":                     "GPT-6-Luna",
		"X-Codex-Promo-Message":                  "Upgrade now",
	} {
		srv.ReplyHeaders.Set(k, v)
	}
	want := map[string]string{
		"X-Codex-Primary-Used-Percent":           "42",
		"X-Codex-Primary-Window-Minutes":         "300",
		"X-Codex-Primary-Reset-At":               "1796376573",
		"X-Codex-Secondary-Used-Percent":         "17.5",
		"X-Codex-Secondary-Window-Minutes":       "10080",
		"X-Codex-Bengalfox-Primary-Used-Percent": "64",
		"X-Codex-Credits-Has-Credits":            "true",
		"X-Codex-Credits-Unlimited":              "false",
		"X-Codex-Credits-Balance":                "12.50",
	}
	base := codexSubscriptionCore(t, srv)

	codexHeaders := func(h http.Header) map[string]string {
		got := map[string]string{}
		for k := range h {
			if strings.HasPrefix(strings.ToLower(k), "x-codex-") {
				got[k] = h.Get(k)
			}
		}
		return got
	}
	for _, tc := range []struct {
		name, path, body string
		want             map[string]string
	}{
		{"responses", "/v1/responses", `{"model":"gpt-6.1-sol","input":"hi"}`, want},
		{"responses streamed", "/v1/responses", `{"model":"gpt-6.1-sol","input":"hi","stream":true}`, want},
		{"codex path", "/backend-api/codex/responses", `{"model":"gpt-6.1-sol","input":"hi","stream":true}`, want},
		{"chat completions", "/v1/chat/completions", `{"model":"gpt-6.1-sol","messages":[{"role":"user","content":"hi"}]}`, map[string]string{}},
		{"chat completions streamed", "/v1/chat/completions", `{"model":"gpt-6.1-sol","stream":true,"messages":[{"role":"user","content":"hi"}]}`, map[string]string{}},
		{"messages", "/v1/messages", `{"model":"gpt-6.1-sol","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`, map[string]string{}},
		{"gemini", "/v1beta/models/gpt-6.1-sol:generateContent", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`, map[string]string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := postPath(t, context.Background(), base, tc.path, clientKey, tc.body)
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status %d: %s", resp.StatusCode, b)
			}
			if got := codexHeaders(resp.Header); !maps.Equal(got, tc.want) {
				t.Errorf("x-codex headers = %v, want %v", got, tc.want)
			}
			for k, vs := range resp.Header {
				for _, v := range vs {
					if strings.Contains(v, "sk-leaked-piece") || strings.Contains(v, "GPT-6-Luna") || strings.Contains(v, "Upgrade now") {
						t.Errorf("header %s = %q reached the client", k, v)
					}
				}
			}
		})
	}
}
