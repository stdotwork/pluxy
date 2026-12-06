package openaichat

import (
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func streamLosses(t *testing.T, chunks ...string) []llm.Loss {
	t.Helper()
	d := NewStreamDecoder()
	for _, c := range chunks {
		if _, err := d.Decode([]byte(c)); err != nil {
			t.Fatalf("decode %s: %v", c, err)
		}
	}
	return d.Losses()
}

func TestChunkedContentNonStreamed(t *testing.T) {
	body := completionBody(`{"role":"assistant","content":[` +
		`{"type":"thinking","thinking":[{"type":"text","text":"let me "},{"type":"text","text":"think"}]},` +
		`{"type":"text","text":"The answer "},{"type":"text","text":"is 4."}]}`)
	if got := responseEvents(t, body); got != "R:let me think|T:The answer is 4." {
		t.Errorf("got %q", got)
	}
}

func TestChunkedContentWithToolCalls(t *testing.T) {
	body := completionBody(`{"role":"assistant","content":[{"type":"thinking","thinking":[{"type":"text","text":"need f"}]}],` +
		`"tool_calls":[{"id":"call_1","type":"function","function":{"name":"f","arguments":"{}"}}]}`)
	evs, err := DecodeResponse([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	var reasoning, calls int
	for _, ev := range evs {
		switch ev.Type {
		case llm.EventReasoningDelta:
			reasoning++
		case llm.EventItemStart:
			if ev.Item != nil && ev.Item.Kind == llm.ItemToolCall {
				calls++
			}
		}
	}
	if reasoning != 1 || calls != 1 {
		t.Errorf("reasoning deltas %d, tool calls %d; want 1 and 1", reasoning, calls)
	}
}

func TestChunkedContentUnknownChunkIsALoss(t *testing.T) {
	body := completionBody(`{"role":"assistant","content":[` +
		`{"type":"text","text":"Hi"},{"type":"reference","reference_ids":[1]},{"type":"reference","reference_ids":[2]},` +
		`{"type":"thinking","thinking":[{"type":"tool_reference","tool":"x"}]}]}`)
	events, losses, err := DecodeResponseLosses([]byte(body))
	if err != nil {
		t.Fatalf("a reply with an unknown chunk failed: %v", err)
	}
	if got := responseEvents(t, body); got != "T:Hi" {
		t.Errorf("got %q, want T:Hi", got)
	}
	if len(events) == 0 {
		t.Fatal("no events")
	}
	want := []llm.Loss{
		{Kind: llm.LossDropped, Path: "choices[0].message.content", Detail: `content chunk of type "reference" has no place in the reply`},
		{Kind: llm.LossDropped, Path: "choices[0].message.content", Detail: `content chunk of type "thinking.tool_reference" has no place in the reply`},
	}
	if len(losses) != len(want) || losses[0] != want[0] || losses[1] != want[1] {
		t.Errorf("losses = %+v, want %+v", losses, want)
	}
}

func TestChunkedContentMalformedStillFails(t *testing.T) {
	if _, err := DecodeResponse([]byte(completionBody(`{"role":"assistant","content":7}`))); err == nil {
		t.Error("a number as content decoded without an error")
	}
}

func TestChunkedContentStreamed(t *testing.T) {
	got := reasoningEvents(t,
		deltaChunk(`{"role":"assistant","content":[{"type":"thinking","thinking":[{"type":"text","text":"hm"}]}]}`),
		deltaChunk(`{"content":[{"type":"thinking","thinking":[{"type":"text","text":"m"}]}]}`),
		deltaChunk(`{"content":[{"type":"thinking","thinking":[]},{"type":"text","text":"Four"}]}`),
		deltaChunk(`{"content":"!"}`),
		finishChunk)
	if got != "R:hm|R:m|T:Four|T:!" {
		t.Errorf("got %q", got)
	}
}

func TestChunkedContentStreamedUnknownChunkIsALossOnce(t *testing.T) {
	chunk := deltaChunk(`{"content":[{"type":"text","text":"a"},{"type":"image_url","image_url":"u"}]}`)
	losses := streamLosses(t, chunk, chunk, finishChunk)
	if len(losses) != 1 || losses[0].Path != "choices[0].delta.content" || !strings.Contains(losses[0].Detail, `"image_url"`) {
		t.Errorf("losses = %+v, want one for image_url at choices[0].delta.content", losses)
	}
	if got := reasoningEvents(t, chunk, finishChunk); got != "T:a" {
		t.Errorf("got %q, want T:a", got)
	}
}

func TestChunkedContentStreamedToolCallAfterThinking(t *testing.T) {
	d := NewStreamDecoder()
	chunks := []string{
		deltaChunk(`{"content":[{"type":"thinking","thinking":[{"type":"text","text":"need f"}]}]}`),
		deltaChunk(`{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"f","arguments":"{}"}}]}`),
		`{"id":"x","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
	}
	var reasoning, calls int
	for _, c := range chunks {
		evs, err := d.Decode([]byte(c))
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range evs {
			switch {
			case ev.Type == llm.EventReasoningDelta:
				reasoning++
			case ev.Type == llm.EventItemStart && ev.Item != nil && ev.Item.Kind == llm.ItemToolCall:
				calls++
			}
		}
	}
	if reasoning != 1 || calls != 1 {
		t.Errorf("reasoning deltas %d, tool calls %d; want 1 and 1", reasoning, calls)
	}
}

func TestChunkedContentOtherCandidate(t *testing.T) {
	d := NewStreamDecoder()
	chunk := `{"id":"x","object":"chat.completion.chunk","model":"m","choices":[{"index":1,"delta":{"content":[` +
		`{"type":"thinking","thinking":[{"type":"text","text":"r"}]},{"type":"text","text":"t"}]},"finish_reason":null}]}`
	evs, err := d.Decode([]byte(chunk))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, ev := range evs {
		if ev.Candidate != nil {
			switch ev.Candidate.Kind {
			case llm.CandidateReasoningDelta:
				got = append(got, "R:"+ev.Candidate.Delta)
			case llm.CandidateTextDelta:
				got = append(got, "T:"+ev.Candidate.Delta)
			}
		}
	}
	if strings.Join(got, "|") != "R:r|T:t" {
		t.Errorf("got %v", got)
	}
}

func TestStringContentUnchanged(t *testing.T) {
	if got := responseEvents(t, completionBody(`{"role":"assistant","content":"<think>a</think>b"}`)); got != "R:a|T:b" {
		t.Errorf("got %q", got)
	}
	if got := responseEvents(t, completionBody(`{"role":"assistant","content":null}`)); got != "" {
		t.Errorf("got %q", got)
	}
}
