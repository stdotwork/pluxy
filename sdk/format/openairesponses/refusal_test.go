package openairesponses

import (
	"reflect"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
)

const (
	refusedPart    = `{"type":"refusal","refusal":"I can't help."}`
	refusedMessage = `{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[` + refusedPart + `]}`
	partlyRefused  = `{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"Sorry. "},` + refusedPart + `]}`
)

func TestStreamedRefusalKeepsItsWords(t *testing.T) {
	for _, c := range []struct {
		name   string
		stream []string
		want   []string
	}{
		{"in deltas", []string{
			itemAdded(0, messageStarted), content("refusal.delta", 0, 0, "delta", "I can't"), content("refusal.delta", 0, 0, "delta", " help."),
			content("refusal.done", 0, 0, "refusal", "I can't help."), itemDone(0, refusedMessage), streamCompleted(refusedMessage),
		}, []string{"message I can't help.", llm.FinishContentFilter}},
		{"in deltas, with nothing in the finished events", []string{
			itemAdded(0, messageStarted), content("refusal.delta", 0, 0, "delta", "I can't help."), streamCompleted(),
		}, []string{"message I can't help.", llm.FinishContentFilter}},
		{"in its done event", []string{
			itemAdded(0, messageStarted), content("refusal.done", 0, 0, "refusal", "I can't help."), itemDone(0, messageStarted), streamCompleted(),
		}, []string{"message I can't help.", llm.FinishContentFilter}},
		{"in the finished item", []string{
			itemAdded(0, messageStarted), itemDone(0, refusedMessage), streamCompleted(),
		}, []string{"message I can't help.", llm.FinishContentFilter}},
		{"in an item that was never added", []string{
			itemDone(0, refusedMessage), streamCompleted(),
		}, []string{"message I can't help.", llm.FinishContentFilter}},
		{"in the completed response only", []string{
			streamCompleted(refusedMessage),
		}, []string{"message I can't help.", llm.FinishContentFilter}},
		{"after some text", []string{
			itemAdded(0, messageStarted), content("output_text.delta", 0, 0, "delta", "Sorry. "), content("refusal.delta", 0, 1, "delta", "I can't help."),
			itemDone(0, partlyRefused), streamCompleted(partlyRefused),
		}, []string{"message Sorry. I can't help.", llm.FinishContentFilter}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := decodedReply(t, append([]string{streamCreated}, c.stream...)...); !reflect.DeepEqual(got, c.want) {
				t.Errorf("reply = %q, want %q", got, c.want)
			}
		})
	}
}

func TestCitationAfterARefusalPartCountsItsWords(t *testing.T) {
	evs, err := DecodeResponse([]byte(`{"id":"r1","model":"m","status":"completed","output":[{"id":"msg_1","type":"message","role":"assistant","content":[` + refusedPart +
		`,{"type":"output_text","text":"See this","annotations":[{"type":"url_citation","url":"https://example.com/","title":"t","start_index":4,"end_index":8}]}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range evs {
		if ev.Type != llm.EventItemEnd {
			continue
		}
		before := len("I can't help.")
		if len(ev.Citations) != 1 || *ev.Citations[0].StartIndex != before+4 || *ev.Citations[0].EndIndex != before+8 {
			t.Errorf("citations = %+v, want one of the word this", ev.Citations)
		}
	}
}
