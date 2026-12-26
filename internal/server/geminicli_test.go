package server

import (
	"context"
	"net/http"
	"testing"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestGeminiCLIGetsTheModelItWasSetToWhenThePoolLacksTheNewerOne(t *testing.T) {
	const cli = "GeminiCLI-tui/0.74.1/gemini-3-pro-preview (linux; x64; terminal)"
	const customTools = "gemini-3.1-pro-preview-customtools"
	for _, c := range []struct {
		name, agent, asked string
		served             []string
		want               string
	}{
		{"3 Pro only", cli, customTools, []string{"gemini-3-pro-preview"}, "gemini-3-pro-preview"},
		{"3.1 Pro before 3 Pro", cli, customTools, []string{"gemini-3-pro-preview", "gemini-3.1-pro-preview"}, "gemini-3.1-pro-preview"},
		{"the newer model when served", cli, customTools, []string{"gemini-3-pro-preview", customTools}, customTools},
		{"3.5 Flash", cli, "gemini-3.8-flash", []string{"gemini-3.5-flash"}, "gemini-3.5-flash"},
		{"3.1 Flash-Lite", cli, "gemini-3.5-flash-lite", []string{"gemini-3.1-flash-lite"}, "gemini-3.1-flash-lite"},
		{"another program", "curl/8", "gemini-3.8-flash", []string{"gemini-3.5-flash"}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			var got string
			var entries []route.ModelEntry
			for _, m := range c.served {
				entries = append(entries, route.ModelEntry{Name: m})
			}
			attempt := func(_ context.Context, _ string, _ protocol.Account, req llm.Request) route.Stream {
				got = req.Model
				return &events{evs: hello(req)}
			}
			router, err := route.New(route.Config{}, []route.Account{{ID: "work", Models: entries}}, attempt, nil)
			if err != nil {
				t.Fatal(err)
			}
			h := NewHandler(fixedSource{&Generation{Config: &Config{ClientKeys: []string{"k"}}, Router: router, Attempt: attempt}}, nil)
			w := do(h, http.MethodPost, "/v1beta/models/"+c.asked+":streamGenerateContent?alt=sse", geminiHiBody, map[string]string{"X-Goog-Api-Key": "k", "User-Agent": c.agent})
			if got != c.want || (c.want == "") != (w.Code == http.StatusNotFound) {
				t.Errorf("status %d, served by %q, want %q: %s", w.Code, got, c.want, w.Body)
			}
		})
	}
}
