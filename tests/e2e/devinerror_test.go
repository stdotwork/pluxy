package e2e

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const devinErrorBodyLimit = 1 << 20

const (
	devinCutSecret = "dvn-Xc7Mq2Wz9Lp4Kf8Rb-7f3a9c1d5e8b2a4f6c0d9e1b3a5c7f9e"
	devinCutAt     = 30
)

const devinStatusMessage = `"Devin answered 500 Internal Server Error"`

func devinChatError(t *testing.T, token string, answer http.HandlerFunc) (int, string, *coreLog) {
	t.Helper()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		answer(w, r)
	}))
	t.Cleanup(up.Close)
	base, logs := runCoreLogged(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "devin", "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id": "devin-1", "models": []string{"m-devin"},
				"settings":   map[string]any{"base_url": up.URL},
				"credential": map[string]any{"kind": "api_key", "api_key": token},
			}},
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/chat/completions",
		strings.NewReader(`{"model":"m-devin","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer "+clientKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	logs.settle(t, base)
	return resp.StatusCode, string(got), logs
}

func textRefusal(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, body)
	}
}

func checkNoTokenPart(t *testing.T, got string, logs *coreLog, part string) {
	t.Helper()
	if i := strings.Index(got, part); i >= 0 {
		t.Errorf("the client's error body carries part of the token: %q", got[max(0, i-40):min(len(got), i+len(part)+20)])
	}
	if logs.contains(part) {
		t.Errorf("core's log carries part of the token")
	}
}

func TestDevinCutErrorBodyKeepsNoCredential(t *testing.T) {
	t.Parallel()
	head := "upstream failed for Authorization: Basic "
	filler := strings.Repeat("x", devinErrorBodyLimit-devinCutAt-len(head))
	body := filler + head + devinCutSecret + " and more text after it"
	if i := strings.Index(body, devinCutSecret); i+devinCutAt != devinErrorBodyLimit {
		t.Fatalf("the token starts at %d; the limit cuts it after %d bytes, want %d", i, devinErrorBodyLimit-i, devinCutAt)
	}
	status, got, logs := devinChatError(t, devinCutSecret, textRefusal(body))
	if status != http.StatusInternalServerError {
		t.Errorf("status %d, want the upstream's 500", status)
	}
	checkNoTokenPart(t, got, logs, devinCutSecret[:devinCutAt-6])
	if !strings.Contains(got, devinStatusMessage) {
		t.Errorf("the client's error does not say what the upstream answered: %.300s", got)
	}
}

func TestDevinBrokenErrorBodyKeepsNoCredential(t *testing.T) {
	t.Parallel()
	const secret = "e2e-early-7f3a9c1d5e8b2a4f6c0d9e1b3a5c7f9e"
	const read = 20
	part := "rejected session token " + secret[:read]
	for _, tc := range []struct {
		name, head, body string
	}{
		{"content-length", "Content-Length: 100000\r\n", part},
		{"chunked", "Transfer-Encoding: chunked\r\n", fmt.Sprintf("%x\r\n%s\r\n", len(part), part)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, got, logs := devinChatError(t, secret, func(w http.ResponseWriter, _ *http.Request) {
				conn, buf, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				defer conn.Close()
				_, _ = buf.WriteString("HTTP/1.1 500 Internal Server Error\r\nContent-Type: text/plain\r\n" + tc.head + "\r\n" + tc.body)
				_ = buf.Flush()
			})
			if status != http.StatusInternalServerError {
				t.Errorf("status %d, want the upstream's 500", status)
			}
			checkNoTokenPart(t, got, logs, secret[:read-4])
			if !strings.Contains(got, devinStatusMessage) {
				t.Errorf("the client's error does not say only the status: %.300s", got)
			}
		})
	}
}

const devinJWT = "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiJ1c2VyLWUyZS0xMjMiLCJleHAiOjE5MDAwMDAwMDAsIm9yZyI6InBsdXh5LXRlc3QifQ.BwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyAhIiMkJSY"

func TestDevinTextErrorIsCleaned(t *testing.T) {
	t.Parallel()
	const secret = "devin-e2e-zz-secret-7f3a9c1d5e8b2a4f6c0d9e1b3a5c7f9e"
	const jwt, token = devinJWT, "devin-session-token$" + devinJWT
	n := len(jwt)
	for _, tc := range []struct {
		name, token, body, want string
		parts                   []string
	}{
		{"split across lines", secret, "upstream failed for Authorization: Basic " + secret[:26] + "\n" + secret[26:] + "\n",
			`"upstream failed for Authorization: Basic [redacted] [redacted]"`, []string{secret[:20], secret[26:46]}},
		{"cut by the upstream", secret, "invalid session token " + secret[:30] + "... (truncated)",
			`"invalid session token [redacted] (truncated)"`, []string{secret[:20]}},
		{"short end on its own line", token, "upstream failed for Authorization: Basic " + token[:len(token)-12] + "\n" + jwt[n-12:] + "\n",
			`"upstream failed for Authorization: Basic [redacted] [redacted]"`, []string{jwt[:20], jwt[n-12:]}},
		{"short start on its own", token, "token was " + jwt[:15] + "\n" + jwt[15:],
			`"token was [redacted] [redacted]"`, []string{jwt[:15], jwt[15:40]}},
		{"short middle cut by the upstream", token, "invalid session token " + jwt[40:60] + "… (truncated)",
			`"invalid session token [redacted]… (truncated)"`, []string{jwt[40:60]}},
		{"short end joined to the prefix", token, "header was …" + jwt[n-8:] + "-" + token[:10] + "… (truncated)",
			`"header was …[redacted]… (truncated)"`, []string{jwt[n-8:]}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, got, logs := devinChatError(t, tc.token, textRefusal(tc.body))
			if status != http.StatusInternalServerError {
				t.Errorf("status %d, want the upstream's 500", status)
			}
			for _, p := range tc.parts {
				checkNoTokenPart(t, got, logs, p)
			}
			if !strings.Contains(got, tc.want) {
				t.Errorf("the client's error body %q does not carry the cleaned text %s", got, tc.want)
			}
		})
	}
}

func TestDevinShortTextErrorReachesClient(t *testing.T) {
	t.Parallel()
	const text = "service overloaded, try again later"
	status, got, _ := devinChatError(t, "devin-e2e-short-token-0123456789", textRefusal("  "+text+"\n"))
	if status != http.StatusInternalServerError {
		t.Errorf("status %d, want the upstream's 500", status)
	}
	if !strings.Contains(got, `"`+text+`"`) {
		t.Errorf("the client's error body %q does not carry the upstream's text as the message", got)
	}
}
