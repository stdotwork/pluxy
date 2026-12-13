package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/quotasource"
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
	src := fixedSource{&Generation{Config: cfg, Quota: func() quotasource.Reply {
		return quotasource.Reply{Version: 1, Accounts: []quotasource.Account{{ID: "acc_1", Label: "Codex · me", Windows: []quotasource.Window{
			{ID: "primary", Kind: quotasource.KindSession, Label: "5 hours", UsedPercent: 40},
		}}}}
	}}}
	reading := NewHandler(src, nil)
	for _, key := range []string{quotaTestQuotaKey, quotaTestClientKey} {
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
	for _, key := range []string{"", "pq-wrong", "sk-wrong"} {
		if rec := quotaRequest(reading, http.MethodGet, QuotaPath, key, "", false); rec.Code != http.StatusUnauthorized {
			t.Errorf("GET %s with %q: %d, want 401", QuotaPath, key, rec.Code)
		}
	}
	if rec := quotaRequest(reading, http.MethodPost, QuotaPath, quotaTestQuotaKey, "{}", false); rec.Code == http.StatusOK {
		t.Errorf("POST %s: %d", QuotaPath, rec.Code)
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
		if cfg.isClientKey(strings.Trim(tc.keys, `[]"`)) {
			t.Errorf("%s: a quota key passes as a client key", tc.keys)
		}
	}
	cfg, err := ParseConfig([]byte(strings.Replace(base, "%s", `["`+quotaTestQuotaKey+`"],"client_key_labels":{"x":"`+quotaTestQuotaKey+`"}`, 1)), "config.json")
	if err == nil {
		t.Errorf("a label that is a quota key: %+v", cfg.ClientKeyLabels)
	}
}
