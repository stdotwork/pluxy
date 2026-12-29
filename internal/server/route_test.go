package server

import (
	"net/http/httptest"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestTenantFollowsTheClientKey(t *testing.T) {
	bearer := httptest.NewRequest("POST", "/v1/messages", nil)
	bearer.Header.Set("Authorization", "Bearer key-a")
	apiKey := httptest.NewRequest("POST", "/v1/messages", nil)
	apiKey.Header.Set("X-Api-Key", "key-a")
	other := httptest.NewRequest("POST", "/v1/messages", nil)
	other.Header.Set("X-Api-Key", "key-b")
	none := httptest.NewRequest("POST", "/v1/messages", nil)

	if tenant(apiKey) == "" || tenant(apiKey) != tenant(bearer) {
		t.Errorf("x-api-key tenant %q, bearer tenant %q; want the same, not empty", tenant(apiKey), tenant(bearer))
	}
	if tenant(other) == tenant(apiKey) {
		t.Errorf("keys key-a and key-b share tenant %q", tenant(other))
	}
	if tenant(none) != "" {
		t.Errorf("no key gave tenant %q, want empty", tenant(none))
	}

	goog := httptest.NewRequest("POST", "/v1beta/models/m:generateContent", nil)
	goog.Header.Set("X-Goog-Api-Key", "key-a")
	query := httptest.NewRequest("POST", "/v1beta/models/m:generateContent?key=key-a", nil)
	if tenant(goog) != tenant(bearer) || tenant(query) != tenant(bearer) {
		t.Errorf("x-goog-api-key tenant %q, ?key= tenant %q, bearer tenant %q; want all the same", tenant(goog), tenant(query), tenant(bearer))
	}
}

func TestSessionKeyReadsPromptCacheKey(t *testing.T) {
	for body, want := range map[string]string{
		"{\"model\":\"m\",\"prompt_cache_key\":\"k1\",\"messages\":[]}":        "k1",
		"{\"messages\":[{\"content\":\"x\"}], \"prompt_cache_key\" : \"k2\" }": "k2",
		"{\"PROMPT_Cache_Key\":\"k3\"}":                                        "k3",
		"{\"prompt_cache_key\":\"a\",\"PROMPT_CACHE_KEY\":\"b\"}":              "b",
		"{\"prompt_cache_key\":\"a\",\"prompt_cache_key\":null}":               "a",
		"{\"prompt_\\u0063ache_key\":\"esc\\u00e9\\n\"}":                       "escé",
		"{\"prompt_cache_key\":\"a\",\"prompt_cache_key\":5}":                  "a",
		"{\"prompt_cache_key\":\"\"}":                                          "",
		"{\"metadata\":{\"prompt_cache_key\":\"nested\"}}":                     "",
		"{\"prompt_cache_key\":\"k\",\"model\":}":                              "",
		"[\"prompt_cache_key\",\"k\"]":                                         "",
		"null":                                                                 "",
		"{\"prompt_cache_key\":\"bad \xff utf-8\"}":                            "bad � utf-8",
		"{\"prompt_cache_key\":\"\\ud83d\\ude00\"}":                            "😀",
	} {
		r := httptest.NewRequest("POST", "/v1/messages", nil)
		got, parent := sessionKey(r, []byte(body))
		if got != want || parent != nil {
			t.Errorf("sessionKey(%s) = (%q, %v), want (%q, nil)", body, got, parent != nil, want)
		}
	}
	r := httptest.NewRequest("POST", "/v1/messages", nil)
	r.Header.Set("Session-Id", "s1")
	if got, parent := sessionKey(r, []byte("{\"prompt_cache_key\":\"k\"}")); got != "s1" || parent != nil {
		t.Errorf("a session header gave (%q, %v), want (\"s1\", nil)", got, parent != nil)
	}
}

func TestRouteRequestParent(t *testing.T) {
	body := []byte(`{"metadata":{"user_id":"{\"session_id\":\"new-sess\",\"parent_session_id\":\"old-sess\"}"}}`)

	t.Run("claude code header reads parent lazily", func(t *testing.T) {
		orig := scanBodySession
		t.Cleanup(func() { scanBodySession = orig })
		scans := 0
		scanBodySession = func(b []byte) (string, string) {
			scans++
			return orig(b)
		}

		r := httptest.NewRequest("POST", "/v1/messages", nil)
		r.Header.Set("X-Claude-Code-Session-Id", "new-sess")
		rr := new(Generation).routeRequest(r, llm.Request{Model: "m"}, body, nil)
		if rr.Session != "new-sess" {
			t.Fatalf("Session = %q, want new-sess", rr.Session)
		}
		if rr.Parent == nil {
			t.Fatal("Parent = nil, want non-nil closure")
		}
		if scans != 0 {
			t.Fatalf("bodySession called %d times before Parent(), want 0", scans)
		}
		if got := rr.Parent(); got != "old-sess" {
			t.Errorf("Parent() = %q, want old-sess", got)
		}
		if scans != 1 {
			t.Errorf("bodySession called %d times after Parent(), want 1", scans)
		}
	})

	t.Run("codex header skips parent", func(t *testing.T) {
		r := httptest.NewRequest("POST", "/v1/responses", nil)
		r.Header.Set("Session-Id", "codex-thread")
		rr := new(Generation).routeRequest(r, llm.Request{Model: "m"}, body, nil)
		if rr.Session != "codex-thread" {
			t.Fatalf("Session = %q, want codex-thread", rr.Session)
		}
		if rr.Parent != nil {
			t.Errorf("Parent != nil, want nil")
		}
	})

	t.Run("body-only claude metadata provides parent", func(t *testing.T) {
		r := httptest.NewRequest("POST", "/v1/messages", nil)
		rr := new(Generation).routeRequest(r, llm.Request{Model: "m"}, body, nil)
		if rr.Session != "new-sess" {
			t.Fatalf("Session = %q, want new-sess", rr.Session)
		}
		if rr.Parent == nil {
			t.Fatal("Parent = nil, want non-nil closure")
		}
		if got := rr.Parent(); got != "old-sess" {
			t.Errorf("Parent() = %q, want old-sess", got)
		}
	})
}
