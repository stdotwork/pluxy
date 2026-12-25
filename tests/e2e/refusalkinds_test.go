package e2e

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestARefusalHoldsBackOnlyWhatItIsAbout(t *testing.T) {
	t.Parallel()
	const a, b = "sk-a", "sk-b"
	for _, c := range []struct {
		name    string
		refuse  func(http.ResponseWriter)
		refused []string
		status  int
		sameNow string
	}{
		{"credit for a large reply",
			func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusPaymentRequired)
				io.WriteString(w, `{"error":{"message":"This request requires more credits, or fewer max_tokens. You requested up to 65536 tokens, but can only afford 51722.","code":402}}`)
			},
			[]string{a, b, a, b, a, b, a, b}, http.StatusOK, a},
		{"a model for verified organizations",
			func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusForbidden)
				io.WriteString(w, `{"error":{"message":"Your organization must be verified to use the model `+"`gpt-test`"+`. Please go to: https://platform.openai.com/settings/organization/general and click on Verify Organization.","type":"invalid_request_error","param":null,"code":null}}`)
			},
			[]string{a, b, b, b, b}, http.StatusOK, b},
		{"a policy, by its code in a stream",
			func(w http.ResponseWriter) {
				w.Header().Set("Content-Type", "text/event-stream")
				sseChunk(w, `{"error":{"code":"cyber_policy","message":"This request was flagged for possible cybersecurity risk."}}`)
			},
			[]string{a, a, a, a}, http.StatusForbidden, a},
	} {
		t.Run(c.name, func(t *testing.T) {
			u := newUpstream(t)
			u.respond = func(w http.ResponseWriter, r *http.Request, body []byte) {
				if keyOf(r) == a && strings.Contains(string(body), "refused") {
					c.refuse(w)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				sseChunk(w, `{`+chatHead+`,"choices":[{"index":0,"delta":{"role":"assistant","content":"answered"},"finish_reason":"stop"}]}`)
				sseChunk(w, "[DONE]")
			}
			base := startCoreAccounts(t, u, map[string]any{"strategy": "fill-first"}, a, b)
			ask := func(model, text string) int {
				resp := post(t, context.Background(), base, clientKey, `{"model":"`+model+`","stream":true,"messages":[{"role":"user","content":"`+text+`"}]}`)
				defer resp.Body.Close()
				if _, err := io.Copy(io.Discard, resp.Body); err != nil {
					t.Fatal(err)
				}
				return resp.StatusCode
			}
			for i := range 4 {
				if status := ask("gpt-test", "refused"); status != c.status {
					t.Fatalf("request %d: status %d, want %d", i+1, status, c.status)
				}
			}
			keys := usedKeys(u)
			if !slices.Equal(keys, c.refused) {
				t.Errorf("four refused requests went to %v, want %v", keys, c.refused)
			}
			for model, want := range map[string]string{"gpt-test": c.sameNow, "gpt-other": a} {
				status := ask(model, "hi")
				if got := usedKeys(u)[len(keys):]; status != http.StatusOK || !slices.Equal(got, []string{want}) {
					t.Errorf("then another request for %s: status %d from %v, want 200 from %s", model, status, got, want)
				}
				keys = usedKeys(u)
			}
		})
	}
}

func TestAModelRefusedOnEveryAccountTellsClientsToStopOnEveryTransport(t *testing.T) {
	t.Parallel()
	const words = "Your organization must be verified to use the model `gpt-test`."
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, `{"error":{"message":"`+words+`","type":"invalid_request_error","param":null,"code":null}}`)
	}
	base := startCoreAccounts(t, u, nil, "sk-a")
	retryHeaders(t, base)
	want := words + " (pluxy asks the provider again in "
	status, message, retry, after := retryHeaders(t, base)
	if status != http.StatusForbidden || !strings.HasPrefix(message, want) || retry != "false" || after != "" {
		t.Errorf("HTTP: status %d, message %q, X-Should-Retry %q, Retry-After %q; want 403, %q, false and none", status, message, retry, after, want)
	}
	m := wsTurn(t, dialResponses(t, base), wsCreate("hi", ""))
	headers, _ := m["headers"].(map[string]any)
	e, _ := m["error"].(map[string]any)
	got, _ := e["message"].(string)
	if m["type"] != "error" || m["status"] != float64(status) || headers["X-Should-Retry"] != retry || !strings.HasPrefix(got, want) {
		t.Errorf("WebSocket: %v; want an error with the status, X-Should-Retry and message of the HTTP reply", m)
	}
	if n := len(usedKeys(u)); n != 1 {
		t.Errorf("the upstream got %d requests, want 1", n)
	}
}
