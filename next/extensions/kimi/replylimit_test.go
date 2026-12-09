package main

import (
	"context"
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

	settings, _ := json.Marshal(map[string]any{"base_url": srv.URL})
	acct := protocol.Account{
		ID:         "kimi-limit",
		Settings:   settings,
		Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-kimi-test"},
	}
	req := llm.Request{
		Model: "kimi-k2",
		Items: []llm.Item{{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "hi"}}}},
	}
	s := ext.CountTokens(context.Background(), acct, req)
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
}
