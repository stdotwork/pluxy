package e2e

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

var planCredential = map[string]any{"kind": "oauth", "access_token": "fake-plan-token"}

func silentUntilCancelled(r *http.Request) {
	select {
	case <-r.Context().Done():
	case <-time.After(20 * time.Second):
	}
}

func TestHeadersThenSilenceOnAPaidKeyGoesToNoOtherKey(t *testing.T) {
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
		if keyOf(r) == "sk-a" {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			silentUntilCancelled(r)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		const head = `"id":"chatcmpl-b","object":"chat.completion.chunk","created":1700000000,"model":"gpt-test"`
		io.WriteString(w, `data: {`+head+`,"choices":[{"index":0,"delta":{"role":"assistant","content":"from-b"},"finish_reason":"stop"}]}`+"\n\n")
		io.WriteString(w, "data: [DONE]\n\n")
	}
	base := startCoreAccounts(t, u, map[string]any{"strategy": "fill-first", "timeouts": map[string]any{"idle_ms": 300}}, "sk-a", "sk-b")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp := post(t, ctx, base, clientKey, `{"model":"gpt-test","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusGatewayTimeout || !strings.Contains(string(b), "paid_timeout") || !slices.Equal(usedKeys(u), []string{"sk-a"}) {
		t.Errorf("sk-a sent headers and then nothing: status %d, keys %v, body %.300s; want 504 paid_timeout and nothing sent to sk-b", resp.StatusCode, usedKeys(u), b)
	}
}

func TestIdleAfterTheFirstByteEndsTheStream(t *testing.T) {
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "text/event-stream")
		const head = `"id":"chatcmpl-a","object":"chat.completion.chunk","created":1700000000,"model":"gpt-test"`
		io.WriteString(w, `data: {`+head+`,"choices":[{"index":0,"delta":{"role":"assistant","content":"partial"}}]}`+"\n\n")
		w.(http.Flusher).Flush()
		silentUntilCancelled(r)
	}
	base := startCoreAccounts(t, u, map[string]any{"strategy": "fill-first", "timeouts": map[string]any{"idle_ms": 300}}, "sk-a", "sk-b")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp := post(t, ctx, base, clientKey, `{"model":"gpt-test","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if keys := usedKeys(u); !slices.Equal(keys, []string{"sk-a"}) || !strings.Contains(string(b), "partial") {
		t.Errorf("sk-a went silent after a byte reached the client: keys %v, body %.300s; want sk-a alone, with its partial text", keys, b)
	}
}

func TestNonStreamingSilentUpstreamEndsAtTheHeaderLimit(t *testing.T) {
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
		if keyOf(r) == "sk-a" {
			silentUntilCancelled(r)
			return
		}
		okReply(w)
	}
	base := startCoreAccounts(t, u, map[string]any{"strategy": "fill-first", "timeouts": map[string]any{"header_ms": 300}}, "sk-a", "sk-b")
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	resp := post(t, ctx, base, clientKey, plainBody)
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if took := time.Since(start); resp.StatusCode != http.StatusGatewayTimeout || took > 5*time.Second || !slices.Equal(usedKeys(u), []string{"sk-a"}) {
		t.Errorf("non-streamed request, sk-a silent, header_ms 300: status %d after %v, keys %v, body %.300s; want 504 within a few seconds, and nothing sent to sk-b, another paid key", resp.StatusCode, took.Round(time.Millisecond), usedKeys(u), b)
	}
}

func TestSilentExtensionMovesOnAfterTheHeaderLimit(t *testing.T) {
	t.Parallel()
	served := filepath.Join(t.TempDir(), "served")
	base := startTestextCore(t, map[string]any{"strategy": "fill-first", "timeouts": map[string]any{"header_ms": 300}},
		map[string]any{"id": "a", "credential": planCredential, "settings": map[string]any{"generate_log": served}},
		map[string]any{"id": "b", "credential": planCredential, "settings": map[string]any{"generate_log": served}})
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/chat/completions", strings.NewReader(`{"model":"silent","messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+clientKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("an extension that sends nothing, header_ms 300: no reply after %v (%v), served %v; want the attempt ended near the header limit", time.Since(start).Round(time.Millisecond), err, servedBy(t, served))
	}
	resp.Body.Close()
	if got, took := servedBy(t, served), time.Since(start); !slices.Equal(got, []string{"a", "b"}) || took > 20*time.Second {
		t.Errorf("served %v after %v; want a then b, each ended within the header limit and a few seconds", got, took)
	}
}

func TestSilentExtensionKeepsTheRealStatusWhileAnotherAccountCanBeTried(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		keepalive  int
		second     string
		wantStatus int
		wantText   string
	}{
		{"both silent", 8000, "silent", http.StatusGatewayTimeout, `"extension_timeout"`},
		{"the second answers", 100, "plain", http.StatusOK, `"chat.completion"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			served := filepath.Join(t.TempDir(), "served")
			base := startTestextCore(t, map[string]any{"strategy": "fill-first", "nonstream_keepalive_ms": tc.keepalive, "timeouts": map[string]any{"header_ms": 300}},
				map[string]any{"id": "a", "credential": planCredential, "settings": map[string]any{"generate_log": served}, "models": []any{map[string]any{"name": "silent", "alias": "pick"}}},
				map[string]any{"id": "b", "credential": planCredential, "settings": map[string]any{"generate_log": served}, "models": []any{map[string]any{"name": tc.second, "alias": "pick"}}})
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			resp := post(t, ctx, base, clientKey, `{"model":"pick","messages":[{"role":"user","content":"hi"}]}`)
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != tc.wantStatus || !strings.HasPrefix(string(b), "{") || !strings.Contains(string(b), tc.wantText) {
				t.Errorf("a silent until its first-frame limit (header_ms and 5s), then b (%s): status %d, body %.400q; want %d with nothing sent before it", tc.second, resp.StatusCode, b, tc.wantStatus)
			}
			if got := servedBy(t, served); !slices.Equal(got, []string{"a", "b"}) {
				t.Errorf("served %v, want a then b", got)
			}
			if resp.Header.Get("X-Pluxy-Attempts") != "2" || resp.Header.Get("X-Pluxy-Account") == "" {
				t.Errorf("headers %v, want the routing headers of b, the second attempt", resp.Header)
			}
		})
	}
}

func TestTheDefaultHeaderLimitFollowsWhatCouldTakeTheRequestOver(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		routing  map[string]any
		stream   bool
		own      map[string]any
		accounts []string
		want     []string
	}{
		{"two accounts", nil, false, nil, []string{"a", "b"}, []string{"a:180000", "b:none"}},
		{"two accounts, no keepalive", map[string]any{"nonstream_keepalive_ms": 0}, false, nil, []string{"a", "b"}, []string{"a:180000", "b:none"}},
		{"one account", nil, false, nil, []string{"b"}, []string{"b:none"}},
		{"streamed", nil, true, nil, []string{"a", "b"}, []string{"a:60000", "b:300000"}},
		{"header_ms set", map[string]any{"timeouts": map[string]any{"header_ms": 4000}}, false, nil, []string{"a", "b"}, []string{"a:4000", "b:4000"}},
		{"header_ms set on the first account", nil, false, map[string]any{"header_ms": 5000}, []string{"a", "b"}, []string{"a:5000", "b:none"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			logged := filepath.Join(t.TempDir(), "timeouts")
			routing := map[string]any{"strategy": "fill-first"}
			for k, v := range tc.routing {
				routing[k] = v
			}
			models := map[string]string{"a": "rate-limited", "b": "plain"}
			var accounts []map[string]any
			for _, id := range tc.accounts {
				account := map[string]any{"id": id, "credential": planCredential, "settings": map[string]any{"timeouts_log": logged},
					"models": []any{map[string]any{"name": models[id], "alias": "pick"}}}
				if id == "a" && tc.own != nil {
					account["timeouts"] = tc.own
				}
				accounts = append(accounts, account)
			}
			base := startTestextCore(t, routing, accounts...)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			stream := "false"
			if tc.stream {
				stream = "true"
			}
			resp := post(t, ctx, base, clientKey, `{"model":"pick","stream":`+stream+`,"messages":[{"role":"user","content":"hi"}]}`)
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if got := withoutBodyTime(t, servedBy(t, logged)); resp.StatusCode != http.StatusOK || !slices.Equal(got, tc.want) {
				t.Errorf("header_ms per attempt %v, status %d, body %.300s; want %v and 200", got, resp.StatusCode, b, tc.want)
			}
		})
	}
}

func withoutBodyTime(t *testing.T, limits []string) []string {
	t.Helper()
	out := make([]string, len(limits))
	for i, limit := range limits {
		account, ms, _ := strings.Cut(limit, ":")
		out[i] = limit
		if n, err := strconv.Atoi(ms); err == nil {
			out[i] = fmt.Sprintf("%s:%d", account, n/100*100)
		}
	}
	return out
}
