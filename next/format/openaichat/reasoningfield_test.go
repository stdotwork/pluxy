package openaichat

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func reasoningItemField(t *testing.T, evs []llm.Event) string {
	t.Helper()
	for _, ev := range evs {
		if ev.Type == llm.EventItemStart && ev.Item.Kind == llm.ItemReasoning {
			return ev.Item.ReasoningField
		}
	}
	t.Fatalf("no reasoning item in %+v", evs)
	return ""
}

func TestDecodeNamesTheFieldTheReasoningCameIn(t *testing.T) {
	for _, c := range []struct{ name, delta, want string }{
		{"reasoning", `{"reasoning":"think"}`, llm.ReasoningFieldReasoning},
		{"reasoning_content", `{"reasoning_content":"think"}`, llm.ReasoningFieldReasoningContent},
		{"both", `{"reasoning":"think","reasoning_content":"think"}`, llm.ReasoningFieldReasoningContent},
		{"reasoning_details", `{"reasoning_details":[{"type":"reasoning.text","text":"think"}]}`, ""},
		{"think tags", `{"content":"<think>think</think>"}`, ""},
	} {
		t.Run("stream "+c.name, func(t *testing.T) {
			evs, _ := decodeStream(t, []string{deltaChunk(c.delta), finishChunk})
			if got := reasoningItemField(t, evs); got != c.want {
				t.Errorf("reasoning field = %q, want %q", got, c.want)
			}
		})
		t.Run("whole "+c.name, func(t *testing.T) {
			message := strings.Replace(c.delta, "{", `{"role":"assistant","content":"Hi",`, 1)
			if c.name == "think tags" {
				message = `{"role":"assistant","content":"<think>think</think>Hi"}`
			}
			evs, err := DecodeResponse([]byte(completionBody(message)))
			if err != nil {
				t.Fatal(err)
			}
			if got := reasoningItemField(t, evs); got != c.want {
				t.Errorf("reasoning field = %q, want %q", got, c.want)
			}
		})
	}
}

func reasoningReply(field string) []llm.Event {
	return []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "x", Model: "m", Format: llm.FormatOpenAIChat}},
		{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemReasoning, ReasoningField: field}},
		{Type: llm.EventReasoningDelta, Index: 0, Delta: "think"},
		{Type: llm.EventItemEnd, Index: 0},
		{Type: llm.EventItemStart, Index: 1, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
		{Type: llm.EventTextDelta, Index: 1, Delta: "Hi"},
		{Type: llm.EventItemEnd, Index: 1},
		{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
	}
}

func TestRenderGivesReasoningUnderTheUpstreamsField(t *testing.T) {
	for _, c := range []struct {
		field, want, notWant string
	}{
		{llm.ReasoningFieldReasoning, `"reasoning":"think"`, `reasoning_content`},
		{llm.ReasoningFieldReasoningContent, `"reasoning_content":"think"`, `"reasoning":`},
		{"", `"reasoning_content":"think"`, `"reasoning":`},
		{"unknown", `"reasoning_content":"think"`, `"reasoning":`},
	} {
		stream, _ := renderStream(t, reasoningReply(c.field))
		if !strings.Contains(stream, c.want) || strings.Contains(stream, c.notWant) {
			t.Errorf("field %q stream = %s, want %s and not %s", c.field, stream, c.want, c.notWant)
		}
		whole, _, _ := renderAgg(t, reasoningReply(c.field))
		if !strings.Contains(string(whole), c.want) || strings.Contains(string(whole), c.notWant) {
			t.Errorf("field %q whole = %s, want %s and not %s", c.field, whole, c.want, c.notWant)
		}
	}
}

func TestReasoningRoundTripsThroughTheFieldItCameIn(t *testing.T) {
	for _, field := range []string{llm.ReasoningFieldReasoning, llm.ReasoningFieldReasoningContent} {
		t.Run(field, func(t *testing.T) {
			evs, err := DecodeResponse([]byte(completionBody(`{"role":"assistant","content":"Hi","` + field + `":"think"}`)))
			if err != nil {
				t.Fatal(err)
			}
			whole, _, _ := renderAgg(t, evs)
			var reply struct {
				Choices []struct {
					Message json.RawMessage `json:"message"`
				} `json:"choices"`
			}
			if err := json.Unmarshal(whole, &reply); err != nil {
				t.Fatal(err)
			}
			req, err := ParseRequest([]byte(`{"model":"m","messages":[{"role":"user","content":"q1"},` +
				string(reply.Choices[0].Message) + `,{"role":"user","content":"q2"}]}`))
			if err != nil {
				t.Fatal(err)
			}
			out, losses, err := EncodeRequest(req)
			if err != nil {
				t.Fatal(err)
			}
			var sent struct {
				Messages []map[string]any `json:"messages"`
			}
			if err := json.Unmarshal(out, &sent); err != nil {
				t.Fatal(err)
			}
			assistant := sent.Messages[1]
			if assistant[field] != "think" {
				t.Errorf("assistant message = %v, want %s: think", assistant, field)
			}
			for _, other := range []string{llm.ReasoningFieldReasoning, llm.ReasoningFieldReasoningContent} {
				if _, ok := assistant[other]; ok && other != field {
					t.Errorf("assistant message = %v, want no %s", assistant, other)
				}
			}
			if len(losses) != 0 {
				t.Errorf("losses = %+v, want none", losses)
			}
		})
	}
}

func TestReasoningFromAnotherFormatIsSentAsReasoningContent(t *testing.T) {
	req := llm.Request{Model: "m", Items: []llm.Item{
		{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "q"}}},
		{Type: llm.ItemTypeReasoning, Text: "think", Origin: &llm.Origin{Format: llm.FormatAnthropicMessages, Path: "messages[1].content[0]"}},
		{Type: llm.ItemTypeMessage, Role: llm.RoleAssistant, Content: []llm.Part{{Type: llm.PartText, Text: "Hi"}}},
	}}
	out, _, err := EncodeRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"reasoning_content":"think"`) || strings.Contains(string(out), `"reasoning":`) {
		t.Errorf("body = %s, want reasoning_content only", out)
	}
}

func TestClientReasoningFieldIsReadFromEitherName(t *testing.T) {
	for _, field := range []string{"reasoning", "reasoning_content"} {
		req, err := ParseRequest([]byte(`{"model":"m","messages":[{"role":"user","content":"q"},{"role":"assistant","content":"Hi","` + field + `":"think"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		var found *llm.Item
		for i, it := range req.Items {
			if it.Type == llm.ItemTypeReasoning {
				found = &req.Items[i]
			}
		}
		if found == nil || found.Text != "think" || !strings.HasSuffix(found.Origin.Path, "."+field) {
			t.Errorf("%s: reasoning item = %+v, want the text with its path ending .%s", field, found, field)
		}
		for _, it := range req.Items {
			if it.Origin != nil && strings.Contains(string(it.Origin.Raw), "think") {
				t.Errorf("%s: the reasoning is also kept raw on %+v", field, it)
			}
		}
	}
}

func TestReasoningThatIsNotTextStaysAsSent(t *testing.T) {
	for _, body := range []string{
		`{"model":"m","messages":[{"role":"user","content":"q","reasoning":{"x":1}}]}`,
		`{"model":"m","messages":[{"role":"user","content":"q"},{"role":"assistant","content":"Hi","reasoning":["a","b"]}]}`,
	} {
		req, err := ParseRequest([]byte(body))
		if err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		for _, it := range req.Items {
			if it.Type == llm.ItemTypeReasoning {
				t.Errorf("%s: reasoning item %+v made from a field that is not text", body, it)
			}
		}
		out, _, err := EncodeRequest(req)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(out), `"reasoning":`) {
			t.Errorf("%s: body = %s, want the field kept as sent", body, out)
		}
	}
}
