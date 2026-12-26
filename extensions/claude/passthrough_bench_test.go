package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func bigClaudeBody(turns int) []byte {
	var msgs []map[string]any
	text := strings.Repeat("lorem ipsum dolor sit amet ", 200)
	for i := 0; i < turns; i++ {
		msgs = append(msgs,
			map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": text}}},
			map[string]any{"role": "assistant", "content": []any{
				map[string]any{"type": "text", "text": text},
				map[string]any{"type": "tool_use", "id": fmt.Sprintf("toolu_%04d", i), "name": "Bash", "input": map[string]any{"command": "ls"}},
			}},
			map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": fmt.Sprintf("toolu_%04d", i), "content": text}}},
		)
	}
	msgs = append(msgs, map[string]any{"role": "user", "content": "go on"})
	var tools []any
	for i := 0; i < 40; i++ {
		tools = append(tools, map[string]any{"name": fmt.Sprintf("tool_%d", i), "description": text[:400], "input_schema": map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"type": "string"}}}})
	}
	b, _ := json.Marshal(map[string]any{"model": "claude-sonnet-4-6", "max_tokens": 32000, "system": []any{map[string]any{"type": "text", "text": text, "cache_control": map[string]any{"type": "ephemeral"}}}, "tools": tools, "messages": msgs})
	return b
}

func BenchmarkPassthroughBody(b *testing.B) {
	body := bigClaudeBody(150)
	b.Logf("body %d KB", len(body)/1024)
	req := llm.Request{Model: "claude-sonnet-4-6", Native: &llm.Native{Format: llm.FormatAnthropicMessages, Body: body}}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := buildBodyFor(req, settings{CacheTTL: "5m"}, anthropicmessages.EncodeOptions{}); err != nil {
			b.Fatal(err)
		}
	}
}

func claudeCodeBody(targetKB int) []byte {
	code := strings.Repeat("func handle(w http.ResponseWriter, r *http.Request) {\n\tif err := run(r.Context()); err != nil {\n\t\thttp.Error(w, err.Error(), 500)\n\t}\n}\n", 6)
	msgs := []any{map[string]any{"role": "user", "content": []any{
		map[string]any{"type": "text", "text": "<system-reminder>context</system-reminder>"},
		map[string]any{"type": "text", "text": "Fix the failing test in the server package."},
	}}}
	size := 0
	for i := 0; size < targetKB<<10; i++ {
		id := fmt.Sprintf("toolu_01%022d", i)
		turn := []any{
			map[string]any{"role": "assistant", "content": []any{
				map[string]any{"type": "thinking", "thinking": "I should read the file. " + strings.Repeat("Weighing the options. ", 8), "signature": strings.Repeat("EqoBCkgIBhABGAIqQK", 20)},
				map[string]any{"type": "text", "text": "Let me read the file."},
				map[string]any{"type": "tool_use", "id": id, "name": "Read", "input": map[string]any{"file_path": "/src/server/handler.go"}},
			}},
			map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": []any{map[string]any{"type": "text", "text": code}}}}},
		}
		b, _ := json.Marshal(turn)
		size += len(b)
		msgs = append(msgs, turn...)
	}
	last := msgs[len(msgs)-1].(map[string]any)["content"].([]any)
	last[len(last)-1].(map[string]any)["cache_control"] = map[string]any{"type": "ephemeral"}
	var tools []any
	for i := range 20 {
		tools = append(tools, map[string]any{"name": fmt.Sprintf("Tool%d", i), "description": strings.Repeat("Does one thing for the agent. ", 30),
			"input_schema": map[string]any{"type": "object", "required": []string{"a"}, "properties": map[string]any{"a": map[string]any{"type": "string"}, "b": map[string]any{"type": "number"}}}})
	}
	b, _ := json.Marshal(map[string]any{"model": "claude-sonnet-4-5", "max_tokens": 32000, "stream": true,
		"thinking": map[string]any{"type": "enabled", "budget_tokens": 31999},
		"system": []any{map[string]any{"type": "text", "text": "You are Claude Code, Anthropic's official CLI for Claude."},
			map[string]any{"type": "text", "text": strings.Repeat("Follow the instructions. ", 400), "cache_control": map[string]any{"type": "ephemeral"}}},
		"tools": tools, "messages": msgs,
		"metadata": map[string]any{"user_id": `{"device_id":"d","session_id":"5f2b7c1e-0000-4000-8000-000000000001"}`}})
	return b
}

func BenchmarkPassthroughClaudeCode(b *testing.B) {
	for _, kb := range []int{100, 800} {
		body := claudeCodeBody(kb)
		req := llm.Request{Model: "claude-sonnet-4-5", Stream: true, Native: &llm.Native{Format: llm.FormatAnthropicMessages, Body: body,
			Headers: map[string]string{"x-app": "cli", "user-agent": "claude-cli/2.1.0 (external, cli)", "anthropic-beta": "claude-code-20250219"}}}
		b.Run(fmt.Sprintf("%dKB", kb), func(b *testing.B) {
			b.SetBytes(int64(len(body)))
			b.ReportAllocs()
			for b.Loop() {
				out, _, err := buildBodyFor(req, settings{CacheTTL: "5m"}, anthropicmessages.EncodeOptions{})
				if err != nil {
					b.Fatal(err)
				}
				out, _ = bodyBetas(out, false)
				isFast(out, "")
			}
		})
	}
}
