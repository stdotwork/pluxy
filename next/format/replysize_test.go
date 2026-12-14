package format_test

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/internal/testenv"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const (
	manyCites = 40
	citeTitle = 256 << 10
)

func bigTitle() string { return strings.Repeat("t", citeTitle) }

func citedBytes(evs []llm.Event) (cites, sources int) {
	for _, ev := range evs {
		for _, c := range ev.Citations {
			cites += len(c.URL) + len(c.Title)
		}
		for _, s := range ev.Sources {
			sources += len(s.URL) + len(s.Title)
		}
	}
	return cites, sources
}

func checkCitationsCapped(t *testing.T, evs []llm.Event, losses []llm.Loss) {
	t.Helper()
	cites, sources := citedBytes(evs)
	if cites+sources == 0 {
		t.Fatal("no citation or source kept: the cap must keep what fits")
	}
	if cites > llm.MaxCitationBytes || sources > llm.MaxCitationBytes {
		t.Errorf("the reply keeps %d MiB of citations and %d MiB of sources, want at most %d MiB of each", cites>>20, sources>>20, llm.MaxCitationBytes>>20)
	}
	for _, ev := range evs {
		if err := protocol.WriteFrame(io.Discard, protocol.Reply{Event: ev}); err != nil {
			t.Errorf("%s event: %v", ev.Type, err)
		}
	}
	if !hasLoss(losses, "citations") {
		t.Errorf("losses = %+v, want one for the citations left out", losses)
	}
}

func decodeStreamChunks(t *testing.T, d interface {
	Decode([]byte) ([]llm.Event, error)
	Close() ([]llm.Event, error)
}, chunks []string) []llm.Event {
	t.Helper()
	var evs []llm.Event
	for _, c := range chunks {
		e, err := d.Decode([]byte(c))
		if err != nil {
			t.Fatalf("decode: %v", err)
		}
		evs = append(evs, e...)
	}
	return evs
}

func TestCitationsAndSourcesAreCappedPerReply(t *testing.T) {
	t.Parallel()
	title := bigTitle()
	t.Run("messages", func(t *testing.T) {
		var cites, results []string
		for i := range manyCites {
			cites = append(cites, fmt.Sprintf(`{"type":"web_search_result_location","url":"https://a.example/%d","title":%q}`, i, title))
			results = append(results, fmt.Sprintf(`{"type":"web_search_result","url":"https://s.example/%d","title":%q}`, i, title))
		}
		body := fmt.Sprintf(`{"id":"m","type":"message","role":"assistant","model":"claude","content":[
			{"type":"web_search_tool_result","tool_use_id":"srv_1","content":[%s]},
			{"type":"text","text":"Alpha beta.","citations":[%s]}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`,
			strings.Join(results, ","), strings.Join(cites, ","))
		evs, losses, err := anthropicmessages.DecodeResponseLosses([]byte(body), true)
		if err != nil {
			t.Fatal(err)
		}
		checkCitationsCapped(t, evs, losses)
	})
	t.Run("messages stream", func(t *testing.T) {
		d := anthropicmessages.NewStreamDecoder()
		chunks := []string{
			`{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"claude","content":[],"usage":{"input_tokens":1,"output_tokens":1}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Alpha beta."}}`,
		}
		for i := range manyCites {
			chunks = append(chunks, fmt.Sprintf(`{"type":"content_block_delta","index":0,"delta":{"type":"citations_delta","citation":{"type":"web_search_result_location","url":"https://a.example/%d","title":%q}}}`, i, title))
		}
		chunks = append(chunks, `{"type":"content_block_stop","index":0}`, `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`, `{"type":"message_stop"}`)
		evs := decodeStreamChunks(t, d, chunks)
		checkCitationsCapped(t, evs, d.Losses())
	})
	t.Run("chat", func(t *testing.T) {
		var anns []string
		for i := range manyCites {
			anns = append(anns, fmt.Sprintf(`{"type":"url_citation","url_citation":{"url":"https://a.example/%d","title":%q,"start_index":0,"end_index":5}}`, i, title))
		}
		body := fmt.Sprintf(`{"id":"c","object":"chat.completion","created":1,"model":"gpt","choices":[{"index":0,"message":{"role":"assistant","content":"Alpha beta.","annotations":[%s]},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`, strings.Join(anns, ","))
		evs, losses, err := openaichat.DecodeResponseLosses([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		checkCitationsCapped(t, evs, losses)
	})
	t.Run("chat stream", func(t *testing.T) {
		d := openaichat.NewStreamDecoder()
		chunks := []string{`{"id":"c","object":"chat.completion.chunk","created":1,"model":"gpt","choices":[{"index":0,"delta":{"role":"assistant","content":"Alpha beta."}}]}`}
		for i := range manyCites {
			chunks = append(chunks, fmt.Sprintf(`{"id":"c","object":"chat.completion.chunk","created":1,"model":"gpt","choices":[{"index":0,"delta":{"annotations":[{"type":"url_citation","url_citation":{"url":"https://a.example/%d","title":%q,"start_index":0,"end_index":5}}]}}]}`, i, title))
		}
		chunks = append(chunks, `{"id":"c","object":"chat.completion.chunk","created":1,"model":"gpt","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`, `[DONE]`)
		evs := decodeStreamChunks(t, d, chunks)
		checkCitationsCapped(t, evs, d.Losses())
	})
	t.Run("responses", func(t *testing.T) {
		var anns, srcs []string
		for i := range manyCites {
			anns = append(anns, fmt.Sprintf(`{"type":"url_citation","url":"https://a.example/%d","title":%q,"start_index":0,"end_index":5}`, i, title))
			srcs = append(srcs, fmt.Sprintf(`{"type":"url","url":"https://s.example/%d","title":%q}`, i, title))
		}
		body := fmt.Sprintf(`{"id":"r","object":"response","status":"completed","model":"gpt","output":[
			{"type":"web_search_call","id":"ws_1","status":"completed","action":{"type":"search","sources":[%s]}},
			{"type":"message","id":"m1","role":"assistant","content":[{"type":"output_text","text":"Alpha beta.","annotations":[%s]}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`,
			strings.Join(srcs, ","), strings.Join(anns, ","))
		evs, losses, err := openairesponses.DecodeResponseLosses([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		checkCitationsCapped(t, evs, losses)
	})
	t.Run("responses stream", func(t *testing.T) {
		d := openairesponses.NewStreamDecoder()
		chunks := []string{
			`{"type":"response.created","response":{"id":"r","model":"gpt","status":"in_progress"}}`,
			`{"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"m1","role":"assistant","content":[]}}`,
			`{"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"Alpha beta."}`,
		}
		for i := range manyCites {
			chunks = append(chunks, fmt.Sprintf(`{"type":"response.output_text.annotation.added","output_index":0,"content_index":0,"annotation_index":%d,"annotation":{"type":"url_citation","url":"https://a.example/%d","title":%q,"start_index":0,"end_index":5}}`, i, i, title))
		}
		chunks = append(chunks,
			`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"m1","role":"assistant","content":[{"type":"output_text","text":"Alpha beta.","annotations":[]}]}}`,
			`{"type":"response.completed","response":{"id":"r","model":"gpt","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}`)
		evs := decodeStreamChunks(t, d, chunks)
		checkCitationsCapped(t, evs, d.Losses())
	})
	t.Run("gemini", func(t *testing.T) {
		var chunks, supports []string
		for i := range manyCites {
			chunks = append(chunks, fmt.Sprintf(`{"web":{"uri":"https://a.example/%d","title":%q}}`, i, title))
			supports = append(supports, fmt.Sprintf(`{"segment":{"startIndex":0,"endIndex":5,"text":"Alpha"},"groundingChunkIndices":[%d]}`, i))
		}
		body := fmt.Sprintf(`{"responseId":"g","modelVersion":"gemini","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"Alpha beta."}]},"finishReason":"STOP","groundingMetadata":{"groundingChunks":[%s],"groundingSupports":[%s]}}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1,"totalTokenCount":2}}`,
			strings.Join(chunks, ","), strings.Join(supports, ","))
		evs, losses, err := geminigenerate.DecodeResponseLosses([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		checkCitationsCapped(t, evs, losses)
	})
}

func TestFinishFitsOneFrameBesideItsRawBody(t *testing.T) {
	t.Parallel()
	check := func(t *testing.T, evs []llm.Event, losses []llm.Loss) {
		t.Helper()
		last := evs[len(evs)-1]
		if last.Type != llm.EventFinish {
			t.Fatalf("last event is %s", last.Type)
		}
		if len(last.Raw) < 50<<20 {
			t.Fatalf("finish Raw is %d MiB: the test needs a reply near the limit", len(last.Raw)>>20)
		}
		if err := protocol.WriteFrame(io.Discard, protocol.Reply{Event: last}); err != nil {
			t.Errorf("finish frame: %v", err)
		}
		if !hasLoss(losses, "finish") {
			t.Errorf("losses = %+v, want one for what the finish event left out", losses)
		}
	}
	t.Run("responses runs", func(t *testing.T) {
		body := fmt.Sprintf(`{"id":"r","object":"response","status":"completed","model":"gpt","output":[
			{"type":"code_interpreter_call","id":"ci_1","status":"completed","code":"print(1)","container_id":"c","outputs":[{"type":"logs","logs":%q}]},
			{"type":"code_interpreter_call","id":"ci_2","status":"completed","code":"print(2)","container_id":"c","outputs":[{"type":"logs","logs":%q}]}],
			"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`,
			strings.Repeat("a", 3900<<10), strings.Repeat("b", 58<<20))
		evs, losses, err := openairesponses.DecodeResponseLosses([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		check(t, evs, losses)
	})
	t.Run("messages sources", func(t *testing.T) {
		var results []string
		for i := range 15 {
			results = append(results, fmt.Sprintf(`{"type":"web_search_result","url":"https://s.example/%d","title":%q}`, i, strings.Repeat("t", 256<<10)))
		}
		body := fmt.Sprintf(`{"id":"m","type":"message","role":"assistant","model":"claude","content":[
			{"type":"web_search_tool_result","tool_use_id":"srv_1","content":[%s]},
			{"type":"text","text":%q}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`,
			strings.Join(results, ","), strings.Repeat("x", 59<<20))
		evs, losses, err := anthropicmessages.DecodeResponseLosses([]byte(body), true)
		if err != nil {
			t.Fatal(err)
		}
		check(t, evs, losses)
	})
}

func TestGeminiAggregatorDoesNotCountANativeRepliesRunsAgain(t *testing.T) {
	a := geminigenerate.NewAggregator()
	raw := json.RawMessage(`{"candidates":[{"content":{"parts":[{"text":"` + strings.Repeat("x", llm.MaxNonStreamedReplyBytes-2<<20) + `"}]}}]}`)
	a.Add(llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "g", Model: "gemini", Format: llm.FormatGeminiGenerate}})
	a.Add(llm.Event{Type: llm.EventNative, Raw: raw})
	a.Add(llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop},
		CodeExecutions: llm.CodeExecutions{{Code: strings.Repeat("c", 3<<20), Language: "python"}}})
	if got := a.Size(); got > llm.MaxNonStreamedReplyBytes {
		t.Errorf("Size = %d MiB for a %d MiB reply that holds its runs in its chunks: it would be refused as too large", got>>20, len(raw)>>20)
	}
}

func TestSameFormatGeminiStreamKeepsItsGroundingSupports(t *testing.T) {
	d := geminigenerate.NewStreamDecoder()
	chunks := []string{
		`{"responseId":"g","modelVersion":"gemini","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"Alpha beta. "}]}}]}`,
		`{"responseId":"g","modelVersion":"gemini","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"Gamma delta."}]}}]}`,
		`{"responseId":"g","modelVersion":"gemini","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":""}]},"finishReason":"STOP","groundingMetadata":{"groundingChunks":[{"web":{"uri":"https://a.example/1","title":"A"}},{"web":{"uri":"https://a.example/2","title":"B"}},{"web":{"uri":"https://a.example/3","title":"C"}}],"groundingSupports":[{"segment":{"startIndex":0,"endIndex":5,"text":"Alpha"},"groundingChunkIndices":[0]},{"segment":{"startIndex":6,"endIndex":10,"text":"beta"},"groundingChunkIndices":[1]},{"segment":{"startIndex":12,"endIndex":17,"text":"Gamma"},"groundingChunkIndices":[2]}]}}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1,"totalTokenCount":2}}`,
	}
	evs := decodeStreamChunks(t, d, chunks)
	end, err := d.Close()
	if err != nil {
		t.Fatal(err)
	}
	a := geminigenerate.NewAggregator()
	for _, ev := range append(evs, end...) {
		a.Add(ev)
	}
	out, err := a.Response()
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Candidates []struct {
			GroundingMetadata struct {
				GroundingChunks   []json.RawMessage `json:"groundingChunks"`
				GroundingSupports []json.RawMessage `json:"groundingSupports"`
			} `json:"groundingMetadata"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(out, &got); err != nil || len(got.Candidates) == 0 {
		t.Fatalf("response: %v: %s", err, out)
	}
	gm := got.Candidates[0].GroundingMetadata
	if len(gm.GroundingChunks) != 3 || len(gm.GroundingSupports) != 3 {
		t.Errorf("chunks %d, supports %d, want 3 and 3: %s", len(gm.GroundingChunks), len(gm.GroundingSupports), out)
	}
}

func TestCitedTextIsCountedBeforeImagesAreLeftOut(t *testing.T) {
	image := strings.Repeat("QUJD", (llm.MaxNonStreamedReplyBytes-1<<20)/8/4)
	text := strings.Repeat("a", 700<<10)
	end := len([]rune(text))
	zero := 0
	evs := []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r", Model: "gpt", Format: llm.FormatOpenAIResponses}},
		{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
		{Type: llm.EventTextDelta, Index: 0, Delta: text},
		{Type: llm.EventItemEnd, Index: 0, Citations: llm.Citations{{URL: "https://a.example/1", Title: "A", StartIndex: &zero, EndIndex: &end}}},
	}
	for range 8 {
		evs = append(evs, llm.Event{Type: llm.EventMedia, Media: &llm.OutputMedia{Kind: llm.MediaImage, MediaType: "image/png", Data: image}})
	}
	evs = append(evs, llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}})
	a := geminigenerate.NewAggregator()
	for _, ev := range evs {
		a.Add(ev)
	}
	out, err := a.Response()
	if err != nil {
		t.Fatal(err)
	}
	if got := a.Size(); got > llm.MaxNonStreamedReplyBytes {
		t.Errorf("Size after the response = %d MiB, over the %d MiB limit the server then fails the reply at", got>>20, llm.MaxNonStreamedReplyBytes>>20)
	}
	if n := strings.Count(string(out), `"inlineData"`); n < 1 {
		t.Errorf("%d images kept, want the ones that fit", n)
	}
	if !strings.Contains(string(out), text[:100]) {
		t.Error("the reply lost its text")
	}
}

func TestSourcesDoNotUseUpTheCitationBudget(t *testing.T) {
	title := strings.Repeat("t", 20<<10)
	var srcs, anns []string
	for i := range 200 {
		srcs = append(srcs, fmt.Sprintf(`{"type":"url","url":"https://s.example/%d","title":%q}`, i, title))
		anns = append(anns, fmt.Sprintf(`{"type":"url_citation","url":"https://a.example/%d","title":%q,"start_index":0,"end_index":5}`, i, title))
	}
	body := fmt.Sprintf(`{"id":"r","object":"response","status":"completed","model":"gpt","output":[
		{"type":"web_search_call","id":"ws_1","status":"completed","action":{"type":"search","sources":[%s]}},
		{"type":"message","id":"m1","role":"assistant","content":[{"type":"output_text","text":"Alpha beta.","annotations":[%s]}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`,
		strings.Join(srcs, ","), strings.Join(anns, ","))
	evs, losses, err := openairesponses.DecodeResponseLosses([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	var cites, sources int
	for _, ev := range evs {
		cites += len(ev.Citations)
		sources += len(ev.Sources)
	}
	if cites != 200 || sources != 200 {
		t.Errorf("kept %d of 200 citations and %d of 200 sources, want all of both: each has 4 MiB to itself", cites, sources)
	}
	if hasLoss(losses, "citations") {
		t.Errorf("losses = %+v, want none: both fit", losses)
	}
}

func TestGeminiSegmentTextIsCountedAndBounded(t *testing.T) {
	text := strings.Repeat("a", 1<<20)
	var cites []string
	for i := range 70 {
		cites = append(cites, fmt.Sprintf(`{"type":"web_search_result_location","url":"https://a.example/%d","title":"t"}`, i))
	}
	body := fmt.Sprintf(`{"id":"m","type":"message","role":"assistant","model":"claude","content":[
		{"type":"text","text":%q,"citations":[%s]}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`, text, strings.Join(cites, ","))
	evs, err := anthropicmessages.DecodeResponse([]byte(body), true)
	if err != nil {
		t.Fatal(err)
	}
	a := geminigenerate.NewAggregator()
	for _, ev := range evs {
		a.Add(ev)
	}
	out, err := a.Response()
	if err != nil {
		t.Fatal(err)
	}
	if a.Size() < len(out)-len(out)/20 {
		t.Errorf("Size = %d for a response of %d bytes: the check against the reply limit does not see it", a.Size(), len(out))
	}
	if len(out) > 4<<20 {
		t.Errorf("response is %d MiB for a 1 MiB message", len(out)>>20)
	}
	if !hasLoss(a.Losses(), "groundingMetadata.groundingSupports.segment.text") {
		t.Errorf("losses = %+v, want one for the cited text left out", a.Losses())
	}
}

func TestImagesOverTheNonStreamedLimitAreLeftOut(t *testing.T) {
	image := strings.Repeat("QUJD", (15<<20)/4)
	a := geminigenerate.NewAggregator()
	evs := []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r", Model: "gpt", Format: llm.FormatOpenAIResponses}},
		{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
		{Type: llm.EventTextDelta, Index: 0, Delta: "the text"},
		{Type: llm.EventItemEnd, Index: 0},
	}
	for range 10 {
		evs = append(evs, llm.Event{Type: llm.EventMedia, Media: &llm.OutputMedia{Kind: llm.MediaImage, MediaType: "image/png", Data: image}})
	}
	evs = append(evs, llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}})
	for _, ev := range evs {
		a.Add(ev)
		if got := a.Size(); got > llm.MaxNonStreamedReplyBytes {
			t.Fatalf("after %s the reply holds %d MiB, over the %d MiB limit the server fails it at", ev.Type, got>>20, llm.MaxNonStreamedReplyBytes>>20)
		}
	}
	out, err := a.Response()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "the text") {
		t.Error("the reply lost its text")
	}
	if n := strings.Count(string(out), `"inlineData"`); n < 1 || n >= 10 {
		t.Errorf("%d of 10 images kept, want some but not all", n)
	}
	if !hasLoss(a.Losses(), "media.image") {
		t.Errorf("losses = %+v, want one for the images left out", a.Losses())
	}
	if got := a.Size(); got > llm.MaxNonStreamedReplyBytes {
		t.Errorf("Size after the response = %d MiB, over the limit", got>>20)
	}
}

func TestSameFormatGeminiStreamKeepsLongCitedText(t *testing.T) {
	text := strings.Repeat("a", 2<<20)
	d := geminigenerate.NewStreamDecoder()
	chunks := []string{
		fmt.Sprintf(`{"responseId":"g","modelVersion":"gemini","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":%q}]}}]}`, text),
		fmt.Sprintf(`{"responseId":"g","modelVersion":"gemini","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":""}]},"finishReason":"STOP","groundingMetadata":{"groundingChunks":[{"web":{"uri":"https://a.example/1","title":"A"}}],"groundingSupports":[{"segment":{"startIndex":0,"endIndex":%d,"text":%q},"groundingChunkIndices":[0]}]}}]}`, len(text), text),
	}
	evs := decodeStreamChunks(t, d, chunks)
	end, err := d.Close()
	if err != nil {
		t.Fatal(err)
	}
	a := geminigenerate.NewAggregator()
	for _, ev := range append(evs, end...) {
		a.Add(ev)
	}
	out, err := a.Response()
	if err != nil {
		t.Fatal(err)
	}
	if len(out) < 2*len(text) {
		t.Errorf("response is %d bytes, want the text and the cited text it repeats (%d)", len(out), 2*len(text))
	}
	if hasLoss(a.Losses(), "groundingMetadata") {
		t.Errorf("losses = %+v, want none", a.Losses())
	}
}

func TestNativeGeminiReplySizeCountedOnce(t *testing.T) {
	testenv.SkipUnderRace(t)
	t.Parallel()
	halfPlus := llm.MaxNonStreamedReplyBytes/2 + 4<<20
	overLimit := llm.MaxNonStreamedReplyBytes + 1<<20

	t.Run("single response under limit", func(t *testing.T) {
		body := `{"responseId":"g","modelVersion":"gemini","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"` +
			strings.Repeat("a", halfPlus) + `"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1,"totalTokenCount":2}}`
		evs, err := geminigenerate.DecodeResponse([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		a := geminigenerate.NewAggregator()
		for _, ev := range evs {
			a.Add(ev)
			if got := a.Size(); got > llm.MaxNonStreamedReplyBytes {
				t.Fatalf("after %s: Size = %d, exceeds limit %d for a %d-byte reply", ev.Type, got, llm.MaxNonStreamedReplyBytes, len(body))
			}
		}
		out, err := a.Response()
		if err != nil {
			t.Fatal(err)
		}
		if got := a.Size(); got > llm.MaxNonStreamedReplyBytes {
			t.Fatalf("after Response: Size = %d, exceeds limit %d", got, llm.MaxNonStreamedReplyBytes)
		}
		if string(out) != body {
			t.Errorf("Response length = %d, want exact raw body length %d", len(out), len(body))
		}
	})

	t.Run("streamed chunks under limit", func(t *testing.T) {
		part := strings.Repeat("b", halfPlus/2)
		d := geminigenerate.NewStreamDecoder()
		chunks := []string{
			`{"responseId":"g","modelVersion":"gemini","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"` + part + `"}]}}]}`,
			`{"responseId":"g","modelVersion":"gemini","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"` + part + `"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1,"totalTokenCount":2}}`,
		}
		evs := decodeStreamChunks(t, d, chunks)
		end, err := d.Close()
		if err != nil {
			t.Fatal(err)
		}
		a := geminigenerate.NewAggregator()
		for _, ev := range append(evs, end...) {
			a.Add(ev)
			if got := a.Size(); got > llm.MaxNonStreamedReplyBytes {
				t.Fatalf("after %s: Size = %d, exceeds limit %d for a %d-byte streamed reply", ev.Type, got, llm.MaxNonStreamedReplyBytes, len(part)*2)
			}
		}
		out, err := a.Response()
		if err != nil {
			t.Fatal(err)
		}
		if got := a.Size(); got > llm.MaxNonStreamedReplyBytes {
			t.Fatalf("after Response: Size = %d, exceeds limit %d", got, llm.MaxNonStreamedReplyBytes)
		}
		if len(out) < len(part)*2 {
			t.Errorf("Response length = %d, want at least %d", len(out), len(part)*2)
		}
	})

	t.Run("single response over limit", func(t *testing.T) {
		body := `{"responseId":"g","modelVersion":"gemini","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"` +
			strings.Repeat("a", overLimit) + `"}]},"finishReason":"STOP"}]}`
		evs, err := geminigenerate.DecodeResponse([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		a := geminigenerate.NewAggregator()
		for _, ev := range evs {
			a.Add(ev)
		}
		if got := a.Size(); got <= llm.MaxNonStreamedReplyBytes {
			t.Errorf("Size = %d, want > %d for a %d-byte reply", got, llm.MaxNonStreamedReplyBytes, len(body))
		}
	})

	t.Run("streamed chunks over limit", func(t *testing.T) {
		part := strings.Repeat("b", llm.MaxNonStreamedReplyBytes/2+1<<20)
		d := geminigenerate.NewStreamDecoder()
		chunks := []string{
			`{"responseId":"g","modelVersion":"gemini","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"` + part + `"}]}}]}`,
			`{"responseId":"g","modelVersion":"gemini","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"` + part + `"}]},"finishReason":"STOP"}]}`,
		}
		evs := decodeStreamChunks(t, d, chunks)
		end, err := d.Close()
		if err != nil {
			t.Fatal(err)
		}
		a := geminigenerate.NewAggregator()
		for _, ev := range append(evs, end...) {
			a.Add(ev)
		}
		if got := a.Size(); got <= llm.MaxNonStreamedReplyBytes {
			t.Errorf("Size = %d, want > %d for a %d-byte streamed reply", got, llm.MaxNonStreamedReplyBytes, len(part)*2)
		}
	})

	t.Run("native events without raw over limit", func(t *testing.T) {
		a := geminigenerate.NewAggregator()
		for _, ev := range []llm.Event{
			{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "g", Model: "gemini", Format: llm.FormatGeminiGenerate}},
			{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
			{Type: llm.EventTextDelta, Index: 0, Delta: strings.Repeat("c", overLimit)},
			{Type: llm.EventItemEnd, Index: 0},
			{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
		} {
			a.Add(ev)
		}
		if got := a.Size(); got <= llm.MaxNonStreamedReplyBytes {
			t.Errorf("Size = %d, want > %d for rawless native text over the limit", got, llm.MaxNonStreamedReplyBytes)
		}
	})
}

type replyAggregator interface {
	Add(llm.Event)
	Size() int
	Response() ([]byte, error)
}

var clientAggregators = map[string]func() replyAggregator{
	"chat":        func() replyAggregator { return openaichat.NewAggregator() },
	"completions": func() replyAggregator { return openaichat.NewCompletionsAggregator() },
	"responses":   func() replyAggregator { return openairesponses.NewAggregator(llm.Request{}) },
	"messages":    func() replyAggregator { return anthropicmessages.NewAggregator() },
	"gemini":      func() replyAggregator { return geminigenerate.NewAggregator() },
}

func literalJSON(t *testing.T, v any) string {
	t.Helper()
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func upstreamReplies(t *testing.T, text string) map[string][]llm.Event {
	t.Helper()
	half := len(text) / 2
	for !utf8.RuneStart(text[half]) {
		half++
	}
	a, b := literalJSON(t, text[:half]), literalJSON(t, text[half:])
	whole := literalJSON(t, text)
	decode := func(evs []llm.Event, err error) []llm.Event {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return evs
	}
	chatChunk := func(delta string) string {
		return `{"id":"c","object":"chat.completion.chunk","created":1,"model":"gpt","choices":[{"index":0,"delta":{"content":` + delta + `},"finish_reason":null}]}`
	}
	return map[string][]llm.Event{
		"chat whole": decode(openaichat.DecodeResponse([]byte(`{"id":"c","object":"chat.completion","created":1,"model":"gpt","choices":[{"index":0,"message":{"role":"assistant","content":` +
			whole + `},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))),
		"chat stream": decodeStreamChunks(t, openaichat.NewStreamDecoder(), []string{chatChunk(a), chatChunk(b),
			`{"id":"c","object":"chat.completion.chunk","created":1,"model":"gpt","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`}),
		"responses whole": decode(openairesponses.DecodeResponse([]byte(`{"id":"r","object":"response","status":"completed","model":"gpt","output":[{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":` +
			whole + `,"annotations":[]}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`))),
		"responses stream": decodeStreamChunks(t, openairesponses.NewStreamDecoder(), []string{
			`{"type":"response.created","response":{"id":"r","object":"response","status":"in_progress","model":"gpt","output":[]}}`,
			`{"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","status":"in_progress","content":[]}}`,
			`{"type":"response.content_part.added","output_index":0,"content_index":0,"item_id":"msg_1","part":{"type":"output_text","text":""}}`,
			`{"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_1","delta":` + a + `}`,
			`{"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_1","delta":` + b + `}`,
			`{"type":"response.output_text.done","output_index":0,"content_index":0,"item_id":"msg_1","text":` + whole + `}`,
			`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":` + whole + `,"annotations":[]}]}}`,
			`{"type":"response.completed","response":{"id":"r","object":"response","status":"completed","model":"gpt","output":[{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":` + whole + `,"annotations":[]}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}`,
		}),
		"messages whole": decode(anthropicmessages.DecodeResponse([]byte(`{"id":"m","type":"message","role":"assistant","model":"claude","content":[{"type":"text","text":`+
			whole+`}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`), true)),
		"messages stream": decodeStreamChunks(t, anthropicmessages.NewStreamDecoder(), []string{
			`{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"claude","content":[],"usage":{"input_tokens":1,"output_tokens":1}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":` + a + `}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":` + b + `}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`,
			`{"type":"message_stop"}`,
		}),
		"gemini whole": decode(geminigenerate.DecodeResponse([]byte(`{"responseId":"g","modelVersion":"gemini","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":` +
			whole + `}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1,"totalTokenCount":2}}`))),
		"gemini stream": decodeGeminiStream(t, []string{
			`{"responseId":"g","modelVersion":"gemini","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":` + a + `}]}}]}`,
			`{"responseId":"g","modelVersion":"gemini","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":` + b + `}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1,"totalTokenCount":2}}`,
		}),
	}
}

func TestReplySizeIsTheRenderedReplyCountedOnce(t *testing.T) {
	t.Parallel()
	const slack = 64 << 10
	sep := string(rune(0x2028))
	texts := map[string]string{
		"plain":   strings.Repeat("plain words ", (1<<18)/12),
		"escaped": strings.Repeat(`<b>&amp;</b> "quoted" \ back`+"\n\t\x01 "+sep+" é 日本 ", (1<<18)/48),
		"html":    strings.Repeat("<", 1<<18),
	}
	for textName, text := range texts {
		for upstream, evs := range upstreamReplies(t, text) {
			for client, newAgg := range clientAggregators {
				a := newAgg()
				for _, ev := range evs {
					a.Add(ev)
				}
				out, err := a.Response()
				if err != nil {
					t.Fatalf("%s text, %s upstream, %s client: %v", textName, upstream, client, err)
				}
				if size := a.Size(); len(out) > size+size/10+slack || size > len(out)+len(out)/10+slack {
					t.Errorf("%s text, %s upstream, %s client: Size %d for a %d-byte reply", textName, upstream, client, size, len(out))
				}
			}
		}
	}
}

func TestNativeRepliesAreCountedOnceWhileTheyArrive(t *testing.T) {
	const slack = 64 << 10
	text := strings.Repeat("a", 1<<20)
	evs := upstreamReplies(t, text)
	for upstream, client := range map[string]string{
		"chat whole": "chat", "chat stream": "chat", "responses whole": "responses", "responses stream": "responses",
		"messages whole": "messages", "messages stream": "messages", "gemini whole": "gemini", "gemini stream": "gemini",
	} {
		a := clientAggregators[client]()
		for _, ev := range evs[upstream] {
			a.Add(ev)
			if got := a.Size(); got > len(text)+len(text)/10+slack {
				t.Fatalf("%s: after %s Size = %d for %d bytes of text, so a reply over half the limit would be refused", upstream, ev.Type, got, len(text))
			}
		}
	}
}
