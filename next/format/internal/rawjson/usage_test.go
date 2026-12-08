package rawjson

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestUsageLosses(t *testing.T) {
	if got := UsageLosses(nil, llm.FormatOpenAIChat); got != nil {
		t.Errorf("nil usage = %v, want nil", got)
	}
	if got := UsageLosses(&llm.Usage{}, llm.FormatOpenAIChat); got != nil {
		t.Errorf("empty raw = %v, want nil", got)
	}

	cases := []struct {
		name      string
		u         *llm.Usage
		upFormat  string
		uncarried []UsageField
		want      []string
	}{
		{
			name: "messages_documented",
			u: &llm.Usage{
				InputTokens:           llm.Int64(6197),
				OutputTokens:          llm.Int64(503),
				CachedInputTokens:     llm.Int64(2051),
				CacheWriteInputTokens: llm.Int64(2051),
				ReasoningTokens:       llm.Int64(0),
				Raw: json.RawMessage(`{
					"cache_creation":{"ephemeral_1h_input_tokens":0,"ephemeral_5m_input_tokens":0},
					"cache_creation_input_tokens":2051,
					"cache_read_input_tokens":2051,
					"inference_geo":"global",
					"input_tokens":2095,
					"output_tokens":503,
					"output_tokens_details":{"thinking_tokens":0},
					"server_tool_use":{"web_fetch_requests":2,"web_search_requests":0},
					"service_tier":"standard",
					"speed":"standard"
				}`),
			},
			upFormat: llm.FormatAnthropicMessages,
			want:     []string{"inference_geo", "server_tool_use.web_fetch_requests", "service_tier", "speed"},
		},
		{
			name: "messages_uncarried_cache_write",
			u: &llm.Usage{
				InputTokens:           llm.Int64(22),
				OutputTokens:          llm.Int64(6),
				CacheWriteInputTokens: llm.Int64(10),
				Raw:                   json.RawMessage(`{"input_tokens":12,"output_tokens":6,"cache_creation_input_tokens":10}`),
			},
			upFormat:  llm.FormatAnthropicMessages,
			uncarried: []UsageField{UsageCacheWrite},
			want:      []string{"cache_creation_input_tokens"},
		},
		{
			name: "gemini_all_carried",
			u: &llm.Usage{
				InputTokens:       llm.Int64(20),
				OutputTokens:      llm.Int64(10),
				CachedInputTokens: llm.Int64(5),
				ReasoningTokens:   llm.Int64(4),
				Raw:               json.RawMessage(`{"promptTokenCount":15,"toolUsePromptTokenCount":5,"candidatesTokenCount":6,"thoughtsTokenCount":4,"totalTokenCount":30,"cachedContentTokenCount":5}`),
			},
			upFormat: llm.FormatGeminiGenerate,
			want:     nil,
		},
		{
			name: "chat_nested_extra_and_zero_like_values",
			u: &llm.Usage{
				InputTokens:       llm.Int64(12),
				OutputTokens:      llm.Int64(6),
				CachedInputTokens: llm.Int64(4),
				Raw: json.RawMessage(`{
					"prompt_tokens":12,
					"completion_tokens":6,
					"total_tokens":18,
					"prompt_tokens_details":{"cached_tokens":4,"audio_tokens":5},
					"zero_int":0,
					"zero_float":0.0,
					"empty_str":"",
					"empty_arr":[],
					"empty_obj":{},
					"null_val":null,
					"false_val":false,
					"non_empty_arr":[{"a":1}],
					"true_val":true
				}`),
			},
			upFormat: llm.FormatOpenAIChat,
			want:     []string{"non_empty_arr", "prompt_tokens_details.audio_tokens", "true_val"},
		},
		{
			name: "responses_all_carried",
			u: &llm.Usage{
				InputTokens:           llm.Int64(10),
				OutputTokens:          llm.Int64(8),
				CachedInputTokens:     llm.Int64(2),
				CacheWriteInputTokens: llm.Int64(3),
				ReasoningTokens:       llm.Int64(4),
				Raw:                   json.RawMessage(`{"input_tokens":10,"output_tokens":8,"total_tokens":18,"input_tokens_details":{"cached_tokens":2,"cache_write_tokens":3},"output_tokens_details":{"reasoning_tokens":4}}`),
			},
			upFormat: llm.FormatOpenAIResponses,
			want:     nil,
		},
		{
			name: "optional_field_nil_reported_lost",
			u: &llm.Usage{
				InputTokens:  llm.Int64(5),
				OutputTokens: llm.Int64(9),
				Raw:          json.RawMessage(`{"prompt_tokens":5,"completion_tokens":9,"completion_tokens_details":{"reasoning_tokens":4}}`),
			},
			upFormat: llm.FormatOpenAIChat,
			want:     []string{"completion_tokens_details.reasoning_tokens"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := UsageLosses(tc.u, tc.upFormat, tc.uncarried...)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("UsageLosses() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestMessagesBlockType(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{`{"type":"content_block_start","index":0,"content_block":{"type":"redacted_thinking","data":"abc"}}`, "redacted_thinking"},
		{`{"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use"}}`, "server_tool_use"},
		{`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`, ""},
		{`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`, ""},
		{`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use"}}`, ""},
		{`{"type":"content_block_start","index":0,"content_block":{}}`, ""},
		{`{"type":"content_block_delta","index":0,"content_block":{"type":"redacted_thinking"}}`, ""},
		{`{"type":"ping"}`, ""},
		{`not json`, ""},
	}
	for _, tc := range cases {
		if got := MessagesBlockType(json.RawMessage(tc.raw)); got != tc.want {
			t.Errorf("MessagesBlockType(%s) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}
