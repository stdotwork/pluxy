package anthropicmessages

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/sdk/llm"
)

var srvToolIDPattern = regexp.MustCompile(`^srvtoolu_[0-9a-f]{24}$`)

func intPtr(v int) *int { return &v }

func aggregateReply(t *testing.T, evs []llm.Event) ([]byte, []llm.Loss) {
	t.Helper()
	a := NewAggregator()
	for _, ev := range evs {
		a.Add(ev)
	}
	out, err := a.Response()
	if err != nil {
		t.Fatal(err)
	}
	return out, a.Losses()
}

func streamReply(t *testing.T, evs []llm.Event) ([]byte, []string, []llm.Loss) {
	t.Helper()
	var buf bytes.Buffer
	w := NewStreamWriter(&buf)
	for _, ev := range evs {
		if err := w.Write(ev); err != nil {
			t.Fatal(err)
		}
	}
	raw := buf.Bytes()
	var lines []string
	for _, c := range strings.Split(strings.TrimSuffix(string(raw), "\n\n"), "\n\n") {
		if c == "" {
			continue
		}
		parts := strings.SplitN(c, "\n", 2)
		lines = append(lines, strings.TrimPrefix(parts[0], "event: ")+" "+strings.TrimPrefix(parts[1], "data: "))
	}
	return raw, lines, w.Losses()
}

func hasLoss(losses []llm.Loss, path string) (llm.Loss, bool) {
	for _, l := range losses {
		if l.Path == path {
			return l, true
		}
	}
	return llm.Loss{}, false
}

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
	a := citedAggregate(3)
	out, err := a.Response()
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
	again, err := a.Response()
	if err != nil {
		t.Fatal(err)
	}
	sameJSON(t, "second response", again, string(out))
	small := testing.AllocsPerRun(1, func() { citedAggregate(500) })
	large := testing.AllocsPerRun(1, func() { citedAggregate(2000) })
	if large > 8*small {
		t.Errorf("4x the citations took %.0f allocations against %.0f: each delta rewrites the whole list", large, small)
	}
}

func TestNonAnthropicWebSearchBlocksAndCitations(t *testing.T) {
	evs := []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "gem_1", Model: "gemini-2.5-pro", Format: llm.FormatGeminiGenerate}},
		{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemReasoning}},
		{Type: llm.EventReasoningDelta, Index: 0, Delta: "Checking Tokyo facts."},
		{Type: llm.EventItemEnd, Index: 0, Opaque: &llm.Opaque{Format: llm.FormatGeminiGenerate, Data: "gsig"}},
		{Type: llm.EventItemStart, Index: 1, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
		{Type: llm.EventTextDelta, Index: 1, Delta: "Café "},
		{Type: llm.EventTextDelta, Index: 1, Delta: "東京 🚀 info"},
		{Type: llm.EventItemEnd, Index: 1, Citations: llm.Citations{
			{URL: "https://example.com/tokyo", Title: "Tokyo Guide", StartIndex: intPtr(5), EndIndex: intPtr(9)},
		}},
		{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop},
			Usage: &llm.Usage{InputTokens: llm.Int64(12), OutputTokens: llm.Int64(7)},
			Sources: llm.Sources{
				{URL: "https://example.com/tokyo", Title: "Tokyo Guide"},
				{URL: "https://example.com/tokyo", Title: "Duplicate Title"},
				{URL: "https://example.com/untitled"},
			}},
	}

	t.Run("aggregator", func(t *testing.T) {
		body, losses := aggregateReply(t, evs)
		if len(losses) != 0 {
			t.Fatalf("losses = %+v, want none", losses)
		}
		var reply struct {
			Content []map[string]any `json:"content"`
			Usage   map[string]any   `json:"usage"`
		}
		if err := json.Unmarshal(body, &reply); err != nil {
			t.Fatalf("unmarshal: %v\n%s", err, body)
		}
		if len(reply.Content) != 6 {
			t.Fatalf("content len = %d, want 6 (thinking, server_tool_use, web_search_tool_result, 3 text segments): %s", len(reply.Content), body)
		}
		if reply.Content[0]["type"] != "thinking" || reply.Content[0]["signature"] != "gsig" {
			t.Errorf("content[0] = %+v, want leading thinking block", reply.Content[0])
		}
		call := reply.Content[1]
		callID, _ := call["id"].(string)
		if call["type"] != "server_tool_use" || call["name"] != "web_search" || !srvToolIDPattern.MatchString(callID) {
			t.Errorf("content[1] = %+v, want server_tool_use web_search with srvtoolu_<24hex>", call)
		}
		input, ok := call["input"].(map[string]any)
		if !ok || len(input) != 0 {
			t.Errorf("server_tool_use input = %+v, want empty object", call["input"])
		}
		res := reply.Content[2]
		if res["type"] != "web_search_tool_result" || res["tool_use_id"] != callID {
			t.Errorf("content[2] = %+v, want web_search_tool_result matching %q", res, callID)
		}
		results, _ := res["content"].([]any)
		if len(results) != 2 {
			t.Fatalf("search results len = %d, want 2 distinct sources: %s", len(results), body)
		}
		r0 := results[0].(map[string]any)
		if r0["type"] != "web_search_result" || r0["url"] != "https://example.com/tokyo" || r0["title"] != "Tokyo Guide" {
			t.Errorf("result[0] = %+v", r0)
		}
		if v, exists := r0["page_age"]; !exists || v != nil {
			t.Errorf("result[0].page_age = %v (exists=%v), want null", v, exists)
		}
		if _, exists := r0["encrypted_content"]; exists {
			t.Errorf("result[0] unexpectedly has encrypted_content: %+v", r0)
		}
		r1 := results[1].(map[string]any)
		if r1["type"] != "web_search_result" || r1["url"] != "https://example.com/untitled" || r1["title"] != "https://example.com/untitled" {
			t.Errorf("result[1] = %+v, want URL as title when title is empty", r1)
		}
		if v, exists := r1["page_age"]; !exists || v != nil {
			t.Errorf("result[1].page_age = %v (exists=%v), want null", v, exists)
		}

		var joined strings.Builder
		for _, blk := range reply.Content[3:] {
			if blk["type"] != "text" {
				t.Fatalf("expected text block, got %+v", blk)
			}
			joined.WriteString(blk["text"].(string))
		}
		if joined.String() != "Café 東京 🚀 info" {
			t.Errorf("joined text = %q, want %q", joined.String(), "Café 東京 🚀 info")
		}
		if reply.Content[3]["text"] != "Café " || reply.Content[3]["citations"] != nil {
			t.Errorf("content[3] = %+v, want plain text 'Café '", reply.Content[3])
		}
		if reply.Content[4]["text"] != "東京 🚀" {
			t.Errorf("content[4].text = %q, want '東京 🚀'", reply.Content[4]["text"])
		}
		cits, _ := reply.Content[4]["citations"].([]any)
		if len(cits) != 1 {
			t.Fatalf("content[4].citations = %+v, want 1", reply.Content[4]["citations"])
		}
		c0 := cits[0].(map[string]any)
		if c0["type"] != "web_search_result_location" || c0["url"] != "https://example.com/tokyo" ||
			c0["title"] != "Tokyo Guide" || c0["cited_text"] != "東京 🚀" {
			t.Errorf("citation[0] = %+v", c0)
		}
		if _, exists := c0["encrypted_index"]; exists {
			t.Errorf("citation[0] unexpectedly has encrypted_index: %+v", c0)
		}
		if reply.Content[5]["text"] != " info" || reply.Content[5]["citations"] != nil {
			t.Errorf("content[5] = %+v, want plain text ' info'", reply.Content[5])
		}

		stu, _ := reply.Usage["server_tool_use"].(map[string]any)
		if stu == nil || int(stu["web_search_requests"].(float64)) != 1 {
			t.Errorf("usage = %+v, want server_tool_use.web_search_requests = 1", reply.Usage)
		}
	})

	t.Run("stream", func(t *testing.T) {
		_, lines, losses := streamReply(t, evs)
		if len(losses) != 0 {
			t.Fatalf("losses = %+v, want none", losses)
		}
		var types []string
		var citationDeltas []map[string]any
		var searchCall, searchRes map[string]any
		var callIdx, resIdx int
		var msgDeltaUsage map[string]any
		var textStopPos, citeDeltaPos, callStartPos, callStopPos, resStartPos, resStopPos, msgDeltaPos int
		for i, line := range lines {
			typ, data, _ := strings.Cut(line, " ")
			types = append(types, typ)
			var m map[string]any
			if err := json.Unmarshal([]byte(data), &m); err != nil {
				t.Fatalf("unmarshal event %d: %v", i, err)
			}
			switch typ {
			case "content_block_start":
				cb := m["content_block"].(map[string]any)
				idx := int(m["index"].(float64))
				switch cb["type"] {
				case "server_tool_use":
					searchCall, callIdx, callStartPos = cb, idx, i
				case "web_search_tool_result":
					searchRes, resIdx, resStartPos = cb, idx, i
				}
			case "content_block_delta":
				d := m["delta"].(map[string]any)
				if d["type"] == "citations_delta" {
					citationDeltas = append(citationDeltas, m)
					citeDeltaPos = i
				}
			case "content_block_stop":
				idx := int(m["index"].(float64))
				switch idx {
				case 1:
					textStopPos = i
				case 2:
					callStopPos = i
				case 3:
					resStopPos = i
				}
			case "message_delta":
				msgDeltaPos = i
				msgDeltaUsage, _ = m["usage"].(map[string]any)
			}
		}
		if len(citationDeltas) != 1 {
			t.Fatalf("citations_delta count = %d, want 1; events:\n%s", len(citationDeltas), strings.Join(lines, "\n"))
		}
		if int(citationDeltas[0]["index"].(float64)) != 1 || citeDeltaPos >= textStopPos {
			t.Errorf("citations_delta index=%v pos=%d textStopPos=%d, want index 1 before block stop", citationDeltas[0]["index"], citeDeltaPos, textStopPos)
		}
		cit := citationDeltas[0]["delta"].(map[string]any)["citation"].(map[string]any)
		if cit["type"] != "web_search_result_location" || cit["url"] != "https://example.com/tokyo" ||
			cit["title"] != "Tokyo Guide" || cit["cited_text"] != "東京 🚀" {
			t.Errorf("citations_delta citation = %+v", cit)
		}
		if searchCall == nil || searchRes == nil {
			t.Fatalf("missing search blocks in stream:\n%s", strings.Join(lines, "\n"))
		}
		callID, _ := searchCall["id"].(string)
		if !srvToolIDPattern.MatchString(callID) || searchCall["name"] != "web_search" {
			t.Errorf("search call = %+v", searchCall)
		}
		if searchRes["tool_use_id"] != callID {
			t.Errorf("search result tool_use_id = %v, want %q", searchRes["tool_use_id"], callID)
		}
		if callIdx != 2 || resIdx != 3 {
			t.Errorf("search block indexes = %d, %d, want 2, 3", callIdx, resIdx)
		}
		if !(textStopPos < callStartPos && callStartPos < callStopPos && callStopPos < resStartPos && resStartPos < resStopPos && resStopPos < msgDeltaPos) {
			t.Errorf("event order wrong: textStop=%d callStart=%d callStop=%d resStart=%d resStop=%d msgDelta=%d\ntypes=%v",
				textStopPos, callStartPos, callStopPos, resStartPos, resStopPos, msgDeltaPos, types)
		}
		results := searchRes["content"].([]any)
		if len(results) != 2 {
			t.Fatalf("stream search results len = %d, want 2", len(results))
		}
		r1 := results[1].(map[string]any)
		if r1["title"] != "https://example.com/untitled" {
			t.Errorf("untitled source title = %v, want URL", r1["title"])
		}
		stu, _ := msgDeltaUsage["server_tool_use"].(map[string]any)
		if stu == nil || int(stu["web_search_requests"].(float64)) != 1 {
			t.Errorf("message_delta usage = %+v, want server_tool_use.web_search_requests = 1", msgDeltaUsage)
		}
	})
}

func TestNonAnthropicAggregatorSplitOverlappingAndNilRanges(t *testing.T) {
	t.Run("overlapping and touching ranges", func(t *testing.T) {
		text := "Alpha beta gamma delta!"
		evs := []llm.Event{
			{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r1", Model: "gemini-2.5-pro", Format: llm.FormatGeminiGenerate}},
			{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
			{Type: llm.EventTextDelta, Index: 0, Delta: text},
			{Type: llm.EventItemEnd, Index: 0, Citations: llm.Citations{
				{URL: "https://a.example/1", Title: "One", StartIndex: intPtr(6), EndIndex: intPtr(16)},
				{URL: "https://a.example/0", Title: "Zero", StartIndex: intPtr(0), EndIndex: intPtr(10)},
				{URL: "https://a.example/2", Title: "Two", StartIndex: intPtr(16), EndIndex: intPtr(22)},
			}},
			{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
		}
		body, losses := aggregateReply(t, evs)
		if len(losses) != 0 {
			t.Fatalf("losses = %+v, want none", losses)
		}
		var reply struct {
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
		if err := json.Unmarshal(body, &reply); err != nil {
			t.Fatal(err)
		}
		if len(reply.Content) != 3 {
			t.Fatalf("got %d blocks, want 3 (merged [0,16), touching [16,22), trailing '!'): %s", len(reply.Content), body)
		}
		var joined strings.Builder
		for _, b := range reply.Content {
			joined.WriteString(b.Text)
		}
		if joined.String() != text {
			t.Errorf("joined = %q, want %q", joined.String(), text)
		}
		if reply.Content[0].Text != "Alpha beta gamma" || len(reply.Content[0].Citations) != 2 {
			t.Fatalf("block[0] = %+v, want merged 'Alpha beta gamma' with 2 citations", reply.Content[0])
		}
		if reply.Content[0].Citations[0].URL != "https://a.example/0" || reply.Content[0].Citations[0].CitedText != "Alpha beta" {
			t.Errorf("block[0].citations[0] = %+v", reply.Content[0].Citations[0])
		}
		if reply.Content[0].Citations[1].URL != "https://a.example/1" || reply.Content[0].Citations[1].CitedText != "beta gamma" {
			t.Errorf("block[0].citations[1] = %+v", reply.Content[0].Citations[1])
		}
		if reply.Content[1].Text != " delta" || len(reply.Content[1].Citations) != 1 || reply.Content[1].Citations[0].CitedText != " delta" {
			t.Errorf("block[1] = %+v, want touching ' delta' with 1 citation", reply.Content[1])
		}
		if reply.Content[2].Text != "!" || len(reply.Content[2].Citations) != 0 {
			t.Errorf("block[2] = %+v, want plain '!'", reply.Content[2])
		}
	})

	t.Run("nil range only", func(t *testing.T) {
		text := "Whole item cited."
		evs := []llm.Event{
			{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r2", Model: "gemini-2.5-pro", Format: llm.FormatGeminiGenerate}},
			{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
			{Type: llm.EventTextDelta, Index: 0, Delta: text},
			{Type: llm.EventItemEnd, Index: 0, Citations: llm.Citations{
				{URL: "https://a.example/whole", Title: "Whole"},
			}},
			{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
		}
		body, losses := aggregateReply(t, evs)
		if len(losses) != 0 {
			t.Fatalf("losses = %+v, want none", losses)
		}
		var reply struct {
			Content []struct {
				Text      string `json:"text"`
				Citations []struct {
					URL       string `json:"url"`
					CitedText string `json:"cited_text"`
				} `json:"citations"`
			} `json:"content"`
		}
		if err := json.Unmarshal(body, &reply); err != nil {
			t.Fatal(err)
		}
		if len(reply.Content) != 1 || reply.Content[0].Text != text || len(reply.Content[0].Citations) != 1 || reply.Content[0].Citations[0].CitedText != text {
			t.Errorf("content = %+v, want single block with whole text cited", reply.Content)
		}
		_, lines, streamLosses := streamReply(t, evs)
		if len(streamLosses) != 0 {
			t.Fatalf("stream losses = %+v, want none", streamLosses)
		}
		if !slices.ContainsFunc(lines, func(l string) bool {
			return strings.HasPrefix(l, "content_block_delta ") && strings.Contains(l, `"citations_delta"`) && strings.Contains(l, `"cited_text":"Whole item cited."`)
		}) {
			t.Errorf("stream missing nil-range citations_delta with whole text:\n%s", strings.Join(lines, "\n"))
		}
	})

	t.Run("ranged plus nil range puts nil on last segment", func(t *testing.T) {
		text := "Alpha beta."
		evs := []llm.Event{
			{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r3", Model: "gemini-2.5-pro", Format: llm.FormatGeminiGenerate}},
			{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
			{Type: llm.EventTextDelta, Index: 0, Delta: text},
			{Type: llm.EventItemEnd, Index: 0, Citations: llm.Citations{
				{URL: "https://a.example/alpha", Title: "Alpha", StartIndex: intPtr(0), EndIndex: intPtr(5)},
				{URL: "https://a.example/all", Title: "All"},
			}},
			{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
		}
		body, _ := aggregateReply(t, evs)
		var reply struct {
			Content []struct {
				Text      string `json:"text"`
				Citations []struct {
					URL       string `json:"url"`
					CitedText string `json:"cited_text"`
				} `json:"citations"`
			} `json:"content"`
		}
		if err := json.Unmarshal(body, &reply); err != nil {
			t.Fatal(err)
		}
		if len(reply.Content) != 2 {
			t.Fatalf("blocks = %+v, want 2", reply.Content)
		}
		if reply.Content[0].Text+reply.Content[1].Text != text {
			t.Errorf("rejoined = %q, want %q", reply.Content[0].Text+reply.Content[1].Text, text)
		}
		if len(reply.Content[0].Citations) != 1 || reply.Content[0].Citations[0].URL != "https://a.example/alpha" {
			t.Errorf("block[0] = %+v", reply.Content[0])
		}
		if len(reply.Content[1].Citations) != 1 || reply.Content[1].Citations[0].URL != "https://a.example/all" || reply.Content[1].Citations[0].CitedText != text {
			t.Errorf("block[1] = %+v, want nil-range citation on last segment with whole text", reply.Content[1])
		}
	})

	t.Run("sources without text block go at end", func(t *testing.T) {
		evs := []llm.Event{
			{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r4", Model: "gemini-2.5-pro", Format: llm.FormatGeminiGenerate}},
			{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemReasoning}},
			{Type: llm.EventReasoningDelta, Index: 0, Delta: "Thinking."},
			{Type: llm.EventItemEnd, Index: 0},
			{Type: llm.EventItemStart, Index: 1, Item: &llm.ItemStart{Kind: llm.ItemToolCall, CallID: "call_1", Name: "lookup"}},
			{Type: llm.EventToolInputDelta, Index: 1, Delta: `{"q":"x"}`},
			{Type: llm.EventItemEnd, Index: 1},
			{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishToolCalls},
				Sources: llm.Sources{{URL: "https://a.example/s", Title: "S"}}},
		}
		body, losses := aggregateReply(t, evs)
		if len(losses) != 0 {
			t.Fatalf("losses = %+v, want none", losses)
		}
		var reply struct {
			Content []map[string]any `json:"content"`
		}
		if err := json.Unmarshal(body, &reply); err != nil {
			t.Fatal(err)
		}
		var gotTypes []string
		for _, blk := range reply.Content {
			gotTypes = append(gotTypes, blk["type"].(string))
		}
		wantTypes := []string{"thinking", "tool_use", "server_tool_use", "web_search_tool_result"}
		if !slices.Equal(gotTypes, wantTypes) {
			t.Errorf("block types = %v, want %v", gotTypes, wantTypes)
		}
	})
}

func TestNonAnthropicInvalidURLAndBudgetLosses(t *testing.T) {
	t.Run("invalid citation and source URLs keep losses and omit search blocks", func(t *testing.T) {
		evs := []llm.Event{
			{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r_bad", Model: "gemini-2.5-pro", Format: llm.FormatGeminiGenerate}},
			{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
			{Type: llm.EventTextDelta, Index: 0, Delta: "Hello"},
			{Type: llm.EventItemEnd, Index: 0, Citations: llm.Citations{
				{URL: "javascript:alert(1)", Title: "Bad", StartIndex: intPtr(0), EndIndex: intPtr(5)},
			}},
			{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop},
				Usage:   &llm.Usage{InputTokens: llm.Int64(5), OutputTokens: llm.Int64(2)},
				Sources: llm.Sources{{URL: "data:text/plain,bad", Title: "BadSrc"}}},
		}

		body, aggLosses := aggregateReply(t, evs)
		if strings.Contains(string(body), "javascript:") || strings.Contains(string(body), "data:text/plain") ||
			strings.Contains(string(body), "server_tool_use") || strings.Contains(string(body), "web_search_tool_result") ||
			strings.Contains(string(body), "citations") {
			t.Errorf("agg leaked invalid URL or search blocks: %s", body)
		}
		if l, ok := hasLoss(aggLosses, "content.citations"); !ok || l.Kind != llm.LossDropped || !strings.Contains(l.Detail, "web URL") {
			t.Errorf("agg losses = %+v, want dropped content.citations mentioning web URL", aggLosses)
		}
		if l, ok := hasLoss(aggLosses, "sources"); !ok || l.Kind != llm.LossDropped || !strings.Contains(l.Detail, "web URL") {
			t.Errorf("agg losses = %+v, want dropped sources mentioning web URL", aggLosses)
		}

		rawStream, _, streamLosses := streamReply(t, evs)
		if strings.Contains(string(rawStream), "citations_delta") || strings.Contains(string(rawStream), "server_tool_use") ||
			strings.Contains(string(rawStream), "web_search_tool_result") {
			t.Errorf("stream leaked invalid URL or search blocks:\n%s", rawStream)
		}
		if l, ok := hasLoss(streamLosses, "content.citations"); !ok || l.Kind != llm.LossDropped || !strings.Contains(l.Detail, "web URL") {
			t.Errorf("stream losses = %+v, want dropped content.citations mentioning web URL", streamLosses)
		}
		if l, ok := hasLoss(streamLosses, "sources"); !ok || l.Kind != llm.LossDropped || !strings.Contains(l.Detail, "web URL") {
			t.Errorf("stream losses = %+v, want dropped sources mentioning web URL", streamLosses)
		}
	})

	t.Run("size budget caps citations and sources with loss", func(t *testing.T) {
		bigTitle := strings.Repeat("t", 256<<10)
		var cits llm.Citations
		var srcs llm.Sources
		for i := range 25 {
			cits = append(cits, llm.Citation{URL: fmt.Sprintf("https://c.example/%d", i), Title: bigTitle, StartIndex: intPtr(0), EndIndex: intPtr(5)})
			srcs = append(srcs, llm.Source{URL: fmt.Sprintf("https://s.example/%d", i), Title: bigTitle})
		}
		evs := []llm.Event{
			{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r_big", Model: "gemini-2.5-pro", Format: llm.FormatGeminiGenerate}},
			{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
			{Type: llm.EventTextDelta, Index: 0, Delta: "Hello"},
			{Type: llm.EventItemEnd, Index: 0, Citations: cits},
			{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}, Sources: srcs},
		}
		body, aggLosses := aggregateReply(t, evs)
		if l, ok := hasLoss(aggLosses, llm.LossPathCitations); !ok || l.Kind != llm.LossDropped {
			t.Errorf("agg losses = %+v, want dropped %q", aggLosses, llm.LossPathCitations)
		}
		if strings.Count(string(body), `"web_search_result_location"`) == 0 || strings.Count(string(body), `"web_search_result_location"`) >= 25 {
			t.Errorf("agg kept %d citations, want some but fewer than 25", strings.Count(string(body), `"web_search_result_location"`))
		}
		if strings.Count(string(body), `"web_search_result"`) == 0 || strings.Count(string(body), `"web_search_result"`) >= 25 {
			t.Errorf("agg kept %d sources, want some but fewer than 25", strings.Count(string(body), `"web_search_result"`))
		}

		rawStream, _, streamLosses := streamReply(t, evs)
		if l, ok := hasLoss(streamLosses, llm.LossPathCitations); !ok || l.Kind != llm.LossDropped {
			t.Errorf("stream losses = %+v, want dropped %q", streamLosses, llm.LossPathCitations)
		}
		if n := strings.Count(string(rawStream), `"citations_delta"`); n == 0 || n >= 25 {
			t.Errorf("stream kept %d citations_delta, want some but fewer than 25", n)
		}
		if n := strings.Count(string(rawStream), `"web_search_result"`); n == 0 || n >= 25 {
			t.Errorf("stream kept %d sources, want some but fewer than 25", n)
		}
	})
}

func TestNonAnthropicUsageAndPlainReplyUnchanged(t *testing.T) {
	t.Run("citations without sources do not add server_tool_use usage", func(t *testing.T) {
		evs := []llm.Event{
			{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r_cit", Model: "gemini-2.5-pro", Format: llm.FormatGeminiGenerate}},
			{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
			{Type: llm.EventTextDelta, Index: 0, Delta: "Hello"},
			{Type: llm.EventItemEnd, Index: 0, Citations: llm.Citations{
				{URL: "https://example.com/a", Title: "A", StartIndex: intPtr(0), EndIndex: intPtr(5)},
			}},
			{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop},
				Usage: &llm.Usage{InputTokens: llm.Int64(10), OutputTokens: llm.Int64(3)}},
		}
		body, losses := aggregateReply(t, evs)
		if len(losses) != 0 {
			t.Fatalf("agg losses = %+v, want none", losses)
		}
		if !strings.Contains(string(body), `"web_search_result_location"`) {
			t.Fatalf("agg missing citation: %s", body)
		}
		if strings.Contains(string(body), "server_tool_use") || strings.Contains(string(body), "web_search_requests") {
			t.Errorf("agg unexpectedly added server_tool_use without sources: %s", body)
		}

		rawStream, _, streamLosses := streamReply(t, evs)
		if len(streamLosses) != 0 {
			t.Fatalf("stream losses = %+v, want none", streamLosses)
		}
		if !strings.Contains(string(rawStream), `"citations_delta"`) {
			t.Fatalf("stream missing citations_delta:\n%s", rawStream)
		}
		if strings.Contains(string(rawStream), "server_tool_use") || strings.Contains(string(rawStream), "web_search_requests") {
			t.Errorf("stream unexpectedly added server_tool_use without sources:\n%s", rawStream)
		}
	})

	t.Run("plain reply without citations or sources is byte-for-byte unchanged", func(t *testing.T) {
		evs := []llm.Event{
			{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "plain_1", Model: "gemini-2.5-pro", Format: llm.FormatGeminiGenerate}},
			{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemReasoning}},
			{Type: llm.EventReasoningDelta, Index: 0, Delta: "Hmm."},
			{Type: llm.EventItemEnd, Index: 0, Opaque: &llm.Opaque{Format: llm.FormatGeminiGenerate, Data: "sig1"}},
			{Type: llm.EventItemStart, Index: 1, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
			{Type: llm.EventTextDelta, Index: 1, Delta: "Hello world."},
			{Type: llm.EventItemEnd, Index: 1},
			{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop},
				Usage: &llm.Usage{InputTokens: llm.Int64(10), OutputTokens: llm.Int64(4)}},
		}
		wantAgg := `{"content":[{"signature":"sig1","thinking":"Hmm.","type":"thinking"},{"text":"Hello world.","type":"text"}],"id":"plain_1","model":"gemini-2.5-pro","role":"assistant","stop_reason":"end_turn","stop_sequence":null,"type":"message","usage":{"input_tokens":10,"output_tokens":4}}`
		gotAgg, aggLosses := aggregateReply(t, evs)
		if len(aggLosses) != 0 {
			t.Fatalf("agg losses = %+v, want none", aggLosses)
		}
		if string(gotAgg) != wantAgg {
			t.Errorf("agg bytes changed:\ngot:  %s\nwant: %s", gotAgg, wantAgg)
		}

		wantStream := strings.Join([]string{
			`event: message_start`,
			`data: {"message":{"content":[],"id":"plain_1","model":"gemini-2.5-pro","role":"assistant","stop_reason":null,"stop_sequence":null,"type":"message","usage":{"input_tokens":0,"output_tokens":0}},"type":"message_start"}`,
			``,
			`event: content_block_start`,
			`data: {"content_block":{"thinking":"","type":"thinking"},"index":0,"type":"content_block_start"}`,
			``,
			`event: content_block_delta`,
			`data: {"delta":{"thinking":"Hmm.","type":"thinking_delta"},"index":0,"type":"content_block_delta"}`,
			``,
			`event: content_block_delta`,
			`data: {"delta":{"signature":"sig1","type":"signature_delta"},"index":0,"type":"content_block_delta"}`,
			``,
			`event: content_block_stop`,
			`data: {"index":0,"type":"content_block_stop"}`,
			``,
			`event: content_block_start`,
			`data: {"content_block":{"text":"","type":"text"},"index":1,"type":"content_block_start"}`,
			``,
			`event: content_block_delta`,
			`data: {"delta":{"text":"Hello world.","type":"text_delta"},"index":1,"type":"content_block_delta"}`,
			``,
			`event: content_block_stop`,
			`data: {"index":1,"type":"content_block_stop"}`,
			``,
			`event: message_delta`,
			`data: {"delta":{"stop_reason":"end_turn","stop_sequence":null},"type":"message_delta","usage":{"input_tokens":10,"output_tokens":4}}`,
			``,
			`event: message_stop`,
			`data: {"type":"message_stop"}`,
			``,
			``,
		}, "\n")
		gotStream, _, streamLosses := streamReply(t, evs)
		if len(streamLosses) != 0 {
			t.Fatalf("stream losses = %+v, want none", streamLosses)
		}
		if string(gotStream) != wantStream {
			t.Errorf("stream bytes changed:\ngot:\n%s\nwant:\n%s", gotStream, wantStream)
		}
	})
}

func TestStreamWriterQueuedCitedBlockEmitsCitationsDelta(t *testing.T) {
	t.Run("cited block ends while another block is active", func(t *testing.T) {
		evs := []llm.Event{
			{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "q1", Model: "gemini-2.5-pro", Format: llm.FormatGeminiGenerate}},
			{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemReasoning}},
			{Type: llm.EventReasoningDelta, Index: 0, Delta: "First "},
			{Type: llm.EventItemStart, Index: 1, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
			{Type: llm.EventTextDelta, Index: 1, Delta: "Hello "},
			{Type: llm.EventTextDelta, Index: 1, Delta: "world!"},
			{Type: llm.EventItemEnd, Index: 1, Citations: llm.Citations{
				{URL: "https://example.com/w", Title: "World", StartIndex: intPtr(6), EndIndex: intPtr(11)},
			}},
			{Type: llm.EventReasoningDelta, Index: 0, Delta: "done."},
			{Type: llm.EventItemEnd, Index: 0},
			{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
		}
		_, lines, losses := streamReply(t, evs)
		if len(losses) != 0 {
			t.Fatalf("losses = %+v, want none", losses)
		}
		wantSeq := []string{
			`content_block_start {"content_block":{"text":"","type":"text"},"index":1,"type":"content_block_start"}`,
			`content_block_delta {"delta":{"text":"Hello world!","type":"text_delta"},"index":1,"type":"content_block_delta"}`,
			`content_block_delta {"delta":{"citation":{"cited_text":"world","title":"World","type":"web_search_result_location","url":"https://example.com/w"},"type":"citations_delta"},"index":1,"type":"content_block_delta"}`,
			`content_block_stop {"index":1,"type":"content_block_stop"}`,
		}
		idx := slices.Index(lines, wantSeq[0])
		if idx < 0 || idx+len(wantSeq) > len(lines) || !slices.Equal(lines[idx:idx+len(wantSeq)], wantSeq) {
			t.Errorf("queued cited block events:\ngot:\n%s\nwant subsequence:\n%s", strings.Join(lines, "\n"), strings.Join(wantSeq, "\n"))
		}
	})

	t.Run("cited block receives deltas both while queued and after opening", func(t *testing.T) {
		evs := []llm.Event{
			{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "q2", Model: "gemini-2.5-pro", Format: llm.FormatGeminiGenerate}},
			{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemReasoning}},
			{Type: llm.EventReasoningDelta, Index: 0, Delta: "Think"},
			{Type: llm.EventItemStart, Index: 1, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
			{Type: llm.EventTextDelta, Index: 1, Delta: "Hello "},
			{Type: llm.EventItemEnd, Index: 0},
			{Type: llm.EventTextDelta, Index: 1, Delta: "world!"},
			{Type: llm.EventItemEnd, Index: 1, Citations: llm.Citations{
				{URL: "https://example.com/hw", Title: "HW", StartIndex: intPtr(3), EndIndex: intPtr(9)},
			}},
			{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
		}
		_, lines, losses := streamReply(t, evs)
		if len(losses) != 0 {
			t.Fatalf("losses = %+v, want none", losses)
		}
		wantDelta := `content_block_delta {"delta":{"citation":{"cited_text":"lo wor","title":"HW","type":"web_search_result_location","url":"https://example.com/hw"},"type":"citations_delta"},"index":1,"type":"content_block_delta"}`
		if !slices.Contains(lines, wantDelta) {
			t.Errorf("missing cross-boundary citations_delta:\ngot:\n%s\nwant:\n%s", strings.Join(lines, "\n"), wantDelta)
		}
	})
}

func TestUnencryptedWebSearchHistoryParseAndRepair(t *testing.T) {
	unencryptedBody := `{"model":"claude-opus-4-6","max_tokens":1024,"messages":[{"role":"user","content":"Search Tokyo"},{"role":"assistant","content":[{"type":"server_tool_use","id":"srvtoolu_0123456789abcdef01234567","name":"web_search","input":{}},{"type":"web_search_tool_result","tool_use_id":"srvtoolu_0123456789abcdef01234567","content":[{"type":"web_search_result","url":"https://example.com/tokyo","title":"Tokyo Guide","page_age":null}]},{"type":"text","text":"Café ","cache_control":{"type":"ephemeral"},"citations":[{"type":"web_search_result_location","url":"https://example.com/tokyo","title":"Tokyo Guide","cited_text":"Café "}]},{"type":"text","text":"東京 🚀","citations":[{"type":"web_search_result_location","url":"https://example.com/tokyo","title":"Tokyo Guide","cited_text":"東京 🚀"},{"type":"web_search_result_location","url":"https://example.com/real","title":"Real","encrypted_index":"IDX_REAL","cited_text":"東京"}]}]},{"role":"user","content":"More?"}]}`

	t.Run("RepairTurns strips unencrypted search blocks and citations with one approximated loss", func(t *testing.T) {
		out, losses, err := RepairTurns([]byte(unencryptedBody), "claude-opus-4-6")
		if err != nil {
			t.Fatalf("RepairTurns: %v", err)
		}
		if len(losses) != 1 || losses[0].Kind != llm.LossApproximated {
			t.Fatalf("losses = %+v, want one LossApproximated", losses)
		}
		if !strings.Contains(strings.ToLower(losses[0].Detail), "encrypted") {
			t.Errorf("loss detail = %q, want mention of encrypted data", losses[0].Detail)
		}
		var parsed struct {
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(out, &parsed); err != nil {
			t.Fatalf("unmarshal repaired: %v\n%s", err, out)
		}
		if len(parsed.Messages) != 3 {
			t.Fatalf("messages len = %d, want 3: %s", len(parsed.Messages), out)
		}
		var blocks []map[string]any
		if err := json.Unmarshal(parsed.Messages[1].Content, &blocks); err != nil {
			t.Fatalf("unmarshal assistant content: %v", err)
		}
		if len(blocks) != 2 {
			t.Fatalf("assistant blocks = %+v, want 2 text blocks", blocks)
		}
		if blocks[0]["type"] != "text" || blocks[0]["text"] != "Café " {
			t.Errorf("block[0] = %+v", blocks[0])
		}
		if _, hasCitations := blocks[0]["citations"]; hasCitations {
			t.Errorf("block[0] still has citations key after all entries were stripped: %+v", blocks[0])
		}
		if blocks[0]["cache_control"] == nil {
			t.Errorf("block[0] lost cache_control: %+v", blocks[0])
		}
		cits, _ := blocks[1]["citations"].([]any)
		if len(cits) != 1 || cits[0].(map[string]any)["encrypted_index"] != "IDX_REAL" {
			t.Errorf("block[1].citations = %+v, want only IDX_REAL kept", blocks[1]["citations"])
		}
	})

	t.Run("RepairTurns leaves real encrypted web search history byte-for-byte unchanged", func(t *testing.T) {
		encryptedBody := `{"model":"claude-opus-4-6","max_tokens":1024,"messages":[{"role":"user","content":"Search Tokyo"},{"role":"assistant","content":[{"type":"server_tool_use","id":"srvtoolu_real","name":"web_search","input":{"query":"tokyo"}},{"type":"web_search_tool_result","tool_use_id":"srvtoolu_real","content":[{"type":"web_search_result","url":"https://example.com/tokyo","title":"Tokyo Guide","encrypted_content":"ENC1"}]},{"type":"text","text":"東京 🚀","citations":[{"type":"web_search_result_location","url":"https://example.com/tokyo","title":"Tokyo Guide","encrypted_index":"IDX1","cited_text":"東京 🚀"}]}]},{"role":"user","content":"More?"}]}`
		out, losses, err := RepairTurns([]byte(encryptedBody), "claude-opus-4-6")
		if err != nil {
			t.Fatalf("RepairTurns: %v", err)
		}
		if len(losses) != 0 {
			t.Errorf("losses = %+v, want none", losses)
		}
		if string(out) != encryptedBody {
			t.Errorf("encrypted body changed:\ngot:  %s\nwant: %s", out, encryptedBody)
		}
	})

	t.Run("ParseRequest keeps real encrypted search and drops only unencrypted pair and citations", func(t *testing.T) {
		mixedBody := `{"model":"claude-opus-4-6","max_tokens":1024,"messages":[{"role":"user","content":"q"},{"role":"assistant","content":[{"type":"server_tool_use","id":"srvtoolu_real","name":"web_search","input":{"query":"a"}},{"type":"web_search_tool_result","tool_use_id":"srvtoolu_real","content":[{"type":"web_search_result","url":"https://a.example","title":"A","encrypted_content":"ENC_A"}]},{"type":"server_tool_use","id":"srvtoolu_fake","name":"web_search","input":{}},{"type":"web_search_tool_result","tool_use_id":"srvtoolu_fake","content":[{"type":"web_search_result","url":"https://b.example","title":"B","page_age":null}]},{"type":"text","text":"Done","citations":[{"type":"web_search_result_location","url":"https://b.example","title":"B","cited_text":"Done"},{"type":"web_search_result_location","url":"https://a.example","title":"A","encrypted_index":"IDX_A","cited_text":"Done"}]}]},{"role":"user","content":"next"}]}`
		req, err := ParseRequest([]byte(mixedBody))
		if err != nil {
			t.Fatalf("ParseRequest: %v", err)
		}
		var nativeIDs []string
		var assistantText *llm.Part
		for i := range req.Items {
			it := &req.Items[i]
			if it.Type == llm.ItemTypeNative && it.Origin != nil {
				nativeIDs = append(nativeIDs, string(it.Origin.Raw))
			}
			if it.Type == llm.ItemTypeMessage && it.Role == llm.RoleAssistant && len(it.Content) > 0 {
				assistantText = &it.Content[0]
			}
		}
		if len(nativeIDs) != 2 || !strings.Contains(nativeIDs[0], "srvtoolu_real") || !strings.Contains(nativeIDs[1], "ENC_A") {
			t.Fatalf("native items = %v, want only srvtoolu_real call and result", nativeIDs)
		}
		if assistantText == nil || assistantText.Origin == nil {
			t.Fatalf("missing assistant text part or origin: %+v", assistantText)
		}
		if strings.Contains(string(assistantText.Origin.Raw), "https://b.example") || !strings.Contains(string(assistantText.Origin.Raw), "IDX_A") {
			t.Errorf("assistant text origin = %s, want only IDX_A citation kept", assistantText.Origin.Raw)
		}
	})

	t.Run("error result, empty result, and unmatched server_tool_use stay untouched", func(t *testing.T) {
		body := `{"model":"claude-opus-4-6","max_tokens":1024,"messages":[{"role":"user","content":"q"},{"role":"assistant","content":[{"type":"server_tool_use","id":"srvtoolu_err","name":"web_search","input":{"query":"e"}},{"type":"web_search_tool_result","tool_use_id":"srvtoolu_err","content":{"type":"web_search_tool_result_error","error_code":"too_many_requests"}},{"type":"server_tool_use","id":"srvtoolu_empty","name":"web_search","input":{"query":"z"}},{"type":"web_search_tool_result","tool_use_id":"srvtoolu_empty","content":[]},{"type":"text","text":"ok"}]},{"role":"user","content":"next"}]}`
		out, losses, err := RepairTurns([]byte(body), "claude-opus-4-6")
		if err != nil {
			t.Fatalf("RepairTurns: %v", err)
		}
		if len(losses) != 0 || string(out) != body {
			t.Errorf("RepairTurns modified error/empty search results: losses=%+v out=%s", losses, out)
		}
		req, err := ParseRequest([]byte(body))
		if err != nil {
			t.Fatalf("ParseRequest: %v", err)
		}
		nativeCount := 0
		for _, it := range req.Items {
			if it.Type == llm.ItemTypeNative {
				nativeCount++
			}
		}
		if nativeCount != 4 {
			t.Errorf("ParseRequest nativeCount = %d, want 4", nativeCount)
		}
	})
}

func TestCitedTextCappedAt150Runes(t *testing.T) {
	t.Run("multi-byte rune boundary cap", func(t *testing.T) {
		text := strings.Repeat("東京🚀", 70)
		evs := []llm.Event{
			{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "cap_mb", Model: "gemini-2.5-pro", Format: llm.FormatGeminiGenerate}},
			{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
			{Type: llm.EventTextDelta, Index: 0, Delta: text},
			{Type: llm.EventItemEnd, Index: 0, Citations: llm.Citations{
				{URL: "https://example.com/ranged", Title: "Ranged", StartIndex: intPtr(0), EndIndex: intPtr(200)},
				{URL: "https://example.com/unranged", Title: "Unranged"},
			}},
			{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
		}

		body, losses := aggregateReply(t, evs)
		if len(losses) != 0 {
			t.Fatalf("agg losses = %+v, want none", losses)
		}
		var reply struct {
			Content []struct {
				Text      string `json:"text"`
				Citations []struct {
					URL       string `json:"url"`
					CitedText string `json:"cited_text"`
				} `json:"citations"`
			} `json:"content"`
		}
		if err := json.Unmarshal(body, &reply); err != nil {
			t.Fatal(err)
		}
		var joined strings.Builder
		citedCount := 0
		for _, blk := range reply.Content {
			joined.WriteString(blk.Text)
			for _, c := range blk.Citations {
				citedCount++
				if !utf8.ValidString(c.CitedText) || utf8.RuneCountInString(c.CitedText) != 150 {
					t.Errorf("agg citation %s cited_text rune len = %d (valid=%v), want 150", c.URL, utf8.RuneCountInString(c.CitedText), utf8.ValidString(c.CitedText))
				}
			}
		}
		if joined.String() != text {
			t.Errorf("agg joined text rune len = %d, want full %d", utf8.RuneCountInString(joined.String()), utf8.RuneCountInString(text))
		}
		if citedCount != 2 {
			t.Errorf("agg citedCount = %d, want 2", citedCount)
		}

		_, lines, streamLosses := streamReply(t, evs)
		if len(streamLosses) != 0 {
			t.Fatalf("stream losses = %+v, want none", streamLosses)
		}
		streamCites := 0
		for _, line := range lines {
			if !strings.Contains(line, `"citations_delta"`) {
				continue
			}
			_, data, _ := strings.Cut(line, " ")
			var ev struct {
				Delta struct {
					Citation struct {
						URL       string `json:"url"`
						CitedText string `json:"cited_text"`
					} `json:"citation"`
				} `json:"delta"`
			}
			if err := json.Unmarshal([]byte(data), &ev); err != nil {
				t.Fatal(err)
			}
			streamCites++
			ct := ev.Delta.Citation.CitedText
			if !utf8.ValidString(ct) || utf8.RuneCountInString(ct) != 150 {
				t.Errorf("stream citation %s cited_text rune len = %d (valid=%v), want 150", ev.Delta.Citation.URL, utf8.RuneCountInString(ct), utf8.ValidString(ct))
			}
		}
		if streamCites != 2 {
			t.Errorf("stream citations_delta count = %d, want 2", streamCites)
		}
	})

	t.Run("100 KiB block with 2000 unranged citations stays small", func(t *testing.T) {
		const (
			blockSize = 100 << 10
			numCites  = 2000
			maxBytes  = blockSize + numCites*(150+300)
		)
		text := strings.Repeat("a", blockSize)
		cits := make(llm.Citations, numCites)
		for i := range numCites {
			cits[i] = llm.Citation{URL: fmt.Sprintf("https://example.com/%d", i), Title: "Source"}
		}
		evs := []llm.Event{
			{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "cap_big", Model: "gemini-2.5-pro", Format: llm.FormatGeminiGenerate}},
			{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
			{Type: llm.EventTextDelta, Index: 0, Delta: text},
			{Type: llm.EventItemEnd, Index: 0, Citations: cits},
			{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
		}

		a := NewAggregator()
		for _, ev := range evs {
			a.Add(ev)
		}
		if a.Size() > maxBytes {
			t.Errorf("Aggregator.Size() = %d, want <= %d", a.Size(), maxBytes)
		}
		body, err := a.Response()
		if err != nil {
			t.Fatal(err)
		}
		if len(body) > maxBytes {
			t.Errorf("Aggregator response len = %d, want <= %d", len(body), maxBytes)
		}

		rawStream, _, streamLosses := streamReply(t, evs)
		if len(streamLosses) != 0 {
			t.Fatalf("stream losses = %+v, want none", streamLosses)
		}
		if len(rawStream) > maxBytes {
			t.Errorf("StreamWriter output len = %d, want <= %d", len(rawStream), maxBytes)
		}
	})
}

func TestStreamWriterCapsBufferedTextForCitations(t *testing.T) {
	prefix := strings.Repeat("a", llm.MaxCitationBytes-10)
	boundary := "123456789🚀"
	suffix := strings.Repeat("b", 1000)
	keptRunes := llm.MaxCitationBytes - 1
	fullText := prefix + boundary + suffix

	var buf bytes.Buffer
	w := NewStreamWriter(&buf)
	for _, ev := range []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "stream_cap", Model: "gemini-2.5-pro", Format: llm.FormatGeminiGenerate}},
		{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
		{Type: llm.EventTextDelta, Index: 0, Delta: prefix},
		{Type: llm.EventTextDelta, Index: 0, Delta: boundary},
		{Type: llm.EventTextDelta, Index: 0, Delta: suffix},
		{Type: llm.EventItemEnd, Index: 0, Citations: llm.Citations{
			{URL: "https://example.com/in", Title: "In", StartIndex: intPtr(0), EndIndex: intPtr(10)},
			{URL: "https://example.com/cross-short", Title: "CrossShort", StartIndex: intPtr(keptRunes - 4), EndIndex: intPtr(keptRunes + 20)},
			{URL: "https://example.com/cross-long", Title: "CrossLong", StartIndex: intPtr(keptRunes - 200), EndIndex: intPtr(keptRunes + 50)},
			{URL: "https://example.com/past", Title: "Past", StartIndex: intPtr(keptRunes), EndIndex: intPtr(keptRunes + 20)},
		}},
		{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
	} {
		if err := w.Write(ev); err != nil {
			t.Fatal(err)
		}
	}

	var streamedText strings.Builder
	gotCites := map[string]string{}
	for _, chunk := range strings.Split(strings.TrimSuffix(buf.String(), "\n\n"), "\n\n") {
		if chunk == "" {
			continue
		}
		parts := strings.SplitN(chunk, "\n", 2)
		if strings.TrimPrefix(parts[0], "event: ") != "content_block_delta" {
			continue
		}
		var ev struct {
			Delta struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				Citation struct {
					URL       string `json:"url"`
					CitedText string `json:"cited_text"`
				} `json:"citation"`
			} `json:"delta"`
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(parts[1], "data: ")), &ev); err != nil {
			t.Fatal(err)
		}
		switch ev.Delta.Type {
		case "text_delta":
			streamedText.WriteString(ev.Delta.Text)
		case "citations_delta":
			gotCites[ev.Delta.Citation.URL] = ev.Delta.Citation.CitedText
		}
	}

	if streamedText.String() != fullText {
		t.Errorf("streamed text len = %d, want full %d unchanged", streamedText.Len(), len(fullText))
	}
	if gotCites["https://example.com/in"] != "aaaaaaaaaa" {
		t.Errorf("in-range citation = %q, want 10 'a's", gotCites["https://example.com/in"])
	}
	if gotCites["https://example.com/cross-short"] != "6789" {
		t.Errorf("short crossing citation = %q, want %q", gotCites["https://example.com/cross-short"], "6789")
	}
	if ct := gotCites["https://example.com/cross-long"]; utf8.RuneCountInString(ct) != 150 {
		t.Errorf("long crossing citation rune len = %d, want 150", utf8.RuneCountInString(ct))
	}
	if _, exists := gotCites["https://example.com/past"]; exists {
		t.Errorf("past-cap citation should have been omitted, got %q", gotCites["https://example.com/past"])
	}
	if l, ok := hasLoss(w.Losses(), "content.citations"); !ok || l.Kind != llm.LossDropped {
		t.Errorf("losses = %+v, want dropped content.citations for past-cap citation", w.Losses())
	}

	t.Run("crossing citation alone reports no loss", func(t *testing.T) {
		var buf2 bytes.Buffer
		w2 := NewStreamWriter(&buf2)
		for _, ev := range []llm.Event{
			{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "stream_cross", Model: "gemini-2.5-pro", Format: llm.FormatGeminiGenerate}},
			{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
			{Type: llm.EventTextDelta, Index: 0, Delta: prefix},
			{Type: llm.EventTextDelta, Index: 0, Delta: boundary},
			{Type: llm.EventTextDelta, Index: 0, Delta: suffix},
			{Type: llm.EventItemEnd, Index: 0, Citations: llm.Citations{
				{URL: "https://example.com/cross-short", Title: "CrossShort", StartIndex: intPtr(keptRunes - 4), EndIndex: intPtr(keptRunes + 20)},
			}},
			{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
		} {
			if err := w2.Write(ev); err != nil {
				t.Fatal(err)
			}
		}
		if len(w2.Losses()) != 0 {
			t.Errorf("losses = %+v, want none when citation starts inside kept text", w2.Losses())
		}
	})
}

func finishSearchQueries(t *testing.T, evs []llm.Event) []string {
	t.Helper()
	for _, ev := range evs {
		if ev.Type == llm.EventFinish {
			return ev.SearchQueries
		}
	}
	t.Fatalf("no finish event in %+v", evs)
	return nil
}

func TestWebSearchQueriesDecode(t *testing.T) {
	want := []string{"oslo weather", "bergen rain"}

	t.Run("stream with streamed input", func(t *testing.T) {
		d := NewStreamDecoder()
		var evs []llm.Event
		for _, c := range []string{
			`{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"claude","content":[],"usage":{"input_tokens":1,"output_tokens":1}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"srvtoolu_1","name":"web_search","input":{}}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"query\": \" oslo wea"}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"ther \"}"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"content_block_start","index":1,"content_block":{"type":"server_tool_use","id":"srvtoolu_2","name":"web_search","input":{}}}`,
			`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"query\":\"bergen rain\"}"}}`,
			`{"type":"content_block_stop","index":1}`,
			`{"type":"content_block_start","index":2,"content_block":{"type":"server_tool_use","id":"srvtoolu_3","name":"web_search","input":{"query":"oslo weather"}}}`,
			`{"type":"content_block_stop","index":2}`,
			`{"type":"content_block_start","index":3,"content_block":{"type":"server_tool_use","id":"srvtoolu_4","name":"web_fetch","input":{"query":"not a search"}}}`,
			`{"type":"content_block_stop","index":3}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`,
			`{"type":"message_stop"}`,
		} {
			e, err := d.Decode([]byte(c))
			if err != nil {
				t.Fatal(err)
			}
			evs = append(evs, e...)
		}
		if got := finishSearchQueries(t, evs); !slices.Equal(got, want) {
			t.Errorf("search queries = %q, want %q", got, want)
		}
		if losses := d.Losses(); len(losses) != 0 {
			t.Errorf("losses = %+v, want none", losses)
		}
	})

	t.Run("whole reply", func(t *testing.T) {
		evs, err := DecodeResponse([]byte(`{"id":"m","type":"message","role":"assistant","model":"claude","content":[
			{"type":"server_tool_use","id":"srvtoolu_1","name":"web_search","input":{"query":" oslo weather "}},
			{"type":"server_tool_use","id":"srvtoolu_2","name":"web_search","input":{"query":""}},
			{"type":"server_tool_use","id":"srvtoolu_3","name":"web_search","input":{"query":"bergen rain"}},
			{"type":"server_tool_use","id":"srvtoolu_4","name":"web_search","input":{"query":"oslo weather"}},
			{"type":"server_tool_use","id":"srvtoolu_5","name":"web_fetch","input":{"query":"not a search"}},
			{"type":"text","text":"Rain."}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`), true)
		if err != nil {
			t.Fatal(err)
		}
		if got := finishSearchQueries(t, evs); !slices.Equal(got, want) {
			t.Errorf("search queries = %q, want %q", got, want)
		}
	})
}

func searchReply(queries []string, sources llm.Sources) []llm.Event {
	return []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "gem_q", Model: "gemini-2.5-pro", Format: llm.FormatGeminiGenerate}},
		{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
		{Type: llm.EventTextDelta, Index: 0, Delta: "Rain."},
		{Type: llm.EventItemEnd, Index: 0},
		{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}, Sources: sources, SearchQueries: queries},
	}
}

func searchInputs(t *testing.T, evs []llm.Event) (whole, streamed map[string]any, wholeLosses, streamLosses []llm.Loss) {
	t.Helper()
	body, wholeLosses := aggregateReply(t, evs)
	var reply struct {
		Content []map[string]any `json:"content"`
	}
	if err := json.Unmarshal(body, &reply); err != nil {
		t.Fatal(err)
	}
	for _, blk := range reply.Content {
		if blk["type"] == "server_tool_use" {
			whole, _ = blk["input"].(map[string]any)
		}
	}
	_, lines, streamLosses := streamReply(t, evs)
	for _, line := range lines {
		name, data, _ := strings.Cut(line, " ")
		var ev struct {
			Block map[string]any `json:"content_block"`
		}
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			t.Fatal(err)
		}
		if name == "content_block_start" && ev.Block["type"] == "server_tool_use" {
			streamed, _ = ev.Block["input"].(map[string]any)
		}
		if strings.Contains(data, "input_json_delta") {
			t.Errorf("unexpected input delta: %s", line)
		}
	}
	return whole, streamed, wholeLosses, streamLosses
}

func TestSearchBlockCarriesQuery(t *testing.T) {
	sources := llm.Sources{{URL: "https://example.com/oslo", Title: "Oslo"}}
	for _, tc := range []struct {
		name    string
		queries []string
		sources llm.Sources
		input   map[string]any
		loss    string
	}{
		{"one query", []string{"oslo weather"}, sources, map[string]any{"query": "oslo weather"}, ""},
		{"two queries", []string{"oslo weather", "bergen rain"}, sources, map[string]any{"query": "oslo weather"},
			"a Messages search block holds one query; the rest are left out"},
		{"no query", nil, sources, map[string]any{}, ""},
		{"no sources", []string{"oslo weather"}, nil, map[string]any{"query": "oslo weather"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			whole, streamed, wholeLosses, streamLosses := searchInputs(t, searchReply(tc.queries, tc.sources))
			for mode, got := range map[string]struct {
				input  map[string]any
				losses []llm.Loss
			}{"whole": {whole, wholeLosses}, "stream": {streamed, streamLosses}} {
				if !reflect.DeepEqual(got.input, tc.input) {
					t.Errorf("%s: server_tool_use input = %v, want %v", mode, got.input, tc.input)
				}
				loss, lost := hasLoss(got.losses, "search_queries")
				if lost != (tc.loss != "") || lost && (loss.Detail != tc.loss || loss.Kind != llm.LossDropped) {
					t.Errorf("%s: losses = %+v, want search_queries loss %q", mode, got.losses, tc.loss)
				}
			}
		})
	}
}

func TestQueryOnlySearchIsAPairWithNoResults(t *testing.T) {
	evs := searchReply([]string{"oslo weather"}, nil)
	body, _ := aggregateReply(t, evs)
	var whole struct {
		Content []map[string]any `json:"content"`
		Usage   struct {
			ServerToolUse struct {
				WebSearchRequests int `json:"web_search_requests"`
			} `json:"server_tool_use"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &whole); err != nil {
		t.Fatal(err)
	}
	if whole.Usage.ServerToolUse.WebSearchRequests != 1 {
		t.Errorf("whole: web_search_requests = %d, want 1", whole.Usage.ServerToolUse.WebSearchRequests)
	}
	_, lines, _ := streamReply(t, evs)
	var streamed []map[string]any
	var streamedRequests float64
	for _, line := range lines {
		name, data, _ := strings.Cut(line, " ")
		var ev struct {
			Block map[string]any `json:"content_block"`
			Usage map[string]any `json:"usage"`
		}
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			t.Fatal(err)
		}
		if name == "content_block_start" {
			streamed = append(streamed, ev.Block)
		}
		if st, ok := ev.Usage["server_tool_use"].(map[string]any); name == "message_delta" && ok {
			streamedRequests, _ = st["web_search_requests"].(float64)
		}
	}
	if streamedRequests != 1 {
		t.Errorf("stream: web_search_requests = %v, want 1", streamedRequests)
	}
	for mode, blocks := range map[string][]map[string]any{"whole": whole.Content, "stream": streamed} {
		var call, result map[string]any
		for _, blk := range blocks {
			switch blk["type"] {
			case "server_tool_use":
				call = blk
			case "web_search_tool_result":
				result = blk
			}
		}
		if call == nil || result == nil {
			t.Fatalf("%s: blocks = %v, want a server_tool_use and its web_search_tool_result", mode, blocks)
		}
		id, _ := call["id"].(string)
		if !strings.HasPrefix(id, serverToolIDPrefix) || result["tool_use_id"] != id {
			t.Errorf("%s: call id %q, result tool_use_id %v, want one srvtoolu_ id on both", mode, id, result["tool_use_id"])
		}
		if got, ok := result["content"].([]any); !ok || len(got) != 0 {
			t.Errorf("%s: result content = %v, want an empty list", mode, result["content"])
		}
	}
}

func TestSearchQueryBytesAreMetered(t *testing.T) {
	query := strings.Repeat("q", 100_000)
	size := func(queries []string) (int, string) {
		a := NewAggregator()
		for _, ev := range searchReply(queries, llm.Sources{{URL: "https://example.com/oslo"}}) {
			a.Add(ev)
		}
		body, err := a.Response()
		if err != nil {
			t.Fatal(err)
		}
		return a.Size(), string(body)
	}
	without, _ := size(nil)
	with, body := size([]string{query})
	if !strings.Contains(body, query) {
		t.Fatal("reply lacks the query")
	}
	if with-without < len(query) {
		t.Errorf("Size() grew by %d for a query of %d bytes", with-without, len(query))
	}
}
