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

	settings, _ := json.Marshal(map[string]any{"base_url": srv.URL})
	acct := protocol.Account{
		ID:         "antigravity-limit",
		Settings:   settings,
		Credential: signedIn("access-token", "refresh-token"),
	}

	t.Run("countTokens", func(t *testing.T) {
		call := sdk.Call{
			Account: acct,
			Request: llm.Request{
				Model: "gemini-3.8-flash-high",
				Items: []llm.Item{{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "count me"}}}},
			},
		}
		var sink countedSink
		err := countTokensTo(context.Background(), call, &sink)
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeUpstream || e.Scope != llm.ScopeRequest || !strings.Contains(e.Message, "larger than 128 MiB") {
			t.Fatalf("err = %+v, want *llm.Error naming larger than 128 MiB", err)
		}
	})

	t.Run("images", func(t *testing.T) {
		ext, err := host.Start(conformance.BuildExtension(t, "pluxy-extension.json", "."), host.Options{Log: io.Discard})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(ext.Stop)

		evs := imageEvents(t, ext, acct, "gemini-3.1-flash-image", llm.FormatOpenAIImagesGenerations,
			`{"model":"gemini-3.1-flash-image","prompt":"draw a cat"}`)
		if len(evs) != 1 || evs[0].Type != llm.EventError || evs[0].Error == nil {
			t.Fatalf("events = %+v, want one error", evs)
		}
		if e := evs[0].Error; e.Code != llm.CodeUpstream || e.Scope != llm.ScopeRequest || !strings.Contains(e.Message, "larger than 128 MiB") {
			t.Fatalf("error = %+v, want *llm.Error naming larger than 128 MiB", e)
		}
	})
}
