package openairesponses

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestRenderGeminiSearchSources(t *testing.T) {
	req := llm.Request{Model: "gemini-2.5-pro"}
	evs := []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "g_ws1", Created: 1700000000, Model: "gemini-2.5-pro", Format: llm.FormatGeminiGenerate}},
		{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
		{Type: llm.EventTextDelta, Index: 0, Delta: "Tokyo weather is sunny."},
		{Type: llm.EventItemEnd, Index: 0},
		{
			Type:   llm.EventFinish,
			Finish: &llm.Finish{Reason: llm.FinishStop},
			Sources: llm.Sources{
				{URL: "https://a.example/one", Title: "One"},
				{URL: "javascript:alert(1)", Title: "Bad"},
				{URL: "https://a.example/one", Title: "Dup"},
				{URL: "https://b.example/two", Title: "Two"},
			},
		},
	}

	agg := NewAggregator(req)
	var streamBuf bytes.Buffer
	sw := NewStreamWriter(&streamBuf, req)
	for _, ev := range evs {
		agg.Add(ev)
		if err := sw.Write(ev); err != nil {
			t.Fatal(err)
		}
	}

	if len(agg.Losses()) != 0 {
		t.Errorf("agg losses = %+v, want none", agg.Losses())
	}
	if len(sw.Losses()) != 0 {
		t.Errorf("stream losses = %+v, want none", sw.Losses())
	}

	wantSources := []any{
		map[string]any{"type": "url", "url": "https://a.example/one"},
		map[string]any{"type": "url", "url": "https://b.example/two"},
	}

	body, err := agg.Response()
	if err != nil {
		t.Fatal(err)
	}
	var resp map[string]any
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatal(err)
	}
	out := resp["output"].([]any)
	if len(out) != 2 {
		t.Fatalf("agg output len = %d, want 2: %s", len(out), body)
	}
	ws := out[0].(map[string]any)
	msg := out[1].(map[string]any)
	if ws["type"] != "web_search_call" || msg["type"] != "message" {
		t.Fatalf("agg output order wrong: [0]=%v [1]=%v", ws["type"], msg["type"])
	}
	wsID, _ := ws["id"].(string)
	if !strings.HasPrefix(wsID, "ws_") || len(wsID) <= 3 {
		t.Errorf("agg ws id = %q, want ws_<hex>", wsID)
	}
	if ws["status"] != "completed" {
		t.Errorf("agg ws status = %v, want completed", ws["status"])
	}
	action, _ := ws["action"].(map[string]any)
	if action["type"] != "search" {
		t.Errorf("agg ws action.type = %v, want search", action["type"])
	}
	if _, hasQuery := action["query"]; hasQuery {
		t.Errorf("agg ws action unexpectedly has query: %+v", action)
	}
	if !reflect.DeepEqual(action["sources"], wantSources) {
		t.Errorf("agg ws sources = %#v, want %#v", action["sources"], wantSources)
	}

	frames := parseSSEFrames(t, streamBuf.String())
	assertMonotonicSeq(t, frames)
	var wsAdded, wsCompleted, wsDone, respCompleted *sseFrame
	var wsAddedIdx, wsCompletedIdx, wsDoneIdx, msgDoneIdx, respCompletedIdx int
	for i := range frames {
		f := &frames[i]
		switch f.event {
		case "response.output_item.added":
			if it, ok := f.data["item"].(map[string]any); ok && it["type"] == "web_search_call" {
				wsAdded, wsAddedIdx = f, i
			}
		case "response.web_search_call.completed":
			wsCompleted, wsCompletedIdx = f, i
		case "response.output_item.done":
			if it, ok := f.data["item"].(map[string]any); ok {
				if it["type"] == "web_search_call" {
					wsDone, wsDoneIdx = f, i
				} else if it["type"] == "message" {
					msgDoneIdx = i
				}
			}
		case "response.completed":
			respCompleted, respCompletedIdx = f, i
		}
	}
	if wsAdded == nil || wsCompleted == nil || wsDone == nil || respCompleted == nil {
		t.Fatalf("missing stream search events: added=%v completed=%v done=%v respCompleted=%v\n%s",
			wsAdded != nil, wsCompleted != nil, wsDone != nil, respCompleted != nil, streamBuf.String())
	}
	if !(msgDoneIdx < wsAddedIdx && wsAddedIdx < wsCompletedIdx && wsCompletedIdx < wsDoneIdx && wsDoneIdx < respCompletedIdx) {
		t.Errorf("stream event order wrong: msgDone=%d wsAdded=%d wsCompleted=%d wsDone=%d respCompleted=%d",
			msgDoneIdx, wsAddedIdx, wsCompletedIdx, wsDoneIdx, respCompletedIdx)
	}
	addedItem := wsAdded.data["item"].(map[string]any)
	streamID, _ := addedItem["id"].(string)
	if !strings.HasPrefix(streamID, "ws_") || len(streamID) <= 3 {
		t.Errorf("stream ws id = %q, want ws_<hex>", streamID)
	}
	if addedItem["status"] != "in_progress" {
		t.Errorf("stream added status = %v, want in_progress", addedItem["status"])
	}
	if int(wsAdded.data["output_index"].(float64)) != 1 {
		t.Errorf("stream added output_index = %v, want 1", wsAdded.data["output_index"])
	}
	if int(wsCompleted.data["output_index"].(float64)) != 1 || wsCompleted.data["item_id"] != streamID {
		t.Errorf("stream web_search_call.completed = %+v", wsCompleted.data)
	}
	doneItem := wsDone.data["item"].(map[string]any)
	doneAction := doneItem["action"].(map[string]any)
	if _, hasQuery := doneAction["query"]; hasQuery {
		t.Errorf("stream ws done action unexpectedly has query: %+v", doneAction)
	}
	if int(wsDone.data["output_index"].(float64)) != 1 ||
		doneItem["id"] != streamID || doneItem["status"] != "completed" ||
		!reflect.DeepEqual(doneAction["sources"], wantSources) {
		t.Errorf("stream ws done = %+v", wsDone.data)
	}
	finalOut := respCompleted.data["response"].(map[string]any)["output"].([]any)
	if len(finalOut) != 2 {
		t.Fatalf("stream response.completed output len = %d, want 2", len(finalOut))
	}
	if finalOut[0].(map[string]any)["type"] != "message" || finalOut[1].(map[string]any)["type"] != "web_search_call" {
		t.Errorf("stream response.completed output order = %v, %v; want message then web_search_call",
			finalOut[0].(map[string]any)["type"], finalOut[1].(map[string]any)["type"])
	}
	if finalOut[1].(map[string]any)["id"] != streamID {
		t.Errorf("stream final ws id = %v, want %s", finalOut[1].(map[string]any)["id"], streamID)
	}

	t.Run("plain reply without images or sources is byte-for-byte unchanged", func(t *testing.T) {
		plainEvs := []llm.Event{
			{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "g_plain", Created: 1700000000, Model: "gemini-2.5-pro", Format: llm.FormatGeminiGenerate}},
			{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
			{Type: llm.EventTextDelta, Index: 0, Delta: "Hello."},
			{Type: llm.EventItemEnd, Index: 0},
			{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
		}
		a := NewAggregator(req)
		var buf bytes.Buffer
		w := NewStreamWriter(&buf, req)
		for _, ev := range plainEvs {
			a.Add(ev)
			if err := w.Write(ev); err != nil {
				t.Fatal(err)
			}
		}
		gotAgg, err := a.Response()
		if err != nil {
			t.Fatal(err)
		}
		wantAgg := `{"background":false,"created_at":1700000000,"error":null,"id":"g_plain","incomplete_details":null,"model":"gemini-2.5-pro","object":"response","output":[{"content":[{"annotations":[],"logprobs":[],"text":"Hello.","type":"output_text"}],"id":"msg_g_plain_0","role":"assistant","status":"completed","type":"message"}],"status":"completed"}`
		if string(gotAgg) != wantAgg {
			t.Errorf("plain agg changed:\n got %s\nwant %s", gotAgg, wantAgg)
		}
		wantSSE := strings.Join([]string{
			"event: response.created",
			`data: {"response":{"background":false,"created_at":1700000000,"error":null,"id":"g_plain","model":"gemini-2.5-pro","object":"response","output":[],"status":"in_progress"},"sequence_number":1,"type":"response.created"}`,
			"",
			"event: response.in_progress",
			`data: {"response":{"created_at":1700000000,"id":"g_plain","model":"gemini-2.5-pro","object":"response","output":[],"status":"in_progress"},"sequence_number":2,"type":"response.in_progress"}`,
			"",
			"event: response.output_item.added",
			`data: {"item":{"content":[],"id":"msg_g_plain_0","role":"assistant","status":"in_progress","type":"message"},"output_index":0,"sequence_number":3,"type":"response.output_item.added"}`,
			"",
			"event: response.content_part.added",
			`data: {"content_index":0,"item_id":"msg_g_plain_0","output_index":0,"part":{"annotations":[],"logprobs":[],"text":"","type":"output_text"},"sequence_number":4,"type":"response.content_part.added"}`,
			"",
			"event: response.output_text.delta",
			`data: {"content_index":0,"delta":"Hello.","item_id":"msg_g_plain_0","logprobs":[],"output_index":0,"sequence_number":5,"type":"response.output_text.delta"}`,
			"",
			"event: response.output_text.done",
			`data: {"content_index":0,"item_id":"msg_g_plain_0","logprobs":[],"output_index":0,"sequence_number":6,"text":"Hello.","type":"response.output_text.done"}`,
			"",
			"event: response.content_part.done",
			`data: {"content_index":0,"item_id":"msg_g_plain_0","output_index":0,"part":{"annotations":[],"logprobs":[],"text":"Hello.","type":"output_text"},"sequence_number":7,"type":"response.content_part.done"}`,
			"",
			"event: response.output_item.done",
			`data: {"item":{"content":[{"annotations":[],"logprobs":[],"text":"Hello.","type":"output_text"}],"id":"msg_g_plain_0","role":"assistant","status":"completed","type":"message"},"output_index":0,"sequence_number":8,"type":"response.output_item.done"}`,
			"",
			"event: response.completed",
			`data: {"response":{"background":false,"created_at":1700000000,"error":null,"id":"g_plain","model":"gemini-2.5-pro","object":"response","output":[{"content":[{"annotations":[],"logprobs":[],"text":"Hello.","type":"output_text"}],"id":"msg_g_plain_0","role":"assistant","status":"completed","type":"message"}],"status":"completed"},"sequence_number":9,"type":"response.completed"}`,
			"",
			"",
		}, "\n")
		if buf.String() != wantSSE {
			t.Errorf("plain stream changed:\n got:\n%s\nwant:\n%s", buf.String(), wantSSE)
		}
		if len(a.Losses()) != 0 || len(w.Losses()) != 0 {
			t.Errorf("plain reply losses: agg=%+v stream=%+v", a.Losses(), w.Losses())
		}
	})

	t.Run("anthropic and responses upstreams unchanged", func(t *testing.T) {
		for _, up := range []string{llm.FormatAnthropicMessages, llm.FormatOpenAIResponses} {
			upEvs := []llm.Event{
				{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "u1", Created: 1700000000, Format: up}},
				{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
				{Type: llm.EventTextDelta, Index: 0, Delta: "ok"},
				{Type: llm.EventItemEnd, Index: 0},
				{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}, Sources: llm.Sources{{URL: "https://a.example/"}}},
			}
			a := NewAggregator(req)
			var buf bytes.Buffer
			w := NewStreamWriter(&buf, req)
			for _, ev := range upEvs {
				a.Add(ev)
				if err := w.Write(ev); err != nil {
					t.Fatal(err)
				}
			}
			b, err := a.Response()
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(b), "web_search_call") || strings.Contains(buf.String(), "web_search_call") {
				t.Errorf("%s unexpectedly synthesized web_search_call: agg=%s sse=%s", up, b, buf.String())
			}
			if len(a.Losses()) != 0 || len(w.Losses()) != 0 {
				t.Errorf("%s unexpected losses: agg=%+v stream=%+v", up, a.Losses(), w.Losses())
			}
		}
	})
}

func TestRenderGeminiSearchSourcesPlacedBeforeFirstMessage(t *testing.T) {
	req := llm.Request{Model: "gemini-2.5-pro"}
	evs := []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "g_ws2", Created: 1700000000, Format: llm.FormatGeminiGenerate}},
		{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemReasoning}},
		{Type: llm.EventReasoningDelta, Index: 0, Delta: "Thinking."},
		{Type: llm.EventItemEnd, Index: 0},
		{Type: llm.EventItemStart, Index: 1, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
		{Type: llm.EventTextDelta, Index: 1, Delta: "Answer."},
		{Type: llm.EventItemEnd, Index: 1},
		{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}, Sources: llm.Sources{{URL: "https://a.example/"}}},
	}
	agg := NewAggregator(req)
	for _, ev := range evs {
		agg.Add(ev)
	}
	body, err := agg.Response()
	if err != nil {
		t.Fatal(err)
	}
	var resp struct {
		Output []struct {
			Type string `json:"type"`
		} `json:"output"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatal(err)
	}
	got := make([]string, len(resp.Output))
	for i, it := range resp.Output {
		got[i] = it.Type
	}
	want := []string{"reasoning", "web_search_call", "message"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("agg output order = %v, want %v", got, want)
	}
}
