package openaichat

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestEncodeRequestProducesExpectedJSON(t *testing.T) {
	strict := true
	notStrict := false
	escaping := "a\"b\\c\nd\te\rf\bg\fh\u2028\u2029<script>&</script>\x01\xff"
	escaped, err := json.Marshal(escaping)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name       string
		req        llm.Request
		wantBody   string
		wantLosses []llm.Loss
		wantErr    bool
	}{
		{
			name: "streaming_with_options_and_tools",
			req: llm.Request{
				Model:  "gpt-4o",
				Stream: true,
				Items: []llm.Item{
					{Type: llm.ItemTypeMessage, Role: llm.RoleSystem, Content: []llm.Part{{Type: llm.PartText, Text: "Be brief."}}, TextContent: true},
					{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{
						{Type: llm.PartText, Text: "Check Oslo."},
						{Type: llm.PartImage, URL: "https://example.com/a.png", Detail: "low"},
					}},
					{Type: llm.ItemTypeToolCall, CallID: "call_1", Name: "get_weather", Arguments: `{"city":"Oslo"}`},
					{Type: llm.ItemTypeToolResult, CallID: "call_1", Output: "4C rain"},
				},
				Tools: []llm.Tool{{
					Name:        "get_weather",
					Description: "Weather",
					Parameters:  json.RawMessage(`{"type":"object"}`),
					Strict:      &strict,
				}},
				Options: llm.Options{
					MaxOutputTokens:   ptr(64),
					Temperature:       ptrF(0.5),
					TopP:              ptrF(0.9),
					Stop:              []string{"END"},
					ParallelToolCalls: &notStrict,
					ToolChoice:        &llm.ToolChoice{Mode: llm.ToolChoiceTool, Name: "get_weather"},
					ReasoningEffort:   "high",
				},
			},
			wantBody: `{"model":"gpt-4o","messages":[{"role":"system","content":"Be brief."},{"role":"user","content":[{"type":"text","text":"Check Oslo."},{"type":"image_url","image_url":{"url":"https://example.com/a.png","detail":"low"}}]},{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"Oslo\"}"}}]},{"role":"tool","content":"4C rain","tool_call_id":"call_1"}],"stream":true,"stream_options":{"include_usage":true},"max_tokens":64,"temperature":0.5,"top_p":0.9,"stop":["END"],"tools":[{"type":"function","function":{"name":"get_weather","description":"Weather","parameters":{"type":"object"},"strict":true}}],"tool_choice":{"function":{"name":"get_weather"},"type":"function"},"parallel_tool_calls":false,"reasoning_effort":"high"}`,
		},
		{
			name: "non_streaming_with_reasoning_and_custom_call",
			req: llm.Request{
				Model: "m",
				Items: []llm.Item{
					{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "hi"}}, TextContent: true},
					{Type: llm.ItemTypeReasoning, Text: "thinking"},
					{Type: llm.ItemTypeToolCall, CallID: "c1", Name: "patch", Arguments: "*** Begin", Custom: true},
					{Type: llm.ItemTypeToolResult, CallID: "c1", Output: "ok"},
				},
			},
			wantBody: `{"model":"m","messages":[{"role":"user","content":"hi"},{"role":"assistant","reasoning_content":"thinking","tool_calls":[{"id":"c1","type":"custom","custom":{"name":"patch","input":"*** Begin"}}]},{"role":"tool","content":"ok","tool_call_id":"c1"}],"stream":false}`,
		},
		{
			name: "empty_assistant_content_becomes_empty_string",
			req: llm.Request{
				Model: "m",
				Items: []llm.Item{
					{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "hi"}}, TextContent: true},
					{Type: llm.ItemTypeMessage, Role: llm.RoleAssistant},
				},
			},
			wantBody: `{"model":"m","messages":[{"role":"user","content":"hi"},{"role":"assistant","content":""}],"stream":false}`,
		},
		{
			name: "assistant_text_after_tool_call_merges_with_loss",
			req: llm.Request{
				Model: "m",
				Items: []llm.Item{
					{Type: llm.ItemTypeToolCall, CallID: "c1", Name: "f", Arguments: "{}"},
					{Type: llm.ItemTypeMessage, Role: llm.RoleAssistant, Content: []llm.Part{{Type: llm.PartText, Text: "after"}}},
				},
			},
			wantBody: `{"model":"m","messages":[{"role":"assistant","content":"after","tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{}"}}]}],"stream":false}`,
			wantLosses: []llm.Loss{{
				Kind:   llm.LossApproximated,
				Path:   "items[1]",
				Detail: "assistant text after tool calls sent in the message with the calls",
			}},
		},
		{
			name: "response_format_json_schema",
			req: llm.Request{
				Model: "m",
				Items: []llm.Item{
					{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "hi"}}, TextContent: true},
				},
				Options: llm.Options{
					ResponseFormat: &llm.ResponseFormat{
						Type:        llm.ResponseFormatJSONSchema,
						Name:        "r",
						Description: "d",
						Schema:      json.RawMessage(`{"type":"object"}`),
						Strict:      &strict,
					},
				},
			},
			wantBody: `{"model":"m","messages":[{"role":"user","content":"hi"}],"stream":false,"response_format":{"type":"json_schema","json_schema":{"name":"r","description":"d","schema":{"type":"object"},"strict":true}}}`,
		},
		{
			name: "string_escaping_matches_encoding_json",
			req: llm.Request{
				Model: "m",
				Items: []llm.Item{
					{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: escaping}}, TextContent: true},
				},
			},
			wantBody: `{"model":"m","messages":[{"role":"user","content":` + string(escaped) + `}],"stream":false}`,
		},
		{
			name: "file_and_audio_parts",
			req: llm.Request{
				Model: "m",
				Items: []llm.Item{
					{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{
						{Type: llm.PartFile, FileData: "data:text/plain;base64,AA==", Filename: "a.txt"},
						{Type: llm.PartFile, FileData: "data:audio/wav;base64,AAAA"},
					}},
				},
			},
			wantBody: `{"model":"m","messages":[{"role":"user","content":[{"type":"file","file":{"file_data":"data:text/plain;base64,AA==","filename":"a.txt"}},{"type":"input_audio","input_audio":{"data":"AAAA","format":"wav"}}]}],"stream":false}`,
		},
		{
			name: "same_format_origin_and_native_fields_kept",
			req: llm.Request{
				Model:  "m",
				Origin: &llm.Origin{Format: llm.FormatOpenAIChat, Raw: json.RawMessage(`{"metadata":{"team":"a"}}`)},
				Tools: []llm.Tool{{
					Type:   llm.ToolNative,
					Origin: &llm.Origin{Format: llm.FormatOpenAIChat, Path: "tools[0]", Raw: json.RawMessage(`{"type":"custom","custom":{"name":"patch"}}`)},
				}},
				Items: []llm.Item{{
					Type:        llm.ItemTypeMessage,
					Role:        llm.RoleUser,
					TextContent: true,
					Content:     []llm.Part{{Type: llm.PartText, Text: "hi"}},
					Origin:      &llm.Origin{Format: llm.FormatOpenAIChat, Path: "messages[0]", Raw: json.RawMessage(`{"name":"alice"}`)},
				}},
			},
			wantBody: `{"messages":[{"content":"hi","name":"alice","role":"user"}],"metadata":{"team":"a"},"model":"m","stream":false,"tools":[{"type":"custom","custom":{"name":"patch"}}]}`,
		},
		{
			name: "foreign_native_tool_and_item_dropped_with_losses",
			req: llm.Request{
				Model: "m",
				Tools: []llm.Tool{{
					Type:   llm.ToolNative,
					Origin: &llm.Origin{Format: llm.FormatAnthropicMessages, Path: "tools[0]", Raw: json.RawMessage(`{"type":"computer"}`)},
				}},
				Items: []llm.Item{
					{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "hi"}}, TextContent: true},
					{Type: llm.ItemTypeNative, Origin: &llm.Origin{Format: llm.FormatAnthropicMessages, Path: "messages[1]"}},
				},
			},
			wantBody: `{"model":"m","messages":[{"role":"user","content":"hi"}],"stream":false}`,
			wantLosses: []llm.Loss{
				{Kind: llm.LossDropped, Path: "tools[0]", Detail: "Chat Completions has no such tool"},
				{Kind: llm.LossDropped, Path: "messages[1]", Detail: "Chat Completions has no such item"},
			},
		},
		{
			name: "gemini_thought_signature_translated_on_tool_call",
			req: llm.Request{
				Model: "m",
				Items: []llm.Item{{
					Type:      llm.ItemTypeToolCall,
					CallID:    "c1",
					Name:      "f",
					Arguments: `{"a":1}`,
					Origin:    &llm.Origin{Format: llm.FormatGeminiGenerate, Path: "p", Raw: json.RawMessage(`{"thoughtSignature":"sig","x":1}`)},
				}},
			},
			wantBody: `{"model":"m","messages":[{"role":"assistant","tool_calls":[{"extra_content":{"google":{"thought_signature":"sig"}},"function":{"name":"f","arguments":"{\"a\":1}"},"id":"c1","type":"function"}]}],"stream":false}`,
			wantLosses: []llm.Loss{{
				Kind:   llm.LossDropped,
				Path:   "p.x",
				Detail: "no place for it in openai.chat",
			}},
		},
		{
			name: "unknown_item_type_fails",
			req: llm.Request{
				Model: "m",
				Items: []llm.Item{{Type: "bogus"}},
			},
			wantErr: true,
		},
		{
			name: "user_turn_with_only_unsendable_part_fails",
			req: llm.Request{
				Model: "m",
				Items: []llm.Item{{
					Type:    llm.ItemTypeMessage,
					Role:    llm.RoleUser,
					Content: []llm.Part{{Type: llm.PartImage, FileID: "f1"}},
				}},
			},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, losses, err := EncodeRequest(tc.req)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("EncodeRequest succeeded with %s, want error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("EncodeRequest: %v", err)
			}
			if string(got) != tc.wantBody {
				t.Fatalf("body =\n  %s\nwant:\n  %s", got, tc.wantBody)
			}
			if !reflect.DeepEqual(losses, tc.wantLosses) {
				t.Fatalf("losses = %+v, want %+v", losses, tc.wantLosses)
			}
		})
	}
}

func TestEncodeBodyFastMatchesMarshal(t *testing.T) {
	strict := true
	text := "hello\n<world>\u2028\xff"
	empty := ""

	cases := []struct {
		name string
		out  outRequest
		msgs []*outMessage
	}{
		{
			name: "minimal",
			out:  outRequest{Model: "gpt-4o"},
			msgs: []*outMessage{
				{Role: llm.RoleUser, Content: "hi"},
			},
		},
		{
			name: "full_fields_and_escapes",
			out: outRequest{
				Model: "m\"1",
				outTail: outTail{
					tailHead: tailHead{
						Stream: true,
						StreamOptions: &struct {
							IncludeUsage bool `json:"include_usage"`
						}{IncludeUsage: true},
						MaxTokens:   ptr(128),
						Temperature: ptrF(0.25),
						TopP:        ptrF(0.8),
						Stop:        []string{"A", "B"},
					},
					Tools: []json.RawMessage{
						json.RawMessage(`{"type":"function","function":{"name":"f","parameters":{"type":"object"}}}`),
					},
					tailRest: tailRest{
						ToolChoice:        map[string]any{"type": "function", "function": map[string]string{"name": "f"}},
						ParallelToolCalls: &strict,
						ResponseFormat:    map[string]string{"type": "json_object"},
						ReasoningEffort:   "medium",
						ServiceTier:       "auto",
						Verbosity:         "low",
						N:                 ptr(2),
						WebSearchOptions:  json.RawMessage(`{"search_context_size":"low"}`),
					},
				},
			},
			msgs: []*outMessage{
				{Role: llm.RoleSystem, Content: text},
				{Role: llm.RoleUser, Content: []json.RawMessage{
					partJSON(outPart{Type: "text", Text: &text}, nil),
					partJSON(outPart{Type: "image_url", ImageURL: &struct {
						URL    string `json:"url"`
						Detail string `json:"detail,omitempty"`
					}{URL: "https://e/a.png", Detail: "high"}}, nil),
					partJSON(outPart{Type: "file", File: &struct {
						FileID   string `json:"file_id,omitempty"`
						FileData string `json:"file_data,omitempty"`
						Filename string `json:"filename,omitempty"`
					}{FileID: "f1", FileData: "data:text/plain;base64,AA==", Filename: "a.txt"}}, nil),
					partJSON(outPart{Type: "input_audio", InputAudio: &chatInputAudio{Data: "AAAA", Format: "wav"}}, nil),
				}},
				{
					Role:             llm.RoleAssistant,
					Content:          &empty,
					ReasoningContent: "thought",
					ToolCalls: []json.RawMessage{
						chatToolCallJSON(chatToolCall{ID: "c1", Type: "function", Function: struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						}{Name: "f", Arguments: `{"k":"v"}`}}, nil),
						customToolCallJSON(customToolCall{ID: "c2", Type: "custom", Custom: struct {
							Name  string `json:"name"`
							Input string `json:"input"`
						}{Name: "patch", Input: "diff"}}, nil),
					},
				},
				{Role: "tool", Content: "done", ToolCallID: "c1"},
				{Role: llm.RoleAssistant, Content: (*string)(nil)},
				{Role: llm.RoleUser, Content: ([]json.RawMessage)(nil)},
			},
		},
		{
			name: "message_with_raw_falls_back_to_merge",
			out:  outRequest{Model: "m"},
			msgs: []*outMessage{
				{Role: llm.RoleUser, Content: "hi", raw: json.RawMessage(`{"name":"alice"}`)},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fast, err := encodeBodyFast(&tc.out, tc.msgs)
			if err != nil {
				t.Fatalf("encodeBodyFast: %v", err)
			}
			refOut := tc.out
			refOut.Messages = make([]json.RawMessage, len(tc.msgs))
			for i, m := range tc.msgs {
				refOut.Messages[i] = marshal(m, m.raw)
			}
			want, err := json.Marshal(refOut)
			if err != nil {
				t.Fatalf("json.Marshal: %v", err)
			}
			if !bytes.Equal(fast, want) {
				t.Fatalf("encodeBodyFast =\n  %s\njson.Marshal =\n  %s", fast, want)
			}
		})
	}
}

func TestEncodeRequestParsesAndRoundTrips(t *testing.T) {
	bodies := []struct {
		name string
		body string
		want string
	}{
		{
			name: "parse_then_encode_keeps_fields",
			body: `{"model":"m","stream":true,"max_tokens":50,"temperature":0.5,"stop":"END","metadata":{"team":"a"},"tools":[{"type":"function","function":{"name":"get_weather","description":"Weather","parameters":{"type":"object"}}}],"messages":[{"role":"system","content":"Be brief."},{"role":"user","content":[{"type":"text","text":"Weather?"},{"type":"image_url","image_url":{"url":"https://example.com/a.png","detail":"low"}},{"type":"input_audio","input_audio":{"data":"AAAA","format":"wav"}}]},{"role":"assistant","content":"Checking.","tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"Oslo\"}"}}]},{"role":"tool","tool_call_id":"call_1","content":"4C rain"}]}`,
			want: `{"max_tokens":50,"messages":[{"role":"system","content":"Be brief."},{"role":"user","content":[{"type":"text","text":"Weather?"},{"type":"image_url","image_url":{"url":"https://example.com/a.png","detail":"low"}},{"type":"input_audio","input_audio":{"data":"AAAA","format":"wav"}}]},{"role":"assistant","content":"Checking.","tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"Oslo\"}"}}]},{"role":"tool","content":"4C rain","tool_call_id":"call_1"}],"metadata":{"team":"a"},"model":"m","stop":["END"],"stream":true,"stream_options":{"include_usage":true},"temperature":0.5,"tools":[{"type":"function","function":{"name":"get_weather","description":"Weather","parameters":{"type":"object"}}}]}`,
		},
		{
			name: "stream_options_kept_when_streaming",
			body: `{"model":"m","stream":true,"stream_options":{"include_usage":true,"include_obfuscation":false},"messages":[{"role":"user","content":"hi"}]}`,
			want: `{"messages":[{"role":"user","content":"hi"}],"model":"m","stream":true,"stream_options":{"include_obfuscation":false,"include_usage":true}}`,
		},
	}

	for _, tc := range bodies {
		t.Run(tc.name, func(t *testing.T) {
			req, err := ParseRequest([]byte(tc.body))
			if err != nil {
				t.Fatalf("ParseRequest: %v", err)
			}
			got, losses, err := EncodeRequest(req)
			if err != nil {
				t.Fatalf("EncodeRequest: %v", err)
			}
			if len(losses) != 0 {
				t.Fatalf("losses = %+v, want none", losses)
			}
			if string(got) != tc.want {
				t.Fatalf("body =\n  %s\nwant:\n  %s", got, tc.want)
			}
		})
	}
}

func ptr[T any](v T) *T       { return &v }
func ptrF(v float64) *float64 { return &v }
