package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const benchClaudeAccount = "bench-claude"

func claudeScenarios(bodyKB int, setRequests bool, requests int) []ScenarioSpec {
	stream := func(name string, chat bool) ScenarioSpec {
		s := ScenarioSpec{Name: name, Claude: true, Translate: chat, Stream: true, Concurrency: 1, Requests: 30, BodyKB: bodyKB,
			TTFT: 100 * time.Millisecond, Chunks: 50, Interval: 10 * time.Millisecond}
		if setRequests {
			s.Requests = requests
		}
		return s
	}
	throughput := func(name string, chat bool) ScenarioSpec {
		return ScenarioSpec{Name: name, Claude: true, Translate: chat, Concurrency: 16, Duration: 10 * time.Second, BodyKB: bodyKB}
	}
	return []ScenarioSpec{
		stream("claude-chat", true),
		stream("claude-pass", false),
		throughput("claude-chat-throughput", true),
		throughput("claude-pass-throughput", false),
	}
}

func buildClaudeExtension(moduleRoot, binDir string) (manifest string, err error) {
	dir := filepath.Join(binDir, "claude")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	cmd := exec.Command("go", "build", "-buildvcs=false", "-o", filepath.Join(dir, binaryName("pluxy-claude")), "./extensions/claude")
	cmd.Dir = moduleRoot
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("building ./extensions/claude: %w\n%s", err, out)
	}
	b, err := json.Marshal(map[string]any{
		"manifest_version": 0,
		"id":               "pluxy/claude",
		"version":          "0.1.0",
		"protocol":         []int{0},
		"programs":         map[string]string{runtime.GOOS + "/" + runtime.GOARCH: binaryName("pluxy-claude")},
	})
	if err != nil {
		return "", err
	}
	manifest = filepath.Join(dir, "pluxy-extension.json")
	return manifest, os.WriteFile(manifest, b, 0o644)
}

func (k *proxyKit) startClaudeCore() (*runningProxy, error) {
	if k.claude == "" {
		return nil, errors.New("the Claude extension was not built")
	}
	dir := filepath.Join(k.scratchDir, "claude-core")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	cfgPath := filepath.Join(dir, "config.json")
	if _, err := writeCoreConfigFor(cfgPath, map[string]any{"manifest": k.claude, "accounts": []any{map[string]any{
		"id":         benchClaudeAccount,
		"models":     []string{k.claudeModel},
		"settings":   map[string]any{"base_url": strings.TrimSuffix(k.mockBaseURL, "/v1")},
		"credential": map[string]any{"kind": "api_key", "api_key": benchUpstreamKey},
	}}}); err != nil {
		return nil, err
	}
	proc, err := startCoreProcess(k.coreBin, cfgPath, nil)
	if err != nil {
		return nil, err
	}
	return &runningProxy{URL: proc.BaseURL, Key: benchClientKey, PID: proc.PID, proc: proc}, nil
}

func BuildAgentTemplate(chat bool, model string, stream bool, targetKB, replyBytes int) (*RequestTemplate, error) {
	system := strings.Repeat("You are a coding agent working in a software repository. Follow its conventions, read files before editing them, and run the tests after every change. ", 6)
	turnText := strings.Repeat("The agent read the file and found the handler it was asked about, then checked its callers and tests. ", 8)
	last := "Please provide the next delta response for request " + string(placeholderToken) + replySizeToken(replyBytes)
	var tools []map[string]any
	for _, tl := range benchTools() {
		schema := map[string]any{"type": "object", "properties": tl.Properties, "required": tl.Required}
		if chat {
			tools = append(tools, map[string]any{"type": "function", "function": map[string]any{"name": tl.Name, "description": tl.Description, "parameters": schema}})
		} else {
			tools = append(tools, map[string]any{"name": tl.Name, "description": tl.Description, "input_schema": schema})
		}
	}
	makeDoc := func(turns int) ([]byte, error) {
		var msgs []map[string]any
		if chat {
			msgs = append(msgs, map[string]any{"role": "system", "content": system})
		}
		for i := range turns {
			id := fmt.Sprintf("call_%04d", i)
			args := map[string]any{"path": fmt.Sprintf("internal/server/file_%d.go", i)}
			if chat {
				argText, _ := json.Marshal(args)
				msgs = append(msgs,
					map[string]any{"role": "user", "content": turnText},
					map[string]any{"role": "assistant", "content": turnText, "tool_calls": []any{map[string]any{
						"id": id, "type": "function", "function": map[string]any{"name": "read_file", "arguments": string(argText)}}}},
					map[string]any{"role": "tool", "tool_call_id": id, "content": turnText})
			} else {
				msgs = append(msgs,
					map[string]any{"role": "user", "content": turnText},
					map[string]any{"role": "assistant", "content": []any{
						map[string]any{"type": "text", "text": turnText},
						map[string]any{"type": "tool_use", "id": id, "name": "read_file", "input": args}}},
					map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": turnText}}})
			}
		}
		msgs = append(msgs, map[string]any{"role": "user", "content": last})
		doc := map[string]any{"model": model, "stream": stream, "max_tokens": 1024, "tools": tools, "messages": msgs}
		if chat && stream {
			doc["stream_options"] = map[string]any{"include_usage": true}
		}
		if !chat {
			doc["system"] = system
		}
		return json.Marshal(doc)
	}
	turns := 0
	base, err := makeDoc(turns)
	for err == nil && len(base) < targetKB*1024 {
		turns++
		base, err = makeDoc(turns)
	}
	if err != nil {
		return nil, err
	}
	idx := bytes.Index(base, placeholderToken)
	if idx < 0 {
		return nil, fmt.Errorf("placeholder token missing in serialized agent payload")
	}
	return &RequestTemplate{raw: base, idOffset: idx + len("bm-req:")}, nil
}
