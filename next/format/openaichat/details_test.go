package openaichat

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

const detailsTag = "openrouter"

func decodeTagged(t *testing.T, tag string, chunks ...string) []llm.Event {
	t.Helper()
	d := NewStreamDecoderWith(DecodeOptions{ReasoningTag: tag})
	var out []llm.Event
	var seq llm.Sequence
	keep := func(evs []llm.Event, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range evs {
			if err := seq.Check(ev); err != nil {
				t.Fatalf("the decoder broke the event rules: %v", err)
			}
			out = append(out, ev)
		}
	}
	for _, c := range chunks {
		keep(d.Decode([]byte(c)))
	}
	keep(d.Close())
	return out
}

func carriedSignatures(events []llm.Event) []string {
	var sigs []string
	for _, ev := range events {
		if ev.Type == llm.EventItemEnd && ev.Opaque != nil && ev.Opaque.Format == llm.FormatOpenAIChat {
			sigs = append(sigs, ev.Opaque.Data)
		}
	}
	return sigs
}

func joinedDetails(t *testing.T, sigs []string) string {
	t.Helper()
	var list []reasoningDetail
	for _, sig := range sigs {
		got := carriedDetails(sig, detailsTag)
		if got == nil {
			t.Fatalf("signature %q does not carry details tagged %q", sig, detailsTag)
		}
		list = joinDetails(list, got)
	}
	b, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func sameJSON(t *testing.T, got, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("details = %s\nwant      %s", got, want)
	}
}

const streamedDetails = `[{"type":"reasoning.text","text":"Let me","format":"anthropic-claude-v1","index":0},` +
	`{"type":"reasoning.text","text":" look.","format":"anthropic-claude-v1","index":0},` +
	`{"type":"reasoning.text","text":"","signature":"EqQBCkgsig","format":"anthropic-claude-v1","index":0},` +
	`{"type":"reasoning.encrypted","data":"c2VjcmV0","format":"anthropic-claude-v1","index":1}]`

const keptDetails = `[{"type":"reasoning.text","text":"Let me look.","signature":"EqQBCkgsig","format":"anthropic-claude-v1","index":0},` +
	`{"type":"reasoning.encrypted","data":"c2VjcmV0","format":"anthropic-claude-v1","index":1}]`

func detailChunks(t *testing.T) []string {
	t.Helper()
	var list []json.RawMessage
	if err := json.Unmarshal([]byte(streamedDetails), &list); err != nil {
		t.Fatal(err)
	}
	text := []string{`"Let me"`, `" look."`, `null`, `null`}
	var chunks []string
	for i, d := range list {
		chunks = append(chunks, chunk(`{"role":"assistant","reasoning":`+text[i]+`,"reasoning_details":[`+string(d)+`]}`))
	}
	return chunks
}

func TestStreamedReasoningDetailsAreKeptTaggedOnTheReasoningItem(t *testing.T) {
	chunks := append(detailChunks(t),
		chunk(`{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{}"}}]}`),
		`{"id":"x","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`)
	events := decodeTagged(t, detailsTag, chunks...)
	sigs := carriedSignatures(events)
	if len(sigs) != 1 || !strings.HasPrefix(sigs[0], detailsTag+"#") {
		t.Fatalf("carried signatures = %q, want one tagged %q", sigs, detailsTag)
	}
	sameJSON(t, joinedDetails(t, sigs), keptDetails)
	var reasoning string
	for _, ev := range events {
		if ev.Type == llm.EventReasoningDelta {
			reasoning += ev.Delta
		}
	}
	if reasoning != "Let me look." {
		t.Errorf("reasoning text = %q, want %q", reasoning, "Let me look.")
	}
}

func TestReasoningDetailsArrivingAfterTheTextAreKeptOnALaterReasoningItem(t *testing.T) {
	all := detailChunks(t)
	chunks := []string{all[0], all[1], chunk(`{"content":"Hi"}`), all[2], all[3],
		`{"id":"x","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`}
	events := decodeTagged(t, detailsTag, chunks...)
	sigs := carriedSignatures(events)
	if len(sigs) != 2 {
		t.Fatalf("carried signatures = %q, want the text's details and the late ones", sigs)
	}
	sameJSON(t, joinedDetails(t, sigs), keptDetails)
}

func TestEncryptedOnlyReasoningDetailsOpenAReasoningItem(t *testing.T) {
	events := decodeTagged(t, detailsTag,
		chunk(`{"role":"assistant","reasoning_details":[{"type":"reasoning.encrypted","data":"c2VjcmV0","format":"openai-responses-v1","index":0}]}`),
		chunk(`{"content":"Hi"}`),
		`{"id":"x","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`)
	if events[1].Type != llm.EventItemStart || events[1].Item.Kind != llm.ItemReasoning {
		t.Fatalf("events[1] = %+v, want the reasoning item first", events[1])
	}
	sameJSON(t, joinedDetails(t, carriedSignatures(events)), `[{"type":"reasoning.encrypted","data":"c2VjcmV0","format":"openai-responses-v1","index":0}]`)
}

func TestReasoningDetailsAreNotKeptWithoutATag(t *testing.T) {
	events := decodeTagged(t, "", append(detailChunks(t), `{"id":"x","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`)...)
	for _, ev := range events {
		if ev.Opaque != nil {
			t.Errorf("event %+v carries an opaque, want none without a tag", ev)
		}
	}
	body := `{"id":"x","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"Hi","reasoning_details":` + keptDetails + `},"finish_reason":"stop"}]}`
	whole, _, err := DecodeResponseLosses([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if sigs := carriedSignatures(whole); len(sigs) != 0 {
		t.Errorf("whole reply carried %q, want nothing without a tag", sigs)
	}
}

func TestWholeReplyReasoningDetailsAreKeptAsSent(t *testing.T) {
	body := `{"id":"x","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"Hi","reasoning":"Let me look.","reasoning_details":` + streamedDetails + `},"finish_reason":"stop"}]}`
	events, _, err := DecodeResponseLossesWith([]byte(body), DecodeOptions{ReasoningTag: detailsTag})
	if err != nil {
		t.Fatal(err)
	}
	sameJSON(t, joinedDetails(t, carriedSignatures(events)), streamedDetails)

	only := `{"id":"x","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"Hi","reasoning_details":[{"type":"reasoning.encrypted","data":"c2VjcmV0"}]},"finish_reason":"stop"}]}`
	events, _, err = DecodeResponseLossesWith([]byte(only), DecodeOptions{ReasoningTag: detailsTag})
	if err != nil {
		t.Fatal(err)
	}
	if events[1].Type != llm.EventItemStart || events[1].Item.Kind != llm.ItemReasoning || len(carriedSignatures(events)) != 1 {
		t.Errorf("events = %+v, want a reasoning item carrying the encrypted details", events)
	}
}

func thinkingOrigin(t *testing.T, sig string) *llm.Origin {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"signature": sig})
	if err != nil {
		t.Fatal(err)
	}
	return &llm.Origin{Format: llm.FormatAnthropicMessages, Path: "messages[1].content[0]", Raw: raw}
}

func TestCarriedReasoningDetailsAreSentBackWithTheToolCall(t *testing.T) {
	all := detailChunks(t)
	events := decodeTagged(t, detailsTag, all[0], all[1], chunk(`{"content":"Checking."}`), all[2], all[3],
		chunk(`{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{}"}}]}`),
		`{"id":"x","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`)
	sigs := carriedSignatures(events)
	if len(sigs) != 2 {
		t.Fatalf("carried signatures = %q, want two", sigs)
	}
	req := llm.Request{Model: "m", Items: []llm.Item{
		{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "q"}}},
		{Type: llm.ItemTypeReasoning, Text: "Let me look.", Origin: thinkingOrigin(t, sigs[0])},
		{Type: llm.ItemTypeMessage, Role: llm.RoleAssistant, Content: []llm.Part{{Type: llm.PartText, Text: "Checking."}}},
		{Type: llm.ItemTypeToolCall, CallID: "call_1", Name: "lookup", Arguments: "{}"},
		{Type: llm.ItemTypeReasoning, Origin: thinkingOrigin(t, sigs[1])},
		{Type: llm.ItemTypeToolResult, CallID: "call_1", Output: "42"},
	}}

	out, losses, err := EncodeRequestWith(req, EncodeOptions{ReasoningTag: detailsTag})
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Messages []map[string]json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal(out, &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Messages) != 3 {
		t.Fatalf("messages = %s, want user, assistant with the call, tool", out)
	}
	assistant := body.Messages[1]
	sameJSON(t, string(assistant["reasoning_details"]), keptDetails)
	if len(assistant["tool_calls"]) == 0 || string(assistant["content"]) != `"Checking."` {
		t.Errorf("assistant = %s, want the text and the call in one message", out)
	}
	for _, l := range losses {
		if strings.Contains(l.Path, "signature") {
			t.Errorf("loss %+v, want the carried signature not reported lost", l)
		}
	}

	for _, tag := range []string{"", "grok"} {
		out, _, err := EncodeRequestWith(req, EncodeOptions{ReasoningTag: tag})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(out), "reasoning_details") {
			t.Errorf("tag %q: body = %s, want no reasoning_details", tag, out)
		}
	}
}
