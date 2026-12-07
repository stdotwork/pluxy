package geminigenerate

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func arrayOf(t *testing.T, events ...llm.Event) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	w := NewArrayStreamWriter(&out)
	for _, ev := range events {
		if err := w.Write(ev); err != nil {
			t.Fatal(err)
		}
	}
	got := out.String()
	if !strings.HasPrefix(got, "[") || !strings.HasSuffix(got, "]") {
		t.Fatalf("the reply is not one array from its first byte to its last: %q", got)
	}
	var elements []map[string]any
	if err := json.Unmarshal(out.Bytes(), &elements); err != nil {
		t.Fatalf("%v: %q", err, got)
	}
	return elements
}

func TestArrayStreamWriter(t *testing.T) {
	start := llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{Format: llm.FormatOpenAIChat}}
	native := llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{Format: format}}
	text := func(s string) llm.Event { return llm.Event{Type: llm.EventTextDelta, Delta: s} }
	finish := llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}}
	broke := llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUpstream, Message: "the upstream stream broke off"}}

	t.Run("translated", func(t *testing.T) {
		got := arrayOf(t, start, text("a"), text("b"), finish)
		if len(got) != 3 || got[0]["candidates"] == nil || got[2]["candidates"] == nil {
			t.Errorf("elements = %v, want one per response", got)
		}
	})
	t.Run("native", func(t *testing.T) {
		raw := func(s string) llm.Event {
			return llm.Event{Type: llm.EventNative, Raw: json.RawMessage(s)}
		}
		got := arrayOf(t, native, raw("{\n \"responseId\": \"1\"\n}"), raw(`{"responseId":"2"}`), finish)
		if len(got) != 2 || got[0]["responseId"] != "1" || got[1]["responseId"] != "2" {
			t.Errorf("elements = %v, want the upstream's responses", got)
		}
	})
	t.Run("an error ends the array as its last element", func(t *testing.T) {
		got := arrayOf(t, start, text("a"), broke)
		if len(got) != 2 || got[1]["error"] == nil {
			t.Errorf("elements = %v, want the response and then the error", got)
		}
	})
	t.Run("no responses", func(t *testing.T) {
		if got := arrayOf(t, native, finish); len(got) != 0 {
			t.Errorf("elements = %v, want none", got)
		}
	})
	t.Run("each response is written as it arrives", func(t *testing.T) {
		var out bytes.Buffer
		w := NewArrayStreamWriter(&out)
		for _, ev := range []llm.Event{start, text("a")} {
			if err := w.Write(ev); err != nil {
				t.Fatal(err)
			}
		}
		if got := out.String(); !strings.HasPrefix(got, "[{") || !strings.HasSuffix(got, "}") {
			t.Errorf("after one response the reply holds %q", got)
		}
	})
}
