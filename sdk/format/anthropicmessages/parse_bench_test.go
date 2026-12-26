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

func claudeCodeSessionBody(turns int) []byte {
	code := strings.Repeat("func (s *Server) handle(w http.ResponseWriter, r *http.Request) {\n\tif err := s.check(r); err != nil {\n\t\thttp.Error(w, \"bad request: \"+err.Error(), 400)\n\t\treturn\n\t}\n}\n", 24)
	thinking := strings.Repeat("The user wants the handler to reject requests without a body. I should read the file first and check how errors are returned. ", 6)
	signature := strings.Repeat("EqQBCkYIBxgCKkDx7Zk3pQ9mW2rT8vB1nL4sY6uH0jF5cX3eR9aK2dG7iO1pM8qN4wS6zV0bU3yT5", 8)
	reply := strings.Repeat("I'll read the handler and then make the change. ", 4)
	ephemeral := map[string]any{"type": "ephemeral"}
	messages := []any{map[string]any{"role": "user", "content": []any{
		map[string]any{"type": "text", "text": "<system-reminder>\nAs you answer the user's questions, you can use the following context.\n</system-reminder>"},
		map[string]any{"type": "text", "text": "Make the handler reject requests without a body."},
	}}}
	for i := range turns {
		id := fmt.Sprintf("toolu_01%022d", i)
		result := map[string]any{"type": "tool_result", "tool_use_id": id, "content": code}
		if i == turns-1 {
			result["cache_control"] = ephemeral
		}
		messages = append(messages,
			map[string]any{"role": "assistant", "content": []any{
				map[string]any{"type": "thinking", "thinking": thinking, "signature": signature},
				map[string]any{"type": "text", "text": reply},
				map[string]any{"type": "tool_use", "id": id, "name": "Read", "input": map[string]any{"file_path": fmt.Sprintf("/home/user/project/internal/server/handler_%d.go", i), "limit": 2000}},
			}},
			map[string]any{"role": "user", "content": []any{result}},
		)
	}
	var tools []any
	for i := range 20 {
		name := fmt.Sprintf("Tool%d", i)
		if i == 0 {
			name = "Read"
		}
		tools = append(tools, map[string]any{
			"name":        name,
			"description": strings.Repeat("Runs a tool for the agent. Use it when the task needs it, and read its output before going on. ", 10),
			"input_schema": map[string]any{
				"$schema":              "http://json-schema.org/draft-07/schema#",
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"file_path"},
				"properties": map[string]any{
					"file_path": map[string]any{"type": "string", "description": "The absolute path to the file to read"},
					"offset":    map[string]any{"type": "number", "description": "The line number to start reading from"},
					"limit":     map[string]any{"type": "number", "description": "The number of lines to read"},
					"mode":      map[string]any{"type": "string", "enum": []string{"text", "binary", "auto"}},
				},
			},
		})
	}
	doc := map[string]any{
		"model":      "claude-opus-4-1-20250805",
		"stream":     true,
		"max_tokens": 32000,
		"thinking":   map[string]any{"type": "enabled", "budget_tokens": 31999},
		"metadata":   map[string]any{"user_id": "user_0123456789abcdef_account__session_0123"},
		"system": []any{
			map[string]any{"type": "text", "text": "You are Claude Code, Anthropic's official CLI for Claude.", "cache_control": ephemeral},
			map[string]any{"type": "text", "text": strings.Repeat("You are an interactive CLI tool that helps users with software engineering tasks. ", 120), "cache_control": ephemeral},
		},
		"tools":    tools,
		"messages": messages,
	}
	b, err := json.Marshal(doc)
	if err != nil {
		panic(err)
	}
	return b
}

type parseCase struct {
	name   string
	bodies [][]byte
}

func parseCases() []parseCase {
	var history [][]byte
	for turns := 125; turns <= 128; turns++ {
		history = append(history, claudeCodeSessionBody(turns))
	}
	return []parseCase{
		{"small", [][]byte{
			[]byte(`{"model":"claude-sonnet-4-6","max_tokens":64,"messages":[{"role":"user","content":"Hello"}]}`),
			[]byte(`{"model":"claude-sonnet-4-6","max_tokens":64,"messages":[{"role":"user","content":"Next?"}]}`),
		}},
		{"small_tools", [][]byte{agentMessagesBody(0, 20)}},
		{"agent_100k", [][]byte{agentMessagesBody(32, 30)}},
		{"claude_code", history},
	}
}

func BenchmarkParseRequest(b *testing.B) {
	for _, tc := range parseCases() {
		b.Run(tc.name, func(b *testing.B) {
			var size int
			for _, body := range tc.bodies {
				size += len(body)
			}
			b.SetBytes(int64(size / len(tc.bodies)))
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				if _, err := ParseRequest(tc.bodies[i%len(tc.bodies)]); err != nil {
					b.Fatal(err)
				}
				i++
			}
		})
	}
}
