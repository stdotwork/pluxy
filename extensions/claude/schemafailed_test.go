package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/extensions/claude/claudetest"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestSchemaEnforcementFailedIsAnErrorOutsideMessages(t *testing.T) {
	const body = `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-5-6","content":[{"type":"tool_use","id":"toolu_1","name":"w","input":{}}],"stop_reason":"schema_enforcement_failed","stop_sequence":null,"usage":{"input_tokens":3,"output_tokens":4}}`
	srv := claudetest.New(t)
	srv.Messages = func(w http.ResponseWriter, _ *http.Request, req claudetest.Request) {
		if !strings.Contains(string(req.Body), `"stream":true`) {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, body)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"claude-sonnet-5-6\",\"content\":[],\"usage\":{\"input_tokens\":3,\"output_tokens\":0}}}\n\n"+
			"data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_1\",\"name\":\"w\",\"input\":{}}}\n\n"+
			"data: {\"type\":\"content_block_stop\",\"index\":0}\n\n"+
			"data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"schema_enforcement_failed\",\"stop_sequence\":null},\"usage\":{\"output_tokens\":4}}\n\n"+
			"data: {\"type\":\"message_stop\"}\n\n")
	}
	ext := startExtension(t)
	account := protocol.Account{ID: "schema", Settings: srv.Settings(""),
		Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: srv.IssueKey()}}
	for _, stream := range []bool{false, true} {
		req := llm.Request{Model: "claude-sonnet-5-6", Stream: stream,
			Items: []llm.Item{{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "hi"}}}},
			Tools: []llm.Tool{{Type: llm.ToolFunction, Name: "w"}}}
		evs := events(t, ext.Generate(context.Background(), account, req))
		end := evs[len(evs)-1]
		if end.Error == nil || end.Error.ProviderCode != schemaFailed || end.Error.Usage == nil || end.Error.Usage.OutputTokens == nil || *end.Error.Usage.OutputTokens != 4 {
			t.Errorf("stream %v: ended with %+v, want an error naming %s with the usage", stream, end, schemaFailed)
		}

		native := json.RawMessage(`{"model":"claude-sonnet-5-6","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`)
		if stream {
			native = json.RawMessage(`{"model":"claude-sonnet-5-6","max_tokens":16,"stream":true,"messages":[{"role":"user","content":"hi"}]}`)
		}
		evs = events(t, ext.Generate(context.Background(), account, llm.Request{Model: "claude-sonnet-5-6", Stream: stream,
			Native: &llm.Native{Format: llm.FormatAnthropicMessages, Body: native}}))
		if end := evs[len(evs)-1]; end.Type != llm.EventFinish || end.Finish.RawReason != schemaFailed {
			t.Errorf("stream %v: a Messages client's reply ended with %+v, want Claude's own stop reason", stream, end)
		}
	}
}
