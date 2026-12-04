package openaichat

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

type parsedChatImage struct {
	Type     string `json:"type"`
	Index    *int   `json:"index"`
	ImageURL struct {
		URL string `json:"url"`
	} `json:"image_url"`
}

type parsedChatChunk struct {
	Choices []struct {
		Index int `json:"index"`
		Delta struct {
			Role    string            `json:"role"`
			Content *string           `json:"content"`
			Images  []parsedChatImage `json:"images"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
}

type parsedChatResponse struct {
	Choices []struct {
		Index   int `json:"index"`
		Message struct {
			Role    string            `json:"role"`
			Content *string           `json:"content"`
			Images  []parsedChatImage `json:"images"`
		} `json:"message"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
}

func parseSSEChunks(t *testing.T, sse string) []parsedChatChunk {
	t.Helper()
	var chunks []parsedChatChunk
	for line := range strings.SplitSeq(sse, "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		payload := strings.TrimPrefix(line, "data: ")
		if payload == "[DONE]" {
			continue
		}
		var ch parsedChatChunk
		if err := json.Unmarshal([]byte(payload), &ch); err != nil {
			t.Fatalf("unmarshal SSE chunk %s: %v", payload, err)
		}
		chunks = append(chunks, ch)
	}
	return chunks
}

func assertChatImage(t *testing.T, got parsedChatImage, wantIndex int, wantURL string) {
	t.Helper()
	if got.Type != "image_url" {
		t.Errorf("image type = %q, want %q", got.Type, "image_url")
	}
	if got.Index == nil || *got.Index != wantIndex {
		t.Errorf("image index = %v, want %d", got.Index, wantIndex)
	}
	if got.ImageURL.URL != wantURL {
		t.Errorf("image url = %q, want %q", got.ImageURL.URL, wantURL)
	}
}

func TestOutputImageSingle(t *testing.T) {
	png := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"))
	wantURL := "data:image/png;base64," + png
	evs := []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "g1", Model: "gemini-2.5-flash-image", Format: llm.FormatGeminiGenerate}},
		{Type: llm.EventMedia, Media: &llm.OutputMedia{Kind: llm.MediaImage, MediaType: "image/png", Data: png}},
		{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
	}

	body, aggLosses, aggSize := renderAgg(t, evs)
	if len(aggLosses) != 0 {
		t.Fatalf("agg losses = %+v, want none", aggLosses)
	}
	if aggSize < len(png) {
		t.Errorf("aggSize = %d, want >= %d", aggSize, len(png))
	}
	var resp parsedChatResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("unmarshal agg response: %v", err)
	}
	if len(resp.Choices) != 1 {
		t.Fatalf("choices len = %d, want 1", len(resp.Choices))
	}
	if resp.Choices[0].Message.Content == nil || *resp.Choices[0].Message.Content != "" {
		t.Errorf("image-only content = %v, want empty string", resp.Choices[0].Message.Content)
	}
	if len(resp.Choices[0].Message.Images) != 1 {
		t.Fatalf("message.images len = %d, want 1 (body=%s)", len(resp.Choices[0].Message.Images), body)
	}
	assertChatImage(t, resp.Choices[0].Message.Images[0], 0, wantURL)

	sse, streamLosses := renderStream(t, evs)
	if len(streamLosses) != 0 {
		t.Fatalf("stream losses = %+v, want none", streamLosses)
	}
	chunks := parseSSEChunks(t, sse)
	var gotImgs []parsedChatImage
	for _, ch := range chunks {
		for _, c := range ch.Choices {
			if c.Index == 0 && len(c.Delta.Images) > 0 {
				if len(c.Delta.Images) != 1 {
					t.Errorf("stream chunk had %d images, want 1 per chunk", len(c.Delta.Images))
				}
				gotImgs = append(gotImgs, c.Delta.Images...)
			}
		}
	}
	if len(gotImgs) != 1 {
		t.Fatalf("stream images = %d, want 1 (sse=%s)", len(gotImgs), sse)
	}
	assertChatImage(t, gotImgs[0], 0, wantURL)
}

func TestOutputImageMultipleIndexes(t *testing.T) {
	png := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nfirst"))
	jpeg := base64.StdEncoding.EncodeToString([]byte("\xff\xd8\xffsecond"))
	want0 := "data:image/png;base64," + png
	want1 := "data:image/jpeg;base64," + jpeg
	evs := []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "g2", Model: "gemini-2.5-flash-image", Format: llm.FormatGeminiGenerate}},
		{Type: llm.EventMedia, Media: &llm.OutputMedia{Kind: llm.MediaImage, MediaType: "image/png", Data: png}},
		{Type: llm.EventMedia, Media: &llm.OutputMedia{Kind: llm.MediaImage, MediaType: "image/jpeg", Data: jpeg}},
		{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
	}

	body, aggLosses, _ := renderAgg(t, evs)
	if len(aggLosses) != 0 {
		t.Fatalf("agg losses = %+v, want none", aggLosses)
	}
	var resp parsedChatResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("unmarshal agg response: %v", err)
	}
	if len(resp.Choices[0].Message.Images) != 2 {
		t.Fatalf("message.images len = %d, want 2", len(resp.Choices[0].Message.Images))
	}
	assertChatImage(t, resp.Choices[0].Message.Images[0], 0, want0)
	assertChatImage(t, resp.Choices[0].Message.Images[1], 1, want1)

	sse, streamLosses := renderStream(t, evs)
	if len(streamLosses) != 0 {
		t.Fatalf("stream losses = %+v, want none", streamLosses)
	}
	var gotImgs []parsedChatImage
	for _, ch := range parseSSEChunks(t, sse) {
		for _, c := range ch.Choices {
			if len(c.Delta.Images) > 0 {
				if len(c.Delta.Images) != 1 {
					t.Errorf("stream chunk had %d images, want 1 per chunk", len(c.Delta.Images))
				}
				gotImgs = append(gotImgs, c.Delta.Images...)
			}
		}
	}
	if len(gotImgs) != 2 {
		t.Fatalf("stream images = %d, want 2", len(gotImgs))
	}
	assertChatImage(t, gotImgs[0], 0, want0)
	assertChatImage(t, gotImgs[1], 1, want1)
}

func TestOutputImageWithText(t *testing.T) {
	png := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nhello"))
	wantURL := "data:image/png;base64," + png
	evs := []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "g3", Model: "gemini-2.5-flash-image", Format: llm.FormatGeminiGenerate}},
		{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
		{Type: llm.EventTextDelta, Index: 0, Delta: "Here it is."},
		{Type: llm.EventItemEnd, Index: 0},
		{Type: llm.EventMedia, Media: &llm.OutputMedia{Kind: llm.MediaImage, MediaType: "image/png", Data: png}},
		{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
	}

	body, aggLosses, _ := renderAgg(t, evs)
	if len(aggLosses) != 0 {
		t.Fatalf("agg losses = %+v, want none", aggLosses)
	}
	var resp parsedChatResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("unmarshal agg response: %v", err)
	}
	if resp.Choices[0].Message.Content == nil || *resp.Choices[0].Message.Content != "Here it is." {
		t.Errorf("content = %v, want %q", resp.Choices[0].Message.Content, "Here it is.")
	}
	if len(resp.Choices[0].Message.Images) != 1 {
		t.Fatalf("message.images len = %d, want 1", len(resp.Choices[0].Message.Images))
	}
	assertChatImage(t, resp.Choices[0].Message.Images[0], 0, wantURL)

	sse, streamLosses := renderStream(t, evs)
	if len(streamLosses) != 0 {
		t.Fatalf("stream losses = %+v, want none", streamLosses)
	}
	var text strings.Builder
	var gotImgs []parsedChatImage
	for _, ch := range parseSSEChunks(t, sse) {
		for _, c := range ch.Choices {
			if c.Delta.Content != nil {
				text.WriteString(*c.Delta.Content)
			}
			gotImgs = append(gotImgs, c.Delta.Images...)
		}
	}
	if text.String() != "Here it is." {
		t.Errorf("stream text = %q, want %q", text.String(), "Here it is.")
	}
	if len(gotImgs) != 1 {
		t.Fatalf("stream images = %d, want 1", len(gotImgs))
	}
	assertChatImage(t, gotImgs[0], 0, wantURL)
}

func TestOutputImageCandidateChoice(t *testing.T) {
	png0 := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nchoice0"))
	png1a := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nchoice1a"))
	png1b := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nchoice1b"))
	evs := []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "g4", Model: "gemini-2.5-flash-image", Format: llm.FormatGeminiGenerate}},
		{Type: llm.EventMedia, Media: &llm.OutputMedia{Kind: llm.MediaImage, MediaType: "image/png", Data: png0}},
		{Type: llm.EventCandidate, Candidate: &llm.CandidateEvent{Index: 1, Kind: llm.CandidateMedia, Media: &llm.OutputMedia{Kind: llm.MediaImage, MediaType: "image/png", Data: png1a}}},
		{Type: llm.EventCandidate, Candidate: &llm.CandidateEvent{Index: 1, Kind: llm.CandidateMedia, Media: &llm.OutputMedia{Kind: llm.MediaImage, MediaType: "image/png", Data: png1b}}},
		{Type: llm.EventCandidate, Candidate: &llm.CandidateEvent{Index: 1, Kind: llm.CandidateFinish, Finish: &llm.Finish{Reason: llm.FinishStop}}},
		{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
	}

	body, aggLosses, _ := renderAgg(t, evs)
	if len(aggLosses) != 0 {
		t.Fatalf("agg losses = %+v, want none", aggLosses)
	}
	var resp parsedChatResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("unmarshal agg response: %v", err)
	}
	if len(resp.Choices) != 2 {
		t.Fatalf("choices len = %d, want 2", len(resp.Choices))
	}
	if resp.Choices[0].Index != 0 || len(resp.Choices[0].Message.Images) != 1 {
		t.Fatalf("choice 0 = %+v, want 1 image", resp.Choices[0])
	}
	assertChatImage(t, resp.Choices[0].Message.Images[0], 0, "data:image/png;base64,"+png0)
	if resp.Choices[1].Index != 1 || len(resp.Choices[1].Message.Images) != 2 {
		t.Fatalf("choice 1 = %+v, want 2 images", resp.Choices[1])
	}
	assertChatImage(t, resp.Choices[1].Message.Images[0], 0, "data:image/png;base64,"+png1a)
	assertChatImage(t, resp.Choices[1].Message.Images[1], 1, "data:image/png;base64,"+png1b)

	sse, streamLosses := renderStream(t, evs)
	if len(streamLosses) != 0 {
		t.Fatalf("stream losses = %+v, want none", streamLosses)
	}
	byChoice := map[int][]parsedChatImage{}
	for _, ch := range parseSSEChunks(t, sse) {
		for _, c := range ch.Choices {
			if len(c.Delta.Images) > 0 {
				byChoice[c.Index] = append(byChoice[c.Index], c.Delta.Images...)
			}
		}
	}
	if len(byChoice[0]) != 1 {
		t.Fatalf("stream choice 0 images = %d, want 1", len(byChoice[0]))
	}
	assertChatImage(t, byChoice[0][0], 0, "data:image/png;base64,"+png0)
	if len(byChoice[1]) != 2 {
		t.Fatalf("stream choice 1 images = %d, want 2", len(byChoice[1]))
	}
	assertChatImage(t, byChoice[1][0], 0, "data:image/png;base64,"+png1a)
	assertChatImage(t, byChoice[1][1], 1, "data:image/png;base64,"+png1b)
}

func TestOutputImageInvalidDroppedWithLoss(t *testing.T) {
	svg := base64.StdEncoding.EncodeToString([]byte(`<svg><script>alert(1)</script></svg>`))
	cases := []struct {
		name  string
		media *llm.OutputMedia
	}{
		{"svg", &llm.OutputMedia{Kind: llm.MediaImage, MediaType: "image/svg+xml", Data: svg}},
		{"bad base64", &llm.OutputMedia{Kind: llm.MediaImage, MediaType: "image/png", Data: "!!!not-base64!!!"}},
		{"mismatched type", &llm.OutputMedia{Kind: llm.MediaImage, MediaType: "audio/wav", Data: "QUJD"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			evs := []llm.Event{
				{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "g5", Model: "m", Format: llm.FormatGeminiGenerate}},
				{Type: llm.EventMedia, Media: tc.media},
				{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
			}

			body, aggLosses, _ := renderAgg(t, evs)
			if strings.Contains(string(body), `"images"`) || strings.Contains(string(body), tc.media.Data) {
				t.Errorf("agg body carried invalid image: %s", body)
			}
			if len(aggLosses) != 1 || aggLosses[0].Kind != llm.LossDropped || aggLosses[0].Path != "media.image" || !strings.Contains(aggLosses[0].Detail, "invalid") {
				t.Errorf("agg losses = %+v, want dropped media.image with invalid/unsafe detail", aggLosses)
			}

			sse, streamLosses := renderStream(t, evs)
			if strings.Contains(sse, `"images"`) || strings.Contains(sse, tc.media.Data) {
				t.Errorf("stream carried invalid image: %s", sse)
			}
			if len(streamLosses) != 1 || streamLosses[0].Kind != llm.LossDropped || streamLosses[0].Path != "media.image" || !strings.Contains(streamLosses[0].Detail, "invalid") {
				t.Errorf("stream losses = %+v, want dropped media.image with invalid/unsafe detail", streamLosses)
			}
		})
	}
}

func TestOutputImageOverNonStreamedLimitLeftOut(t *testing.T) {
	image := strings.Repeat("QUJD", (15<<20)/4)
	a := NewAggregator()
	evs := []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "g6", Model: "gemini-2.5-flash-image", Format: llm.FormatGeminiGenerate}},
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
			t.Fatalf("after %s Size = %d MiB, over limit %d MiB", ev.Type, got>>20, llm.MaxNonStreamedReplyBytes>>20)
		}
	}
	out, err := a.Response()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "the text") {
		t.Error("reply lost its text")
	}
	if n := strings.Count(string(out), `"data:image/png;base64,`); n < 1 || n >= 10 {
		t.Errorf("%d of 10 images kept, want some but not all", n)
	}
	hasLimitLoss := false
	for _, l := range a.Losses() {
		if l.Kind == llm.LossDropped && l.Path == "media.image" && strings.Contains(l.Detail, "128 MiB") {
			hasLimitLoss = true
		}
	}
	if !hasLimitLoss {
		t.Errorf("losses = %+v, want dropped media.image limit loss", a.Losses())
	}
	if got := a.Size(); got > llm.MaxNonStreamedReplyBytes {
		t.Errorf("Size after Response = %d MiB, over limit", got>>20)
	}
}

func TestOutputImageDataURLUsesTheBaseType(t *testing.T) {
	png := "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
	got := makeOutImage(0, &llm.OutputMedia{Kind: llm.MediaImage, MediaType: " Image/PNG; name=a ", Data: png})
	if want := "data:image/png;base64," + png; got.ImageURL.URL != want {
		t.Errorf("url = %q, want %q", got.ImageURL.URL, want)
	}
}
