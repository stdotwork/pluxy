package format_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
)

func roundTripEvents(t *testing.T, evs []llm.Event) []llm.Event {
	t.Helper()
	b, err := json.Marshal(evs)
	if err != nil {
		t.Fatalf("marshal events: %v", err)
	}
	var out []llm.Event
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal events: %v", err)
	}
	return out
}

func decodeMessagesStream(t *testing.T, chunks []string) []llm.Event {
	t.Helper()
	d := anthropicmessages.NewStreamDecoder()
	var evs []llm.Event
	for _, c := range chunks {
		e, err := d.Decode([]byte(c))
		if err != nil {
			t.Fatalf("messages stream decode %s: %v", c, err)
		}
		evs = append(evs, e...)
	}
	e, err := d.Close()
	if err != nil {
		t.Fatalf("messages stream close: %v", err)
	}
	return roundTripEvents(t, append(evs, e...))
}

func decodeResponsesStream(t *testing.T, chunks []string) []llm.Event {
	t.Helper()
	d := openairesponses.NewStreamDecoder()
	var evs []llm.Event
	for _, c := range chunks {
		e, err := d.Decode([]byte(c))
		if err != nil {
			t.Fatalf("responses stream decode %s: %v", c, err)
		}
		evs = append(evs, e...)
	}
	e, err := d.Close()
	if err != nil {
		t.Fatalf("responses stream close: %v", err)
	}
	return roundTripEvents(t, append(evs, e...))
}

func decodeGeminiStream(t *testing.T, chunks []string) []llm.Event {
	t.Helper()
	d := geminigenerate.NewStreamDecoder()
	var evs []llm.Event
	for _, c := range chunks {
		e, err := d.Decode([]byte(c))
		if err != nil {
			t.Fatalf("gemini stream decode %s: %v", c, err)
		}
		evs = append(evs, e...)
	}
	e, err := d.Close()
	if err != nil {
		t.Fatalf("gemini stream close: %v", err)
	}
	return roundTripEvents(t, append(evs, e...))
}

func decodeChatStream(t *testing.T, chunks []string) []llm.Event {
	t.Helper()
	d := openaichat.NewStreamDecoder()
	var evs []llm.Event
	for _, c := range chunks {
		e, err := d.Decode([]byte(c))
		if err != nil {
			t.Fatalf("chat stream decode %s: %v", c, err)
		}
		evs = append(evs, e...)
	}
	e, err := d.Close()
	if err != nil {
		t.Fatalf("chat stream close: %v", err)
	}
	return roundTripEvents(t, append(evs, e...))
}

func renderResponsesAgg(t *testing.T, evs []llm.Event) (map[string]any, []llm.Loss) {
	t.Helper()
	a := openairesponses.NewAggregator(llm.Request{Model: "m"})
	for _, ev := range evs {
		a.Add(ev)
	}
	body, err := a.Response()
	if err != nil {
		t.Fatalf("responses agg: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("unmarshal responses agg: %v", err)
	}
	return m, a.Losses()
}

func renderResponsesStream(t *testing.T, evs []llm.Event) (string, []llm.Loss) {
	t.Helper()
	var buf bytes.Buffer
	w := openairesponses.NewStreamWriter(&buf, llm.Request{Model: "m"})
	for _, ev := range evs {
		if err := w.Write(ev); err != nil {
			t.Fatalf("responses stream write: %v", err)
		}
	}
	return buf.String(), w.Losses()
}

func renderChatAgg(t *testing.T, evs []llm.Event) map[string]any {
	t.Helper()
	a := openaichat.NewAggregator()
	for _, ev := range evs {
		a.Add(ev)
	}
	body, err := a.Response()
	if err != nil {
		t.Fatalf("chat agg: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("unmarshal chat agg: %v", err)
	}
	return m
}

func renderGeminiAgg(t *testing.T, evs []llm.Event) (map[string]any, []llm.Loss) {
	t.Helper()
	a := geminigenerate.NewAggregator()
	for _, ev := range evs {
		a.Add(ev)
	}
	body, err := a.Response()
	if err != nil {
		t.Fatalf("gemini agg: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("unmarshal gemini agg: %v", err)
	}
	return m, a.Losses()
}

func renderGeminiStream(t *testing.T, evs []llm.Event) (string, []llm.Loss) {
	t.Helper()
	var buf bytes.Buffer
	w := geminigenerate.NewStreamWriter(&buf)
	for _, ev := range evs {
		if err := w.Write(ev); err != nil {
			t.Fatalf("gemini stream write: %v", err)
		}
	}
	return buf.String(), w.Losses()
}

func renderMessagesAgg(t *testing.T, evs []llm.Event) ([]byte, []llm.Loss) {
	t.Helper()
	a := anthropicmessages.NewAggregator()
	for _, ev := range evs {
		a.Add(ev)
	}
	body, err := a.Response()
	if err != nil {
		t.Fatalf("messages agg: %v", err)
	}
	return body, a.Losses()
}

func renderMessagesStream(t *testing.T, evs []llm.Event) (string, []llm.Loss) {
	t.Helper()
	var buf bytes.Buffer
	w := anthropicmessages.NewStreamWriter(&buf)
	for _, ev := range evs {
		if err := w.Write(ev); err != nil {
			t.Fatalf("messages stream write: %v", err)
		}
	}
	return buf.String(), w.Losses()
}

func TestGeminiToAllFormatsNonASCII(t *testing.T) {
	geminiBody := []byte(`{
		"responseId": "resp_g1",
		"modelVersion": "gemini-2.5-pro",
		"candidates": [{
			"index": 0,
			"content": {"role": "model", "parts": [{"text": "Café 東京 🚀 info"}]},
			"finishReason": "STOP",
			"groundingMetadata": {
				"groundingChunks": [
					{"web": {"uri": "https://vertexaisearch.cloud.google.com/grounding-api-redirect/abc", "title": "Tokyo Guide"}},
					{"web": {"uri": "https://example.com/extra", "title": "Extra Source"}}
				],
				"groundingSupports": [{
					"segment": {"startIndex": 6, "endIndex": 17, "text": "東京 🚀"},
					"groundingChunkIndices": [0]
				}]
			}
		}]
	}`)

	nonStreamEvs, err := geminigenerate.DecodeResponse(geminiBody)
	if err != nil {
		t.Fatalf("gemini DecodeResponse: %v", err)
	}
	nonStreamEvs = roundTripEvents(t, nonStreamEvs)

	streamEvs := decodeGeminiStream(t, []string{
		`{"responseId":"resp_g1","modelVersion":"gemini-2.5-pro","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"Café "}]}}]}`,
		`{"responseId":"resp_g1","modelVersion":"gemini-2.5-pro","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"東京 🚀 info"}]},"finishReason":"STOP","groundingMetadata":{"groundingChunks":[{"web":{"uri":"https://vertexaisearch.cloud.google.com/grounding-api-redirect/abc","title":"Tokyo Guide"}},{"web":{"uri":"https://example.com/extra","title":"Extra Source"}}],"groundingSupports":[{"segment":{"startIndex":6,"endIndex":17,"text":"東京 🚀"},"groundingChunkIndices":[0]}]}}]}`,
	})

	for _, mode := range []struct {
		name string
		evs  []llm.Event
	}{
		{"nonstream", nonStreamEvs},
		{"stream", streamEvs},
	} {
		t.Run(mode.name, func(t *testing.T) {
			respAgg, respAggLosses := renderResponsesAgg(t, mode.evs)
			if len(respAggLosses) != 0 {
				t.Errorf("responses agg losses = %+v, want none", respAggLosses)
			}
			out := respAgg["output"].([]any)
			if len(out) != 2 || out[0].(map[string]any)["type"] != "web_search_call" || out[1].(map[string]any)["type"] != "message" {
				t.Fatalf("responses agg output = %+v, want [web_search_call, message]", out)
			}
			msg := out[1].(map[string]any)
			content := msg["content"].([]any)[0].(map[string]any)
			anns := content["annotations"].([]any)
			if len(anns) != 1 {
				t.Fatalf("responses agg annotations = %v, want 1", anns)
			}
			ann := anns[0].(map[string]any)
			if ann["type"] != "url_citation" ||
				ann["url"] != "https://vertexaisearch.cloud.google.com/grounding-api-redirect/abc" ||
				ann["title"] != "Tokyo Guide" ||
				int(ann["start_index"].(float64)) != 5 || int(ann["end_index"].(float64)) != 9 {
				t.Errorf("responses agg annotation = %+v, want start=5 end=9", ann)
			}

			respSSE, respStreamLosses := renderResponsesStream(t, mode.evs)
			if len(respStreamLosses) != 0 {
				t.Errorf("responses stream losses = %+v, want none", respStreamLosses)
			}
			if !strings.Contains(respSSE, "event: response.output_text.annotation.added") {
				t.Errorf("responses stream missing annotation.added:\n%s", respSSE)
			}
			if !strings.Contains(respSSE, "event: response.web_search_call.completed") {
				t.Errorf("responses stream missing web_search_call.completed:\n%s", respSSE)
			}
			if !strings.Contains(respSSE, `"start_index":5`) || !strings.Contains(respSSE, `"end_index":9`) {
				t.Errorf("responses stream wrong rune offsets:\n%s", respSSE)
			}

			chatAgg := renderChatAgg(t, mode.evs)
			chMsg := chatAgg["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)
			chatAnns, ok := chMsg["annotations"].([]any)
			if !ok || len(chatAnns) != 1 {
				t.Fatalf("chat agg annotations = %v, want 1", chMsg["annotations"])
			}
			uc := chatAnns[0].(map[string]any)["url_citation"].(map[string]any)
			if uc["url"] != "https://vertexaisearch.cloud.google.com/grounding-api-redirect/abc" ||
				int(uc["start_index"].(float64)) != 5 || int(uc["end_index"].(float64)) != 9 {
				t.Errorf("chat agg url_citation = %+v, want start=5 end=9", uc)
			}

			msgBody, msgLosses := renderMessagesAgg(t, mode.evs)
			if len(msgLosses) != 0 {
				t.Errorf("messages agg losses = %+v, want none", msgLosses)
			}
			var gotMsg struct {
				Content []struct {
					Type      string           `json:"type"`
					Name      string           `json:"name"`
					Text      string           `json:"text"`
					Content   []map[string]any `json:"content"`
					Citations []struct {
						Type      string `json:"type"`
						URL       string `json:"url"`
						Title     string `json:"title"`
						CitedText string `json:"cited_text"`
					} `json:"citations"`
				} `json:"content"`
				Usage struct {
					ServerToolUse struct {
						WebSearchRequests int `json:"web_search_requests"`
					} `json:"server_tool_use"`
				} `json:"usage"`
			}
			if err := json.Unmarshal(msgBody, &gotMsg); err != nil {
				t.Fatalf("unmarshal messages agg: %v (%s)", err, msgBody)
			}
			if gotMsg.Usage.ServerToolUse.WebSearchRequests != 1 {
				t.Errorf("messages agg web_search_requests = %d, want 1", gotMsg.Usage.ServerToolUse.WebSearchRequests)
			}
			if len(gotMsg.Content) != 5 ||
				gotMsg.Content[0].Type != "server_tool_use" || gotMsg.Content[0].Name != "web_search" ||
				gotMsg.Content[1].Type != "web_search_tool_result" || len(gotMsg.Content[1].Content) != 2 ||
				gotMsg.Content[1].Content[0]["url"] != "https://vertexaisearch.cloud.google.com/grounding-api-redirect/abc" ||
				gotMsg.Content[1].Content[1]["url"] != "https://example.com/extra" ||
				gotMsg.Content[2].Type != "text" || gotMsg.Content[2].Text != "Café " || len(gotMsg.Content[2].Citations) != 0 ||
				gotMsg.Content[3].Type != "text" || gotMsg.Content[3].Text != "東京 🚀" ||
				len(gotMsg.Content[3].Citations) != 1 ||
				gotMsg.Content[3].Citations[0].Type != "web_search_result_location" ||
				gotMsg.Content[3].Citations[0].URL != "https://vertexaisearch.cloud.google.com/grounding-api-redirect/abc" ||
				gotMsg.Content[3].Citations[0].Title != "Tokyo Guide" ||
				gotMsg.Content[3].Citations[0].CitedText != "東京 🚀" ||
				gotMsg.Content[4].Type != "text" || gotMsg.Content[4].Text != " info" || len(gotMsg.Content[4].Citations) != 0 {
				t.Errorf("messages agg content = %+v (body=%s)", gotMsg.Content, msgBody)
			}
			msgSSE, msgStreamLosses := renderMessagesStream(t, mode.evs)
			if len(msgStreamLosses) != 0 {
				t.Errorf("messages stream losses = %+v, want none", msgStreamLosses)
			}
			if !strings.Contains(msgSSE, `"citations_delta"`) ||
				!strings.Contains(msgSSE, `"cited_text":"東京 🚀"`) ||
				!strings.Contains(msgSSE, `"server_tool_use"`) ||
				!strings.Contains(msgSSE, `"web_search_tool_result"`) ||
				!strings.Contains(msgSSE, `"web_search_requests":1`) {
				t.Errorf("messages stream missing citations_delta or web search blocks:\n%s", msgSSE)
			}
		})
	}

	directEvs, err := geminigenerate.DecodeResponse(geminiBody)
	if err != nil {
		t.Fatalf("direct gemini decode: %v", err)
	}
	a := geminigenerate.NewAggregator()
	for _, ev := range directEvs {
		a.Add(ev)
	}
	gotSame, err := a.Response()
	if err != nil {
		t.Fatalf("same-format gemini: %v", err)
	}
	if !bytes.Equal(gotSame, geminiBody) {
		t.Errorf("same-format gemini changed bytes:\ngot:  %s\nwant: %s", gotSame, geminiBody)
	}
}

func TestMessagesToResponsesChatGemini(t *testing.T) {
	msgBody := []byte(`{
		"id": "msg_1",
		"type": "message",
		"role": "assistant",
		"model": "claude-opus-4-6",
		"content": [
			{"type": "server_tool_use", "id": "srvtoolu_1", "name": "web_search", "input": {"query": "oslo"}},
			{"type": "web_search_tool_result", "tool_use_id": "srvtoolu_1", "content": [
				{"type": "web_search_result", "url": "https://example.com/oslo", "title": "Oslo Guide", "encrypted_content": "ENC1"}
			]},
			{"type": "text", "text": "Intro: "},
			{"type": "text", "text": "Café 🚀", "citations": [
				{"type": "web_search_result_location", "url": "https://example.com/oslo", "title": "Oslo Guide", "encrypted_index": "IDX1", "cited_text": "Café info"}
			]}
		],
		"stop_reason": "end_turn",
		"stop_sequence": null,
		"usage": {"input_tokens": 10, "output_tokens": 5}
	}`)

	nonStreamEvs, err := anthropicmessages.DecodeResponse(msgBody, true)
	if err != nil {
		t.Fatalf("messages DecodeResponse: %v", err)
	}
	nonStreamEvs = roundTripEvents(t, nonStreamEvs)

	streamEvs := decodeMessagesStream(t, []string{
		`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-4-6","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":10,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"srvtoolu_1","name":"web_search","input":{}}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"query\":\"oslo\"}"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"web_search_tool_result","tool_use_id":"srvtoolu_1","content":[{"type":"web_search_result","url":"https://example.com/oslo","title":"Oslo Guide","encrypted_content":"ENC1"}]}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"content_block_start","index":2,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"Intro: "}}`,
		`{"type":"content_block_stop","index":2}`,
		`{"type":"content_block_start","index":3,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":3,"delta":{"type":"text_delta","text":"Café 🚀"}}`,
		`{"type":"content_block_delta","index":3,"delta":{"type":"citations_delta","citation":{"type":"web_search_result_location","url":"https://example.com/oslo","title":"Oslo Guide","encrypted_index":"IDX1","cited_text":"Café info"}}}`,
		`{"type":"content_block_stop","index":3}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":5}}`,
		`{"type":"message_stop"}`,
	})

	for _, mode := range []struct {
		name string
		evs  []llm.Event
	}{
		{"nonstream", nonStreamEvs},
		{"stream", streamEvs},
	} {
		t.Run(mode.name, func(t *testing.T) {
			respAgg, _ := renderResponsesAgg(t, mode.evs)
			out := respAgg["output"].([]any)
			var foundAnn map[string]any
			for _, raw := range out {
				it := raw.(map[string]any)
				if it["type"] == "message" {
					c := it["content"].([]any)[0].(map[string]any)
					if anns := c["annotations"].([]any); len(anns) > 0 {
						foundAnn = anns[0].(map[string]any)
					}
				}
			}
			if foundAnn == nil || foundAnn["url"] != "https://example.com/oslo" ||
				int(foundAnn["start_index"].(float64)) != 0 || int(foundAnn["end_index"].(float64)) != 6 {
				t.Errorf("responses agg annotation = %+v, want [0, 6)", foundAnn)
			}

			respSSE, _ := renderResponsesStream(t, mode.evs)
			if !strings.Contains(respSSE, "event: response.output_text.annotation.added") {
				t.Errorf("responses stream missing annotation.added:\n%s", respSSE)
			}

			chatAgg := renderChatAgg(t, mode.evs)
			chMsg := chatAgg["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)
			chatAnns := chMsg["annotations"].([]any)
			if len(chatAnns) != 1 {
				t.Fatalf("chat agg annotations = %v, want 1", chatAnns)
			}
			uc := chatAnns[0].(map[string]any)["url_citation"].(map[string]any)
			if int(uc["start_index"].(float64)) != 7 || int(uc["end_index"].(float64)) != 13 {
				t.Errorf("chat agg url_citation = %+v, want [7, 13)", uc)
			}

			gemAgg, _ := renderGeminiAgg(t, mode.evs)
			cand := gemAgg["candidates"].([]any)[0].(map[string]any)
			gm, ok := cand["groundingMetadata"].(map[string]any)
			if !ok {
				t.Fatalf("gemini agg missing groundingMetadata: %+v", cand)
			}
			supports := gm["groundingSupports"].([]any)
			seg := supports[0].(map[string]any)["segment"].(map[string]any)
			if int(seg["partIndex"].(float64)) != 1 || int(seg["startIndex"].(float64)) != 0 || int(seg["endIndex"].(float64)) != 10 {
				t.Errorf("gemini agg segment = %+v, want partIndex=1 start=0 end=10", seg)
			}

			gemSSE, _ := renderGeminiStream(t, mode.evs)
			if !strings.Contains(gemSSE, `"groundingMetadata"`) || !strings.Contains(gemSSE, `"endIndex":17`) {
				t.Errorf("gemini stream missing groundingMetadata or wrong byte offsets:\n%s", gemSSE)
			}
		})
	}

	directMsgEvs, err := anthropicmessages.DecodeResponse(msgBody, true)
	if err != nil {
		t.Fatalf("direct messages decode: %v", err)
	}
	gotSame, _ := renderMessagesAgg(t, directMsgEvs)
	if !bytes.Equal(gotSame, msgBody) {
		t.Errorf("same-format messages changed bytes:\ngot:  %s\nwant: %s", gotSame, msgBody)
	}
}

func TestResponsesToChatGeminiMessages(t *testing.T) {
	respBody := []byte(`{
		"id": "resp_1",
		"object": "response",
		"model": "gpt-5",
		"status": "completed",
		"output": [
			{"id": "ws_1", "type": "web_search_call", "status": "completed", "action": {"type": "search", "query": "tokyo", "sources": [{"type": "url", "url": "https://example.com/tokyo"}]}},
			{"id": "msg_1", "type": "message", "status": "completed", "role": "assistant", "content": [
				{"type": "output_text", "text": "Hi 東京!", "annotations": [
					{"type": "url_citation", "url": "https://example.com/tokyo", "title": "Tokyo", "start_index": 3, "end_index": 5}
				]}
			]}
		],
		"usage": {"input_tokens": 5, "output_tokens": 3, "total_tokens": 8}
	}`)

	nonStreamEvs, err := openairesponses.DecodeResponse(respBody)
	if err != nil {
		t.Fatalf("responses DecodeResponse: %v", err)
	}
	nonStreamEvs = roundTripEvents(t, nonStreamEvs)

	streamEvs := decodeResponsesStream(t, []string{
		`{"type":"response.created","sequence_number":1,"response":{"id":"resp_1","model":"gpt-5","status":"in_progress","output":[]}}`,
		`{"type":"response.output_item.done","sequence_number":2,"output_index":0,"item":{"id":"ws_1","type":"web_search_call","status":"completed","action":{"type":"search","query":"tokyo","sources":[{"type":"url","url":"https://example.com/tokyo"}]}}}`,
		`{"type":"response.output_item.added","sequence_number":3,"output_index":1,"item":{"id":"msg_1","type":"message","status":"in_progress","role":"assistant","content":[]}}`,
		`{"type":"response.output_text.delta","sequence_number":4,"output_index":1,"content_index":0,"delta":"Hi 東京!"}`,
		`{"type":"response.output_text.annotation.added","sequence_number":5,"output_index":1,"content_index":0,"annotation_index":0,"annotation":{"type":"url_citation","url":"https://example.com/tokyo","title":"Tokyo","start_index":3,"end_index":5}}`,
		`{"type":"response.output_item.done","sequence_number":6,"output_index":1,"item":{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"Hi 東京!","annotations":[{"type":"url_citation","url":"https://example.com/tokyo","title":"Tokyo","start_index":3,"end_index":5}]}]}}`,
		`{"type":"response.completed","sequence_number":7,"response":{"id":"resp_1","model":"gpt-5","status":"completed","output":[{"id":"ws_1","type":"web_search_call","status":"completed","action":{"type":"search","query":"tokyo","sources":[{"type":"url","url":"https://example.com/tokyo"}]}},{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"Hi 東京!","annotations":[{"type":"url_citation","url":"https://example.com/tokyo","title":"Tokyo","start_index":3,"end_index":5}]}]}]}}`,
	})

	for _, mode := range []struct {
		name string
		evs  []llm.Event
	}{
		{"nonstream", nonStreamEvs},
		{"stream", streamEvs},
	} {
		t.Run(mode.name, func(t *testing.T) {
			chatAgg := renderChatAgg(t, mode.evs)
			chMsg := chatAgg["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)
			uc := chMsg["annotations"].([]any)[0].(map[string]any)["url_citation"].(map[string]any)
			if uc["url"] != "https://example.com/tokyo" || int(uc["start_index"].(float64)) != 3 || int(uc["end_index"].(float64)) != 5 {
				t.Errorf("chat agg url_citation = %+v", uc)
			}

			gemAgg, _ := renderGeminiAgg(t, mode.evs)
			gm := gemAgg["candidates"].([]any)[0].(map[string]any)["groundingMetadata"].(map[string]any)
			seg := gm["groundingSupports"].([]any)[0].(map[string]any)["segment"].(map[string]any)
			if int(seg["startIndex"].(float64)) != 3 || int(seg["endIndex"].(float64)) != 9 {
				t.Errorf("gemini agg segment = %+v, want [3, 9)", seg)
			}

			gemSSE, _ := renderGeminiStream(t, mode.evs)
			if !strings.Contains(gemSSE, `"groundingMetadata"`) || !strings.Contains(gemSSE, `"endIndex":9`) {
				t.Errorf("gemini stream missing groundingMetadata:\n%s", gemSSE)
			}

			msgBody, msgLosses := renderMessagesAgg(t, mode.evs)
			for _, l := range msgLosses {
				if l.Path == "content.citations" || l.Path == "sources" {
					t.Errorf("messages agg reported citation/source loss: %+v", l)
				}
			}
			if !strings.Contains(string(msgBody), `"server_tool_use"`) ||
				!strings.Contains(string(msgBody), `"web_search_tool_result"`) ||
				!strings.Contains(string(msgBody), `"web_search_result_location"`) ||
				!strings.Contains(string(msgBody), `"cited_text":"東京"`) {
				t.Errorf("messages agg missing web search blocks or citations: %s", msgBody)
			}
		})
	}

	directRespEvs, err := openairesponses.DecodeResponse(respBody)
	if err != nil {
		t.Fatalf("direct responses decode: %v", err)
	}
	a := openairesponses.NewAggregator(llm.Request{Model: "gpt-5"})
	for _, ev := range directRespEvs {
		a.Add(ev)
	}
	gotSame, err := a.Response()
	if err != nil {
		t.Fatalf("same-format responses: %v", err)
	}
	if !bytes.Equal(gotSame, respBody) {
		t.Errorf("same-format responses changed bytes")
	}
}

func TestChatToResponsesGeminiMessages(t *testing.T) {
	chatBody := []byte(`{
		"id": "chatcmpl_1",
		"object": "chat.completion",
		"created": 1700000000,
		"model": "gpt-5-search-api",
		"choices": [{
			"index": 0,
			"message": {
				"role": "assistant",
				"content": "Hi 🚀!",
				"annotations": [{
					"type": "url_citation",
					"url_citation": {"url": "https://example.com/rocket", "title": "Rocket", "start_index": 3, "end_index": 4}
				}]
			},
			"finish_reason": "stop"
		}]
	}`)

	nonStreamEvs, err := openaichat.DecodeResponse(chatBody)
	if err != nil {
		t.Fatalf("chat DecodeResponse: %v", err)
	}
	nonStreamEvs = roundTripEvents(t, nonStreamEvs)

	streamEvs := decodeChatStream(t, []string{
		`{"id":"chatcmpl_1","object":"chat.completion.chunk","created":1700000000,"model":"gpt-5-search-api","choices":[{"index":0,"delta":{"role":"assistant","content":"Hi 🚀!"}}]}`,
		`{"id":"chatcmpl_1","object":"chat.completion.chunk","created":1700000000,"model":"gpt-5-search-api","choices":[{"index":0,"delta":{"annotations":[{"type":"url_citation","url_citation":{"url":"https://example.com/rocket","title":"Rocket","start_index":3,"end_index":4}}]},"finish_reason":"stop"}]}`,
		`[DONE]`,
	})

	for _, mode := range []struct {
		name string
		evs  []llm.Event
	}{
		{"nonstream", nonStreamEvs},
		{"stream", streamEvs},
	} {
		t.Run(mode.name, func(t *testing.T) {
			respAgg, _ := renderResponsesAgg(t, mode.evs)
			ann := respAgg["output"].([]any)[0].(map[string]any)["content"].([]any)[0].(map[string]any)["annotations"].([]any)[0].(map[string]any)
			if ann["url"] != "https://example.com/rocket" || int(ann["start_index"].(float64)) != 3 || int(ann["end_index"].(float64)) != 4 {
				t.Errorf("responses agg ann = %+v", ann)
			}

			respSSE, _ := renderResponsesStream(t, mode.evs)
			if !strings.Contains(respSSE, "event: response.output_text.annotation.added") {
				t.Errorf("responses stream missing annotation.added:\n%s", respSSE)
			}

			gemAgg, _ := renderGeminiAgg(t, mode.evs)
			gm := gemAgg["candidates"].([]any)[0].(map[string]any)["groundingMetadata"].(map[string]any)
			seg := gm["groundingSupports"].([]any)[0].(map[string]any)["segment"].(map[string]any)
			if int(seg["startIndex"].(float64)) != 3 || int(seg["endIndex"].(float64)) != 7 {
				t.Errorf("gemini agg segment = %+v, want [3, 7)", seg)
			}

			msgBody, msgLosses := renderMessagesAgg(t, mode.evs)
			if len(msgLosses) != 0 {
				t.Errorf("messages agg losses = %+v, want none", msgLosses)
			}
			var gotMsg struct {
				Content []struct {
					Type      string `json:"type"`
					Text      string `json:"text"`
					Citations []struct {
						Type      string `json:"type"`
						URL       string `json:"url"`
						Title     string `json:"title"`
						CitedText string `json:"cited_text"`
					} `json:"citations"`
				} `json:"content"`
			}
			if err := json.Unmarshal(msgBody, &gotMsg); err != nil {
				t.Fatalf("unmarshal messages agg: %v (%s)", err, msgBody)
			}
			if len(gotMsg.Content) != 3 ||
				gotMsg.Content[0].Type != "text" || gotMsg.Content[0].Text != "Hi " || len(gotMsg.Content[0].Citations) != 0 ||
				gotMsg.Content[1].Type != "text" || gotMsg.Content[1].Text != "🚀" ||
				len(gotMsg.Content[1].Citations) != 1 ||
				gotMsg.Content[1].Citations[0].Type != "web_search_result_location" ||
				gotMsg.Content[1].Citations[0].URL != "https://example.com/rocket" ||
				gotMsg.Content[1].Citations[0].Title != "Rocket" ||
				gotMsg.Content[1].Citations[0].CitedText != "🚀" ||
				gotMsg.Content[2].Type != "text" || gotMsg.Content[2].Text != "!" || len(gotMsg.Content[2].Citations) != 0 {
				t.Errorf("messages agg content = %+v (body=%s)", gotMsg.Content, msgBody)
			}
		})
	}
}

func TestBadMetadataAndNonHTTPURLsNeverFailReply(t *testing.T) {
	badGemini := []byte(`{"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"Still works"}]},"finishReason":"STOP","groundingMetadata":"not-an-object"}]}`)
	evs, err := geminigenerate.DecodeResponse(badGemini)
	if err != nil {
		t.Fatalf("malformed groundingMetadata failed reply: %v", err)
	}
	chatAgg := renderChatAgg(t, evs)
	msg := chatAgg["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)
	if msg["content"] != "Still works" || msg["annotations"] != nil {
		t.Errorf("malformed groundingMetadata chat msg = %+v", msg)
	}

	mixedGemini := []byte(`{
		"candidates": [{
			"index": 0,
			"content": {"role": "model", "parts": [{"text": "café"}]},
			"finishReason": "STOP",
			"groundingMetadata": {
				"groundingChunks": [
					{"web": {"uri": "javascript:alert(1)", "title": "XSS"}},
					{"web": {"uri": "https://example.com/ok", "title": "OK"}},
					{"web": {"uri": "data:text/plain,bad", "title": "Data"}}
				],
				"groundingSupports": [
					{"segment": {"startIndex": 0, "endIndex": 5}, "groundingChunkIndices": [0, 99, -1, 2]},
					{"segment": {"startIndex": 0, "endIndex": 4}, "groundingChunkIndices": [1]}
				]
			}
		}]
	}`)
	evs, err = geminigenerate.DecodeResponse(mixedGemini)
	if err != nil {
		t.Fatalf("mixed gemini failed: %v", err)
	}
	var itemCits []llm.Citation
	var finSources []llm.Source
	for _, ev := range evs {
		if ev.Type == llm.EventItemEnd {
			itemCits = append(itemCits, ev.Citations...)
		}
		if ev.Type == llm.EventFinish {
			finSources = ev.Sources
		}
	}
	if len(finSources) != 1 || finSources[0].URL != "https://example.com/ok" {
		t.Errorf("sources = %+v, want only https://example.com/ok", finSources)
	}
	if len(itemCits) != 1 || itemCits[0].URL != "https://example.com/ok" {
		t.Fatalf("citations = %+v, want only https://example.com/ok", itemCits)
	}
	if itemCits[0].StartIndex != nil || itemCits[0].EndIndex != nil {
		t.Errorf("mid-rune offset produced range [%v, %v], want nil range", itemCits[0].StartIndex, itemCits[0].EndIndex)
	}

	badMsg := []byte(`{
		"id":"msg_bad","type":"message","role":"assistant","model":"claude-opus-4-6",
		"content":[{"type":"text","text":"Hi","citations":[
			{"type":"web_search_result_location","url":"javascript:void(0)","title":"Bad","encrypted_index":"X"},
			{"type":"unknown_citation_kind","url":"https://example.com/u","title":"Unknown"}
		]}],
		"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}
	}`)
	evs, err = anthropicmessages.DecodeResponse(badMsg, true)
	if err != nil {
		t.Fatalf("bad messages citations failed: %v", err)
	}
	for _, ev := range evs {
		if len(ev.Citations) != 0 {
			t.Errorf("expected bad/unknown citations to be dropped, got %+v", ev.Citations)
		}
	}
}

func TestNextTurnReplayAcrossAllTargets(t *testing.T) {
	targets := []struct {
		name   string
		encode func(llm.Request) ([]byte, []llm.Loss, error)
	}{
		{"claude", func(r llm.Request) ([]byte, []llm.Loss, error) {
			return anthropicmessages.EncodeRequest(r)
		}},
		{"responses", func(r llm.Request) ([]byte, []llm.Loss, error) {
			return openairesponses.EncodeRequest(r)
		}},
		{"chat", func(r llm.Request) ([]byte, []llm.Loss, error) {
			return openaichat.EncodeRequest(r)
		}},
		{"gemini", func(r llm.Request) ([]byte, []llm.Loss, error) {
			return geminigenerate.EncodeRequestWith(r, geminigenerate.EncodeOptions{})
		}},
	}

	replays := []struct {
		name  string
		parse func() (llm.Request, error)
	}{
		{
			name: "responses_with_url_citation",
			parse: func() (llm.Request, error) {
				return openairesponses.ParseRequest([]byte(`{
					"model": "claude-opus-4-6",
					"input": [
						{"type": "message", "role": "user", "content": [{"type": "input_text", "text": "Hi"}]},
						{"type": "message", "role": "assistant", "content": [
							{"type": "output_text", "text": "Tokyo info", "annotations": [
								{"type": "url_citation", "url": "https://example.com/tokyo", "title": "Tokyo", "start_index": 0, "end_index": 5}
							]}
						]},
						{"type": "message", "role": "user", "content": [{"type": "input_text", "text": "More?"}]}
					]
				}`))
			},
		},
		{
			name: "chat_with_annotations",
			parse: func() (llm.Request, error) {
				return openaichat.ParseRequest([]byte(`{
					"model": "claude-opus-4-6",
					"messages": [
						{"role": "user", "content": "Hi"},
						{"role": "assistant", "content": "Tokyo info", "annotations": [
							{"type": "url_citation", "url_citation": {"url": "https://example.com/tokyo", "title": "Tokyo", "start_index": 0, "end_index": 5}}
						]},
						{"role": "user", "content": "More?"}
					]
				}`))
			},
		},
		{
			name: "messages_cross_format_no_citations",
			parse: func() (llm.Request, error) {
				return anthropicmessages.ParseRequest([]byte(`{
					"model": "claude-opus-4-6",
					"max_tokens": 1024,
					"messages": [
						{"role": "user", "content": "Hi"},
						{"role": "assistant", "content": [{"type": "text", "text": "Tokyo info"}]},
						{"role": "user", "content": "More?"}
					]
				}`))
			},
		},
		{
			name: "gemini_model_turn",
			parse: func() (llm.Request, error) {
				return geminigenerate.ParseRequest("claude-opus-4-6", false, []byte(`{
					"contents": [
						{"role": "user", "parts": [{"text": "Hi"}]},
						{"role": "model", "parts": [{"text": "Tokyo info"}]},
						{"role": "user", "parts": [{"text": "More?"}]}
					]
				}`))
			},
		},
	}

	for _, rp := range replays {
		req, err := rp.parse()
		if err != nil {
			t.Fatalf("parse %s: %v", rp.name, err)
		}
		for _, tg := range targets {
			t.Run(rp.name+"_to_"+tg.name, func(t *testing.T) {
				body, _, err := tg.encode(req)
				if err != nil {
					t.Fatalf("encode %s -> %s: %v", rp.name, tg.name, err)
				}
				if !strings.Contains(string(body), "Tokyo info") {
					t.Errorf("encoded body lost assistant text: %s", body)
				}
				if tg.name == "claude" && (strings.Contains(string(body), "url_citation") || strings.Contains(string(body), "annotations")) {
					t.Errorf("claude encoder leaked foreign citation fields: %s", body)
				}
			})
		}
	}
}

func TestMessagesUnencryptedWebSearchReplay(t *testing.T) {
	unencrypted := []byte(`{
		"model": "claude-opus-4-6",
		"max_tokens": 1024,
		"messages": [
			{"role": "user", "content": "Search Tokyo"},
			{"role": "assistant", "content": [
				{"type": "server_tool_use", "id": "srvtoolu_0123456789abcdef01234567", "name": "web_search", "input": {}},
				{"type": "web_search_tool_result", "tool_use_id": "srvtoolu_0123456789abcdef01234567", "content": [
					{"type": "web_search_result", "url": "https://example.com/tokyo", "title": "Tokyo Guide", "page_age": null}
				]},
				{"type": "text", "text": "Café "},
				{"type": "text", "text": "東京 🚀", "citations": [
					{"type": "web_search_result_location", "url": "https://example.com/tokyo", "title": "Tokyo Guide", "cited_text": "東京 🚀"}
				]},
				{"type": "text", "text": " info"}
			]},
			{"role": "user", "content": "Tell me more"}
		]
	}`)

	req, err := anthropicmessages.ParseRequest(unencrypted)
	if err != nil {
		t.Fatalf("ParseRequest(unencrypted): %v", err)
	}

	encoders := []struct {
		name   string
		encode func(llm.Request) ([]byte, []llm.Loss, error)
	}{
		{"gemini", func(in llm.Request) ([]byte, []llm.Loss, error) {
			return geminigenerate.EncodeRequestWith(in, geminigenerate.EncodeOptions{})
		}},
		{"responses", openairesponses.EncodeRequest},
		{"chat", openaichat.EncodeRequest},
	}

	for _, enc := range encoders {
		t.Run("unencrypted_to_"+enc.name, func(t *testing.T) {
			body, losses, err := enc.encode(req)
			if err != nil {
				t.Fatalf("encode to %s: %v", enc.name, err)
			}
			if len(losses) != 0 {
				t.Errorf("%s losses = %+v, want none", enc.name, losses)
			}
			for _, want := range []string{"Café ", "東京 🚀", " info"} {
				if !strings.Contains(string(body), want) {
					t.Errorf("%s body missing assistant text %q: %s", enc.name, want, body)
				}
			}
			for _, unwanted := range []string{"server_tool_use", "web_search_tool_result", "web_search_result_location"} {
				if strings.Contains(string(body), unwanted) {
					t.Errorf("%s body leaked %q: %s", enc.name, unwanted, body)
				}
			}
		})
	}

	encrypted := []byte(`{
		"model": "claude-opus-4-6",
		"max_tokens": 1024,
		"messages": [
			{"role": "user", "content": "Search Tokyo"},
			{"role": "assistant", "content": [
				{"type": "server_tool_use", "id": "srvtoolu_0123456789abcdef01234567", "name": "web_search", "input": {"query": "tokyo"}},
				{"type": "web_search_tool_result", "tool_use_id": "srvtoolu_0123456789abcdef01234567", "content": [
					{"type": "web_search_result", "url": "https://example.com/tokyo", "title": "Tokyo Guide", "encrypted_content": "ENC_DATA"}
				]},
				{"type": "text", "text": "東京 🚀", "citations": [
					{"type": "web_search_result_location", "url": "https://example.com/tokyo", "title": "Tokyo Guide", "encrypted_index": "ENC_IDX", "cited_text": "東京 🚀"}
				]}
			]},
			{"role": "user", "content": "Tell me more"}
		]
	}`)

	encReq, err := anthropicmessages.ParseRequest(encrypted)
	if err != nil {
		t.Fatalf("ParseRequest(encrypted): %v", err)
	}
	reencoded, encLosses, err := anthropicmessages.EncodeRequest(encReq)
	if err != nil {
		t.Fatalf("EncodeRequest(encrypted): %v", err)
	}
	if len(encLosses) != 0 {
		t.Errorf("EncodeRequest(encrypted) losses = %+v, want none", encLosses)
	}
	for _, want := range []string{"server_tool_use", "web_search_tool_result", "ENC_DATA", "ENC_IDX"} {
		if !strings.Contains(string(reencoded), want) {
			t.Errorf("encrypted history lost %q on Messages round-trip: %s", want, reencoded)
		}
	}
	for _, enc := range encoders {
		t.Run("encrypted_to_"+enc.name, func(t *testing.T) {
			_, losses, err := enc.encode(encReq)
			if err != nil {
				t.Fatalf("encode encrypted to %s: %v", enc.name, err)
			}
			for _, wantPath := range []string{"messages[1].content[0]", "messages[1].content[1]", "messages[1].content[2].citations"} {
				if !hasLossPath(losses, wantPath) {
					t.Errorf("%s losses = %v, want %q preserved for real encrypted blocks", enc.name, lossPaths(losses), wantPath)
				}
			}
		})
	}
}

func geminiGrounding(t *testing.T, evs []llm.Event) (whole, streamed []any) {
	t.Helper()
	queriesOf := func(raw []byte) []any {
		var reply struct {
			Candidates []struct {
				GroundingMetadata struct {
					Queries []any `json:"webSearchQueries"`
				} `json:"groundingMetadata"`
			} `json:"candidates"`
		}
		if err := json.Unmarshal(raw, &reply); err != nil {
			t.Fatalf("unmarshal %s: %v", raw, err)
		}
		if len(reply.Candidates) == 0 {
			return nil
		}
		return reply.Candidates[0].GroundingMetadata.Queries
	}
	a := geminigenerate.NewAggregator()
	for _, ev := range evs {
		a.Add(ev)
	}
	body, err := a.Response()
	if err != nil {
		t.Fatal(err)
	}
	whole = queriesOf(body)
	sse, _ := renderGeminiStream(t, evs)
	for _, line := range strings.Split(sse, "\n") {
		if data, ok := strings.CutPrefix(line, "data: "); ok {
			streamed = append(streamed, queriesOf([]byte(data))...)
		}
	}
	return whole, streamed
}

func TestSearchQueriesAcrossFormats(t *testing.T) {
	gemini := decodeGeminiStream(t, []string{
		`{"candidates":[{"content":{"parts":[{"text":"Rain."}],"role":"model"},"finishReason":"STOP","groundingMetadata":{"webSearchQueries":["oslo weather"],"groundingChunks":[{"web":{"uri":"https://example.com/oslo","title":"Oslo"}}]}}],"responseId":"r1"}`,
	})
	claude, err := anthropicmessages.DecodeResponse([]byte(`{"id":"msg_1","type":"message","role":"assistant","model":"claude","content":[
		{"type":"server_tool_use","id":"srvtoolu_1","name":"web_search","input":{"query":"oslo weather"}},
		{"type":"web_search_tool_result","tool_use_id":"srvtoolu_1","content":[{"type":"web_search_result","url":"https://example.com/oslo","title":"Oslo","encrypted_content":"E"}]},
		{"type":"server_tool_use","id":"srvtoolu_2","name":"web_search","input":{"query":"bergen rain"}},
		{"type":"web_search_tool_result","tool_use_id":"srvtoolu_2","content":[]},
		{"type":"text","text":"Rain."}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`), true)
	if err != nil {
		t.Fatal(err)
	}
	claude = roundTripEvents(t, claude)

	t.Run("a Messages client of Gemini gets the query", func(t *testing.T) {
		body, _ := renderMessagesAgg(t, gemini)
		stream, _ := renderMessagesStream(t, gemini)
		for mode, got := range map[string]string{"whole": string(body), "stream": stream} {
			if !strings.Contains(got, `"input":{"query":"oslo weather"}`) {
				t.Errorf("%s: no input.query:\n%s", mode, got)
			}
		}
	})

	t.Run("a Gemini client of Claude gets the queries", func(t *testing.T) {
		want := []any{"oslo weather", "bergen rain"}
		whole, streamed := geminiGrounding(t, claude)
		if !reflect.DeepEqual(whole, want) {
			t.Errorf("whole webSearchQueries = %v, want %v", whole, want)
		}
		if !reflect.DeepEqual(streamed, want) {
			t.Errorf("stream webSearchQueries = %v, want %v", streamed, want)
		}
	})

	t.Run("a Gemini client gets queries with no sources", func(t *testing.T) {
		evs := []llm.Event{
			{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r", Model: "m", Format: llm.FormatOpenAIResponses}},
			{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}, SearchQueries: []string{"oslo weather"}},
		}
		whole, streamed := geminiGrounding(t, evs)
		want := []any{"oslo weather"}
		if !reflect.DeepEqual(whole, want) || !reflect.DeepEqual(streamed, want) {
			t.Errorf("webSearchQueries = %v and %v, want %v", whole, streamed, want)
		}
		body, _ := renderGeminiAgg(t, evs)
		cand := body["candidates"].([]any)[0].(map[string]any)
		if gm := cand["groundingMetadata"]; !reflect.DeepEqual(gm, map[string]any{"webSearchQueries": want}) {
			t.Errorf("groundingMetadata = %v, want the queries alone", gm)
		}
	})

	t.Run("clients with no place for the query report it", func(t *testing.T) {
		chatLosses := func(evs []llm.Event) (whole, streamed []llm.Loss) {
			a := openaichat.NewAggregator()
			var buf bytes.Buffer
			w := openaichat.NewStreamWriter(&buf, false)
			for _, ev := range evs {
				a.Add(ev)
				if err := w.Write(ev); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := a.Response(); err != nil {
				t.Fatal(err)
			}
			return a.Losses(), w.Losses()
		}
		chatWhole, chatStream := chatLosses(gemini)
		_, respWhole := renderResponsesAgg(t, gemini)
		_, respStream := renderResponsesStream(t, gemini)
		for name, losses := range map[string][]llm.Loss{"responses whole": respWhole, "responses stream": respStream} {
			if hasLossPath(losses, "search_queries") {
				t.Errorf("%s: losses = %+v, want none: the search item holds the queries", name, losses)
			}
		}
		for name, losses := range map[string][]llm.Loss{"chat whole": chatWhole, "chat stream": chatStream} {
			if n := len(slices.DeleteFunc(slices.Clone(losses), func(l llm.Loss) bool { return l.Path != "search_queries" || l.Kind != llm.LossDropped })); n != 1 {
				t.Errorf("%s: losses = %+v, want one dropped loss at search_queries", name, losses)
			}
		}
		_, claudeWhole := renderResponsesAgg(t, claude)
		_, claudeStream := renderResponsesStream(t, claude)
		for name, losses := range map[string][]llm.Loss{"whole": claudeWhole, "stream": claudeStream} {
			if hasLossPath(losses, "search_queries") {
				t.Errorf("%s of Claude: losses = %+v, want none for the queries a Response writes from Claude's blocks", name, losses)
			}
		}
	})
}
