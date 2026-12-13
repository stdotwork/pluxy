package server

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSessionKey(t *testing.T) {
	longID := strings.Repeat("a", 300)
	longSum := sha256.Sum256([]byte(longID))
	longHash := "sha256:" + hex.EncodeToString(longSum[:16])

	longParent := strings.Repeat("b", 300)
	longParentSum := sha256.Sum256([]byte(longParent))
	longParentHash := "sha256:" + hex.EncodeToString(longParentSum[:16])

	exact256 := strings.Repeat("x", 256)

	tests := []struct {
		name       string
		headers    map[string]string
		body       string
		wantSess   string
		wantParent string
	}{
		{
			name:     "claude code header and json metadata",
			headers:  map[string]string{"X-Claude-Code-Session-Id": "0b6f1111-2222-3333-4444-555566667777"},
			body:     `{"model":"claude-sonnet-4-6","metadata":{"user_id":"{\"device_id\":\"d\",\"account_uuid\":\"a\",\"session_id\":\"0b6f1111-2222-3333-4444-555566667777\"}"}}`,
			wantSess: "0b6f1111-2222-3333-4444-555566667777",
		},
		{
			name:     "claude code body only json metadata",
			body:     `{"model":"claude-sonnet-4-6","metadata":{"user_id":"{\"device_id\":\"d\",\"account_uuid\":\"a\",\"session_id\":\"0b6f1111-2222-3333-4444-555566667777\"}"}}`,
			wantSess: "0b6f1111-2222-3333-4444-555566667777",
		},
		{
			name:     "claude code legacy metadata user_id",
			body:     `{"metadata":{"user_id":"user_deadbeef01234567_account_11111111-2222-3333-4444-555555555555_session_0b6f1111-2222-3333-4444-555566667777"}}`,
			wantSess: "0b6f1111-2222-3333-4444-555566667777",
		},
		{
			name:       "claude code clear with header and parent_session_id",
			headers:    map[string]string{"X-Claude-Code-Session-Id": "0b6f1111-2222-3333-4444-555566667777"},
			body:       `{"metadata":{"user_id":"{\"device_id\":\"d\",\"account_uuid\":\"a\",\"session_id\":\"0b6f1111-2222-3333-4444-555566667777\",\"parent_session_id\":\"7c1e0000-1111-2222-3333-444444444444\"}"}}`,
			wantSess:   "0b6f1111-2222-3333-4444-555566667777",
			wantParent: "7c1e0000-1111-2222-3333-444444444444",
		},
		{
			name:     "another tool's session header leaves the body unread",
			headers:  map[string]string{"Session-Id": "codex-thread"},
			body:     `{"metadata":{"user_id":"{\"session_id\":\"new-sess\",\"parent_session_id\":\"old-sess\"}"}}`,
			wantSess: "codex-thread",
		},
		{
			name:       "claude code clear body only with parent_session_id",
			body:       `{"metadata":{"user_id":"{\"session_id\":\"new-sess\",\"parent_session_id\":\"old-sess\"}"}}`,
			wantSess:   "new-sess",
			wantParent: "old-sess",
		},
		{
			name:     "claude code parent equal to session omitted",
			body:     `{"metadata":{"user_id":"{\"session_id\":\"same-sess\",\"parent_session_id\":\"same-sess\"}"}}`,
			wantSess: "same-sess",
		},
		{
			name: "claude code parent without session omitted",
			body: `{"metadata":{"user_id":"{\"parent_session_id\":\"orphan-parent\"}"}}`,
		},
		{
			name:     "codex header and prompt_cache_key",
			headers:  map[string]string{"session-id": "codex-thread-1"},
			body:     `{"model":"gpt-5.4","prompt_cache_key":"codex-thread-1"}`,
			wantSess: "codex-thread-1",
		},
		{
			name:     "codex thread-id without session-id",
			headers:  map[string]string{"thread-id": "codex-thread-2"},
			wantSess: "codex-thread-2",
		},
		{
			name:     "codex session-id beats thread-id",
			headers:  map[string]string{"thread-id": "codex-thread-3", "session-id": "codex-session-3"},
			wantSess: "codex-session-3",
		},
		{
			name:     "xai conversation header",
			headers:  map[string]string{"x-grok-conv-id": "grok-conv-1"},
			body:     `{"model":"grok-4"}`,
			wantSess: "grok-conv-1",
		},
		{
			name:     "codex body only prompt_cache_key",
			body:     `{"model":"gpt-5.4","prompt_cache_key":"codex-thread-1"}`,
			wantSess: "codex-thread-1",
		},
		{
			name: "opencode x-session-affinity beats x-opencode-session-id",
			headers: map[string]string{
				"x-session-affinity":    "opencode-root-1",
				"x-opencode-session-id": "opencode-child-2",
			},
			wantSess: "opencode-root-1",
		},
		{
			name:    "opencode x-opencode-session-id alone ignored",
			headers: map[string]string{"x-opencode-session-id": "opencode-child-2"},
		},
		{
			name:     "pi lowercase session_id header with underscore",
			headers:  map[string]string{"session_id": "pi-chat-1"},
			wantSess: "pi-chat-1",
		},
		{
			name: "kilo child session names its parent",
			headers: map[string]string{
				"x-session-affinity":  "ses_child",
				"X-Session-Id":        "ses_child",
				"x-parent-session-id": "ses_parent",
			},
			wantSess:   "ses_child",
			wantParent: "ses_parent",
		},
		{
			name:     "parent header equal to session omitted",
			headers:  map[string]string{"x-session-affinity": "ses_same", "x-parent-session-id": "ses_same"},
			wantSess: "ses_same",
		},
		{
			name:    "parent header without a session ignored",
			headers: map[string]string{"x-parent-session-id": "ses_parent"},
		},
		{
			name:       "parent header beats claude metadata parent",
			body:       `{"metadata":{"user_id":"{\"session_id\":\"new-sess\",\"parent_session_id\":\"old-sess\"}"}}`,
			headers:    map[string]string{"x-parent-session-id": "hdr-parent"},
			wantSess:   "new-sess",
			wantParent: "hdr-parent",
		},
		{
			name:     "x-session-id header",
			headers:  map[string]string{"x-session-id": "hdr-x-session"},
			wantSess: "hdr-x-session",
		},
		{
			name:     "body session_id",
			body:     `{"session_id":"body-snake"}`,
			wantSess: "body-snake",
		},
		{
			name:     "body sessionId",
			body:     `{"sessionId":"body-camel"}`,
			wantSess: "body-camel",
		},
		{
			name:     "body conversation string",
			body:     `{"conversation":"conv-str-1"}`,
			wantSess: "conv-str-1",
		},
		{
			name:     "body conversation object",
			body:     `{"conversation":{"id":"conv-obj-1"}}`,
			wantSess: "conv-obj-1",
		},
		{
			name:     "body conversation_id",
			body:     `{"conversation_id":"conv-id-1"}`,
			wantSess: "conv-id-1",
		},
		{
			name:     "header beats body",
			headers:  map[string]string{"X-Session-Affinity": "hdr-aff"},
			body:     `{"prompt_cache_key":"body-pck"}`,
			wantSess: "hdr-aff",
		},
		{
			name: "header priority order",
			headers: map[string]string{
				"X-Session-Affinity":       "h5",
				"X-Session-Id":             "h4",
				"session_id":               "h3",
				"Session-Id":               "h2",
				"X-Claude-Code-Session-Id": "h1",
			},
			wantSess: "h1",
		},
		{
			name:     "prompt_cache_key beats session_id regardless of order",
			body:     `{"session_id":"s1","prompt_cache_key":"pck1"}`,
			wantSess: "pck1",
		},
		{
			name:     "metadata beats session_id regardless of order",
			body:     `{"conversation_id":"c1","sessionId":"sc1","session_id":"s1","metadata":{"user_id":"{\"session_id\":\"m1\"}"}}`,
			wantSess: "m1",
		},
		{
			name:     "session_id beats sessionId regardless of order",
			body:     `{"sessionId":"sc1","session_id":"s1"}`,
			wantSess: "s1",
		},
		{
			name:     "sessionId beats conversation regardless of order",
			body:     `{"conversation":"c1","sessionId":"sc1"}`,
			wantSess: "sc1",
		},
		{
			name:     "conversation beats conversation_id regardless of order",
			body:     `{"conversation_id":"cid1","conversation":{"id":"cobj1"}}`,
			wantSess: "cobj1",
		},
		{
			name: "plain metadata user_id ignored",
			body: `{"metadata":{"user_id":"user-42"}}`,
		},
		{
			name: "legacy metadata user_id non-hex suffix ignored",
			body: `{"metadata":{"user_id":"user_abc_account_def_session_not-hex-xyz"}}`,
		},
		{
			name: "legacy metadata user_id empty suffix ignored",
			body: `{"metadata":{"user_id":"user_abc_account_def_session_"}}`,
		},
		{
			name: "legacy metadata user_id without user_ prefix ignored",
			body: `{"metadata":{"user_id":"other_abc_account_def_session_0b6f1111"}}`,
		},
		{
			name: "legacy metadata user_id without _account_ before _session_ ignored",
			body: `{"metadata":{"user_id":"user_abc_session_0b6f1111"}}`,
		},
		{
			name:     "control char in header skipped to next header",
			headers:  map[string]string{"X-Claude-Code-Session-Id": "bad\x07id", "Session-Id": "good-id"},
			wantSess: "good-id",
		},
		{
			name:     "del char in header skipped to body",
			headers:  map[string]string{"Session-Id": "bad\x7fid"},
			body:     `{"session_id":"fallback-body"}`,
			wantSess: "fallback-body",
		},
		{
			name:     "control char in body field skipped to next body field",
			body:     `{"prompt_cache_key":"bad\nid","session_id":"good-snake"}`,
			wantSess: "good-snake",
		},
		{
			name:     "300-byte id hashed",
			headers:  map[string]string{"Session-Id": "  " + longID + "  "},
			wantSess: longHash,
		},
		{
			name:       "300-byte session and parent hashed",
			body:       `{"metadata":{"user_id":"{\"session_id\":\"` + longID + `\",\"parent_session_id\":\"` + longParent + `\"}"}}`,
			wantSess:   longHash,
			wantParent: longParentHash,
		},
		{
			name:     "256-byte id kept verbatim",
			headers:  map[string]string{"Session-Id": exact256},
			wantSess: exact256,
		},
		{
			name:     "wrong-typed members ignored",
			body:     `{"prompt_cache_key":123,"metadata":["bad"],"session_id":true,"sessionId":{"nested":1},"conversation":{"id":42},"conversation_id":"valid-cid"}`,
			wantSess: "valid-cid",
		},
		{
			name:     "member name needing repair does not block other fields",
			body:     "{\"bad\xffkey\":1,\"session_id\":\"repaired-ok\"}",
			wantSess: "repaired-ok",
		},
		{
			name: "no id at all",
			body: `{"model":"gpt-5.4","messages":[]}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/v1/responses", nil)
			for k, v := range tc.headers {
				r.Header.Set(k, v)
			}
			gotSess, parentFn := sessionKey(r, []byte(tc.body))
			gotParent := ""
			if parentFn != nil {
				gotParent = parentFn()
			}
			if gotSess != tc.wantSess || gotParent != tc.wantParent {
				t.Errorf("sessionKey() = (%q, %q), want (%q, %q)", gotSess, gotParent, tc.wantSess, tc.wantParent)
			}
		})
	}
}
