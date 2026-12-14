package anthropicmessages

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func agentMessagesBody(turns, toolCount int) []byte {
	text := strings.Repeat("The agent read the file and found the function it was asked about. ", 12)
	var messages []map[string]any
	for i := range turns {
		id := fmt.Sprintf("toolu_%04d", i)
		messages = append(messages,
			map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": text}}},
			map[string]any{"role": "assistant", "content": []any{
				map[string]any{"type": "text", "text": text},
				map[string]any{"type": "tool_use", "id": id, "name": "Bash", "input": map[string]any{"command": "ls -la"}},
			}},
			map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "tool_result", "tool_use_id": id, "content": text},
			}},
		)
	}
	messages = append(messages, map[string]any{"role": "user", "content": "Go on."})
	var tools []any
	for i := range toolCount {
		tools = append(tools, map[string]any{
			"name":        fmt.Sprintf("tool_%d", i),
			"description": strings.Repeat("Runs a tool for the agent. ", 8),
			"input_schema": map[string]any{
				"type":     "object",
				"required": []string{"path"},
				"properties": map[string]any{
					"path":   map[string]any{"type": "string", "description": "The file to act on"},
					"offset": map[string]any{"type": "integer"},
					"limit":  map[string]any{"type": "integer"},
				},
			},
		})
	}
	doc := map[string]any{
		"model":       "claude-sonnet-4-6",
		"stream":      true,
		"max_tokens":  4096,
		"system":      strings.Repeat("You are a coding agent. Follow the repository's conventions. ", 20),
		"tools":       tools,
		"tool_choice": map[string]any{"type": "auto"},
		"messages":    messages,
	}
	b, err := json.Marshal(doc)
	if err != nil {
		panic(err)
	}
	return b
}

func BenchmarkParseRequest(b *testing.B) {
	for _, tc := range []struct {
		name         string
		turns, tools int
	}{
		{"small_tools", 0, 20},
		{"agent_100k", 32, 30},
	} {
		body := agentMessagesBody(tc.turns, tc.tools)
		b.Run(tc.name, func(b *testing.B) {
			b.SetBytes(int64(len(body)))
			b.ReportAllocs()
			for b.Loop() {
				if _, err := ParseRequest(body); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
