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

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestReplyLimit(t *testing.T) {
	t.Run("compact", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Length", strconv.FormatInt(llm.MaxNonStreamedReplyBytes+1, 10))
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{}`)
		}))
		defer srv.Close()

		settings, _ := json.Marshal(map[string]any{"base_url": srv.URL})
		acct := protocol.Account{
			ID:         "claude-limit",
			Settings:   settings,
			Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-ant-api-test"},
		}
		ext := startExtension(t)
		evs := events(t, ext.Endpoint(context.Background(), acct, compactRequest(compactBody)))
		if len(evs) != 1 || evs[0].Type != llm.EventError || evs[0].Error == nil {
			t.Fatalf("events = %+v, want one error", evs)
		}
		if e := evs[0].Error; e.Code != llm.CodeUpstream || e.Scope != llm.ScopeRequest || !strings.Contains(e.Message, "larger than 128 MiB") {
			t.Fatalf("error = %+v, want *llm.Error naming larger than 128 MiB", e)
		}
	})

	t.Run("countTokens", func(t *testing.T) {
		old := client.Transport
		client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: llm.MaxNonStreamedReplyBytes + 1,
				Header: http.Header{
					"Content-Type":   {"application/json"},
					"Content-Length": {strconv.FormatInt(llm.MaxNonStreamedReplyBytes+1, 10)},
				},
				Body:    io.NopCloser(strings.NewReader(`{"input_tokens":1}`)),
				Request: r,
			}, nil
		})
		t.Cleanup(func() { client.Transport = old })

		err := countTokens(context.Background(), countCall(nil), nil)
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeUpstream || e.Scope != llm.ScopeRequest || !strings.Contains(e.Message, "larger than 128 MiB") {
			t.Fatalf("err = %+v, want *llm.Error naming larger than 128 MiB", err)
		}
	})
}
