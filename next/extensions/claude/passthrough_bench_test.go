package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/llm"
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
