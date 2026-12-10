package main

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestSetField(t *testing.T) {
	t.Run("adds new key and preserves existing keys", func(t *testing.T) {
		out, err := setField([]byte(`{"model":"claude-test","stream":true}`), "max_tokens", 2048)
		if err != nil {
			t.Fatal(err)
		}
		if !jsonEqual(out, json.RawMessage(`{"model":"claude-test","stream":true,"max_tokens":2048}`)) {
			t.Errorf("out = %s", out)
		}
	})

	t.Run("overwrites existing key", func(t *testing.T) {
		out, err := setField([]byte(`{"model":"claude-test","max_tokens":10}`), "max_tokens", 500)
		if err != nil {
			t.Fatal(err)
		}
		if !jsonEqual(out, json.RawMessage(`{"model":"claude-test","max_tokens":500}`)) {
			t.Errorf("out = %s", out)
		}
	})

	t.Run("rejects malformed json body", func(t *testing.T) {
		if _, err := setField([]byte(`{not-json`), "max_tokens", 10); err == nil {
			t.Error("want error for malformed JSON body")
		}
	})

	t.Run("rejects unmarshalable value", func(t *testing.T) {
		if _, err := setField([]byte(`{"model":"claude-test"}`), "bad", math.NaN()); err == nil {
			t.Error("want error for unmarshalable value")
		}
	})
}

func TestRefuseDrops(t *testing.T) {
	t.Run("reject policy returns unsupported error naming dropped paths", func(t *testing.T) {
		req := llm.Request{DropPolicy: llm.DropReject}
		tr := &llm.Translation{
			Losses: []llm.Loss{
				{Kind: llm.LossApproximated, Path: "reasoning"},
				{Kind: llm.LossDropped, Path: "response_format"},
				{Kind: llm.LossDropped, Path: "tools[1]"},
			},
		}
		e := llmError(t, refuseDrops(req, tr))
		if e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential || !e.Retryable {
			t.Errorf("error = %+v, want unsupported, credential scope, retryable", e)
		}
		want := []string{"response_format", "tools[1]"}
		if !slices.Equal(e.Dropped, want) {
			t.Errorf("Dropped = %v, want %v", e.Dropped, want)
		}
		for _, p := range want {
			if !strings.Contains(e.Message, p) {
				t.Errorf("Message %q does not name %q", e.Message, p)
			}
		}
	})

	t.Run("reject policy allows non-dropped losses", func(t *testing.T) {
		req := llm.Request{DropPolicy: llm.DropReject}
		tr := &llm.Translation{
			Losses: []llm.Loss{{Kind: llm.LossApproximated, Path: "reasoning"}},
		}
		if err := refuseDrops(req, tr); err != nil {
			t.Errorf("got %v, want nil", err)
		}
	})

	t.Run("default policy allows dropped losses", func(t *testing.T) {
		req := llm.Request{}
		tr := &llm.Translation{
			Losses: []llm.Loss{{Kind: llm.LossDropped, Path: "response_format"}},
		}
		if err := refuseDrops(req, tr); err != nil {
			t.Errorf("got %v, want nil", err)
		}
	})
}
