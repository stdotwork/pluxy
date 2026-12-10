package format_test

import (
	"encoding/json"
	"maps"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
)

var (
	ownImageID  = regexp.MustCompile(`^ig_pluxy_[0-9a-f]{24}$`)
	ownSearchID = regexp.MustCompile(`^ws_pluxy_[0-9a-f]{24}$`)
)

func geminiWhole(t *testing.T, body string) []llm.Event {
	t.Helper()
	evs, err := geminigenerate.DecodeResponse([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return roundTripEvents(t, evs)
}

func responsesOutput(t *testing.T, evs []llm.Event) []map[string]any {
	t.Helper()
	body, losses := renderResponsesAgg(t, evs)
	if len(losses) != 0 {
		t.Errorf("whole losses = %+v, want none", losses)
	}
	var out []map[string]any
	for _, it := range body["output"].([]any) {
		out = append(out, it.(map[string]any))
	}
	return out
}

func responsesFrames(t *testing.T, evs []llm.Event) []map[string]any {
	t.Helper()
	frames, losses := responsesFramesAndLosses(t, evs)
	if len(losses) != 0 {
		t.Errorf("stream losses = %+v, want none", losses)
	}
	return frames
}

func responsesFramesAndLosses(t *testing.T, evs []llm.Event) ([]map[string]any, []llm.Loss) {
	t.Helper()
	sse, losses := renderResponsesStream(t, evs)
	var out []map[string]any
	for _, line := range strings.Split(sse, "\n") {
		if data, ok := strings.CutPrefix(line, "data: "); ok {
			var m map[string]any
			if err := json.Unmarshal([]byte(data), &m); err != nil {
				t.Fatalf("frame %s: %v", data, err)
			}
			out = append(out, m)
		}
	}
	return out, losses
}

func itemFrames(t *testing.T, frames []map[string]any, kind, call string) (added, done map[string]any) {
	t.Helper()
	var order []string
	for _, f := range frames {
		typ := f["type"].(string)
		it, _ := f["item"].(map[string]any)
		switch {
		case typ == "response.output_item.added" && it["type"] == kind:
			added = it
			order = append(order, "added")
		case typ == "response."+call+".completed":
			order = append(order, "call completed")
		case typ == "response.output_item.done" && it["type"] == kind:
			done = it
			order = append(order, "done")
		case typ == "response.completed":
			order = append(order, "response completed")
		}
	}
	want := []string{"added", "call completed", "done", "response completed"}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("%s events = %v, want %v: %v", kind, order, want, frames)
	}
	return added, done
}

func finalOutput(frames []map[string]any) []any {
	return frames[len(frames)-1]["response"].(map[string]any)["output"].([]any)
}

func itemTypes(items []map[string]any) []string {
	var out []string
	for _, it := range items {
		out = append(out, it["type"].(string))
	}
	return out
}

func takeID(t *testing.T, item map[string]any, form *regexp.Regexp) string {
	t.Helper()
	id, _ := item["id"].(string)
	if !form.MatchString(id) {
		t.Errorf("id = %q, want %s", id, form)
	}
	delete(item, "id")
	return id
}

func TestResponsesClientGetsGeminiImage(t *testing.T) {
	for mediaType, format := range map[string]string{"image/png": "png", "image/jpeg": "jpeg", "image/webp": "webp"} {
		body := `{"responseId":"g1","candidates":[{"index":0,"content":{"role":"model","parts":[{"inlineData":{"mimeType":"` + mediaType + `","data":"AQID"}}]},"finishReason":"STOP"}]}`
		done := map[string]any{"type": "image_generation_call", "status": "completed", "output_format": format, "result": "AQID"}

		t.Run(format+" whole", func(t *testing.T) {
			out := responsesOutput(t, geminiWhole(t, body))
			if len(out) != 1 {
				t.Fatalf("output = %v, want one image item", out)
			}
			takeID(t, out[0], ownImageID)
			if !reflect.DeepEqual(out[0], done) {
				t.Errorf("item = %v, want %v", out[0], done)
			}
		})

		t.Run(format+" stream", func(t *testing.T) {
			frames := responsesFrames(t, decodeGeminiStream(t, []string{body}))
			added, got := itemFrames(t, frames, "image_generation_call", "image_generation_call")
			id := takeID(t, added, ownImageID)
			if want := map[string]any{"type": "image_generation_call", "status": "in_progress", "output_format": format, "result": ""}; !reflect.DeepEqual(added, want) {
				t.Errorf("added = %v, want %v", added, want)
			}
			final := finalOutput(frames)
			if len(final) != 1 || final[0].(map[string]any)["id"] != id || got["id"] != id {
				t.Fatalf("final output = %v, done = %v, want the added item %s", final, got, id)
			}
			delete(got, "id")
			if !reflect.DeepEqual(got, done) {
				t.Errorf("done = %v, want %v", got, done)
			}
		})
	}
}

const groundedGemini = `{"responseId":"g2","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"Rain."}]},"finishReason":"STOP","groundingMetadata":{"webSearchQueries":["oslo weather","bergen rain"],"groundingChunks":[{"web":{"uri":"https://example.com/oslo","title":"Oslo"}},{"web":{"uri":"https://example.com/bergen","title":"Bergen"}},{"web":{"uri":"https://example.com/oslo","title":"Oslo again"}}]}}]}`

func TestResponsesClientGetsGeminiSearch(t *testing.T) {
	full := map[string]any{"type": "web_search_call", "status": "completed", "action": map[string]any{
		"type": "search", "query": "oslo weather", "queries": []any{"oslo weather", "bergen rain"},
		"sources": []any{
			map[string]any{"type": "url", "url": "https://example.com/oslo", "title": "Oslo"},
			map[string]any{"type": "url", "url": "https://example.com/bergen", "title": "Bergen"},
		},
	}}

	t.Run("whole", func(t *testing.T) {
		out := responsesOutput(t, geminiWhole(t, groundedGemini))
		if want := []string{"web_search_call", "message"}; !reflect.DeepEqual(itemTypes(out), want) {
			t.Fatalf("output types = %v, want %v", itemTypes(out), want)
		}
		takeID(t, out[0], ownSearchID)
		if !reflect.DeepEqual(out[0], full) {
			t.Errorf("item = %v, want %v", out[0], full)
		}
	})

	t.Run("stream", func(t *testing.T) {
		frames := responsesFrames(t, decodeGeminiStream(t, []string{groundedGemini}))
		added, done := itemFrames(t, frames, "web_search_call", "web_search_call")
		id := takeID(t, added, ownSearchID)
		want := map[string]any{"type": "web_search_call", "status": "in_progress", "action": map[string]any{
			"type": "search", "query": "oslo weather", "queries": []any{"oslo weather", "bergen rain"},
		}}
		if !reflect.DeepEqual(added, want) {
			t.Errorf("added = %v, want %v", added, want)
		}
		final := finalOutput(frames)
		if len(final) != 2 || final[0].(map[string]any)["type"] != "message" || final[1].(map[string]any)["id"] != id || done["id"] != id {
			t.Fatalf("final output = %v, done = %v, want the message then %s", final, done, id)
		}
		delete(done, "id")
		if !reflect.DeepEqual(done, full) {
			t.Errorf("done = %v, want %v", done, full)
		}
	})
}

func TestResponsesSearchItemNeedsAQueryOrASource(t *testing.T) {
	grounded := func(metadata string) string {
		return `{"responseId":"g3","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"Rain."}]},"finishReason":"STOP","groundingMetadata":` + metadata + `}]}`
	}
	for _, c := range []struct {
		name, metadata string
		action         map[string]any
	}{
		{"queries only", `{"webSearchQueries":["oslo weather"]}`,
			map[string]any{"type": "search", "query": "oslo weather", "queries": []any{"oslo weather"}}},
		{"sources only", `{"groundingChunks":[{"web":{"uri":"https://example.com/oslo"}}]}`,
			map[string]any{"type": "search", "query": "", "sources": []any{map[string]any{"type": "url", "url": "https://example.com/oslo"}}}},
		{"neither", `{"webSearchQueries":[" "],"groundingChunks":[{"web":{"uri":"ftp://example.com/oslo"}}]}`, nil},
	} {
		for mode, evs := range map[string][]llm.Event{
			"whole":  geminiWhole(t, grounded(c.metadata)),
			"stream": decodeGeminiStream(t, []string{grounded(c.metadata)}),
		} {
			t.Run(c.name+" "+mode, func(t *testing.T) {
				var items []any
				if mode == "whole" {
					body, _ := renderResponsesAgg(t, evs)
					items = body["output"].([]any)
				} else {
					frames, _ := responsesFramesAndLosses(t, evs)
					items = finalOutput(frames)
				}
				var actions []any
				for _, it := range items {
					if m := it.(map[string]any); m["type"] == "web_search_call" {
						actions = append(actions, m["action"])
					}
				}
				var want []any
				if c.action != nil {
					want = []any{c.action}
				}
				if !reflect.DeepEqual(actions, want) {
					t.Errorf("search actions = %v, want %v", actions, want)
				}
			})
		}
	}
}

var requestEncoders = map[string]func(llm.Request) ([]byte, []llm.Loss, error){
	"gemini": func(r llm.Request) ([]byte, []llm.Loss, error) {
		return geminigenerate.EncodeRequestWith(r, geminigenerate.EncodeOptions{})
	},
	"messages": func(r llm.Request) ([]byte, []llm.Loss, error) { return anthropicmessages.EncodeRequest(r) },
	"chat":     func(r llm.Request) ([]byte, []llm.Loss, error) { return openaichat.EncodeRequest(r) },
}

func TestResponsesClientSendsPluxyItemsBack(t *testing.T) {
	evs := geminiWhole(t, `{"responseId":"g4","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"Rain."},{"inlineData":{"mimeType":"image/png","data":"AQID"}}]},"finishReason":"STOP","groundingMetadata":{"webSearchQueries":["oslo weather"],"groundingChunks":[{"web":{"uri":"https://example.com/oslo"}}]}}]}`)
	out := responsesOutput(t, evs)
	if want := []string{"web_search_call", "message", "image_generation_call"}; !reflect.DeepEqual(itemTypes(out), want) {
		t.Fatalf("output types = %v, want %v", itemTypes(out), want)
	}
	turn := func(extra ...any) []byte {
		input := []any{map[string]any{"type": "message", "role": "user", "content": "Draw the weather."}}
		for _, it := range out {
			input = append(input, it)
		}
		input = append(input, extra...)
		input = append(input, map[string]any{"type": "message", "role": "user", "content": "Again."})
		body, err := json.Marshal(map[string]any{"model": "m", "input": input})
		if err != nil {
			t.Fatal(err)
		}
		return body
	}

	req, err := openairesponses.ParseRequest(turn())
	if err != nil {
		t.Fatal(err)
	}
	if s := string(req.Native.Body); strings.Contains(s, "ws_pluxy_") || strings.Contains(s, "ig_pluxy_") || !strings.Contains(s, `{"type":"message","role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,AQID","detail":"auto"}]}`) {
		t.Errorf("native body = %s, want pluxy's image as a user input_image and no pluxy items", s)
	}
	if len(req.Items) != 4 {
		t.Fatalf("items = %+v, want the three messages and the image", req.Items)
	}
	for i, it := range req.Items {
		if it.Type != llm.ItemTypeMessage {
			t.Errorf("items[%d] = %+v, want a message", i, it)
		}
	}
	if img := req.Items[2]; img.Role != llm.RoleUser || len(img.Content) != 1 || img.Content[0].Type != llm.PartImage || img.Content[0].URL != "data:image/png;base64,AQID" {
		t.Errorf("items[2] = %+v, want the generated image as a user image", img)
	}
	encoders := map[string]func(llm.Request) ([]byte, []llm.Loss, error){
		"responses": func(r llm.Request) ([]byte, []llm.Loss, error) { return openairesponses.EncodeRequest(r) },
	}
	maps.Copy(encoders, requestEncoders)
	for name, encode := range encoders {
		b, losses, err := encode(req)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(losses) != 0 {
			t.Errorf("%s losses = %+v, want none", name, losses)
		}
		for _, bad := range []string{"_pluxy_", "web_search_call", "image_generation_call"} {
			if strings.Contains(string(b), bad) {
				t.Errorf("%s request holds %s: %s", name, bad, b)
			}
		}
		if !strings.Contains(string(b), "AQID") {
			t.Errorf("%s request lost the generated image: %s", name, b)
		}
	}

	real := map[string]any{"type": "web_search_call", "id": "ws_abc123", "status": "completed", "action": map[string]any{"type": "search", "query": "tides"}}
	req, err = openairesponses.ParseRequest(turn(real))
	if err != nil {
		t.Fatal(err)
	}
	if s := string(req.Native.Body); !strings.Contains(s, "ws_abc123") || strings.Contains(s, "_pluxy_") {
		t.Errorf("native body = %s, want ws_abc123 and no pluxy item", s)
	}
	if len(req.Items) != 5 || req.Items[3].Type != llm.ItemTypeNative || req.Items[3].ID != "ws_abc123" || req.Items[3].Origin.Path != "input[3]" {
		t.Errorf("items = %+v, want the OpenAI search item fourth", req.Items)
	}
}

func TestResponsesParseLeavesOutOnlyPluxyItems(t *testing.T) {
	const (
		user    = `{"type":"message","role":"user","content":"<a> & b"}`
		kept    = `{"type":"web_search_call","id":"ws_srvtoolu_1","status":"completed"},{"type":"image_generation_call","id":"ig_abc","status":"completed","result":""},{"type":"reasoning","id":"ws_pluxy_not_a_search","summary":[]}`
		search  = `{"type":"web_search_call","id":"ws_pluxy_0123456789abcdef01234567","status":"completed","action":{"type":"search","query":"q"}}`
		image   = `{"type":"image_generation_call","id":"ig_pluxy_0123456789abcdef01234567","status":"completed","result":"AQID"}`
		escape  = `{"type":"web_search_call","id":"ws\u005fpluxy_0123456789abcdef01234567","status":"completed"}`
		ref     = `{"type":"item_reference","id":"ig_pluxy_0123456789abcdef01234567"}`
		asInput = `{"type":"message","role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,AQID","detail":"auto"}]}`
	)
	req, err := openairesponses.ParseRequest([]byte(`{"model":"m","metadata":{"k":"<&>"},"input":[` + user + "," + search + "," + escape + "," + kept + "," + ref + "," + image + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"model":"m","metadata":{"k":"<&>"},"input":[` + user + "," + kept + "," + asInput + `]}`; string(req.Native.Body) != want {
		t.Errorf("native body = %s, want %s", req.Native.Body, want)
	}
	if len(req.Items) != 5 {
		t.Errorf("items = %+v, want five", req.Items)
	}

	for _, unusable := range []string{
		`{"type":"image_generation_call","id":"ig_pluxy_0123456789abcdef01234567","status":"in_progress","result":"AQID"}`,
		`{"type":"image_generation_call","id":"ig_pluxy_0123456789abcdef01234567","status":"completed","result":""}`,
		`{"type":"image_generation_call","id":"ig_pluxy_0123456789abcdef01234567","status":"completed","result":"AQID","output_format":"tiff"}`,
	} {
		only, err := openairesponses.ParseRequest([]byte(`{"model":"m",  "input":[` + unusable + `]}`))
		if err != nil {
			t.Fatal(err)
		}
		if want := `{"model":"m","input":[]}`; string(only.Native.Body) != want || len(only.Items) != 0 {
			t.Errorf("%s: native body = %s, items = %+v, want an empty input", unusable, only.Native.Body, only.Items)
		}
	}
	jpeg, err := openairesponses.ParseRequest([]byte(`{"model":"m","input":[{"type":"image_generation_call","id":"ig_pluxy_0123456789abcdef01234567","status":"completed","result":"AQID","output_format":"jpeg"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(jpeg.Items) != 1 || len(jpeg.Items[0].Content) != 1 || jpeg.Items[0].Content[0].URL != "data:image/jpeg;base64,AQID" {
		t.Errorf("items = %+v, want one user image/jpeg", jpeg.Items)
	}

	for _, body := range []string{
		`{ "model": "m",  "input": [ ` + user + " , " + kept + ` ] , "metadata": {"k":"\u003c ws_pluxy_"} }`,
		`{ "input": "ws_pluxy_ ig_pluxy_", "model": "m" }`,
	} {
		req, err := openairesponses.ParseRequest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		if string(req.Native.Body) != body {
			t.Errorf("native body = %s, want it as sent: %s", req.Native.Body, body)
		}
	}
}

func TestResponsesSearchItemGoesBeforeTheFirstMessage(t *testing.T) {
	evs := []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "g5", Format: llm.FormatGeminiGenerate}},
		{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemReasoning}},
		{Type: llm.EventReasoningDelta, Index: 0, Delta: "Thinking."},
		{Type: llm.EventItemEnd, Index: 0},
		{Type: llm.EventItemStart, Index: 1, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
		{Type: llm.EventTextDelta, Index: 1, Delta: "Answer."},
		{Type: llm.EventItemEnd, Index: 1},
		{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}, Sources: llm.Sources{{URL: "https://a.example/"}}},
	}
	if got, want := itemTypes(responsesOutput(t, evs)), []string{"reasoning", "web_search_call", "message"}; !reflect.DeepEqual(got, want) {
		t.Errorf("output types = %v, want %v", got, want)
	}
}

func TestResponsesAndMessagesUpstreamsGetNoPluxySearchItem(t *testing.T) {
	for _, upstream := range []string{llm.FormatAnthropicMessages, llm.FormatOpenAIResponses} {
		evs := []llm.Event{
			{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "u1", Format: upstream}},
			{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}, Sources: llm.Sources{{URL: "https://a.example/"}}, SearchQueries: []string{"q"}},
		}
		if out := responsesOutput(t, evs); len(out) != 0 {
			t.Errorf("%s whole output = %v, want none", upstream, out)
		}
		if final := finalOutput(responsesFrames(t, evs)); len(final) != 0 {
			t.Errorf("%s stream output = %v, want none", upstream, final)
		}
	}
}

func TestResponsesEscapedPluxyIDsAreFound(t *testing.T) {
	escaped := `{"model":"m","input":[{"type":"message","role":"user","content":"Hi"},{"type":"web_search_call","id":"ws\u005fpluxy_0123456789abcdef01234567","status":"completed"}]}`
	want := `{"model":"m","input":[{"type":"message","role":"user","content":"Hi"}]}`
	req, err := openairesponses.ParseRequest([]byte(escaped))
	if err != nil {
		t.Fatal(err)
	}
	if string(req.Native.Body) != want || len(req.Items) != 1 {
		t.Errorf("parsed native body = %s, items = %d, want %s and one item", req.Native.Body, len(req.Items), want)
	}
	if got := string(openairesponses.ReplayOwnItems([]byte(escaped))); got != want {
		t.Errorf("ReplayOwnItems = %s, want %s", got, want)
	}

	kept := `{"model":"m","input":[{"type":"message","role":"user","content":"caf\u00e9"},{"type":"web_search_call","id":"ws\u005fabc","status":"completed"}]}`
	req, err = openairesponses.ParseRequest([]byte(kept))
	if err != nil {
		t.Fatal(err)
	}
	if string(req.Native.Body) != kept {
		t.Errorf("parsed native body = %s, want it as sent", req.Native.Body)
	}
	if got := string(openairesponses.ReplayOwnItems([]byte(kept))); got != kept {
		t.Errorf("ReplayOwnItems = %s, want it as sent", got)
	}
}

func TestResponsesSearchItemMetersSourceTitles(t *testing.T) {
	title := strings.Repeat("t", 4096)
	size := func(title string) int {
		a := openairesponses.NewAggregator(llm.Request{})
		for _, ev := range []llm.Event{
			{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "g6", Format: llm.FormatGeminiGenerate}},
			{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}, Sources: llm.Sources{{URL: "https://a.example/", Title: title}}},
		} {
			a.Add(ev)
		}
		return a.Size()
	}
	if grew := size(title) - size(""); grew < len(title) {
		t.Errorf("a %d-byte title grew the metered size by %d, want at least the title", len(title), grew)
	}
}
