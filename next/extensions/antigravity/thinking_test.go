package main

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/antigravity/agtest"
	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

type parsedThinkingConfig struct {
	Present         bool
	HasBudget       bool
	Budget          int
	HasLevel        bool
	RawLevel        json.RawMessage
	HasInclude      bool
	IncludeThoughts bool
	HasMaxOut       bool
	MaxOut          int
}

func parseGenThinking(t *testing.T, genRaw json.RawMessage) parsedThinkingConfig {
	t.Helper()
	var out parsedThinkingConfig
	if len(genRaw) == 0 {
		return out
	}
	var gen struct {
		MaxOutputTokens *int `json:"maxOutputTokens"`
		ThinkingConfig  *struct {
			ThinkingBudget  *int            `json:"thinkingBudget"`
			ThinkingLevel   json.RawMessage `json:"thinkingLevel"`
			IncludeThoughts *bool           `json:"includeThoughts"`
		} `json:"thinkingConfig"`
	}
	if err := json.Unmarshal(genRaw, &gen); err != nil {
		t.Fatalf("unmarshal generationConfig: %v", err)
	}
	if gen.MaxOutputTokens != nil {
		out.HasMaxOut = true
		out.MaxOut = *gen.MaxOutputTokens
	}
	if gen.ThinkingConfig != nil {
		out.Present = true
		if gen.ThinkingConfig.ThinkingBudget != nil {
			out.HasBudget = true
			out.Budget = *gen.ThinkingConfig.ThinkingBudget
		}
		if len(gen.ThinkingConfig.ThinkingLevel) > 0 && string(gen.ThinkingConfig.ThinkingLevel) != "null" {
			out.HasLevel = true
			out.RawLevel = gen.ThinkingConfig.ThinkingLevel
		}
		if gen.ThinkingConfig.IncludeThoughts != nil {
			out.HasInclude = true
			out.IncludeThoughts = *gen.ThinkingConfig.IncludeThoughts
		}
	}
	return out
}

func findLoss(losses []llm.Loss, path string) (llm.Loss, bool) {
	for _, l := range losses {
		if l.Path == path {
			return l, true
		}
	}
	return llm.Loss{}, false
}

func lossPaths(losses []llm.Loss) []string {
	out := make([]string, 0, len(losses))
	for _, l := range losses {
		out = append(out, l.Path)
	}
	return out
}

func TestClaudeThinkingFromAnthropic(t *testing.T) {
	defaultMeta := modelMeta{MaxOutputTokens: 64000}

	t.Run("budget in range", func(t *testing.T) {
		body := `{"model":"claude-opus-4-6-thinking","max_tokens":16000,"thinking":{"type":"enabled","budget_tokens":8000},"messages":[{"role":"user","content":"hi"}]}`
		req, err := anthropicmessages.ParseRequest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		req.DropPolicy = llm.DropReject
		built, err := buildBody(req, defaultMeta)
		if err != nil {
			t.Fatalf("buildBody: %v", err)
		}
		got := parseGenThinking(t, built.inner["generationConfig"])
		if !got.Present || !got.HasBudget || got.Budget != 8000 || !got.HasInclude || !got.IncludeThoughts || got.MaxOut != 16000 {
			t.Errorf("generationConfig = %+v, want budget 8000, includeThoughts true, maxOut 16000", got)
		}
		if len(built.tr.Losses) != 0 {
			t.Errorf("losses = %+v, want none", built.tr.Losses)
		}
	})

	t.Run("budget below floor raises to 1024", func(t *testing.T) {
		body := `{"model":"claude-opus-4-6-thinking","max_tokens":16000,"thinking":{"type":"enabled","budget_tokens":500},"messages":[{"role":"user","content":"hi"}]}`
		req, err := anthropicmessages.ParseRequest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		built, err := buildBody(req, defaultMeta)
		if err != nil {
			t.Fatalf("buildBody: %v", err)
		}
		got := parseGenThinking(t, built.inner["generationConfig"])
		if !got.Present || !got.HasBudget || got.Budget != 1024 || !got.HasInclude || !got.IncludeThoughts {
			t.Errorf("generationConfig = %+v, want budget 1024, includeThoughts true", got)
		}
		if _, ok := findLoss(built.tr.Losses, "reasoning_effort"); ok {
			t.Errorf("unexpected reasoning_effort loss in %+v", built.tr.Losses)
		}
		if _, ok := findLoss(built.tr.Losses, "thinking"); ok {
			t.Errorf("unexpected thinking loss in %+v", built.tr.Losses)
		}
		l, ok := findLoss(built.tr.Losses, "generationConfig.thinkingConfig.thinkingBudget")
		if !ok || l.Kind != llm.LossApproximated || !strings.Contains(l.Detail, "500") || !strings.Contains(l.Detail, "1024") {
			t.Errorf("losses = %+v, want approximated thinkingBudget loss naming 500 and 1024", built.tr.Losses)
		}
	})

	t.Run("budget below pulled minThinkingBudget", func(t *testing.T) {
		body := `{"model":"claude-opus-4-6-thinking","max_tokens":16000,"thinking":{"type":"enabled","budget_tokens":1500},"messages":[{"role":"user","content":"hi"}]}`
		req, err := anthropicmessages.ParseRequest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		built, err := buildBody(req, modelMeta{MaxOutputTokens: 64000, MinThinkingBudget: 2048})
		if err != nil {
			t.Fatalf("buildBody: %v", err)
		}
		got := parseGenThinking(t, built.inner["generationConfig"])
		if !got.Present || got.Budget != 2048 || !got.IncludeThoughts {
			t.Errorf("generationConfig = %+v, want budget 2048, includeThoughts true", got)
		}
		l, ok := findLoss(built.tr.Losses, "generationConfig.thinkingConfig.thinkingBudget")
		if !ok || l.Kind != llm.LossApproximated || !strings.Contains(l.Detail, "1500") || !strings.Contains(l.Detail, "2048") {
			t.Errorf("losses = %+v, want approximated thinkingBudget loss naming 1500 and 2048", built.tr.Losses)
		}
	})

	t.Run("budget above max_tokens clamps to max_tokens minus 1", func(t *testing.T) {
		body := `{"model":"claude-opus-4-6-thinking","max_tokens":16000,"thinking":{"type":"enabled","budget_tokens":20000},"messages":[{"role":"user","content":"hi"}]}`
		req, err := anthropicmessages.ParseRequest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		built, err := buildBody(req, defaultMeta)
		if err != nil {
			t.Fatalf("buildBody: %v", err)
		}
		got := parseGenThinking(t, built.inner["generationConfig"])
		if !got.Present || !got.HasBudget || got.Budget != 15999 || !got.HasInclude || !got.IncludeThoughts {
			t.Errorf("generationConfig = %+v, want budget 15999, includeThoughts true", got)
		}
		if _, ok := findLoss(built.tr.Losses, "reasoning_effort"); ok {
			t.Errorf("unexpected reasoning_effort loss in %+v", built.tr.Losses)
		}
		if _, ok := findLoss(built.tr.Losses, "thinking"); ok {
			t.Errorf("unexpected thinking loss in %+v", built.tr.Losses)
		}
		l, ok := findLoss(built.tr.Losses, "generationConfig.thinkingConfig.thinkingBudget")
		if !ok || l.Kind != llm.LossApproximated || !strings.Contains(l.Detail, "20000") || !strings.Contains(l.Detail, "15999") {
			t.Errorf("losses = %+v, want approximated thinkingBudget loss naming 20000 and 15999", built.tr.Losses)
		}
	})

	t.Run("budget clamped after capOutput", func(t *testing.T) {
		body := `{"model":"claude-opus-4-6-thinking","max_tokens":100000,"thinking":{"type":"enabled","budget_tokens":80000},"messages":[{"role":"user","content":"hi"}]}`
		req, err := anthropicmessages.ParseRequest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		built, err := buildBody(req, defaultMeta)
		if err != nil {
			t.Fatalf("buildBody: %v", err)
		}
		got := parseGenThinking(t, built.inner["generationConfig"])
		if !got.Present || got.Budget != 63999 || got.MaxOut != 64000 || !got.IncludeThoughts {
			t.Errorf("generationConfig = %+v, want budget 63999, maxOut 64000, includeThoughts true", got)
		}
		if _, ok := findLoss(built.tr.Losses, "max_output_tokens"); !ok {
			t.Errorf("losses = %+v, want max_output_tokens loss", built.tr.Losses)
		}
		l, ok := findLoss(built.tr.Losses, "generationConfig.thinkingConfig.thinkingBudget")
		if !ok || l.Kind != llm.LossApproximated || !strings.Contains(l.Detail, "80000") || !strings.Contains(l.Detail, "63999") {
			t.Errorf("losses = %+v, want approximated thinkingBudget loss naming 80000 and 63999", built.tr.Losses)
		}
	})

	t.Run("type disabled sends no thinkingConfig and no loss", func(t *testing.T) {
		body := `{"model":"claude-opus-4-6-thinking","max_tokens":16000,"thinking":{"type":"disabled"},"messages":[{"role":"user","content":"hi"}]}`
		req, err := anthropicmessages.ParseRequest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		built, err := buildBody(req, defaultMeta)
		if err != nil {
			t.Fatalf("buildBody: %v", err)
		}
		got := parseGenThinking(t, built.inner["generationConfig"])
		if got.Present {
			t.Errorf("generationConfig = %+v, want no thinkingConfig", got)
		}
		if len(built.tr.Losses) != 0 {
			t.Errorf("losses = %+v, want none", built.tr.Losses)
		}
	})

	t.Run("display omitted sets includeThoughts false", func(t *testing.T) {
		body := `{"model":"claude-opus-4-6-thinking","max_tokens":16000,"thinking":{"type":"enabled","budget_tokens":8000,"display":"omitted"},"messages":[{"role":"user","content":"hi"}]}`
		req, err := anthropicmessages.ParseRequest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		built, err := buildBody(req, defaultMeta)
		if err != nil {
			t.Fatalf("buildBody: %v", err)
		}
		got := parseGenThinking(t, built.inner["generationConfig"])
		if !got.Present || !got.HasBudget || got.Budget != 8000 || !got.HasInclude || got.IncludeThoughts {
			t.Errorf("generationConfig = %+v, want budget 8000, includeThoughts false", got)
		}
		if len(built.tr.Losses) != 0 {
			t.Errorf("losses = %+v, want none", built.tr.Losses)
		}
	})

	t.Run("output limit too small drops thinking with reason", func(t *testing.T) {
		body := `{"model":"claude-opus-4-6-thinking","max_tokens":1024,"thinking":{"type":"enabled","budget_tokens":8000},"messages":[{"role":"user","content":"hi"}]}`
		req, err := anthropicmessages.ParseRequest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		built, err := buildBody(req, defaultMeta)
		if err != nil {
			t.Fatalf("buildBody: %v", err)
		}
		got := parseGenThinking(t, built.inner["generationConfig"])
		if got.Present {
			t.Errorf("generationConfig = %+v, want no thinkingConfig", got)
		}
		l, ok := findLoss(built.tr.Losses, "reasoning_effort")
		if !ok || l.Kind != llm.LossDropped || !strings.Contains(l.Detail, "1024") {
			t.Errorf("losses = %+v, want dropped reasoning_effort loss explaining output limit 1024", built.tr.Losses)
		}
	})

	t.Run("unknown field in thinking keeps thinking loss", func(t *testing.T) {
		body := `{"model":"claude-opus-4-6-thinking","max_tokens":16000,"thinking":{"type":"enabled","budget_tokens":8000,"future_flag":true},"messages":[{"role":"user","content":"hi"}]}`
		req, err := anthropicmessages.ParseRequest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		built, err := buildBody(req, defaultMeta)
		if err != nil {
			t.Fatalf("buildBody: %v", err)
		}
		got := parseGenThinking(t, built.inner["generationConfig"])
		if !got.Present || got.Budget != 8000 || !got.IncludeThoughts {
			t.Errorf("generationConfig = %+v, want budget 8000, includeThoughts true", got)
		}
		if _, ok := findLoss(built.tr.Losses, "reasoning_effort"); ok {
			t.Errorf("unexpected reasoning_effort loss in %+v", built.tr.Losses)
		}
		if _, ok := findLoss(built.tr.Losses, "thinking"); !ok {
			t.Errorf("losses = %+v, want thinking loss kept for unknown field", built.tr.Losses)
		}
	})
}

func TestClaudeThinkingFromEffortAndSuffix(t *testing.T) {
	defaultMeta := modelMeta{MaxOutputTokens: 64000}

	t.Run("openai chat reasoning_effort high writes budget and maxOutputTokens", func(t *testing.T) {
		body := `{"model":"claude-opus-4-6-thinking","reasoning_effort":"high","messages":[{"role":"user","content":"hi"}]}`
		req, err := openaichat.ParseRequest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		built, err := buildBody(req, defaultMeta)
		if err != nil {
			t.Fatalf("buildBody: %v", err)
		}
		got := parseGenThinking(t, built.inner["generationConfig"])
		if !got.Present || !got.HasBudget || got.Budget != 24576 || !got.HasInclude || !got.IncludeThoughts || !got.HasMaxOut || got.MaxOut != 64000 {
			t.Errorf("generationConfig = %+v, want budget 24576, includeThoughts true, maxOut 64000", got)
		}
		if len(built.tr.Losses) != 0 {
			t.Errorf("losses = %+v, want none", built.tr.Losses)
		}
	})

	t.Run("openai chat reasoning_effort levels", func(t *testing.T) {
		for _, tc := range []struct {
			effort     string
			meta       modelMeta
			wantBudget int
			wantApprox bool
		}{
			{"minimal", defaultMeta, 1024, true},
			{"low", defaultMeta, 1024, false},
			{"medium", defaultMeta, 8192, false},
			{"high", defaultMeta, 24576, false},
			{"xhigh", defaultMeta, 32768, false},
			{"max", defaultMeta, 63999, false},
			{"auto", modelMeta{MaxOutputTokens: 64000, ThinkingBudget: 12000}, 12000, false},
			{"auto", defaultMeta, -1, false},
		} {
			body := `{"model":"claude-opus-4-6-thinking","reasoning_effort":"` + tc.effort + `","messages":[{"role":"user","content":"hi"}]}`
			req, err := openaichat.ParseRequest([]byte(body))
			if err != nil {
				t.Fatal(err)
			}
			built, err := buildBody(req, tc.meta)
			if err != nil {
				t.Fatalf("%s: buildBody: %v", tc.effort, err)
			}
			got := parseGenThinking(t, built.inner["generationConfig"])
			if !got.Present || !got.HasBudget || got.Budget != tc.wantBudget || !got.HasInclude || !got.IncludeThoughts || got.MaxOut != 64000 {
				t.Errorf("%s: generationConfig = %+v, want budget %d, includeThoughts true, maxOut 64000", tc.effort, got, tc.wantBudget)
			}
			_, hasApprox := findLoss(built.tr.Losses, "generationConfig.thinkingConfig.thinkingBudget")
			if hasApprox != tc.wantApprox {
				t.Errorf("%s: approximated loss = %v, want %v (losses %+v)", tc.effort, hasApprox, tc.wantApprox, built.tr.Losses)
			}
			if _, ok := findLoss(built.tr.Losses, "reasoning_effort"); ok {
				t.Errorf("%s: unexpected reasoning_effort loss in %+v", tc.effort, built.tr.Losses)
			}
		}
	})

	t.Run("openai chat reasoning_effort none", func(t *testing.T) {
		body := `{"model":"claude-opus-4-6-thinking","reasoning_effort":"none","messages":[{"role":"user","content":"hi"}]}`
		req, err := openaichat.ParseRequest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		built, err := buildBody(req, defaultMeta)
		if err != nil {
			t.Fatalf("buildBody: %v", err)
		}
		got := parseGenThinking(t, built.inner["generationConfig"])
		if got.Present || got.HasMaxOut {
			t.Errorf("generationConfig = %+v, want no thinkingConfig and no maxOutputTokens", got)
		}
		if len(built.tr.Losses) != 0 {
			t.Errorf("losses = %+v, want none", built.tr.Losses)
		}
	})

	t.Run("numeric suffix wins over anthropic body", func(t *testing.T) {
		body := `{"model":"claude-opus-4-6-thinking","max_tokens":16000,"thinking":{"type":"enabled","budget_tokens":8000},"messages":[{"role":"user","content":"hi"}]}`
		req, err := anthropicmessages.ParseRequest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Options.ThinkingSuffix = "4000"
		req.Options.ReasoningEffort = llm.ThinkingEffort("4000")
		built, err := buildBody(req, defaultMeta)
		if err != nil {
			t.Fatalf("buildBody: %v", err)
		}
		got := parseGenThinking(t, built.inner["generationConfig"])
		if !got.Present || got.Budget != 4000 || !got.IncludeThoughts {
			t.Errorf("generationConfig = %+v, want budget 4000, includeThoughts true", got)
		}
		if len(built.tr.Losses) != 0 {
			t.Errorf("losses = %+v, want none", built.tr.Losses)
		}
	})

	t.Run("level suffix wins over anthropic body", func(t *testing.T) {
		body := `{"model":"claude-opus-4-6-thinking","max_tokens":32000,"thinking":{"type":"enabled","budget_tokens":2000},"messages":[{"role":"user","content":"hi"}]}`
		req, err := anthropicmessages.ParseRequest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Options.ThinkingSuffix = "high"
		req.Options.ReasoningEffort = "high"
		built, err := buildBody(req, defaultMeta)
		if err != nil {
			t.Fatalf("buildBody: %v", err)
		}
		got := parseGenThinking(t, built.inner["generationConfig"])
		if !got.Present || got.Budget != 24576 || !got.IncludeThoughts {
			t.Errorf("generationConfig = %+v, want budget 24576, includeThoughts true", got)
		}
		if len(built.tr.Losses) != 0 {
			t.Errorf("losses = %+v, want none", built.tr.Losses)
		}
	})

	t.Run("unknown max output tokens omits maxOutputTokens", func(t *testing.T) {
		body := `{"model":"claude-custom","reasoning_effort":"high","messages":[{"role":"user","content":"hi"}]}`
		req, err := openaichat.ParseRequest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		built, err := buildBody(req, modelMeta{})
		if err != nil {
			t.Fatalf("buildBody: %v", err)
		}
		got := parseGenThinking(t, built.inner["generationConfig"])
		if !got.Present || got.Budget != 24576 || !got.IncludeThoughts || got.HasMaxOut {
			t.Errorf("generationConfig = %+v, want budget 24576, includeThoughts true, no maxOutputTokens", got)
		}
		if len(built.tr.Losses) != 0 {
			t.Errorf("losses = %+v, want none", built.tr.Losses)
		}
	})
}

func TestClaudeThinkingEndToEnd(t *testing.T) {
	clock := time.Now()
	useModelsClock(t, &clock)

	srv := agtest.New(t)
	srv.Models = map[string]map[string]any{
		"claude-opus-4-6-thinking": {
			"displayName":      "Claude Opus 4.6 (Thinking)",
			"maxOutputTokens":  64000,
			"supportsThinking": true,
		},
		"claude-no-think": {
			"displayName":      "Claude No Think",
			"maxOutputTokens":  64000,
			"supportsThinking": false,
		},
	}
	var sent []byte
	srv.Generate = func(w http.ResponseWriter, r *http.Request, upstream agtest.Request) {
		sent = upstream.Body
		agtest.StreamText(w, "ok")
	}
	access, refresh := srv.Grant()
	account := protocol.Account{ID: "thinking-e2e", Settings: srv.Settings(), Credential: signedIn(access, refresh)}
	if _, err := listModels(context.Background(), sdk.ModelsCall{Account: account}); err != nil {
		t.Fatal(err)
	}

	readSentGen := func(t *testing.T, body []byte) parsedThinkingConfig {
		t.Helper()
		var env struct {
			Request struct {
				GenerationConfig json.RawMessage `json:"generationConfig"`
			} `json:"request"`
		}
		if err := json.Unmarshal(body, &env); err != nil {
			t.Fatalf("unmarshal envelope: %v", err)
		}
		return parseGenThinking(t, env.Request.GenerationConfig)
	}

	t.Run("pulled supportsThinking true sends thinkingConfig", func(t *testing.T) {
		body := `{"model":"claude-opus-4-6-thinking","max_tokens":16000,"thinking":{"type":"enabled","budget_tokens":8000},"messages":[{"role":"user","content":"hi"}]}`
		req, err := anthropicmessages.ParseRequest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		sent = nil
		var c collect
		if err := generateTo(context.Background(), sdk.Call{Account: account, Request: req}, &c); err != nil {
			t.Fatalf("generateTo: %v", err)
		}
		got := readSentGen(t, sent)
		if !got.Present || !got.HasBudget || got.Budget != 8000 || !got.HasInclude || !got.IncludeThoughts || got.MaxOut != 16000 {
			t.Errorf("upstream generationConfig = %+v, want budget 8000, includeThoughts true, maxOut 16000", got)
		}
		if losses := lossesOf(c.events); len(losses) != 0 {
			t.Errorf("losses = %+v, want none", losses)
		}
	})

	t.Run("pulled supportsThinking false sends nothing and keeps reasoning_effort loss", func(t *testing.T) {
		body := `{"model":"claude-no-think","max_tokens":16000,"thinking":{"type":"enabled","budget_tokens":8000},"messages":[{"role":"user","content":"hi"}]}`
		req, err := anthropicmessages.ParseRequest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		sent = nil
		var c collect
		if err := generateTo(context.Background(), sdk.Call{Account: account, Request: req}, &c); err != nil {
			t.Fatalf("generateTo: %v", err)
		}
		got := readSentGen(t, sent)
		if got.Present {
			t.Errorf("upstream generationConfig = %+v, want no thinkingConfig", got)
		}
		paths := lossPaths(lossesOf(c.events))
		if !slices.Contains(paths, "reasoning_effort") {
			t.Errorf("losses = %v, want reasoning_effort preserved", paths)
		}
	})

	t.Run("catalog fallback without pulled list still sends thinkingConfig", func(t *testing.T) {
		body := `{"model":"claude-opus-4-6-thinking","max_tokens":16000,"thinking":{"type":"enabled","budget_tokens":8000},"messages":[{"role":"user","content":"hi"}]}`
		req, err := anthropicmessages.ParseRequest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		sent = nil
		unlisted := protocol.Account{ID: "thinking-unlisted", Settings: srv.Settings(), Credential: signedIn(access, refresh)}
		var c collect
		if err := generateTo(context.Background(), sdk.Call{Account: unlisted, Request: req}, &c); err != nil {
			t.Fatalf("generateTo: %v", err)
		}
		got := readSentGen(t, sent)
		if !got.Present || !got.HasBudget || got.Budget != 8000 || !got.HasInclude || !got.IncludeThoughts {
			t.Errorf("upstream generationConfig = %+v, want budget 8000, includeThoughts true", got)
		}
		if losses := lossesOf(c.events); len(losses) != 0 {
			t.Errorf("losses = %+v, want none", losses)
		}
	})
}

func TestThinkingLevel(t *testing.T) {
	anthropicReq := func(t *testing.T, body string) llm.Request {
		t.Helper()
		req, err := anthropicmessages.ParseRequest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		return req
	}
	openaiReq := func(t *testing.T, body string) llm.Request {
		t.Helper()
		req, err := openaichat.ParseRequest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		return req
	}

	for _, tc := range []struct {
		name           string
		req            llm.Request
		meta           modelMeta
		wantLevel      string
		wantBudget     *int
		wantInclude    bool
		wantMaxOut     *int
		wantLoss       bool
		wantLossSubstr []string
	}{
		{
			name:           "claude level 3 from anthropic budget",
			req:            anthropicReq(t, `{"model":"claude-opus-5-5-high","max_tokens":16000,"thinking":{"type":"enabled","budget_tokens":31999},"messages":[{"role":"user","content":"hi"}]}`),
			meta:           modelMeta{Pulled: true, Thinking: true, ThinkingLevel: 3, MaxOutputTokens: 128000},
			wantLevel:      `"HIGH"`,
			wantInclude:    true,
			wantMaxOut:     new(16000),
			wantLoss:       true,
			wantLossSubstr: []string{"claude-opus-5-5-high", "HIGH", "31999"},
		},
		{
			name:        "gemini level 1 matching effort low",
			req:         openaiReq(t, `{"model":"gemini-4-argon-low","reasoning_effort":"low","messages":[{"role":"user","content":"hi"}]}`),
			meta:        modelMeta{Pulled: true, Thinking: true, ThinkingLevel: 1, MaxOutputTokens: 65536},
			wantLevel:   `"LOW"`,
			wantInclude: true,
		},
		{
			name:        "gemini level 100 sends JSON number",
			req:         openaiReq(t, `{"model":"gemini-4-hydrogen-xhigh","messages":[{"role":"user","content":"hi"}]}`),
			meta:        modelMeta{Pulled: true, Thinking: true, ThinkingLevel: 100, MaxOutputTokens: 65536},
			wantLevel:   `100`,
			wantInclude: true,
		},
		{
			name:        "gemini level 100 matches effort max",
			req:         openaiReq(t, `{"model":"gemini-4-hydrogen-xhigh","reasoning_effort":"max","messages":[{"role":"user","content":"hi"}]}`),
			meta:        modelMeta{Pulled: true, Thinking: true, ThinkingLevel: 100, MaxOutputTokens: 65536},
			wantLevel:   `100`,
			wantInclude: true,
		},
		{
			name:        "gemini level 1 matches effort minimal",
			req:         openaiReq(t, `{"model":"gemini-4-argon-low","reasoning_effort":"minimal","messages":[{"role":"user","content":"hi"}]}`),
			meta:        modelMeta{Pulled: true, Thinking: true, ThinkingLevel: 1, MaxOutputTokens: 65536},
			wantLevel:   `"LOW"`,
			wantInclude: true,
		},
		{
			name:           "gemini level 1 mismatch effort high",
			req:            openaiReq(t, `{"model":"gemini-4-argon-low","reasoning_effort":"high","messages":[{"role":"user","content":"hi"}]}`),
			meta:           modelMeta{Pulled: true, Thinking: true, ThinkingLevel: 1, MaxOutputTokens: 65536},
			wantLevel:      `"LOW"`,
			wantInclude:    true,
			wantLoss:       true,
			wantLossSubstr: []string{"gemini-4-argon-low", "LOW", "high"},
		},
		{
			name:           "gemini level 1 cannot turn off",
			req:            openaiReq(t, `{"model":"gemini-4-argon-low","reasoning_effort":"none","messages":[{"role":"user","content":"hi"}]}`),
			meta:           modelMeta{Pulled: true, Thinking: true, ThinkingLevel: 1, MaxOutputTokens: 65536},
			wantLevel:      `"LOW"`,
			wantInclude:    true,
			wantLoss:       true,
			wantLossSubstr: []string{"gemini-4-argon-low", "LOW", "off"},
		},
		{
			name: "native gemini passthrough replaces thinkingConfig and preserves includeThoughts false",
			req: llm.Request{
				Model: "gemini-4-argon-medium",
				Native: &llm.Native{
					Format: llm.FormatGeminiGenerate,
					Body:   json.RawMessage(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"thinkingConfig":{"thinkingBudget":2048,"includeThoughts":false}}}`),
				},
			},
			meta:           modelMeta{Pulled: true, Thinking: true, ThinkingLevel: 2, MaxOutputTokens: 65536},
			wantLevel:      `"MEDIUM"`,
			wantInclude:    false,
			wantLoss:       true,
			wantLossSubstr: []string{"gemini-4-argon-medium", "MEDIUM", "2048"},
		},
		{
			name:        "claude level model fills missing maxOutputTokens",
			req:         openaiReq(t, `{"model":"claude-opus-5-5-high","reasoning_effort":"high","messages":[{"role":"user","content":"hi"}]}`),
			meta:        modelMeta{Pulled: true, Thinking: true, ThinkingLevel: 3, MaxOutputTokens: 128000},
			wantLevel:   `"HIGH"`,
			wantInclude: true,
			wantMaxOut:  new(128000),
		},
		{
			name:           "anthropic display omitted sets includeThoughts false",
			req:            anthropicReq(t, `{"model":"claude-opus-5-5-high","max_tokens":16000,"thinking":{"type":"enabled","budget_tokens":8000,"display":"omitted"},"messages":[{"role":"user","content":"hi"}]}`),
			meta:           modelMeta{Pulled: true, Thinking: true, ThinkingLevel: 3, MaxOutputTokens: 128000},
			wantLevel:      `"HIGH"`,
			wantInclude:    false,
			wantMaxOut:     new(16000),
			wantLoss:       true,
			wantLossSubstr: []string{"claude-opus-5-5-high", "HIGH", "8000"},
		},
		{
			name:        "level 0 model keeps thinkingBudget",
			req:         anthropicReq(t, `{"model":"claude-opus-4-6-thinking","max_tokens":16000,"thinking":{"type":"enabled","budget_tokens":8000},"messages":[{"role":"user","content":"hi"}]}`),
			meta:        modelMeta{Pulled: true, Thinking: true, ThinkingLevel: 0, MaxOutputTokens: 64000},
			wantBudget:  new(8000),
			wantInclude: true,
			wantMaxOut:  new(16000),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			built, err := buildBody(tc.req, tc.meta)
			if err != nil {
				t.Fatalf("buildBody: %v", err)
			}
			got := parseGenThinking(t, built.inner["generationConfig"])
			if !got.Present {
				t.Fatalf("thinkingConfig absent in %s", built.inner["generationConfig"])
			}
			if !got.HasInclude || got.IncludeThoughts != tc.wantInclude {
				t.Errorf("includeThoughts = %v (has %v), want %v", got.IncludeThoughts, got.HasInclude, tc.wantInclude)
			}
			if tc.wantLevel != "" {
				if !got.HasLevel || string(got.RawLevel) != tc.wantLevel {
					t.Errorf("thinkingLevel = %s (has %v), want %s", got.RawLevel, got.HasLevel, tc.wantLevel)
				}
				if got.HasBudget {
					t.Errorf("unexpected thinkingBudget %d alongside thinkingLevel", got.Budget)
				}
			}
			if tc.wantBudget != nil {
				if !got.HasBudget || got.Budget != *tc.wantBudget {
					t.Errorf("thinkingBudget = %d (has %v), want %d", got.Budget, got.HasBudget, *tc.wantBudget)
				}
				if got.HasLevel {
					t.Errorf("unexpected thinkingLevel %s for level 0 model", got.RawLevel)
				}
			}
			if tc.wantMaxOut != nil {
				if !got.HasMaxOut || got.MaxOut != *tc.wantMaxOut {
					t.Errorf("maxOutputTokens = %d (has %v), want %d", got.MaxOut, got.HasMaxOut, *tc.wantMaxOut)
				}
			} else if got.HasMaxOut {
				t.Errorf("unexpected maxOutputTokens %d", got.MaxOut)
			}
			if _, ok := findLoss(built.tr.Losses, "reasoning_effort"); ok {
				t.Errorf("unexpected reasoning_effort loss in %+v", built.tr.Losses)
			}
			if _, ok := findLoss(built.tr.Losses, "thinking"); ok {
				t.Errorf("unexpected thinking loss in %+v", built.tr.Losses)
			}
			if _, ok := findLoss(built.tr.Losses, "generationConfig.thinkingConfig.thinkingBudget"); ok {
				t.Errorf("unexpected thinkingBudget loss in %+v", built.tr.Losses)
			}
			l, hasLoss := findLoss(built.tr.Losses, "generationConfig.thinkingConfig.thinkingLevel")
			if hasLoss != tc.wantLoss {
				t.Fatalf("thinkingLevel loss = %v (%+v), want %v (all losses %+v)", hasLoss, l, tc.wantLoss, built.tr.Losses)
			}
			if tc.wantLoss {
				if l.Kind != llm.LossApproximated {
					t.Errorf("loss kind = %q, want approximated", l.Kind)
				}
				for _, sub := range tc.wantLossSubstr {
					if !strings.Contains(l.Detail, sub) {
						t.Errorf("loss detail %q missing %q", l.Detail, sub)
					}
				}
			}
		})
	}
}

func TestRecordedCatalogueLevelsReachTheUpstream(t *testing.T) {
	clock := time.Now()
	useModelsClock(t, &clock)
	srv := agtest.New(t)
	srv.ModelsReply = agtest.RecordedModels
	var sent []byte
	srv.Generate = func(w http.ResponseWriter, r *http.Request, upstream agtest.Request) {
		sent = upstream.Body
		agtest.StreamText(w, "ok")
	}
	access, refresh := srv.Grant()
	account := protocol.Account{ID: "levels", Settings: srv.Settings(), Credential: signedIn(access, refresh)}
	if _, err := listModels(context.Background(), sdk.ModelsCall{Account: account}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ model, want string }{
		{"gemini-4-argon-high", `{"includeThoughts":true,"thinkingLevel":"HIGH"}`},
		{"gemini-3.8-flash-low", `{"includeThoughts":true,"thinkingLevel":"LOW"}`},
		{"claude-opus-5-5-high", `{"includeThoughts":true,"thinkingLevel":"HIGH"}`},
	} {
		req, err := openaichat.ParseRequest([]byte(`{"model":"` + tc.model + `","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		if err := generateTo(context.Background(), sdk.Call{Account: account, Request: req}, &collect{}); err != nil {
			t.Fatalf("%s: %v", tc.model, err)
		}
		var env struct {
			Request struct {
				GenerationConfig struct {
					ThinkingConfig json.RawMessage `json:"thinkingConfig"`
				} `json:"generationConfig"`
			} `json:"request"`
		}
		if err := json.Unmarshal(sent, &env); err != nil {
			t.Fatal(err)
		}
		if got := string(env.Request.GenerationConfig.ThinkingConfig); got != tc.want {
			t.Errorf("%s sent thinkingConfig %s, want %s", tc.model, got, tc.want)
		}
	}
}
