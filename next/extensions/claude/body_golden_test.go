package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/llm"
)

func TestBuildBodyForGolden(t *testing.T) {
	temp := 0.25
	maxOut := 1024
	cases := []struct {
		name     string
		req      llm.Request
		settings settings
	}{
		{
			name: "basic_chat",
			req: llm.Request{
				Model: "claude-sonnet-4-6",
				Items: []llm.Item{
					{Type: llm.ItemTypeMessage, Role: llm.RoleSystem, Content: []llm.Part{{Type: llm.PartText, Text: "Be concise."}}},
					{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "Hello"}}},
				},
				Options: llm.Options{
					Temperature:     &temp,
					MaxOutputTokens: &maxOut,
				},
				Native: &llm.Native{Format: llm.FormatOpenAIChat, Body: json.RawMessage(`{}`)},
			},
			settings: settings{CacheTTL: cacheTTL5m},
		},
		{
			name: "tools_and_effort",
			req: llm.Request{
				Model: "claude-opus-4-6",
				Items: []llm.Item{
					{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "Read main.go"}}},
					{Type: llm.ItemTypeToolCall, CallID: "call:1.a", Name: "fs.read_file", Arguments: `{"path":"main.go"}`},
					{Type: llm.ItemTypeToolResult, CallID: "call:1.a", Output: "package main"},
				},
				Tools: []llm.Tool{
					{
						Type:        llm.ToolFunction,
						Name:        "fs.read_file",
						Description: "Read a file",
						Parameters:  json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}`),
					},
				},
				Options: llm.Options{ReasoningEffort: "medium"},
				Native:  &llm.Native{Format: llm.FormatOpenAIResponses, Body: json.RawMessage(`{}`)},
			},
			settings: settings{
				CacheTTL:     cacheTTL1h,
				listedOutput: map[string]int{"claude-opus-4-6": 16384},
			},
		},
		{
			name: "structured_output",
			req: llm.Request{
				Model: "claude-sonnet-4-6",
				Items: []llm.Item{
					{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "Return JSON"}}},
					{Type: llm.ItemTypeMessage, Role: llm.RoleSystem, Content: []llm.Part{{Type: llm.PartText, Text: "Mid-conversation rule."}}},
				},
				Options: llm.Options{
					ThinkingSuffix: "low",
					ResponseFormat: &llm.ResponseFormat{
						Type:   llm.ResponseFormatJSONSchema,
						Name:   "answer",
						Schema: json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}`),
					},
				},
				Native: &llm.Native{Format: llm.FormatOpenAIChat, Body: json.RawMessage(`{}`)},
			},
			settings: settings{
				CacheTTL:                cacheTTL5m,
				RebuildMidSystemMessage: true,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := serviceOptions(anthropicmessages.EncodeOptions{}, tc.req, defaultBaseURL)
			body, tr, err := buildBodyFor(tc.req, tc.settings, opts)
			if err != nil {
				t.Fatal(err)
			}
			if tr.Passthrough {
				t.Fatal("expected translated request, got passthrough")
			}
			var decoded any
			if err := json.Unmarshal(body, &decoded); err != nil {
				t.Fatal(err)
			}
			got, err := json.MarshalIndent(decoded, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, '\n')
			goldenPath := filepath.Join("testdata", tc.name+".json")
			want, err := os.ReadFile(goldenPath)
			if err != nil {
				t.Fatalf("read golden %s: %v\nactual:\n%s", goldenPath, err, got)
			}
			if string(got) != string(want) {
				t.Errorf("golden mismatch for %s:\ngot:\n%s\nwant:\n%s", tc.name, got, want)
			}
		})
	}
}
