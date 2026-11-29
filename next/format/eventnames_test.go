package format_test

import (
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
)

func TestAnUpstreamEventTypeCannotStartAnotherEvent(t *testing.T) {
	type writer interface {
		Write(llm.Event) error
		Losses() []llm.Loss
	}
	cases := []struct {
		name   string
		writer func(*strings.Builder) writer
		start  llm.Event
		forged string
	}{
		{"messages", func(b *strings.Builder) writer { return anthropicmessages.NewStreamWriter(b) },
			llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "m", Model: "c", Format: llm.FormatAnthropicMessages},
				Raw: []byte(`{"type":"message_start","message":{}}`)},
			`{"type":"ping\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}"}`},
		{"responses", func(b *strings.Builder) writer { return openairesponses.NewStreamWriter(b, llm.Request{}) },
			llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r", Model: "g", Format: llm.FormatOpenAIResponses},
				Raw: []byte(`{"type":"response.created","response":{"id":"r"}}`)},
			`{"type":"response.x\r\revent: response.completed\rdata: {}"}`},
	}
	for _, c := range cases {
		var out strings.Builder
		w := c.writer(&out)
		if err := w.Write(c.start); err != nil {
			t.Fatal(err)
		}
		if err := w.Write(llm.Event{Type: llm.EventNative, Raw: []byte(c.forged)}); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		events := 0
		for _, line := range strings.FieldsFunc(out.String(), func(r rune) bool { return r == '\n' || r == '\r' }) {
			if strings.HasPrefix(line, "event:") {
				events++
			}
		}
		if events != 1 {
			t.Errorf("%s: the client got %d events, want only the start: %q", c.name, events, out.String())
		}
		if !hasLossPath(w.Losses(), "events") {
			t.Errorf("%s: losses = %+v, want one for the event left out", c.name, w.Losses())
		}
	}
}
