package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/antigravity/agtest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func sentGeneration(t *testing.T, raw []byte) (maxOut, budget int, hasBudget bool) {
	t.Helper()
	var env struct {
		Request struct {
			GenerationConfig struct {
				MaxOutputTokens int `json:"maxOutputTokens"`
				ThinkingConfig  *struct {
					ThinkingBudget *int `json:"thinkingBudget"`
				} `json:"thinkingConfig"`
			} `json:"generationConfig"`
		} `json:"request"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	g := env.Request.GenerationConfig
	if g.ThinkingConfig != nil && g.ThinkingConfig.ThinkingBudget != nil {
		return g.MaxOutputTokens, *g.ThinkingConfig.ThinkingBudget, true
	}
	return g.MaxOutputTokens, 0, false
}

func TestClaudeOutputIsCappedAtThePulledLimit(t *testing.T) {
	clock := time.Now()
	useModelsClock(t, &clock)
	srv := agtest.New(t)
	srv.ModelsReply = strings.Replace(agtest.RecordedModels, `"maxTokens": 1000000, "maxOutputTokens": 128000`, `"maxTokens": 1000000, "maxOutputTokens": 96000`, 1)
	access, refresh := srv.Grant()
	account := protocol.Account{ID: "cap", Settings: srv.Settings(), Credential: signedIn(access, refresh)}
	if _, err := listModels(context.Background(), sdk.ModelsCall{Account: account}); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		model, body       string
		wantMax           int
		wantBudget        int
		wantBudgetPresent bool
		wantLoss          bool
	}{
		{"claude-opus-4-6-thinking", `{"generationConfig":{"maxOutputTokens":100000}}`, 64000, 0, false, true},
		{"claude-opus-4-6-thinking", `{"generationConfig":{"maxOutputTokens":100000,"thinkingConfig":{"thinkingBudget":80000,"includeThoughts":true}}}`, 64000, 63999, true, true},
		{"claude-opus-4-6-thinking", `{"generationConfig":{"maxOutputTokens":32000,"thinkingConfig":{"thinkingBudget":16000}}}`, 32000, 16000, true, false},
		{"claude-opus-5-5-high", `{"generationConfig":{"maxOutputTokens":90000}}`, 90000, 0, false, false},
		{"claude-opus-5-5-high", `{"generationConfig":{"maxOutputTokens":100000}}`, 96000, 0, false, true},
		{"claude-opus-4-6-thinking", `{"generationConfig":{"maxOutputTokens":"100000","thinkingConfig":{"thinkingBudget":"80000"}}}`, 64000, 63999, true, true},
		{"claude-opus-4-6-thinking", `{"generationConfig":{"maxOutputTokens":1e5}}`, 64000, 0, false, true},
	} {
		var sent []byte
		srv.Generate = func(w http.ResponseWriter, r *http.Request, req agtest.Request) {
			sent = req.Body
			agtest.StreamText(w, "ok")
		}
		body := strings.Replace(tc.body, "{", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],`, 1)
		call := sdk.Call{Account: account, Request: llm.Request{Model: tc.model, Native: &llm.Native{Format: llm.FormatGeminiGenerate, Body: json.RawMessage(body)}}}
		var c collect
		if err := generateTo(context.Background(), call, &c); err != nil {
			t.Fatalf("%s %s: %v", tc.model, tc.body, err)
		}
		maxOut, budget, hasBudget := sentGeneration(t, sent)
		if maxOut != tc.wantMax || hasBudget != tc.wantBudgetPresent || budget != tc.wantBudget {
			t.Errorf("%s %s: sent maxOutputTokens %d, budget %d (%v); want %d, %d (%v)", tc.model, tc.body, maxOut, budget, hasBudget, tc.wantMax, tc.wantBudget, tc.wantBudgetPresent)
		}
		var lost bool
		for _, ev := range c.events {
			if ev.Type == llm.EventResponseStart && ev.Response != nil && ev.Response.Translation != nil {
				for _, l := range ev.Response.Translation.Losses {
					lost = lost || l.Path == "max_output_tokens"
				}
			}
		}
		if lost != tc.wantLoss {
			t.Errorf("%s %s: max_output_tokens loss reported %v, want %v", tc.model, tc.body, lost, tc.wantLoss)
		}
	}
}

func TestClaudeOutputUsesTheBuiltInLimitWithoutAPulledList(t *testing.T) {
	clock := time.Now()
	useModelsClock(t, &clock)
	srv := agtest.New(t)
	var sent []byte
	srv.Generate = func(w http.ResponseWriter, r *http.Request, req agtest.Request) {
		sent = req.Body
		agtest.StreamText(w, "ok")
	}
	access, refresh := srv.Grant()
	body := `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"maxOutputTokens":200000}}`
	call := sdk.Call{Account: protocol.Account{ID: "never-listed", Settings: srv.Settings(), Credential: signedIn(access, refresh)},
		Request: llm.Request{Model: "claude-opus-5-5-high", Native: &llm.Native{Format: llm.FormatGeminiGenerate, Body: json.RawMessage(body)}}}
	if err := generateTo(context.Background(), call, &collect{}); err != nil {
		t.Fatal(err)
	}
	if maxOut, _, _ := sentGeneration(t, sent); maxOut != 128000 {
		t.Errorf("sent maxOutputTokens %d, want the built-in list's 128000", maxOut)
	}
}
