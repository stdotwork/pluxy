package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/openaichat"
)

func agentChatBody() []byte {
	text := strings.Repeat("The agent read the file and found the function it was asked about. ", 12)
	var messages []map[string]any
	messages = append(messages, map[string]any{"role": "system", "content": strings.Repeat("You are a coding agent. Follow the repository's conventions. ", 20)})
	for i := range 32 {
		id := fmt.Sprintf("call_%04d", i)
		messages = append(messages,
			map[string]any{"role": "user", "content": text},
			map[string]any{"role": "assistant", "content": text, "tool_calls": []any{map[string]any{
				"id": id, "type": "function", "function": map[string]any{"name": "Bash", "arguments": `{"command":"ls -la"}`},
			}}},
			map[string]any{"role": "tool", "tool_call_id": id, "content": text},
		)
	}
	messages = append(messages, map[string]any{"role": "user", "content": "Go on."})
	var tools []any
	for i := range 30 {
		tools = append(tools, map[string]any{"type": "function", "function": map[string]any{
			"name":        fmt.Sprintf("tool_%d", i),
			"description": strings.Repeat("Runs a tool for the agent. ", 8),
			"parameters": map[string]any{"type": "object", "required": []string{"path"}, "properties": map[string]any{
				"path":   map[string]any{"type": "string", "description": "The file to act on"},
				"offset": map[string]any{"type": "integer"},
				"limit":  map[string]any{"type": "integer"},
			}},
		}})
	}
	b, err := json.Marshal(map[string]any{"model": "claude-sonnet-4-6", "stream": true, "max_tokens": 4096, "tools": tools,
		"tool_choice": "auto", "stream_options": map[string]any{"include_usage": true}, "messages": messages})
	if err != nil {
		panic(err)
	}
	return b
}

func BenchmarkChatBody(b *testing.B) {
	body := agentChatBody()
	b.Logf("body %d KB", len(body)/1024)
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for b.Loop() {
		req, err := openaichat.ParseRequest(body)
		if err != nil {
			b.Fatal(err)
		}
		opts := anthropicmessages.EncodeOptions{ToolCache: &toolCache, CacheScope: "bench"}
		if _, _, err := buildBodyFor(req, settings{CacheTTL: "5m"}, serviceOptions(opts, req, defaultBaseURL)); err != nil {
			b.Fatal(err)
		}
	}
}
