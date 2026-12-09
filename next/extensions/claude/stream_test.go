package main

import (
	"context"
	"io"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/claude/claudetest"
	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestReplyNames(t *testing.T) {
	req := llm.Request{
		Model: "claude-sonnet-4-6",
		Tools: []llm.Tool{
			{Type: llm.ToolFunction, Name: "ok_tool"},
			{Type: llm.ToolFunction, Name: "pkg.search"},
			{Type: llm.ToolFunction, Name: "a.b"},
			{Type: llm.ToolFunction, Name: "a/b"},
		},
	}

	if got := replyNames(req, &llm.Translation{Passthrough: true}); got != nil {
		t.Errorf("passthrough replyNames = %v, want nil", got)
	}

	forward := anthropicmessages.ToolNames(req)
	got := replyNames(req, &llm.Translation{Passthrough: false})
	want := map[string]string{}
	for from, to := range forward {
		want[to] = from
	}
	if len(want) != 3 {
		t.Fatalf("expected 3 renamed tools, got %v", forward)
	}
	if !maps.Equal(got, want) {
		t.Errorf("replyNames = %v, want %v", got, want)
	}
	if _, ok := got["ok_tool"]; ok {
		t.Errorf("unchanged tool ok_tool should not appear in %v", got)
	}
}

func TestGenerateStreamDeliversEventsAndMapsToolNames(t *testing.T) {
	srv := claudetest.New(t)
	srv.Messages = func(w http.ResponseWriter, r *http.Request, req claudetest.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Anthropic-Ratelimit-Requests-Remaining", "42")
		io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_s1\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"claude-sonnet-4-6\",\"content\":[],\"usage\":{\"input_tokens\":7,\"output_tokens\":0}}}\n\n")
		io.WriteString(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
		io.WriteString(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"hel\"}}\n\n")
		io.WriteString(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"lo\"}}\n\n")
		io.WriteString(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
		io.WriteString(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_1\",\"name\":\"mcp_read_file\",\"input\":{}}}\n\n")
		io.WriteString(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"path\\\":\\\"a.txt\\\"}\"}}\n\n")
		io.WriteString(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":1}\n\n")
		io.WriteString(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\",\"stop_sequence\":null},\"usage\":{\"output_tokens\":9}}\n\n")
		io.WriteString(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}

	ext := startExtension(t)
	account := protocol.Account{
		ID:         "claude-stream",
		Settings:   srv.Settings(""),
		Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: srv.IssueKey()},
	}
	req := llm.Request{
		Model:  "claude-sonnet-4-6",
		Stream: true,
		Items:  []llm.Item{{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "read a.txt"}}}},
		Tools:  []llm.Tool{{Type: llm.ToolFunction, Name: "mcp.read_file"}},
	}

	evs := events(t, ext.Generate(context.Background(), account, req))
	if end := evs[len(evs)-1]; end.Type != llm.EventFinish {
		t.Fatalf("ended with %+v, want finish", end)
	}

	var gotText strings.Builder
	var gotToolName string
	var gotTranslation bool
	var gotHeader string
	for _, ev := range evs {
		switch ev.Type {
		case llm.EventResponseStart:
			if ev.Response != nil {
				gotTranslation = ev.Response.Translation != nil && ev.Response.Translation.To == llm.FormatAnthropicMessages
				gotHeader = ev.Response.Headers["anthropic-ratelimit-requests-remaining"]
			}
		case llm.EventTextDelta:
			gotText.WriteString(ev.Delta)
		case llm.EventItemStart:
			if ev.Item != nil && ev.Item.Kind == llm.ItemToolCall {
				gotToolName = ev.Item.Name
			}
		}
	}
	if !gotTranslation {
		t.Errorf("response.start missing translation info: %+v", evs[0])
	}
	if gotHeader != "42" {
		t.Errorf("rate-limit header = %q, want 42", gotHeader)
	}
	if gotText.String() != "hello" {
		t.Errorf("text = %q, want hello", gotText.String())
	}
	if gotToolName != "mcp.read_file" {
		t.Errorf("tool call name = %q, want mcp.read_file", gotToolName)
	}
}

func TestGenerateStreamCutMidWayReturnsUpstreamEndpointError(t *testing.T) {
	for _, tc := range []struct {
		name      string
		abort     bool
		wantScope string
	}{
		{"abort", true, llm.ScopeEndpoint},
		{"eof", false, llm.ScopeRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := claudetest.New(t)
			srv.Messages = func(w http.ResponseWriter, r *http.Request, req claudetest.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_cut\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"claude-sonnet-4-6\",\"content\":[],\"usage\":{\"input_tokens\":5,\"output_tokens\":0}}}\n\n")
				io.WriteString(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
				io.WriteString(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"partial\"}}\n\n")
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
				if tc.abort {
					panic(http.ErrAbortHandler)
				}
			}

			ext := startExtension(t)
			account := protocol.Account{
				ID:         "claude-cut",
				Settings:   srv.Settings(""),
				Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: srv.IssueKey()},
			}
			req := llm.Request{
				Model:  "claude-sonnet-4-6",
				Stream: true,
				Items:  []llm.Item{{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "hi"}}}},
			}

			evs := events(t, ext.Generate(context.Background(), account, req))
			end := evs[len(evs)-1]
			if end.Type != llm.EventError || end.Error == nil {
				t.Fatalf("ended with %+v, want error event", end)
			}
			if end.Error.Code != llm.CodeUpstream || end.Error.Scope != tc.wantScope {
				t.Errorf("error = %+v, want code=%s scope=%s", end.Error, llm.CodeUpstream, tc.wantScope)
			}
		})
	}
}
