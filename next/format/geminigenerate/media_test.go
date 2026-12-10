package geminigenerate

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
)

func contentsOf(t *testing.T, body []byte) []struct {
	Role  string            `json:"role"`
	Parts []json.RawMessage `json:"parts"`
} {
	t.Helper()
	var got struct {
		Contents []struct {
			Role  string            `json:"role"`
			Parts []json.RawMessage `json:"parts"`
		} `json:"contents"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("body %s: %v", body, err)
	}
	return got.Contents
}

func TestEncodeMediaURL(t *testing.T) {
	for _, c := range []struct {
		name string
		body string
		want string
	}{
		{
			name: "Chat image, Files API URI",
			body: `{"model":"gemini-x","messages":[{"role":"user","content":[{"type":"text","text":"look"},{"type":"image_url","image_url":{"url":"https://generativelanguage.googleapis.com/v1beta/files/abc-123"}}]}]}`,
			want: `{"fileData":{"fileUri":"https://generativelanguage.googleapis.com/v1beta/files/abc-123"}}`,
		},
	} {
		req, err := openaichat.ParseRequest([]byte(c.body))
		if err != nil {
			t.Fatal(err)
		}
		body, losses, err := EncodeRequestWith(req, EncodeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		contents := contentsOf(t, body)
		if len(contents) != 1 || len(contents[0].Parts) != 2 {
			t.Fatalf("%s: contents = %s, want one part", c.name, body)
		}
		sameJSON(t, c.name, contents[0].Parts[1], c.want)
		if len(losses) != 0 {
			t.Errorf("%s: losses = %+v, want none", c.name, losses)
		}
	}

	resp, err := openairesponses.ParseRequest([]byte(`{"model":"gemini-x","input":[{"type":"message","role":"user","content":[
		{"type":"input_text","text":"look"},{"type":"input_file","file_url":"https://generativelanguage.googleapis.com/v1beta/files/doc-1"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	body, losses, err := EncodeRequestWith(resp, EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"fileData":{"fileUri":"https://generativelanguage.googleapis.com/v1beta/files/doc-1"}`) || len(losses) != 0 {
		t.Errorf("Responses file URL: body %s, losses %+v", body, losses)
	}
	msgs, err := anthropicmessages.ParseRequest([]byte(`{"model":"gemini-x","max_tokens":9,"messages":[{"role":"user","content":[
		{"type":"text","text":"look"},{"type":"document","source":{"type":"url","url":"https://generativelanguage.googleapis.com/v1beta/files/report-1"}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	body, losses, err = EncodeRequestWith(msgs, EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"fileData":{"fileUri":"https://generativelanguage.googleapis.com/v1beta/files/report-1"}`) || len(losses) != 0 {
		t.Errorf("Messages document URL: body %s, losses %+v", body, losses)
	}
}

func TestEncodeCloudStorageURIDropped(t *testing.T) {
	chat, err := openaichat.ParseRequest([]byte(`{"model":"gemini-x","messages":[{"role":"user","content":[
		{"type":"text","text":"look"},{"type":"image_url","image_url":{"url":"gs://bucket/cat.png"}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	body, losses, err := EncodeRequestWith(chat, EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "gs://") || len(losses) != 1 || losses[0].Kind != llm.LossDropped {
		t.Errorf("Chat image: body %s, losses %+v; want the URI dropped", body, losses)
	}

	msgs, err := anthropicmessages.ParseRequest([]byte(`{"model":"gemini-x","max_tokens":9,"messages":[{"role":"user","content":[
		{"type":"text","text":"look"},{"type":"document","source":{"type":"url","url":"gs://bucket/report.pdf"}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	body, losses, err = EncodeRequestWith(msgs, EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "gs://") || len(losses) != 1 || losses[0].Kind != llm.LossDropped {
		t.Errorf("Messages document: body %s, losses %+v; want the URI dropped", body, losses)
	}
}

func TestEncodeUnsupportedMediaURLDropped(t *testing.T) {
	req, err := openaichat.ParseRequest([]byte(`{"model":"gemini-x","messages":[{"role":"user","content":[
		{"type":"text","text":"look"},
		{"type":"image_url","image_url":{"url":"https://example.com/cat.png"}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	body, losses, err := EncodeRequestWith(req, EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "example.com") {
		t.Errorf("an undocumented URL reached Gemini: %s", body)
	}
	if len(losses) != 1 || losses[0].Kind != llm.LossDropped || losses[0].Path != "messages[0].content[1]" {
		t.Fatalf("losses = %+v, want the image dropped at messages[0].content[1]", losses)
	}
	if tr := (&llm.Translation{Losses: losses}); !tr.Dropped() {
		t.Error("Translation.Dropped() = false, want true so the reject policy refuses the request")
	}

	msgs, err := anthropicmessages.ParseRequest([]byte(`{"model":"gemini-x","max_tokens":9,"messages":[{"role":"user","content":[
		{"type":"text","text":"look"},{"type":"document","source":{"type":"url","url":"https://example.com/report.pdf"}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	body, losses, err = EncodeRequestWith(msgs, EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "example.com") || len(losses) == 0 || losses[0].Kind != llm.LossDropped {
		t.Errorf("document URL: body %s, losses %+v; want it dropped", body, losses)
	}
}

func TestEncodeGeminiFileURLKept(t *testing.T) {
	req, err := ParseRequest("gemini-x", false, []byte(`{"contents":[{"role":"user","parts":[
		{"fileData":{"fileUri":"https://example.com/cat.png","mimeType":"image/png"}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	body, losses, err := EncodeRequestWith(req, EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"fileData":{"fileUri":"https://example.com/cat.png","mimeType":"image/png"}`) {
		t.Errorf("body %s: want the client's own fileData written back", body)
	}
	if len(losses) != 0 {
		t.Errorf("losses = %+v, want none", losses)
	}
}

func TestEncodeInlineImageValidation(t *testing.T) {
	for _, c := range []struct {
		name string
		url  string
		want string
	}{
		{"png", "data:image/png;base64,aGVsbG8=", "image/png"},
		{"jpeg", "data:image/jpeg;base64,aGVsbG8=", "image/jpeg"},
		{"webp", "data:image/webp;base64,aGVsbG8=", "image/webp"},
		{"upper-case media type", "data:IMAGE/PNG;base64,aGVsbG8=", "image/png"},
		{"media type parameters", "data:image/png;charset=utf-8;base64,aGVsbG8=", "image/png"},
		{"upper-case scheme and marker", "DATA:image/png;BASE64,aGVsbG8=", "image/png"},
		{"upper-case scheme, bad base64", "DATA:image/png;base64,%%%", ""},
		{"invalid base64", "data:image/png;base64,not base64", ""},
		{"empty data", "data:image/png;base64,", ""},
		{"unsupported media type", "data:image/tiff;base64,aGVsbG8=", ""},
		{"not a data URL", "https://example.com/cat.png", ""},
	} {
		req, err := openaichat.ParseRequest([]byte(`{"model":"gemini-x","messages":[{"role":"user","content":[
			{"type":"text","text":"look"},{"type":"image_url","image_url":{"url":"` + c.url + `"}}]}]}`))
		if err != nil {
			t.Fatal(err)
		}
		body, losses, err := EncodeRequestWith(req, EncodeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if c.want == "" {
			if strings.Contains(string(body), "inlineData") {
				t.Errorf("%s: body %s carries the image", c.name, body)
			}
			if len(losses) != 1 || losses[0].Kind != llm.LossDropped {
				t.Errorf("%s: losses = %+v, want one drop", c.name, losses)
			}
			continue
		}
		if !strings.Contains(string(body), `"inlineData":{`) || !strings.Contains(string(body), `"mimeType":"`+c.want+`"`) {
			t.Errorf("%s: body %s, want inlineData %s", c.name, body, c.want)
		}
		if len(losses) != 0 {
			t.Errorf("%s: losses = %+v, want none", c.name, losses)
		}
	}
}

func TestEncodeTextDocument(t *testing.T) {
	req, err := anthropicmessages.ParseRequest([]byte(`{"model":"gemini-x","max_tokens":9,"messages":[{"role":"user","content":[
		{"type":"text","text":"summarize"},
		{"type":"document","source":{"type":"text","media_type":"text/plain","data":"Line one\nLine two"},"title":"notes.txt"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	body, losses, err := EncodeRequestWith(req, EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := "[Document: notes.txt]\nLine one\nLine two\n[End of document: notes.txt]"
	if !strings.Contains(string(body), `"text":"`+strings.ReplaceAll(want, "\n", `\n`)+`"`) {
		t.Errorf("body %s, want the document's text carried", body)
	}
	if len(losses) != 1 || losses[0].Kind != llm.LossApproximated || losses[0].Path != "messages[0].content[1]" {
		t.Errorf("losses = %+v, want one approximation at messages[0].content[1]", losses)
	}
}

func transImageRequest(url string) llm.Request {
	return llm.Request{Model: "m", Items: []llm.Item{{
		Type:    llm.ItemTypeMessage,
		Role:    llm.RoleUser,
		Content: []llm.Part{{Type: llm.PartText, Text: "look"}, {Type: llm.PartImage, URL: url}},
	}}}
}

func TestEncodeSameFormatImageNotValidated(t *testing.T) {
	same := transImageRequest("data:image/tiff;base64,aGVsbG8=")
	same.Items[0].Content[1].Origin = &llm.Origin{Format: llm.FormatGeminiGenerate, Path: "messages[0].content[1]"}
	body, losses, err := EncodeRequestWith(same, EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"mimeType":"image/tiff"`) {
		t.Errorf("same-format body %s, want the client's own image written back", body)
	}
	if len(losses) != 0 {
		t.Errorf("same-format losses = %+v, want none", losses)
	}

	translated := transImageRequest("data:image/tiff;base64,aGVsbG8=")
	body, losses, err = EncodeRequestWith(translated, EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "image/tiff") || len(losses) != 1 || losses[0].Kind != llm.LossDropped {
		t.Errorf("translated body %s, losses %+v; want the image dropped", body, losses)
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
	body, losses, err := EncodeRequestWith(req, EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "Line one") || len(losses) != 1 || losses[0].Kind != llm.LossDropped {
		t.Errorf("body %s, losses %+v; want the foreign part dropped", body, losses)
	}
}

func TestGeminiFileURI(t *testing.T) {
	for _, c := range []struct {
		url  string
		want bool
	}{
		{"https://generativelanguage.googleapis.com/v1beta/files/abc-123_X", true},
		{"https://generativelanguage.googleapis.com/v1/files/abc", true},
		{"https://GENERATIVELANGUAGE.GOOGLEAPIS.COM/v1beta/files/abc", true},
		{"https://generativelanguage.googleapis.com/v1beta/files/../models/x:generateContent", false},
		{"https://generativelanguage.googleapis.com/v1beta/files/abc/def", false},
		{"https://generativelanguage.googleapis.com/v1beta/files/", false},
		{"https://generativelanguage.googleapis.com/v1beta/files/abc?x=1", false},
		{"https://generativelanguage.googleapis.com/v1beta/files/abc?", false},
		{"https://generativelanguage.googleapis.com/v1beta/files/abc#x", false},
		{"https://generativelanguage.googleapis.com/v1beta/files/abc#", false},
		{"https://user@generativelanguage.googleapis.com/v1beta/files/abc", false},
		{"https://generativelanguage.googleapis.com:443/v1beta/files/abc", false},
		{"http://generativelanguage.googleapis.com/v1beta/files/abc", false},
		{"https://generativelanguage.googleapis.com/v1alpha/files/abc", false},
		{"https://generativelanguage.googleapis.com/v1beta/files/%2e%2e", false},
		{"https://generativelanguage.googleapis.com/v1beta/files/a%2Fb", false},
		{"https://generativelanguage.googleapis.com/v1beta/files/%61bc", false},
		{"https://generativelanguage.googleapis.com/v1beta/files/a b", false},
		{"https://evil.example/v1beta/files/abc", false},
		{"gs://bucket/cat.png", false},
		{"", false},
	} {
		if got := geminiFileURI(c.url); got != c.want {
			t.Errorf("geminiFileURI(%q) = %v, want %v", c.url, got, c.want)
		}
	}
}

func chatItemStart(index int, kind string) llm.Event {
	return llm.Event{Type: llm.EventItemStart, Index: index, Item: &llm.ItemStart{Kind: kind, CallID: "c1", Name: "f"}}
}

func chatText(index int, delta string) llm.Event {
	return llm.Event{Type: llm.EventTextDelta, Index: index, Delta: delta}
}

func chatReasoning(index int, delta string) llm.Event {
	return llm.Event{Type: llm.EventReasoningDelta, Index: index, Delta: delta}
}

func chatItemEnd(index int, citations ...llm.Citation) llm.Event {
	return llm.Event{Type: llm.EventItemEnd, Index: index, Citations: citations}
}

func chatMedia(kind, mediaType, data string) llm.Event {
	return llm.Event{Type: llm.EventMedia, Media: &llm.OutputMedia{Kind: kind, MediaType: mediaType, Data: data}}
}

func cited(url string, start, end int) llm.Citation {
	return llm.Citation{URL: url, StartIndex: &start, EndIndex: &end}
}

func aggregateChat(t *testing.T, finish llm.Event, events ...llm.Event) (*Aggregator, []byte) {
	t.Helper()
	a := NewAggregator()
	a.Add(llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r", Model: "m", Format: llm.FormatOpenAIChat}})
	for _, ev := range events {
		a.Add(ev)
	}
	a.Add(finish)
	body, err := a.Response()
	if err != nil {
		t.Fatal(err)
	}
	return a, body
}

var chatStop = llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}}

func TestAggregatorKeepsMediaWhereTheUpstreamSentIt(t *testing.T) {
	png := chatMedia(llm.MediaImage, "image/png", "AQID")
	pcm := chatMedia(llm.MediaAudio, "audio/pcm;rate=24000", "BAUG")
	const image = `{"inlineData":{"mimeType":"image/png","data":"AQID"}}`
	const audio = `{"inlineData":{"mimeType":"audio/pcm;rate=24000","data":"BAUG"}}`
	for _, c := range []struct {
		name      string
		events    []llm.Event
		parts     string
		grounding string
	}{
		{
			name: "citation after the media",
			events: []llm.Event{
				chatItemStart(0, llm.ItemMessage), chatText(0, "Here is "), png, chatText(0, "your cat."),
				chatItemEnd(0, cited("https://a.example/", 8, 17)),
			},
			parts: `[{"text":"Here is "},` + image + `,{"text":"your cat."}]`,
			grounding: `{"groundingChunks":[{"web":{"uri":"https://a.example/"}}],
				"groundingSupports":[{"groundingChunkIndices":[0],"segment":{"partIndex":2,"startIndex":0,"endIndex":9,"text":"your cat."}}]}`,
		},
		{
			name: "citations on both sides, counted in bytes",
			events: []llm.Event{
				chatItemStart(0, llm.ItemMessage), chatText(0, "H\u00e9 "), png, chatText(0, "\u00e9t your cat"),
				chatItemEnd(0, cited("https://a.example/", 0, 2), cited("https://b.example/", 6, 10)),
			},
			parts: `[{"text":"H\u00e9 "},` + image + `,{"text":"\u00e9t your cat"}]`,
			grounding: `{"groundingChunks":[{"web":{"uri":"https://a.example/"}},{"web":{"uri":"https://b.example/"}}],
				"groundingSupports":[
					{"groundingChunkIndices":[0],"segment":{"startIndex":0,"endIndex":3,"text":"H\u00e9"}},
					{"groundingChunkIndices":[1],"segment":{"partIndex":2,"startIndex":4,"endIndex":8,"text":"your"}}]}`,
		},
		{
			name: "citation across the media keeps only its source",
			events: []llm.Event{
				chatItemStart(0, llm.ItemMessage), chatText(0, "Here is "), png, chatText(0, "your cat."),
				chatItemEnd(0, cited("https://cross.example/", 5, 12), llm.Citation{URL: "https://whole.example/"},
					cited("https://end.example/", 0, 8), cited("https://start.example/", 8, 12)),
			},
			parts: `[{"text":"Here is "},` + image + `,{"text":"your cat."}]`,
			grounding: `{"groundingChunks":[{"web":{"uri":"https://cross.example/"}},{"web":{"uri":"https://whole.example/"}},
					{"web":{"uri":"https://end.example/"}},{"web":{"uri":"https://start.example/"}}],
				"groundingSupports":[
					{"groundingChunkIndices":[2],"segment":{"startIndex":0,"endIndex":8,"text":"Here is "}},
					{"groundingChunkIndices":[3],"segment":{"partIndex":2,"startIndex":0,"endIndex":4,"text":"your"}}]}`,
		},
		{
			name: "two media in a row, then a third",
			events: []llm.Event{
				chatItemStart(0, llm.ItemMessage), chatText(0, "ab "), png, pcm, chatText(0, "cd "), chatText(0, "ef "), png, chatText(0, "gh"),
				chatItemEnd(0, cited("https://a.example/", 9, 11)),
			},
			parts: `[{"text":"ab "},` + image + `,` + audio + `,{"text":"cd ef "},` + image + `,{"text":"gh"}]`,
			grounding: `{"groundingChunks":[{"web":{"uri":"https://a.example/"}}],
				"groundingSupports":[{"groundingChunkIndices":[0],"segment":{"partIndex":5,"startIndex":0,"endIndex":2,"text":"gh"}}]}`,
		},
		{
			name: "reasoning stays a thought on both sides",
			events: []llm.Event{
				chatItemStart(0, llm.ItemReasoning), chatReasoning(0, "think "), pcm, chatReasoning(0, "more"), chatItemEnd(0),
			},
			parts: `[{"text":"think ","thought":true},` + audio + `,{"text":"more","thought":true}]`,
		},
		{
			name: "every open item continues after the media",
			events: []llm.Event{
				chatItemStart(0, llm.ItemReasoning), chatReasoning(0, "r1"), chatItemStart(1, llm.ItemMessage), chatText(1, "t1"),
				png, chatReasoning(0, "r2"), chatText(1, "t2"), chatItemEnd(0), chatItemEnd(1),
			},
			parts: `[{"text":"r1","thought":true},{"text":"t1"},` + image + `,{"text":"r2","thought":true},{"text":"t2"}]`,
		},
		{
			name: "media before the first text leaves no empty part",
			events: []llm.Event{
				chatItemStart(0, llm.ItemMessage), png, chatText(0, "after"), chatItemEnd(0, cited("https://a.example/", 0, 5)),
			},
			parts: `[` + image + `,{"text":"after"}]`,
			grounding: `{"groundingChunks":[{"web":{"uri":"https://a.example/"}}],
				"groundingSupports":[{"groundingChunkIndices":[0],"segment":{"partIndex":1,"startIndex":0,"endIndex":5,"text":"after"}}]}`,
		},
		{
			name: "no text after the media adds no part",
			events: []llm.Event{
				chatItemStart(0, llm.ItemMessage), chatText(0, "before"), png, chatText(0, ""), chatItemEnd(0),
			},
			parts: `[{"text":"before"},` + image + `]`,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, body := aggregateChat(t, chatStop, c.events...)
			var got struct {
				Candidates []struct {
					Content struct {
						Parts json.RawMessage `json:"parts"`
					} `json:"content"`
					GroundingMetadata json.RawMessage `json:"groundingMetadata"`
				} `json:"candidates"`
			}
			if err := json.Unmarshal(body, &got); err != nil || len(got.Candidates) != 1 {
				t.Fatalf("response: %v: %s", err, body)
			}
			sameJSON(t, "parts", got.Candidates[0].Content.Parts, c.parts)
			if c.grounding != "" {
				sameJSON(t, "groundingMetadata", got.Candidates[0].GroundingMetadata, c.grounding)
			} else if got.Candidates[0].GroundingMetadata != nil {
				t.Errorf("groundingMetadata = %s, want none", got.Candidates[0].GroundingMetadata)
			}
		})
	}
}

func TestAggregatorMetersThePartThatContinuesAfterMedia(t *testing.T) {
	png := chatMedia(llm.MediaImage, "image/png", "AQID")
	end := chatItemEnd(0, cited("https://a.example/", 0, 7))
	split, _ := aggregateChat(t, chatStop, chatItemStart(0, llm.ItemMessage), chatText(0, "before "), png, chatText(0, "after"), end)
	whole, _ := aggregateChat(t, chatStop, chatItemStart(0, llm.ItemMessage), chatText(0, "before "), chatText(0, "after"), png, end)
	if got := split.Size() - whole.Size(); got != partOverhead {
		t.Errorf("the split reply meters %d bytes more than the whole one, want %d", got, partOverhead)
	}
}

func TestAggregatorWithoutMediaWritesTheSameReply(t *testing.T) {
	_, body := aggregateChat(t,
		llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}, Sources: []llm.Source{{URL: "https://d.example/"}},
			CodeExecutions: []llm.CodeExecution{{Code: "print(1)", Output: "1"}}},
		chatItemStart(0, llm.ItemReasoning), chatReasoning(0, "think "), chatReasoning(0, "more"), chatItemEnd(0),
		chatItemStart(1, llm.ItemMessage), chatText(1, "H\u00e9 "), chatItemStart(2, llm.ItemToolCall),
		llm.Event{Type: llm.EventToolInputDelta, Index: 2, Delta: "{}"}, chatText(1, "there"),
		chatItemEnd(1, llm.Citation{URL: "https://a.example/", Title: "T", StartIndex: new(3), EndIndex: new(8)}, llm.Citation{URL: "https://b.example/"}),
		chatItemEnd(2),
		chatItemStart(3, llm.ItemMessage), chatItemEnd(3),
		chatItemStart(4, llm.ItemMessage), chatText(4, "bye"),
		chatItemEnd(4, llm.Citation{URL: "https://c.example/", Title: "T", StartIndex: new(0), EndIndex: new(3)}),
	)
	const want = `{"candidates":[{"content":{"parts":[{"text":"think more","thought":true},{"text":"Hé there"},{"functionCall":{"args":{},"id":"c1","name":"f"}},{"text":""},{"text":"bye"},{"executableCode":{"code":"print(1)","language":"PYTHON"}},{"codeExecutionResult":{"outcome":"OUTCOME_OK","output":"1"}}],"role":"model"},"finishReason":"STOP","groundingMetadata":{"groundingChunks":[{"web":{"title":"T","uri":"https://a.example/"}},{"web":{"uri":"https://b.example/"}},{"web":{"title":"T","uri":"https://c.example/"}},{"web":{"uri":"https://d.example/"}}],"groundingSupports":[{"groundingChunkIndices":[0],"segment":{"endIndex":9,"partIndex":1,"startIndex":4,"text":"there"}},{"groundingChunkIndices":[2],"segment":{"endIndex":3,"partIndex":4,"startIndex":0,"text":"bye"}}]},"index":0}],"modelVersion":"m","responseId":"r"}`
	if string(body) != want {
		t.Errorf("reply changed:\ngot:  %s\nwant: %s", body, want)
	}
}
