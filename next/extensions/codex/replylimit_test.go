package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/conformance"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestReplyLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", strconv.FormatInt(llm.MaxNonStreamedReplyBytes+1, 10))
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{}`)
	}))
	defer srv.Close()

	ext, err := host.Start(conformance.BuildExtension(t, "pluxy-extension.json", "."), host.Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)

	settings, _ := json.Marshal(map[string]any{"base_url": srv.URL + "/v1", "alpha_search": true})
	acct := protocol.Account{
		ID:         "codex-limit",
		Settings:   settings,
		Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"},
	}

	cases := []struct {
		name   string
		format string
		body   string
	}{
		{"compact", llm.FormatOpenAIResponsesCompact, `{"model":"gpt-5.4","input":[{"role":"user","content":"hi"}]}`},
		{"inputTokens", llm.FormatOpenAIResponsesInputTokens, `{"model":"gpt-5.4","input":"hi"}`},
		{"alphaSearch", llm.FormatCodexAlphaSearch, `{"query":"test"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := llm.Request{
				Model:  "gpt-5.4",
				Native: &llm.Native{Format: tc.format, Body: json.RawMessage(tc.body)},
			}
			s := ext.Endpoint(t.Context(), acct, req)
			defer s.Close()
			var evs []llm.Event
			for {
				ev := s.Next()
				evs = append(evs, ev)
				if ev.Terminal() {
					break
				}
			}
			if len(evs) != 1 || evs[0].Type != llm.EventError || evs[0].Error == nil {
				t.Fatalf("events = %+v, want one error", evs)
			}
			if e := evs[0].Error; e.Code != llm.CodeUpstream || e.Scope != llm.ScopeRequest || !strings.Contains(e.Message, "larger than 128 MiB") {
				t.Fatalf("error = %+v, want *llm.Error naming larger than 128 MiB", e)
			}
		})
	}
}
