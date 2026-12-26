package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/quotasource"
	"github.com/stdotwork/pluxy/internal/usage"
)

const (
	quotaTestClientKey = "sk-client-key-for-quota-tests"
	quotaTestQuotaKey  = "pq-quota-key-for-quota-tests"
)

func quotaRequest(h http.Handler, method, path, key, body string, remote bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if remote {
		req.RemoteAddr = "203.0.113.7:4321"
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestQuotaKeyReadsQuotaOnly(t *testing.T) {
	cfg := &Config{ClientKeys: []string{quotaTestClientKey}, QuotaKeys: []string{quotaTestQuotaKey}}
	cfg.prepareClientKeys()
	cfg.prepareQuotaKeys()
	src := fixedSource{&Generation{Config: cfg, Quota: func(bool) quotasource.Reply {
		return quotasource.Reply{Version: 1, Accounts: []quotasource.Account{{ID: "acc_1", Label: "Codex · me", Windows: []quotasource.Window{
			{ID: "primary", Kind: quotasource.KindSession, Label: "5 hours", UsedPercent: 40},
		}}}}
	}}}
	reading := NewHandler(src, nil)
	for _, key := range []string{quotaTestQuotaKey} {
		rec := quotaRequest(reading, http.MethodGet, QuotaPath, key, "", true)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s with %s: %d %s", QuotaPath, key, rec.Code, rec.Body)
		}
		var got quotasource.Reply
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Version != 1 || len(got.Accounts) != 1 {
			t.Errorf("reply %s (%v)", rec.Body, err)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("Cache-Control = %q", cc)
		}
	}
	for _, key := range []string{"", "pq-wrong", "sk-wrong", quotaTestClientKey} {
		if rec := quotaRequest(reading, http.MethodGet, QuotaPath, key, "", false); rec.Code != http.StatusUnauthorized {
			t.Errorf("GET %s with %q: %d, want 401", QuotaPath, key, rec.Code)
		}
	}
	rec := quotaRequest(reading, http.MethodGet, QuotaPath, quotaTestClientKey, "", false)
	if msg := errorMessage(t, rec); !strings.Contains(msg, "quota key") || !strings.Contains(msg, "pluxy key quota add") {
		t.Errorf("a client key on %s was told %q, want it to name the quota key and pluxy key quota add", QuotaPath, msg)
	}
	if got := rec.Header().Get("X-Should-Retry"); got != "false" {
		t.Errorf("a client key on %s: X-Should-Retry = %q, want false", QuotaPath, got)
	}
	rec = quotaRequest(reading, http.MethodGet, QuotaPath, "pq-wrong", "", false)
	if msg := errorMessage(t, rec); msg != "missing or invalid API key" {
		t.Errorf("a wrong key on %s was told %q", QuotaPath, msg)
	}
	rec = quotaRequest(reading, http.MethodPost, QuotaPath, quotaTestQuotaKey, "{}", false)
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Errorf("POST %s: %d %q %s, want 405 with Allow and a JSON body", QuotaPath, rec.Code, rec.Header(), rec.Body)
	}
	if msg := errorMessage(t, rec); msg != QuotaPath+" takes GET, not POST" {
		t.Errorf("POST %s was told %q", QuotaPath, msg)
	}

	h := testHandler(t, cfg, hello)
	for _, c := range []struct{ method, path, body string }{
		{http.MethodPost, "/v1/chat/completions", `{"model":"m","messages":[{"role":"user","content":"hi"}]}`},
		{http.MethodPost, "/v1/messages", `{"model":"m","max_tokens":5,"messages":[{"role":"user","content":"hi"}]}`},
		{http.MethodPost, "/v1/responses", `{"model":"m","input":"hi"}`},
		{http.MethodPost, "/v1beta/models/m:generateContent", `{"contents":[{"parts":[{"text":"hi"}]}]}`},
		{http.MethodPost, "/v1/embeddings", `{"model":"m","input":"hi"}`},
		{http.MethodGet, "/v1/models", ""},
		{http.MethodGet, "/v1beta/models", ""},
	} {
		if rec := quotaRequest(h, c.method, c.path, quotaTestQuotaKey, c.body, false); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s with the quota key: %d, want 401: %s", c.method, c.path, rec.Code, rec.Body)
		}
		if rec := quotaRequest(h, c.method, c.path, quotaTestClientKey, c.body, false); rec.Code == http.StatusUnauthorized {
			t.Errorf("%s %s with the client key: 401", c.method, c.path)
		}
	}
}

func TestQuotaWithoutReadings(t *testing.T) {
	cfg := &Config{ClientKeys: []string{quotaTestClientKey}, QuotaKeys: []string{quotaTestQuotaKey}}
	h := NewHandler(fixedSource{&Generation{Config: cfg}}, nil)
	rec := quotaRequest(h, http.MethodGet, QuotaPath, quotaTestQuotaKey, "", false)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"version":1,"accounts":[]}` {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}

func TestQuotaKeysInConfig(t *testing.T) {
	base := `{"listen":"127.0.0.1:0","client_keys":["` + quotaTestClientKey + `"],"management_key":"m-key-long-enough-1234","quota_keys":%s}`
	for _, tc := range []struct {
		keys, refused, notice string
	}{
		{keys: `["` + quotaTestQuotaKey + `"]`},
		{keys: `["pq-short"]`, notice: "quota_keys entry 1 is shorter"},
		{keys: `["` + quotaTestQuotaKey + `","pq-other-key-0123456789","` + quotaTestQuotaKey + `"]`, notice: "quota_keys entry 1 is listed more than once (entries 1, 3)"},
		{keys: `["m-key-long-enough-1234"]`, notice: "quota_keys entry 1 is the same as management_key"},
		{keys: `["` + quotaTestClientKey + `"]`, refused: "quota_keys entry 1 is also a client key"},
		{keys: `[" "]`, refused: "quota_keys entry 1 is empty"},
		{keys: `[" pq-padded-key-0123456789 "]`, refused: "whitespace"},
	} {
		cfg, err := ParseConfig([]byte(strings.Replace(base, "%s", tc.keys, 1)), "config.json")
		switch {
		case tc.refused != "":
			if err == nil || !strings.Contains(err.Error(), tc.refused) {
				t.Errorf("%s: err = %v, want %q", tc.keys, err, tc.refused)
			}
			continue
		case err != nil:
			t.Errorf("%s: %v", tc.keys, err)
			continue
		}
		joined := strings.Join(cfg.Notices, "\n")
		if tc.notice != "" && !strings.Contains(joined, tc.notice) {
			t.Errorf("%s: notices %q, want %q", tc.keys, cfg.Notices, tc.notice)
		}
		if tc.notice == "" && strings.Contains(joined, "quota_keys") {
			t.Errorf("%s: notices %q", tc.keys, cfg.Notices)
		}
		if cfg.isClientKey(quotaTestQuotaKey) {
			t.Errorf("%s: a quota key passes as a client key", tc.keys)
		}
	}
	cfg, err := ParseConfig([]byte(strings.Replace(base, "%s", `["`+quotaTestQuotaKey+`"],"client_key_labels":{"x":"`+quotaTestQuotaKey+`"}`, 1)), "config.json")
	if err == nil {
		t.Errorf("a label that is a quota key: %+v", cfg.ClientKeyLabels)
	}
}

func quotaCall(h http.Handler, from, key string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, QuotaPath, nil)
	r.RemoteAddr = net.JoinHostPort(from, "1234")
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestQuotaKeysDoNotClearClientKeyLockout(t *testing.T) {
	cfg := &Config{ClientKeys: []string{quotaTestClientKey}, QuotaKeys: []string{quotaTestQuotaKey}}
	h := testHandler(t, cfg, hello)
	const from = "198.51.100.7"
	for round := range 3 {
		for range lockoutFailures - 1 {
			clientCall(h, from, anotherWrongKey())
		}
		if w := quotaCall(h, from, quotaTestQuotaKey); w.Code != http.StatusOK {
			t.Fatalf("round %d: quota key: %d %s", round, w.Code, w.Body)
		}
	}
	if w := clientCall(h, from, quotaTestClientKey); w.Code != http.StatusTooManyRequests {
		t.Errorf("right client key after %d wrong ones broken up by quota reads: %d, want 429", 3*(lockoutFailures-1), w.Code)
	}
	if w := quotaCall(h, from, quotaTestQuotaKey); w.Code != http.StatusOK {
		t.Errorf("quota key while client keys are blocked: %d, want 200", w.Code)
	}
}

func TestStaleQuotaKeyDoesNotBlockClientKeys(t *testing.T) {
	cfg := &Config{ClientKeys: []string{quotaTestClientKey}, QuotaKeys: []string{quotaTestQuotaKey}}
	h := testHandler(t, cfg, hello)
	const from = "198.51.100.9"
	for i := range lockoutFailures {
		if w := quotaCall(h, from, fmt.Sprintf("pq-removed-key-%010d", i)); w.Code != http.StatusUnauthorized {
			t.Fatalf("stale quota key: %d", w.Code)
		}
	}
	if w := quotaCall(h, from, quotaTestQuotaKey); w.Code != http.StatusTooManyRequests {
		t.Errorf("quota reads after %d stale keys: %d, want 429", lockoutFailures, w.Code)
	}
	if w := clientCall(h, from, quotaTestClientKey); w.Code != http.StatusOK {
		t.Errorf("client key from the same address: %d %s, want 200", w.Code, w.Body)
	}
}

func TestClientKeyGuessesOnQuotaRouteCountThere(t *testing.T) {
	var clientKeys []string
	for i := range lockoutFailures {
		clientKeys = append(clientKeys, fmt.Sprintf("%s-%d", quotaTestClientKey, i))
	}
	cfg := &Config{ClientKeys: clientKeys, QuotaKeys: []string{quotaTestQuotaKey}}
	h := testHandler(t, cfg, hello)
	const from = "198.51.100.11"
	for _, key := range clientKeys {
		if w := quotaCall(h, from, key); w.Code != http.StatusUnauthorized {
			t.Fatalf("client key on the quota route: %d, want 401", w.Code)
		}
	}
	if w := quotaCall(h, from, quotaTestQuotaKey); w.Code != http.StatusTooManyRequests {
		t.Errorf("quota key after %d client keys on the quota route: %d, want 429", lockoutFailures, w.Code)
	}
}

func errorMessage(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("reply %q is not an error body: %v", rec.Body, err)
	}
	return body.Error.Message
}

type quotaFeed struct{ current atomic.Pointer[Generation] }

func (f *quotaFeed) Acquire() (*Generation, func()) { return f.current.Load(), func() {} }

func TestQuotaStreamUsageAndRevocation(t *testing.T) {
	store, err := usage.Open(usage.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	cfg := &Config{QuotaKeys: []string{quotaTestQuotaKey}}
	src := new(quotaFeed)
	var calls atomic.Int32
	src.current.Store(&Generation{Config: cfg, Usage: store, Quota: func(details bool) quotasource.Reply {
		calls.Add(1)
		return quotasource.Empty()
	}})
	h := NewHandler(src, nil)
	for range 2 {
		rec := quotaRequest(h, "GET", QuotaPath+"?usage=today", quotaTestQuotaKey, "", false)
		if !strings.Contains(rec.Body.String(), `"enabled":true`) {
			t.Fatal(rec.Body)
		}
	}
	if calls.Load() != 1 {
		t.Fatal("polls did not reuse the snapshot")
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+QuotaPath+"?usage=today", nil)
	req.Header.Set("Authorization", "Bearer "+quotaTestQuotaKey)
	req.Header.Set("Accept", "text/event-stream")
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	scan := bufio.NewScanner(res.Body)
	read := func() *quotasource.Usage {
		t.Helper()
		var reply quotasource.Reply
		if !scan.Scan() || !strings.HasPrefix(scan.Text(), "data: ") || json.Unmarshal([]byte(strings.TrimPrefix(scan.Text(), "data: ")), &reply) != nil || reply.Today == nil || !scan.Scan() || scan.Text() != "" {
			t.Fatalf("bad event: %q %v", scan.Text(), scan.Err())
		}
		return reply.Today
	}
	if got := read(); got.Requests != 0 {
		t.Fatal(got)
	}
	total := int64(42)
	store.Add(usage.Event{Timestamp: time.Now(), Failed: true, Tokens: usage.Tokens{Total: &total}})
	if got := read(); got.Requests != 1 || got.Failed != 1 || got.Tokens != 42 {
		t.Fatal(got)
	}
	src.current.Store(&Generation{Config: &Config{}})
	if scan.Scan() || scan.Err() != nil {
		t.Fatalf("revoked stream: %q %v", scan.Text(), scan.Err())
	}
}
