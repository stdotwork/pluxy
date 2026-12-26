package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
	"github.com/stdotwork/pluxy/sdk/format/geminigenerate"
	"github.com/stdotwork/pluxy/sdk/format/openaichat"
	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol/nativeonly"
)

func TestPassthroughBodiesMatchWithoutParsedForm(t *testing.T) {
	cases := []struct {
		name   string
		format string
		parse  func([]byte) (llm.Request, error)
		body   []byte
	}{
		{
			name:   "messages",
			format: llm.FormatAnthropicMessages,
			parse:  anthropicmessages.ParseRequest,
			body:   []byte(`{"model":"claude-sonnet-4-6","max_tokens":1024,"system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=1"},{"type":"text","text":"be brief"}],"messages":[{"role":"user","content":"hi"}]}`),
		},
		{
			name:   "chat",
			format: llm.FormatOpenAIChat,
			parse:  openaichat.ParseRequest,
			body:   []byte(`{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object"}}}]}`),
		},
		{
			name:   "responses",
			format: llm.FormatOpenAIResponses,
			parse:  openairesponses.ParseRequest,
			body:   []byte(`{"model":"gpt-5","input":[{"role":"user","content":[{"type":"input_text","text":"hi"}]}]}`),
		},
		{
			name:   "gemini",
			format: llm.FormatGeminiGenerate,
			parse: func(b []byte) (llm.Request, error) {
				return geminigenerate.ParseRequest("gemini-2.5-pro", false, b)
			},
			body: []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`),
		},
	}
	s := settings{BaseURL: "https://example.test/v1"}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			full, err := tc.parse(tc.body)
			if err != nil {
				t.Fatal(err)
			}
			bare := nativeonly.Strip(full)
			if err := ensureParsed(&bare, tc.format); err != nil {
				t.Fatal(err)
			}
			if len(bare.Items) != 0 || len(bare.Tools) != 0 || bare.Origin != nil {
				t.Fatalf("ensureParsed parsed pass-through request")
			}
			wantBody, wantTr, wantErr := upstreamBodyFor(full, tc.format, s, "acc-1")
			gotBody, gotTr, gotErr := upstreamBodyFor(bare, tc.format, s, "acc-1")
			if (wantErr == nil) != (gotErr == nil) || wantErr != nil && wantErr.Error() != gotErr.Error() {
				t.Fatalf("error = %v, want %v", gotErr, wantErr)
			}
			if !bytes.Equal(gotBody, wantBody) {
				t.Errorf("body differs:\n got %s\nwant %s", gotBody, wantBody)
			}
			if !reflect.DeepEqual(gotTr, wantTr) {
				t.Errorf("translation = %+v, want %+v", gotTr, wantTr)
			}
			if wantReply, gotReply := replyNames(full, wantTr), replyNames(bare, gotTr); !reflect.DeepEqual(gotReply, wantReply) {
				t.Errorf("replyNames = %v, want %v", gotReply, wantReply)
			}
		})
	}
}

func TestEnsureParsedTranslatesAndErrorsOnInvalidNativeBody(t *testing.T) {
	chatBody := []byte(`{"model":"claude-sonnet-4-6","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"lookup","description":"find","parameters":{"type":"object","properties":{"q":{"type":"string"}}}}}]}`)
	full, err := openaichat.ParseRequest(chatBody)
	if err != nil {
		t.Fatal(err)
	}
	bare := nativeonly.Strip(full)
	if err := ensureParsed(&bare, llm.FormatAnthropicMessages); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(bare.Items, full.Items) || !reflect.DeepEqual(bare.Tools, full.Tools) {
		t.Fatalf("parsed request differs from direct parse")
	}
	s := settings{BaseURL: "https://example.test/v1"}
	want, wantTr, err := upstreamBody(full, llm.FormatAnthropicMessages, s)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		got, gotTr, err := upstreamBodyFor(bare, llm.FormatAnthropicMessages, s, "acc-cache")
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("call %d body differs:\n got %s\nwant %s", i, got, want)
		}
		if !reflect.DeepEqual(gotTr, wantTr) {
			t.Fatalf("call %d translation = %+v, want %+v", i, gotTr, wantTr)
		}
	}

	bad := llm.Request{
		Model:  "claude-sonnet-4-6",
		Native: &llm.Native{Format: llm.FormatOpenAIChat, Body: json.RawMessage(`{"messages":"bad"}`)},
	}
	err = ensureParsed(&bad, llm.FormatAnthropicMessages)
	llmErr, ok := err.(*llm.Error)
	if !ok || llmErr.Code != llm.CodeInternal {
		t.Fatalf("bad body err = %v, want CodeInternal", err)
	}
}

func TestStoredFileNotHereParsesStrippedPassthroughRequest(t *testing.T) {
	body := []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":[{"type":"file","file":{"file_id":"file-abc12345"}}]}]}`)
	full, err := openaichat.ParseRequest(body)
	if err != nil {
		t.Fatal(err)
	}
	bare := nativeonly.Strip(full)
	upstreamErr := &llm.Error{
		Code:   llm.CodeInvalidRequest,
		Status: http.StatusNotFound,
		Raw:    json.RawMessage(`{"error":{"message":"file-abc12345 not found"}}`),
	}
	got := storedFileNotHere(upstreamErr, bare).(*llm.Error)
	if got.Code != llm.CodeUnsupported || got.Scope != llm.ScopeCredential || !got.Retryable {
		t.Fatalf("storedFileNotHere = %+v, want retryable credential unsupported", got)
	}
}

func TestWithStreamUsageMatchesEncodingJSON(t *testing.T) {
	bodies := []string{
		`{"model":"m","stream":true,"messages":[{"role":"user","content":"<hi> & bye"}]}`,
		`{"model":"m","stream":true,"stream_options":null,"messages":[{"role":"user","content":"hi"}]}`,
		`{"model":"m","stream":true,"stream_options":{"include_usage":false,"other":1},"messages":[{"role":"user","content":"hi"}]}`,
		`{"model":"m","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hi"}]}`,
		`{}`,
		` { "model" : "m" , "stream_options" : {} } `,
		`{"stream\u005foptions":null,"model":"m"}`,
	}
	for _, raw := range bodies {
		got := withStreamUsage([]byte(raw))
		var top map[string]any
		if err := json.Unmarshal(got, &top); err != nil {
			t.Fatalf("invalid json from %s: %v", raw, err)
		}
		opts, ok := top["stream_options"].(map[string]any)
		if !ok || opts["include_usage"] != true {
			t.Fatalf("stream_options missing include_usage=true in %s", got)
		}
		var want map[string]any
		if err := json.Unmarshal([]byte(raw), &want); err != nil {
			t.Fatal(err)
		}
		if had, ok := want["stream_options"].(map[string]any); ok {
			had["include_usage"] = true
		} else {
			want["stream_options"] = map[string]any{"include_usage": true}
		}
		if !reflect.DeepEqual(top, want) {
			t.Errorf("withStreamUsage(%s) = %s changed more than stream_options", raw, got)
		}
	}
}

func benchChatBody(tools int) []byte {
	var b strings.Builder
	b.WriteString(`{"model":"bench-messages","stream":true,"tools":[`)
	for i := range tools {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"type":"function","function":{"name":"tool_%d","description":"Tool %d for testing schema caching","parameters":{"type":"object","properties":{"path":{"type":"string"},"limit":{"type":"integer"},"flags":{"type":"array","items":{"type":"string"}}},"required":["path"]}}}`, i, i)
	}
	b.WriteString(`],"messages":[{"role":"user","content":"run a check"}]}`)
	return []byte(b.String())
}

func BenchmarkChatToMessagesBody(b *testing.B) {
	req, err := openaichat.ParseRequest(benchChatBody(20))
	if err != nil {
		b.Fatal(err)
	}
	s := settings{BaseURL: "https://example.test/v1"}
	b.Run("uncached", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, _, err := upstreamBodyFor(req, llm.FormatAnthropicMessages, s, ""); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("cached", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, _, err := upstreamBodyFor(req, llm.FormatAnthropicMessages, s, "bench-acc"); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkWithStreamUsage(b *testing.B) {
	body := benchChatBody(20)
	b.ReportAllocs()
	for b.Loop() {
		_ = withStreamUsage(body)
	}
}
