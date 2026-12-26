package main

import (
	"testing"

	"github.com/stdotwork/pluxy/sdk/format/geminigenerate"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestReplyNamesRestoresClientToolNames(t *testing.T) {
	req := llm.Request{
		Tools: []llm.Tool{{Name: "mcp/server.tool"}, {Name: "get_weather"}},
		Items: []llm.Item{{Type: llm.ItemTypeToolCall, CallID: "c1", Name: "called/only"}},
	}
	tr := &llm.Translation{To: llm.FormatGeminiGenerate, From: llm.FormatAnthropicMessages}
	rec := &recorder{}
	r := &reporting{out: rec, tr: tr, tools: geminigenerate.NewReplyTools(req, tr)}
	if err := r.Send(llm.Event{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{
		Kind: llm.ItemToolCall, CallID: "c1", Name: "mcp_server.tool"}}); err != nil {
		t.Fatal(err)
	}
	if err := r.Send(llm.Event{Type: llm.EventItemStart, Index: 1, Item: &llm.ItemStart{
		Kind: llm.ItemToolCall, CallID: "c2", Name: "called_only"}}); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"mcp/server.tool", "called/only"} {
		if got := rec.events[i].Item.Name; got != want {
			t.Errorf("sent name = %q, want the client's %q", got, want)
		}
	}

	tr = &llm.Translation{To: llm.FormatGeminiGenerate, Passthrough: true}
	pass := &reporting{out: rec, tr: tr, tools: geminigenerate.NewReplyTools(req, tr)}
	if err := pass.Send(llm.Event{Type: llm.EventItemStart, Item: &llm.ItemStart{Kind: llm.ItemToolCall, Name: "mcp_server.tool"}}); err != nil {
		t.Fatal(err)
	}
	if got := rec.events[2].Item.Name; got != "mcp_server.tool" {
		t.Errorf("a reply that is not translated has the name %q, want it as it came", got)
	}
}
