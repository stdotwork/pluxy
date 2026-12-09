package main

import (
	"context"
	"encoding/json"
	"errors"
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
	"github.com/stdotwork/pluxy/next/sdk"
)

func TestReplyLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", strconv.FormatInt(llm.MaxNonStreamedReplyBytes+1, 10))
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{}`)
	}))
	defer srv.Close()

	settingsFor := func(wire string) json.RawMessage {
		raw, _ := json.Marshal(map[string]any{"base_url": srv.URL + "/v1", "wire_api": wire})
		return raw
	}
	checkErr := func(t *testing.T, err error) {
		t.Helper()
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeUpstream || e.Scope != llm.ScopeRequest || !strings.Contains(e.Message, "larger than 128 MiB") {
			t.Fatalf("err = %+v, want *llm.Error naming larger than 128 MiB", err)
		}
	}

	cases := []struct {
		name string
		run  func(t *testing.T)
	}{
		{
			name: "compactResponses",
			run: func(t *testing.T) {
				call := compactCall(settingsFor(wireResponses), "sk-test", "gpt-4.1", compactSampleBody)
				var rec compactRecorder
				checkErr(t, compactTo(context.Background(), call, &rec))
			},
		},
		{
			name: "compactChat",
			run: func(t *testing.T) {
				call := compactCall(settingsFor(wireChat), "sk-test", "gpt-4.1", compactSampleBody)
				var rec compactRecorder
				checkErr(t, compactTo(context.Background(), call, &rec))
			},
		},
		{
			name: "geminiEmbeddings",
			run: func(t *testing.T) {
				call := sdk.Call{
					Account: protocol.Account{
						ID:         "oaic-limit",
						Settings:   settingsFor(wireChat),
						Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"},
					},
					Request: llm.Request{
						Model:  "text-embedding-3-small",
						Native: &llm.Native{Format: llm.FormatGeminiEmbedContent, Body: json.RawMessage(`{"content":{"parts":[{"text":"hello"}]}}`)},
					},
				}
				var rec compactRecorder
				checkErr(t, geminiEmbeddingsTo(context.Background(), call, &rec, llm.FormatGeminiEmbedContent))
			},
		},
		{
			name: "inputTokens",
			run: func(t *testing.T) {
				call := compactCall(settingsFor(wireResponses), "sk-test", "gpt-4.1", `{"model":"gpt-4.1","input":"hello"}`)
				call.Request.Native.Format = llm.FormatOpenAIResponsesInputTokens
				var rec compactRecorder
				checkErr(t, inputTokens(context.Background(), call, &rec))
			},
		},
		{
			name: "countTokens",
			run: func(t *testing.T) {
				ext, err := host.Start(conformance.BuildExtension(t, "pluxy-extension.json", "."), host.Options{Log: io.Discard})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(ext.Stop)

				acct := protocol.Account{
					ID:         "oaic-limit",
					Settings:   settingsFor(wireMessages),
					Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"},
				}
				req := llm.Request{
					Model: "claude-sonnet-4-6",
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
				checkErr(t, evs[0].Error)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, tc.run)
	}
}

func TestModelListOverItsLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"id":"`+strings.Repeat("m", modelsMaxBody)+`"}]}`)
	}))
	defer srv.Close()
	settings, _ := json.Marshal(map[string]any{"base_url": srv.URL + "/v1", "wire_api": wireChat})
	_, err := listModels(context.Background(), sdk.ModelsCall{Account: protocol.Account{
		ID: "oaic-limit", Settings: settings, Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"},
	}})
	var e *llm.Error
	if !errors.As(err, &e) || e.Code != llm.CodeUpstream || e.Scope != llm.ScopeEndpoint || e.Message != "the upstream model list is larger than 8 MiB" {
		t.Fatalf("err = %+v, want the model list's own limit", err)
	}
}
