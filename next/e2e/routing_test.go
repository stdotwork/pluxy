package e2e

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func startCoreAccounts(t *testing.T, u *upstream, routing map[string]any, keys ...string) string {
	t.Helper()
	var accounts []any
	for _, k := range keys {
		accounts = append(accounts, map[string]any{
			"id":         "acct-" + k,
			"settings":   map[string]any{"base_url": u.URL + "/v1"},
			"credential": map[string]any{"kind": "api_key", "api_key": k},
		})
	}
	return runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"routing":        routing,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": accounts,
		},
	})
}

func keyOf(r *http.Request) string {
	return strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
}

func okReply(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, `{"id":"chatcmpl-r","object":"chat.completion","created":1700000002,"model":"gpt-test",`+
		`"choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
}

func usedKeys(u *upstream) []string {
	_, auth := u.received()
	keys := make([]string, len(auth))
	for i, a := range auth {
		keys[i] = strings.TrimPrefix(a, "Bearer ")
	}
	return keys
}

func postOK(t *testing.T, base, body string) {
	t.Helper()
	resp := post(t, context.Background(), base, clientKey, body)
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want 200: %s", resp.StatusCode, raw)
	}
}

const plainBody = `{"model":"gpt-test","messages":[{"role":"user","content":"hi"}]}`

func TestRoundRobinRotatesAccounts(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) { okReply(w) }
	base := startCoreAccounts(t, u, nil, "sk-a", "sk-b", "sk-c")
	for range 6 {
		postOK(t, base, plainBody)
	}
	want := []string{"sk-a", "sk-b", "sk-c", "sk-a", "sk-b", "sk-c"}
	if got := usedKeys(u); !slices.Equal(got, want) {
		t.Errorf("upstream keys = %v, want %v", got, want)
	}
}

func TestRateLimitedAccountRotatesAndCoolsDown(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
		if keyOf(r) == "sk-a" {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"error":{"message":"Rate limit reached","type":"requests","code":"rate_limit_exceeded"}}`)
			return
		}
		okReply(w)
	}
	base := startCoreAccounts(t, u, nil, "sk-a", "sk-b")
	for range 3 {
		postOK(t, base, plainBody)
	}
	want := []string{"sk-a", "sk-b", "sk-b", "sk-b"}
	if got := usedKeys(u); !slices.Equal(got, want) {
		t.Errorf("upstream keys = %v, want %v", got, want)
	}
}

func TestNoRetryAfterFirstByte(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
		if keyOf(r) != "sk-a" {
			okReply(w)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		const head = `"id":"chatcmpl-a","object":"chat.completion.chunk","created":1700000000,"model":"gpt-test"`
		io.WriteString(w, `data: {`+head+`,"choices":[{"index":0,"delta":{"role":"assistant","content":"Hello"},"finish_reason":null}]}`+"\n\n")
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}
	base := startCoreAccounts(t, u, nil, "sk-a", "sk-b")
	resp := post(t, context.Background(), base, clientKey, `{"model":"gpt-test","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("status %d: %s", resp.StatusCode, b)
	}
	var data []string
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		if d, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
			data = append(data, d)
		}
	}
	hello := slices.IndexFunc(data, func(d string) bool { return strings.Contains(d, `"Hello"`) })
	failed := slices.IndexFunc(data, func(d string) bool { return strings.Contains(d, `"error"`) })
	if hello < 0 || failed < hello {
		t.Errorf("client stream = %q, want the Hello chunk and then an error", data)
	}
	if got := usedKeys(u); !slices.Equal(got, []string{"sk-a"}) {
		t.Errorf("upstream keys = %v, want only [sk-a]: no retry after the reply started", got)
	}
}

func TestStaleFailureLeavesNoCooldown(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	var streams atomic.Int32
	u.respond = func(w http.ResponseWriter, r *http.Request, body []byte) {
		if !strings.Contains(string(body), `"stream":true`) {
			okReply(w)
			return
		}
		streams.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		const head = `"id":"chatcmpl-a","object":"chat.completion.chunk","created":1700000000,"model":"gpt-test"`
		io.WriteString(w, `data: {`+head+`,"choices":[{"index":0,"delta":{"role":"assistant","content":"Hello"},"finish_reason":null}]}`+"\n\n")
		w.(http.Flusher).Flush()
		<-u.release
		panic(http.ErrAbortHandler)
	}
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"routing":        map[string]any{"transient_error_cooldown_ms": 600_000},
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": []any{map[string]any{"id": "acct-a", "settings": map[string]any{"base_url": u.URL + "/v1"},
				"credential": map[string]any{"kind": "api_key", "api_key": "sk-a"}}},
		},
	})

	older := post(t, context.Background(), base, clientKey, `{"model":"gpt-test","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	defer older.Body.Close()
	rd := bufio.NewReader(older.Body)
	for {
		line, err := rd.ReadString('\n')
		if err != nil {
			t.Fatalf("older stream ended before its first chunk: %v", err)
		}
		if strings.Contains(line, `"Hello"`) {
			break
		}
	}
	postOK(t, base, plainBody)
	close(u.release)
	if rest, _ := io.ReadAll(rd); !strings.Contains(string(rest), `"error"`) {
		t.Fatalf("older stream ended with %q, want an error", rest)
	}
	if a := getAccount(t, base, "acct-a"); len(a.Cooldowns) != 0 || a.LastError != nil {
		t.Fatalf("after a stale failure: cooldowns %+v, last error %+v; want none", a.Cooldowns, a.LastError)
	}
	postOK(t, base, plainBody)
	if n := streams.Load(); n != 1 {
		t.Errorf("streamed requests upstream = %d, want 1", n)
	}
}

func TestAccountTranslatingTheFormatServesInPlace(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) { okReply(w) }
	var mu sync.Mutex
	var geminiCalls []string
	gemini := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1beta/models/gpt-test:generateContent" {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		geminiCalls = append(geminiCalls, r.Header.Get("x-goog-api-key"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP","index":0}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1,"totalTokenCount":2}}`)
	}))
	t.Cleanup(gemini.Close)
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"routing":        map[string]any{"strategy": "fill-first"},
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": []any{
				map[string]any{
					"id":         "acct-gemini",
					"settings":   map[string]any{"base_url": gemini.URL + "/v1beta", "wire_api": "gemini"},
					"credential": map[string]any{"kind": "api_key", "api_key": "sk-gemini"},
				},
				map[string]any{
					"id":         "acct-chat",
					"settings":   map[string]any{"base_url": u.URL + "/v1"},
					"credential": map[string]any{"kind": "api_key", "api_key": "sk-chat"},
				},
			},
		},
	})
	postOK(t, base, plainBody)
	mu.Lock()
	defer mu.Unlock()
	if want := []string{"sk-gemini"}; !slices.Equal(geminiCalls, want) {
		t.Errorf("Gemini upstream keys = %v, want %v", geminiCalls, want)
	}
	if got := usedKeys(u); len(got) != 0 {
		t.Errorf("Chat upstream keys = %v, want none", got)
	}
}

func TestModelNotFoundRotates(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
		if keyOf(r) == "sk-a" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"error":{"message":"The model `+"`gpt-test`"+` does not exist or you do not have access to it.","type":"invalid_request_error","code":"model_not_found"}}`)
			return
		}
		okReply(w)
	}
	base := startCoreAccounts(t, u, map[string]any{"strategy": "fill-first"}, "sk-a", "sk-b")
	postOK(t, base, plainBody)
	if got, want := usedKeys(u), []string{"sk-a", "sk-b"}; !slices.Equal(got, want) {
		t.Errorf("upstream keys = %v, want %v", got, want)
	}
}

func TestOtherNotFoundDoesNotRotate(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
		if keyOf(r) == "sk-a" {
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `<html>404 page not found</html>`)
			return
		}
		okReply(w)
	}
	base := startCoreAccounts(t, u, map[string]any{"strategy": "fill-first"}, "sk-a", "sk-b")
	resp := post(t, context.Background(), base, clientKey, plainBody)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("status %d, want 404", resp.StatusCode)
	}
	if got, want := usedKeys(u), []string{"sk-a"}; !slices.Equal(got, want) {
		t.Errorf("upstream keys = %v, want %v", got, want)
	}
}

func TestOverloadedAccountMovesToTheNext(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusServiceUnavailable, 529} {
		u := newUpstream(t)
		u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
			if keyOf(r) == "sk-a" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				io.WriteString(w, `{"error":{"message":"The server is overloaded","type":"server_error"}}`)
				return
			}
			okReply(w)
		}
		base := startCoreAccounts(t, u, map[string]any{"strategy": "fill-first"}, "sk-a", "sk-b")
		postOK(t, base, plainBody)
		if got, want := usedKeys(u), []string{"sk-a", "sk-b"}; !slices.Equal(got, want) {
			t.Errorf("%d from sk-a: upstream keys = %v, want %v", status, got, want)
		}
	}
}
