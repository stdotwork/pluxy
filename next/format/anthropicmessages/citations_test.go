package anthropicmessages

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func citedAggregate(n int) *Aggregator {
	a := NewAggregator()
	a.Add(llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "m", Model: "c", Format: format},
		Raw: []byte(`{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"c","content":[],"usage":{"input_tokens":1,"output_tokens":1}}}`)})
	a.Add(llm.Event{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage},
		Raw: []byte(`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":"","citations":[{"type":"char_location","cited_text":"first"}]}}`)})
	for range n {
		a.Add(llm.Event{Type: llm.EventNative, Raw: []byte(`{"type":"content_block_delta","index":0,"delta":{"type":"citations_delta","citation":{"type":"char_location","cited_text":"x","document_index":0,"start_char_index":0,"end_char_index":1}}}`)})
	}
	return a
}

func TestCitationDeltasAreJoinedOnce(t *testing.T) {
	out, err := citedAggregate(3).Response()
	if err != nil {
		t.Fatal(err)
	}
	var reply struct {
		Content []struct {
			Citations []struct {
				CitedText string `json:"cited_text"`
			} `json:"citations"`
		} `json:"content"`
	}
	if err := json.Unmarshal(out, &reply); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range reply.Content[0].Citations {
		got = append(got, c.CitedText)
	}
	if strings.Join(got, ",") != "first,x,x,x" {
		t.Errorf("citations = %v, want the start's one and the three deltas: %s", got, out)
	}
	small := testing.AllocsPerRun(1, func() { citedAggregate(500) })
	large := testing.AllocsPerRun(1, func() { citedAggregate(2000) })
	if large > 8*small {
		t.Errorf("4x the citations took %.0f allocations against %.0f: each delta rewrites the whole list", large, small)
	}
}
