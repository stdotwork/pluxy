package openairesponses_test

import (
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
)

func finishQueries(t *testing.T, evs []llm.Event) []string {
	t.Helper()
	for _, ev := range evs {
		if ev.Type == llm.EventFinish {
			return ev.SearchQueries
		}
	}
	t.Fatalf("no finish event in %+v", evs)
	return nil
}

func TestWebSearchCallQueries(t *testing.T) {
	const (
		one  = `{"type":"web_search_call","id":"ws_1","status":"completed","action":{"type":"search","query":"not this one","queries":[" oslo weather "]}}`
		many = `{"type":"web_search_call","id":"ws_2","status":"completed","action":{"type":"search","queries":["bergen rain","","oslo weather","tromso snow"]}}`
		old  = `{"type":"web_search_call","id":"ws_4","status":"completed","action":{"type":"search","query":"narvik wind","queries":[""," "]}}`
		open = `{"type":"web_search_call","id":"ws_3","status":"completed","action":{"type":"open_page","url":"https://example.com/"}}`
		done = `{"id":"resp_1","object":"response","status":"completed","model":"gpt-5","output":[` + one + "," + many + "," + old + "," + open + `]}`
	)
	want := []string{"oslo weather", "bergen rain", "tromso snow", "narvik wind"}

	t.Run("whole reply", func(t *testing.T) {
		evs, err := openairesponses.DecodeResponse([]byte(done))
		if err != nil {
			t.Fatal(err)
		}
		if got := finishQueries(t, evs); !slices.Equal(got, want) {
			t.Errorf("search queries = %q, want %q", got, want)
		}
	})

	t.Run("stream", func(t *testing.T) {
		d := openairesponses.NewStreamDecoder()
		var evs []llm.Event
		for _, c := range []string{
			`{"type":"response.created","response":{"id":"resp_1","model":"gpt-5","status":"in_progress","output":[]}}`,
			`{"type":"response.output_item.done","output_index":0,"item":` + one + `}`,
			`{"type":"response.output_item.done","output_index":1,"item":` + many + `}`,
			`{"type":"response.output_item.done","output_index":2,"item":` + old + `}`,
			`{"type":"response.completed","response":` + done + `}`,
		} {
			e, err := d.Decode([]byte(c))
			if err != nil {
				t.Fatal(err)
			}
			evs = append(evs, e...)
		}
		if got := finishQueries(t, evs); !slices.Equal(got, want) {
			t.Errorf("search queries = %q, want %q", got, want)
		}
	})
}
