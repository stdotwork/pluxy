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

	settings, _ := json.Marshal(map[string]any{"base_url": srv.URL, "interactions": true})
	acct := protocol.Account{
		ID:         "gemini-limit",
		Settings:   settings,
		Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "test-api-key"},
	}

	restBody, _ := json.Marshal(llm.GeminiREST{Method: http.MethodGet, Version: "v1beta", Path: "files/abc"})

	cases := []struct {
		name  string
		count bool
		req   llm.Request
	}{
		{
			name: "audioSpeech",
			req: llm.Request{
				Model:  "gemini-2.5-flash-preview-tts",
				Native: &llm.Native{Format: llm.FormatOpenAIAudioSpeech, Body: json.RawMessage(`{"model":"gemini-2.5-flash-preview-tts","input":"hello","voice":"alloy","response_format":"pcm"}`)},
			},
		},
		{
			name: "compact",
			req: llm.Request{
				Model:  "gemini-2.5-pro",
				Native: &llm.Native{Format: llm.FormatOpenAIResponsesCompact, Body: json.RawMessage(compactSampleBody)},
			},
		},
		{
			name:  "countTokens",
			count: true,
			req: llm.Request{
				Model: "gemini-2.5-pro",
				Items: []llm.Item{{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "hi"}}}},
			},
		},
		{
			name: "embeddings",
			req: llm.Request{
				Model:  "gemini-embedding-001",
				Native: &llm.Native{Format: llm.FormatOpenAIEmbeddings, Body: json.RawMessage(`{"model":"gemini-embedding-001","input":"hello"}`)},
			},
		},
		{
			name: "geminiEmbedContent",
			req: llm.Request{
				Model:  "gemini-embedding-001",
				Native: &llm.Native{Format: llm.FormatGeminiEmbedContent, Body: json.RawMessage(`{"content":{"parts":[{"text":"hello"}]}}`)},
			},
		},
		{
			name: "images",
			req: llm.Request{
				Model:  "gemini-3.1-flash-image",
				Native: &llm.Native{Format: llm.FormatOpenAIImagesGenerations, Body: json.RawMessage(`{"model":"gemini-3.1-flash-image","prompt":"draw a cat"}`)},
			},
		},
		{
			name: "interactions",
			req: llm.Request{
				Model:  "gemini-2.5-pro",
				Native: &llm.Native{Format: llm.FormatGeminiInteractions, Body: json.RawMessage(`{"model":"gemini-2.5-pro","input":"hi"}`)},
			},
		},
		{
			name: "rest",
			req: llm.Request{
				Native: &llm.Native{Format: llm.FormatGeminiREST, Body: restBody},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var s *host.Stream
			if tc.count {
				s = ext.CountTokens(context.Background(), acct, tc.req)
			} else {
				s = ext.Endpoint(context.Background(), acct, tc.req)
			}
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
