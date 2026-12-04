package openairesponses

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func imageRequest(url, fileID string) llm.Request {
	p := llm.Part{Type: llm.PartImage, URL: url}
	if url == "" {
		p.FileID = fileID
	}
	return llm.Request{Model: "m", Items: []llm.Item{{
		Type:    llm.ItemTypeMessage,
		Role:    llm.RoleUser,
		Content: []llm.Part{{Type: llm.PartText, Text: "look"}, p},
	}}}
}

func TestEncodeImageByFileID(t *testing.T) {
	body, losses, err := EncodeRequest(imageRequest("", "file_1"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"file_id":"file_1"`) || !strings.Contains(string(body), `"type":"input_image"`) {
		t.Errorf("body %s, want the file id kept", body)
	}
	if len(losses) != 0 {
		t.Errorf("losses = %+v, want none", losses)
	}
}

func TestEncodeFileURL(t *testing.T) {
	req := llm.Request{Model: "m", Items: []llm.Item{{
		Type: llm.ItemTypeMessage, Role: llm.RoleUser,
		Content: []llm.Part{{Type: llm.PartText, Text: "look"}, {Type: llm.PartFile, URL: "https://example.com/report.pdf"}},
	}}}
	body, losses, err := EncodeRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"file_url":"https://example.com/report.pdf"`) || !strings.Contains(string(body), `"type":"input_file"`) {
		t.Errorf("body %s, want the file URL kept", body)
	}
	if len(losses) != 0 {
		t.Errorf("losses = %+v, want none", losses)
	}
}

func TestEncodeInlineImageValidation(t *testing.T) {
	for _, c := range []struct {
		name string
		url  string
		keep bool
	}{
		{"png", "data:image/png;base64,aGVsbG8=", true},
		{"jpeg", "data:image/jpeg;base64,aGVsbG8=", true},
		{"gif", "data:image/gif;base64,aGVsbG8=", true},
		{"webp", "data:image/webp;base64,aGVsbG8=", true},
		{"bmp", "data:image/bmp;base64,aGVsbG8=", true},
		{"https URL", "https://example.com/cat.png", true},
		{"invalid base64", "data:image/png;base64,not base64", false},
		{"empty data", "data:image/png;base64,", false},
		{"not an image type", "data:text/plain;base64,aGVsbG8=", false},
		{"upper-case scheme and marker", "DATA:image/png;BASE64,aGVsbG8=", true},
		{"upper-case scheme, bad base64", "DATA:image/png;base64,%%%", false},
	} {
		body, losses, err := EncodeRequest(imageRequest(c.url, ""))
		if err != nil {
			t.Fatal(err)
		}
		if c.keep {
			if !strings.Contains(string(body), `"image_url":"`+c.url+`"`) {
				t.Errorf("%s: body %s, want the image kept", c.name, body)
			}
			if len(losses) != 0 {
				t.Errorf("%s: losses = %+v, want none", c.name, losses)
			}
			continue
		}
		if strings.Contains(string(body), "input_image") {
			t.Errorf("%s: body %s carries the image", c.name, body)
		}
		if len(losses) != 1 || losses[0].Kind != llm.LossDropped {
			t.Errorf("%s: losses = %+v, want one drop", c.name, losses)
		}
	}
}

func TestEncodeTextDocument(t *testing.T) {
	doc := []byte(`{"type":"document","source":{"type":"text","media_type":"text/plain","data":"Line one\nLine two"}}`)
	req := llm.Request{Model: "m", Items: []llm.Item{{
		Type: llm.ItemTypeMessage, Role: llm.RoleUser,
		Content: []llm.Part{
			{Type: llm.PartText, Text: "summarize"},
			{Type: llm.PartNative, Format: llm.FormatAnthropicMessages, Data: doc,
				Origin: &llm.Origin{Format: llm.FormatAnthropicMessages, Path: "messages[0].content[1]"}},
		},
	}}}
	body, losses, err := EncodeRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	want := "[Document]\nLine one\nLine two\n[End of document]"
	if !strings.Contains(string(body), `"text":"`+strings.ReplaceAll(want, "\n", `\n`)+`"`) {
		t.Errorf("body %s, want the document's text carried", body)
	}
	if len(losses) != 1 || losses[0].Kind != llm.LossApproximated || losses[0].Path != "messages[0].content[1]" {
		t.Errorf("losses = %+v, want one approximation at messages[0].content[1]", losses)
	}
}

func TestEncodeForeignNativeTextDocumentDropped(t *testing.T) {
	doc := []byte(`{"type":"document","source":{"type":"text","media_type":"text/plain","data":"Line one\nLine two"},"title":"notes.txt"}`)
	req := llm.Request{Model: "m", Items: []llm.Item{{
		Type: llm.ItemTypeMessage, Role: llm.RoleUser,
		Content: []llm.Part{
			{Type: llm.PartText, Text: "summarize"},
			{Type: llm.PartNative, Format: llm.FormatOpenAIChat, Data: doc,
				Origin: &llm.Origin{Format: llm.FormatOpenAIChat, Path: "messages[0].content[1]"}},
		},
	}}}
	body, losses, err := EncodeRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "Line one") || len(losses) != 1 || losses[0].Kind != llm.LossDropped {
		t.Errorf("body %s, losses %+v; want the foreign part dropped", body, losses)
	}
}

func TestEncodeTranslatedFileValidation(t *testing.T) {
	file := func(p llm.Part) llm.Request {
		return llm.Request{Model: "m", Items: []llm.Item{{
			Type: llm.ItemTypeMessage, Role: llm.RoleUser,
			Content: []llm.Part{{Type: llm.PartText, Text: "look"}, p},
		}}}
	}
	for _, c := range []struct {
		name string
		part llm.Part
		keep bool
	}{
		{"invalid base64", llm.Part{Type: llm.PartFile, FileData: "data:application/pdf;base64,%%%"}, false},
		{"not a base64 data URL", llm.Part{Type: llm.PartFile, FileData: "data:application/pdf,raw"}, false},
		{"empty", llm.Part{Type: llm.PartFile}, false},
		{"valid data URL", llm.Part{Type: llm.PartFile, FileData: "data:application/pdf;base64,JVBERi0="}, true},
		{"file id", llm.Part{Type: llm.PartFile, FileID: "file_1"}, true},
		{"file URL", llm.Part{Type: llm.PartFile, URL: "https://example.com/r.pdf"}, true},
	} {
		body, losses, err := EncodeRequest(file(c.part))
		if err != nil {
			t.Fatal(err)
		}
		if c.keep {
			if !strings.Contains(string(body), `"type":"input_file"`) {
				t.Errorf("%s: body %s, want the file kept", c.name, body)
			}
			if len(losses) != 0 {
				t.Errorf("%s: losses = %+v, want none", c.name, losses)
			}
			continue
		}
		if strings.Contains(string(body), `"type":"input_file"`) || len(losses) != 1 || losses[0].Kind != llm.LossDropped {
			t.Errorf("%s: body %s, losses %+v; want the file dropped", c.name, body, losses)
		}
	}
}

func TestEncodeTranslatedFileDataForms(t *testing.T) {
	file := func(data string) llm.Request {
		return llm.Request{Model: "m", Items: []llm.Item{{
			Type: llm.ItemTypeMessage, Role: llm.RoleUser,
			Content: []llm.Part{{Type: llm.PartText, Text: "look"}, {Type: llm.PartFile, FileData: data}},
		}}}
	}
	for _, c := range []struct {
		name string
		data string
		keep bool
	}{
		{"data URL", "data:application/pdf;base64,JVBERi0=", true},
		{"raw base64", "JVBERi0=", true},
		{"URL", "https://example.com/r.pdf", true},
		{"garbage", "%%%", false},
		{"not base64 data URL", "data:application/pdf,raw", false},
	} {
		body, losses, err := EncodeRequest(file(c.data))
		if err != nil {
			t.Fatal(err)
		}
		if c.keep {
			if !strings.Contains(string(body), `"type":"input_file"`) || len(losses) != 0 {
				t.Errorf("%s: body %s, losses %+v; want the file kept", c.name, body, losses)
			}
			continue
		}
		if strings.Contains(string(body), `"type":"input_file"`) || len(losses) != 1 || losses[0].Kind != llm.LossDropped {
			t.Errorf("%s: body %s, losses %+v; want the file dropped", c.name, body, losses)
		}
	}
}

func TestEncodeAudioDataURLCase(t *testing.T) {
	req, err := ParseRequest([]byte(`{"model":"m","input":[{"type":"message","role":"user","content":[
		{"type":"input_text","text":"transcribe"},
		{"type":"input_file","file_data":"DATA:audio/wav;BASE64,SUQzBA=="}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	body, losses, err := EncodeRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"input_audio":{"data":"SUQzBA==","format":"wav"}`) {
		t.Errorf("body %s, want input_audio", body)
	}
	if len(losses) != 0 {
		t.Errorf("losses = %+v, want none", losses)
	}
}

func TestEncodeAudioMediaTypeCase(t *testing.T) {
	encode := func(fileData string) string {
		t.Helper()
		req, err := ParseRequest([]byte(`{"model":"m","input":[{"type":"message","role":"user","content":[
			{"type":"input_text","text":"transcribe"},
			{"type":"input_file","file_data":"` + fileData + `"}]}]}`))
		if err != nil {
			t.Fatalf("ParseRequest(%q): %v", fileData, err)
		}
		body, losses, err := EncodeRequest(req)
		if err != nil {
			t.Fatalf("EncodeRequest(%q): %v", fileData, err)
		}
		if len(losses) != 0 {
			t.Fatalf("EncodeRequest(%q): losses = %+v, want none", fileData, losses)
		}
		return string(body)
	}
	for _, c := range []struct {
		lower string
		mixed string
	}{
		{"data:audio/wav;base64,SUQzBA==", "data:AUDIO/WAV;base64,SUQzBA=="},
		{"data:audio/mpeg;base64,SUQzBA==", "data:Audio/MPEG;base64,SUQzBA=="},
		{"data:audio/ogg;base64,SUQzBA==", "DATA:AUDIO/OGG;BASE64,SUQzBA=="},
	} {
		want := encode(c.lower)
		got := encode(c.mixed)
		if got != want {
			t.Errorf("file_data %q:\n got  %s\n want %s", c.mixed, got, want)
		}
	}
}

type sseFrame struct {
	event string
	data  map[string]any
}

func parseSSEFrames(t *testing.T, raw string) []sseFrame {
	t.Helper()
	var frames []sseFrame
	var curEvent string
	for _, line := range strings.Split(raw, "\n") {
		if ev, ok := strings.CutPrefix(line, "event: "); ok {
			curEvent = ev
		} else if d, ok := strings.CutPrefix(line, "data: "); ok {
			var m map[string]any
			if err := json.Unmarshal([]byte(d), &m); err != nil {
				t.Fatalf("unmarshal SSE frame %q: %v", d, err)
			}
			frames = append(frames, sseFrame{event: curEvent, data: m})
			curEvent = ""
		}
	}
	return frames
}

func assertMonotonicSeq(t *testing.T, frames []sseFrame) {
	t.Helper()
	prev := 0
	for i, f := range frames {
		seq, ok := f.data["sequence_number"].(float64)
		if !ok || int(seq) != prev+1 {
			t.Errorf("frame %d (%s): sequence_number = %v, want %d", i, f.event, f.data["sequence_number"], prev+1)
		}
		prev = int(seq)
	}
}

func hasLossPath(losses []llm.Loss, path string) bool {
	for _, l := range losses {
		if l.Path == path {
			return true
		}
	}
	return false
}

func TestRenderGeminiImage(t *testing.T) {
	pngData := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"))
	req := llm.Request{Model: "gemini-2.5-flash-image"}

	for _, tc := range []struct {
		mediaType  string
		wantFormat string
	}{
		{"image/png", "png"},
		{"image/jpeg", "jpeg"},
		{"image/jpg", "jpeg"},
		{"image/webp", "webp"},
		{"image/gif", "gif"},
	} {
		t.Run(tc.mediaType, func(t *testing.T) {
			evs := []llm.Event{
				{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "g1", Created: 1700000000, Model: "gemini-2.5-flash-image", Format: llm.FormatGeminiGenerate}},
				{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
				{Type: llm.EventTextDelta, Index: 0, Delta: "Before."},
				{Type: llm.EventItemEnd, Index: 0},
				{Type: llm.EventMedia, Media: &llm.OutputMedia{Kind: llm.MediaImage, MediaType: tc.mediaType, Data: pngData}},
				{Type: llm.EventItemStart, Index: 1, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
				{Type: llm.EventTextDelta, Index: 1, Delta: "After."},
				{Type: llm.EventItemEnd, Index: 1},
				{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
			}

			agg := NewAggregator(req)
			var streamBuf bytes.Buffer
			sw := NewStreamWriter(&streamBuf, req)
			for _, ev := range evs {
				agg.Add(ev)
				if err := sw.Write(ev); err != nil {
					t.Fatalf("stream Write(%s): %v", ev.Type, err)
				}
			}

			if len(agg.Losses()) != 0 {
				t.Errorf("agg losses = %+v, want none", agg.Losses())
			}
			if len(sw.Losses()) != 0 {
				t.Errorf("stream losses = %+v, want none", sw.Losses())
			}

			body, err := agg.Response()
			if err != nil {
				t.Fatalf("agg.Response: %v", err)
			}
			var resp map[string]any
			if err := json.Unmarshal(body, &resp); err != nil {
				t.Fatalf("unmarshal agg: %v", err)
			}
			out, ok := resp["output"].([]any)
			if !ok || len(out) != 3 {
				t.Fatalf("agg output = %s, want 3 items", body)
			}
			if out[0].(map[string]any)["type"] != "message" || out[2].(map[string]any)["type"] != "message" {
				t.Fatalf("agg output order wrong: %s", body)
			}
			img := out[1].(map[string]any)
			id, _ := img["id"].(string)
			if !strings.HasPrefix(id, "ig_pluxy_") || len(id) != len("ig_pluxy_")+24 {
				t.Errorf("agg image id = %q, want ig_pluxy_<24 hex>", id)
			}
			if img["type"] != "image_generation_call" || img["status"] != "completed" || img["result"] != pngData || img["output_format"] != tc.wantFormat {
				t.Errorf("agg image item = %+v, want image_generation_call completed format=%s", img, tc.wantFormat)
			}
			if agg.Size() < len(pngData) {
				t.Errorf("agg.Size() = %d, want at least %d", agg.Size(), len(pngData))
			}

			frames := parseSSEFrames(t, streamBuf.String())
			assertMonotonicSeq(t, frames)
			var addedFrame, completedFrame, doneFrame, respCompleted *sseFrame
			for i := range frames {
				f := &frames[i]
				switch f.event {
				case "response.output_item.added":
					if it, ok := f.data["item"].(map[string]any); ok && it["type"] == "image_generation_call" {
						addedFrame = f
					}
				case "response.image_generation_call.completed":
					completedFrame = f
				case "response.output_item.done":
					if it, ok := f.data["item"].(map[string]any); ok && it["type"] == "image_generation_call" {
						doneFrame = f
					}
				case "response.completed":
					respCompleted = f
				}
			}
			if addedFrame == nil || completedFrame == nil || doneFrame == nil || respCompleted == nil {
				t.Fatalf("missing image stream events: added=%v completed=%v done=%v respCompleted=%v\n%s",
					addedFrame != nil, completedFrame != nil, doneFrame != nil, respCompleted != nil, streamBuf.String())
			}
			addedItem := addedFrame.data["item"].(map[string]any)
			streamID, _ := addedItem["id"].(string)
			if !strings.HasPrefix(streamID, "ig_pluxy_") || len(streamID) != len("ig_pluxy_")+24 {
				t.Errorf("stream image id = %q, want ig_pluxy_<24 hex>", streamID)
			}
			if addedItem["status"] != "in_progress" {
				t.Errorf("added status = %v, want in_progress", addedItem["status"])
			}
			if result, ok := addedItem["result"]; !ok || result != "" {
				t.Errorf("added item result = %v, want an empty string: %+v", result, addedItem)
			}
			if int(addedFrame.data["output_index"].(float64)) != 1 {
				t.Errorf("added output_index = %v, want 1", addedFrame.data["output_index"])
			}
			if int(completedFrame.data["output_index"].(float64)) != 1 || completedFrame.data["item_id"] != streamID {
				t.Errorf("completed event = %+v, want output_index=1 item_id=%s", completedFrame.data, streamID)
			}
			doneItem := doneFrame.data["item"].(map[string]any)
			if int(doneFrame.data["output_index"].(float64)) != 1 ||
				doneItem["id"] != streamID || doneItem["status"] != "completed" ||
				doneItem["result"] != pngData || doneItem["output_format"] != tc.wantFormat {
				t.Errorf("done item = %+v", doneFrame.data)
			}
			finalOut := respCompleted.data["response"].(map[string]any)["output"].([]any)
			if len(finalOut) != 3 {
				t.Fatalf("stream response.completed output len = %d, want 3", len(finalOut))
			}
			finalImg := finalOut[1].(map[string]any)
			if finalImg["id"] != streamID || finalImg["result"] != pngData || finalImg["output_format"] != tc.wantFormat {
				t.Errorf("stream final image item = %+v", finalImg)
			}
		})
	}
}

func TestRenderGeminiTwoImages(t *testing.T) {
	img1 := base64.StdEncoding.EncodeToString([]byte("image-one"))
	img2 := base64.StdEncoding.EncodeToString([]byte("image-two"))
	req := llm.Request{Model: "gemini-2.5-flash-image"}
	evs := []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "g2", Created: 1700000000, Format: llm.FormatGeminiGenerate}},
		{Type: llm.EventMedia, Media: &llm.OutputMedia{Kind: llm.MediaImage, MediaType: "image/png", Data: img1}},
		{Type: llm.EventMedia, Media: &llm.OutputMedia{Kind: llm.MediaImage, MediaType: "image/webp", Data: img2}},
		{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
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
	if len(agg.Losses()) != 0 || len(sw.Losses()) != 0 {
		t.Fatalf("unexpected losses: agg=%+v stream=%+v", agg.Losses(), sw.Losses())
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
	a, b := out[0].(map[string]any), out[1].(map[string]any)
	if a["id"] == b["id"] || a["result"] != img1 || a["output_format"] != "png" || b["result"] != img2 || b["output_format"] != "webp" {
		t.Errorf("agg two images wrong: %+v / %+v", a, b)
	}

	frames := parseSSEFrames(t, streamBuf.String())
	assertMonotonicSeq(t, frames)
	completedCount := 0
	var finalOut []any
	for _, f := range frames {
		if f.event == "response.image_generation_call.completed" {
			if int(f.data["output_index"].(float64)) != completedCount {
				t.Errorf("completed %d has output_index %v", completedCount, f.data["output_index"])
			}
			completedCount++
		}
		if f.event == "response.completed" {
			finalOut = f.data["response"].(map[string]any)["output"].([]any)
		}
	}
	if completedCount != 2 || len(finalOut) != 2 {
		t.Fatalf("stream completedCount=%d finalOut=%d, want 2 and 2", completedCount, len(finalOut))
	}
}

func TestRenderGeminiInvalidImageAndAudioKeepLosses(t *testing.T) {
	validPNG := base64.StdEncoding.EncodeToString([]byte("valid-png"))
	svgData := base64.StdEncoding.EncodeToString([]byte("<svg></svg>"))
	wavData := base64.StdEncoding.EncodeToString([]byte("RIFFWAVE"))
	req := llm.Request{Model: "gemini-2.5-flash-image"}
	evs := []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "g3", Created: 1700000000, Format: llm.FormatGeminiGenerate}},
		{Type: llm.EventMedia, Media: &llm.OutputMedia{Kind: llm.MediaImage, MediaType: "image/png", Data: validPNG}},
		{Type: llm.EventMedia, Media: &llm.OutputMedia{Kind: llm.MediaImage, MediaType: "image/png", Data: "!!!not-base64!!!"}},
		{Type: llm.EventMedia, Media: &llm.OutputMedia{Kind: llm.MediaImage, MediaType: "image/svg+xml", Data: svgData}},
		{Type: llm.EventMedia, Media: &llm.OutputMedia{Kind: llm.MediaAudio, MediaType: "audio/wav", Data: wavData}},
		{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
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

	body, err := agg.Response()
	if err != nil {
		t.Fatal(err)
	}
	var resp map[string]any
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatal(err)
	}
	out := resp["output"].([]any)
	if len(out) != 1 || out[0].(map[string]any)["result"] != validPNG {
		t.Fatalf("agg output = %s, want only the valid PNG image", body)
	}
	if !hasLossPath(agg.Losses(), "media.image") || !hasLossPath(agg.Losses(), "media.audio") {
		t.Errorf("agg losses = %+v, want media.image and media.audio", agg.Losses())
	}
	if !hasLossPath(sw.Losses(), "media.image") || !hasLossPath(sw.Losses(), "media.audio") {
		t.Errorf("stream losses = %+v, want media.image and media.audio", sw.Losses())
	}
	for _, l := range append(agg.Losses(), sw.Losses()...) {
		if strings.Contains(l.Detail, "!!!not-base64!!!") || strings.Contains(l.Detail, svgData) || strings.Contains(l.Detail, wavData) {
			t.Errorf("loss leaked media data: %+v", l)
		}
	}
	if strings.Contains(streamBuf.String(), svgData) || strings.Contains(streamBuf.String(), wavData) || !strings.Contains(streamBuf.String(), validPNG) {
		t.Errorf("stream carried bad/audio media or dropped valid PNG")
	}
}

func TestRenderGeminiImagesOverReplyLimits(t *testing.T) {
	t.Parallel()
	req := llm.Request{Model: "gemini-2.5-flash-image"}

	t.Run("aggregator non-streamed limit", func(t *testing.T) {
		image := strings.Repeat("QUJD", (15<<20)/4)
		images := llm.MaxNonStreamedReplyBytes/len(image) + 1
		agg := NewAggregator(req)
		evs := []llm.Event{
			{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "g4", Created: 1700000000, Format: llm.FormatGeminiGenerate}},
			{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
			{Type: llm.EventTextDelta, Index: 0, Delta: "kept text"},
			{Type: llm.EventItemEnd, Index: 0},
		}
		for range images {
			evs = append(evs, llm.Event{Type: llm.EventMedia, Media: &llm.OutputMedia{Kind: llm.MediaImage, MediaType: "image/png", Data: image}})
		}
		evs = append(evs, llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}})
		for _, ev := range evs {
			agg.Add(ev)
			if agg.Size() > llm.MaxNonStreamedReplyBytes {
				t.Fatalf("after %s agg.Size() = %d > %d", ev.Type, agg.Size(), llm.MaxNonStreamedReplyBytes)
			}
		}
		out, err := agg.Response()
		if err != nil {
			t.Fatal(err)
		}
		if len(out) > llm.MaxNonStreamedReplyBytes {
			t.Errorf("len(out) = %d > %d", len(out), llm.MaxNonStreamedReplyBytes)
		}
		if !strings.Contains(string(out), "kept text") {
			t.Error("reply lost text")
		}
		n := strings.Count(string(out), `"image_generation_call"`)
		if n < 1 || n >= images {
			t.Errorf("kept %d of %d images, want some but not all", n, images)
		}
		if !hasLossPath(agg.Losses(), "media.image") {
			t.Errorf("losses = %+v, want media.image", agg.Losses())
		}
	})

	t.Run("stream writer reply media limit", func(t *testing.T) {
		image := strings.Repeat("QUJD", (22<<20)/4)
		var buf bytes.Buffer
		sw := NewStreamWriter(&buf, req)
		evs := []llm.Event{
			{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "g5", Created: 1700000000, Format: llm.FormatGeminiGenerate}},
		}
		for range 5 {
			evs = append(evs, llm.Event{Type: llm.EventMedia, Media: &llm.OutputMedia{Kind: llm.MediaImage, MediaType: "image/png", Data: image}})
		}
		evs = append(evs, llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}})
		for _, ev := range evs {
			if err := sw.Write(ev); err != nil {
				t.Fatal(err)
			}
		}
		n := strings.Count(buf.String(), "event: response.image_generation_call.completed")
		if n != 4 {
			t.Errorf("stream emitted %d images, want 4", n)
		}
		if !hasLossPath(sw.Losses(), "media.image") {
			t.Errorf("stream losses = %+v, want media.image", sw.Losses())
		}
	})
}

func TestRenderResponsesWholeImageGetsNoPluxyItem(t *testing.T) {
	pngData := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"))
	nonStreamBody := `{"id":"resp_up","object":"response","created_at":1700000000,"status":"completed","model":"gpt-5","output":[{"id":"ig_orig","type":"image_generation_call","status":"completed","output_format":"png","result":"` + pngData + `"}]}`
	evs, losses, err := DecodeResponseLosses([]byte(nonStreamBody))
	if err != nil || len(losses) != 0 {
		t.Fatalf("DecodeResponseLosses: err=%v losses=%+v", err, losses)
	}
	req := llm.Request{Model: "gpt-5"}
	agg := NewAggregator(req)
	var streamBuf bytes.Buffer
	sw := NewStreamWriter(&streamBuf, req)
	for _, ev := range evs {
		agg.Add(ev)
		if err := sw.Write(ev); err != nil {
			t.Fatal(err)
		}
	}
	gotAgg, err := agg.Response()
	if err != nil {
		t.Fatal(err)
	}
	if string(gotAgg) != nonStreamBody {
		t.Errorf("agg modified native responses body:\n got %s\nwant %s", gotAgg, nonStreamBody)
	}
	if len(agg.Losses()) != 0 {
		t.Errorf("agg losses = %+v, want none", agg.Losses())
	}
	if !hasLossPath(sw.Losses(), "media.image") || strings.Contains(streamBuf.String(), "image_generation_call") {
		t.Errorf("stream losses = %+v, want the upstream's image reported lost and no item made for it:\n%s", sw.Losses(), streamBuf.String())
	}
}
