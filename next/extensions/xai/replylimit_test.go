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

	settings, _ := json.Marshal(map[string]any{"base_url": srv.URL + "/v1"})
	acct := protocol.Account{
		ID:         "xai-limit",
		Settings:   settings,
		Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "xai-test"},
	}

	cases := []struct {
		name   string
		model  string
		format string
		body   string
	}{
		{"compact", "grok-4.6", llm.FormatOpenAIResponsesCompact, `{"model":"grok-4.6","input":[{"role":"user","content":"hi"}]}`},
		{"videos", "grok-imagine-video", llm.FormatXAIVideosGenerations, `{"model":"grok-imagine-video","prompt":"a lake"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := llm.Request{
				Model:  tc.model,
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

func TestLoginErrorReplyOverItsLimitKeepsItsStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, strings.Repeat("<p>challenge</p>", 1<<17))
	}))
	defer srv.Close()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL, nil)
	status, body, _, err := do(t.Context(), req)
	if err != nil || status != http.StatusForbidden || len(body) != 1<<20 {
		t.Fatalf("do = %d, %d bytes, %v; want 403 with the first MiB", status, len(body), err)
	}
}
