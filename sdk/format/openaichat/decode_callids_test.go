package openaichat

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func callIDs(events []llm.Event) (first, others []string) {
	for _, ev := range events {
		if ev.Item != nil && ev.Item.Kind == llm.ItemToolCall {
			first = append(first, ev.Item.CallID)
		}
		if ev.Candidate != nil && ev.Candidate.Kind == llm.CandidateToolCallStart {
			others = append(others, ev.Candidate.CallID)
		}
	}
	return first, others
}

func TestCallsWithoutIDsGetIDsNoOtherReplyHas(t *testing.T) {
	const toolCalls = `[
		{"index":0,"id":"call_0","type":"function","function":{"name":"f","arguments":"{}"}},
		{"index":1,"type":"function","function":{"name":"g","arguments":"{}"}},
		{"index":2,"id":"call_2","type":"function","function":{"name":"h","arguments":"{}"}},
		{"index":3,"type":"function","function":{"name":"i","arguments":"{}"}}]`
	sent := []string{"call_0", "", "call_2", ""}
	choices := func(field string) string {
		return strings.ReplaceAll(fmt.Sprintf(`{"id":"x","model":"m","choices":[
			{"index":0,%[1]q:{"tool_calls":%[2]s},"finish_reason":"tool_calls"},
			{"index":1,%[1]q:{"tool_calls":%[2]s},"finish_reason":"tool_calls"}]}`, field, toolCalls), "\n", "")
	}
	seen := map[string]bool{}
	for _, reply := range []struct {
		name   string
		decode func(*testing.T) []llm.Event
	}{
		{"stream", func(t *testing.T) []llm.Event {
			_, events := decodeAll(t, choices("delta"), `[DONE]`)
			return events
		}},
		{"whole", func(t *testing.T) []llm.Event {
			events, err := DecodeResponse([]byte(choices("message")))
			if err != nil {
				t.Fatal(err)
			}
			return events
		}},
	} {
		for turn := range 2 {
			t.Run(fmt.Sprintf("%s/turn %d", reply.name, turn+1), func(t *testing.T) {
				first, others := callIDs(reply.decode(t))
				for _, got := range [][]string{first, others} {
					if len(got) != len(sent) {
						t.Fatalf("call IDs = %q, want %d of them", got, len(sent))
					}
					for i, id := range got {
						if sent[i] != "" {
							if id != sent[i] {
								t.Errorf("call %d has the ID %q, want the upstream's %q", i, id, sent[i])
							}
							continue
						}
						if id == "" || slices.Contains(sent, id) || seen[id] {
							t.Errorf("call %d got the ID %q, which is empty or another call's", i, id)
						}
						seen[id] = true
					}
				}
			})
		}
	}
}

func TestStreamedPiecesOfACallWithoutAnIDStayOneCall(t *testing.T) {
	for _, c := range []struct{ name, index string }{{"index", `"index":0,`}, {"no index", ""}} {
		t.Run(c.name, func(t *testing.T) {
			_, events := decodeAll(t,
				chunk(`{"tool_calls":[{`+c.index+`"type":"function","function":{"name":"f","arguments":"{\"a\":"}}]}`),
				chunk(`{"tool_calls":[{`+c.index+`"function":{"arguments":"1}"}}]}`),
				`{"id":"x","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
				`[DONE]`,
			)
			var args strings.Builder
			for _, ev := range events {
				if ev.Type == llm.EventToolInputDelta {
					args.WriteString(ev.Delta)
				}
			}
			if ids, _ := callIDs(events); len(ids) != 1 || ids[0] == "" || args.String() != `{"a":1}` {
				t.Errorf("call IDs = %q with arguments %s, want one call with {\"a\":1}", ids, args.String())
			}
		})
	}
}
