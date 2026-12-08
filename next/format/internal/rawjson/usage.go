package rawjson

import (
	"bytes"
	"encoding/json"
	"slices"

	"github.com/stdotwork/pluxy/next/llm"
)

type UsageField int

const (
	UsageInput UsageField = iota + 1
	UsageOutput
	UsageCached
	UsageCacheWrite
	UsageReasoning
	UsageTotal
)

var carriedUsageKeys = map[string]map[string]UsageField{
	llm.FormatOpenAIChat: {
		"prompt_tokens":                              UsageInput,
		"completion_tokens":                          UsageOutput,
		"total_tokens":                               UsageTotal,
		"prompt_tokens_details.cached_tokens":        UsageCached,
		"prompt_tokens_details.cache_write_tokens":   UsageCacheWrite,
		"completion_tokens_details.reasoning_tokens": UsageReasoning,
	},
	llm.FormatOpenAIResponses: {
		"input_tokens":                            UsageInput,
		"output_tokens":                           UsageOutput,
		"total_tokens":                            UsageTotal,
		"input_tokens_details.cached_tokens":      UsageCached,
		"input_tokens_details.cache_write_tokens": UsageCacheWrite,
		"output_tokens_details.reasoning_tokens":  UsageReasoning,
	},
	llm.FormatAnthropicMessages: {
		"input_tokens":                          UsageInput,
		"output_tokens":                         UsageOutput,
		"cache_read_input_tokens":               UsageCached,
		"cache_creation_input_tokens":           UsageCacheWrite,
		"output_tokens_details.thinking_tokens": UsageReasoning,
	},
	llm.FormatGeminiGenerate: {
		"promptTokenCount":        UsageInput,
		"toolUsePromptTokenCount": UsageInput,
		"candidatesTokenCount":    UsageOutput,
		"thoughtsTokenCount":      UsageReasoning,
		"totalTokenCount":         UsageTotal,
		"cachedContentTokenCount": UsageCached,
	},
}

func UsageLosses(u *llm.Usage, upFormat string, uncarried ...UsageField) []string {
	if u == nil || len(u.Raw) == 0 {
		return nil
	}
	root := Object(u.Raw)
	if len(root) == 0 {
		return nil
	}
	known := carriedUsageKeys[upFormat]
	var out []string
	var walk func(prefix string, m map[string]json.RawMessage)
	walk = func(prefix string, m map[string]json.RawMessage) {
		for k, v := range m {
			path := Join(prefix, k)
			if child := Object(v); child != nil {
				if len(child) > 0 {
					walk(path, child)
				}
				continue
			}
			if isZeroUsageValue(v) {
				continue
			}
			if f, ok := known[path]; ok && usageFieldCarried(u, f, uncarried) {
				continue
			}
			out = append(out, path)
		}
	}
	walk("", root)
	slices.Sort(out)
	return out
}

func usageFieldCarried(u *llm.Usage, f UsageField, uncarried []UsageField) bool {
	if slices.Contains(uncarried, f) {
		return false
	}
	switch f {
	case UsageCached:
		return u.CachedInputTokens != nil
	case UsageCacheWrite:
		return u.CacheWriteInputTokens != nil
	case UsageReasoning:
		return u.ReasoningTokens != nil
	default:
		return true
	}
}

func isZeroUsageValue(raw json.RawMessage) bool {
	v := bytes.TrimSpace(raw)
	if len(v) == 0 {
		return true
	}
	switch v[0] {
	case 'n':
		return bytes.Equal(v, []byte("null"))
	case 'f':
		return bytes.Equal(v, []byte("false"))
	case '"':
		return bytes.Equal(v, []byte(`""`))
	case '[':
		return len(v) >= 2 && v[len(v)-1] == ']' && len(bytes.TrimSpace(v[1:len(v)-1])) == 0
	case '{':
		return len(v) >= 2 && v[len(v)-1] == '}' && len(bytes.TrimSpace(v[1:len(v)-1])) == 0
	case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		var n float64
		return json.Unmarshal(v, &n) == nil && n == 0
	}
	return false
}

func MessagesBlockType(raw json.RawMessage) string {
	var ev struct {
		Type         string `json:"type"`
		ContentBlock struct {
			Type string `json:"type"`
		} `json:"content_block"`
	}
	if json.Unmarshal(raw, &ev) != nil || ev.Type != "content_block_start" {
		return ""
	}
	switch ev.ContentBlock.Type {
	case "", "text", "thinking", "tool_use":
		return ""
	default:
		return ev.ContentBlock.Type
	}
}
