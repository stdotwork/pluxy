package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/antigravity/agtest"
	"github.com/stdotwork/pluxy/next/llm"
)

var editPNG = base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89"))

func TestAntigravityImagesEditSendsTheImagesBeforeThePrompt(t *testing.T) {
	ext, srv, acct := imageTestExtension(t)

	body := `{"model":"gemini-3.1-flash-image","prompt":"make the sky purple","size":"1024x1024","images":[` +
		`{"image_url":"data:image/png;base64,` + editPNG + `"},` +
		`{"image_url":"data:application/octet-stream;base64,` + editPNG + `"}],"quality":"auto","response_format":"b64_json"}`
	events := imageEvents(t, ext, acct, "gemini-3.1-flash-image", llm.FormatOpenAIImagesEdits, body)
	reply := decodeImagesReplyAs(t, events, llm.FormatOpenAIImagesEdits)
	if len(reply.Data) != 1 || reply.Data[0].B64JSON != agtest.ImageData {
		t.Fatalf("reply = %+v, want b64_json %q", reply, agtest.ImageData)
	}

	requests := srv.Requests()
	if len(requests) != 1 || requests[0].Path != "/v1internal:generateContent" {
		t.Fatalf("upstream requests = %+v, want one generateContent", requests)
	}
	var env struct {
		RequestType string `json:"requestType"`
		Request     struct {
			Contents []struct {
				Role  string `json:"role"`
				Parts []struct {
					Text       string `json:"text"`
					InlineData *struct {
						MIMEType string `json:"mimeType"`
						Data     string `json:"data"`
					} `json:"inlineData"`
				} `json:"parts"`
			} `json:"contents"`
			GenerationConfig struct {
				ImageConfig struct {
					AspectRatio string `json:"aspectRatio"`
				} `json:"imageConfig"`
			} `json:"generationConfig"`
		} `json:"request"`
	}
	if err := json.Unmarshal(requests[0].Body, &env); err != nil {
		t.Fatal(err)
	}
	if env.RequestType != "image_gen" {
		t.Errorf("requestType = %q, want image_gen", env.RequestType)
	}
	if len(env.Request.Contents) != 1 || env.Request.Contents[0].Role != "user" {
		t.Fatalf("contents = %+v, want one user turn", env.Request.Contents)
	}
	parts := env.Request.Contents[0].Parts
	if len(parts) != 3 {
		t.Fatalf("parts = %+v, want two images and the prompt", parts)
	}
	for i, part := range parts[:2] {
		if part.InlineData == nil || part.InlineData.MIMEType != "image/png" || part.InlineData.Data != editPNG || part.Text != "" {
			t.Errorf("parts[%d] = %+v, want the PNG inline", i, part)
		}
	}
	if parts[2].Text != "make the sky purple" || parts[2].InlineData != nil {
		t.Errorf("last part = %+v, want the prompt", parts[2])
	}
	if strings.Contains(string(requests[0].Body), `"text":""`) {
		t.Errorf("an image part carries an empty text: %s", requests[0].Body)
	}
	if env.Request.GenerationConfig.ImageConfig.AspectRatio != "1:1" {
		t.Errorf("aspectRatio = %q, want 1:1", env.Request.GenerationConfig.ImageConfig.AspectRatio)
	}
}

func TestAntigravityImagesEditWithoutASizeKeepsTheImagesShape(t *testing.T) {
	ext, srv, acct := imageTestExtension(t)

	body := `{"model":"gemini-3.1-flash-image","prompt":"make it night","size":"auto","images":[{"image_url":"data:image/png;base64,` + editPNG + `"}]}`
	decodeImagesReplyAs(t, imageEvents(t, ext, acct, "gemini-3.1-flash-image", llm.FormatOpenAIImagesEdits, body), llm.FormatOpenAIImagesEdits)
	requests := srv.Requests()
	if len(requests) != 1 {
		t.Fatalf("upstream got %d requests, want 1", len(requests))
	}
	if strings.Contains(string(requests[0].Body), "imageConfig") || strings.Contains(string(requests[0].Body), "aspectRatio") {
		t.Errorf("an edit with size auto names an aspect ratio: %s", requests[0].Body)
	}
}

func TestAntigravityImagesEditRefusals(t *testing.T) {
	ext, srv, acct := imageTestExtension(t)
	srv.Generate = func(w http.ResponseWriter, r *http.Request, req agtest.Request) {
		t.Errorf("refused call reached upstream: %s", req.Path)
		http.Error(w, "unexpected", http.StatusInternalServerError)
	}
	image := `{"image_url":"data:image/png;base64,` + editPNG + `"}`
	edit := func(extra string) string {
		return `{"model":"gemini-3.1-flash-image","prompt":"make it night"` + extra + `}`
	}

	for _, tc := range []struct {
		name      string
		body      string
		code      string
		retryable bool
		says      string
	}{
		{"no images", edit(`,"images":[]`), llm.CodeInvalidRequest, false, "images is required"},
		{"mask", edit(`,"images":[` + image + `],"mask":{"image_url":"data:image/png;base64,` + editPNG + `"}`), llm.CodeInvalidRequest, false, "describe the change in prompt"},
		{"file id", edit(`,"images":[{"file_id":"file-abc"}]`), llm.CodeInvalidRequest, false, "file_id"},
		{"web URL", edit(`,"images":[{"image_url":"https://example.com/cat.png"}]`), llm.CodeInvalidRequest, false, "images[0]"},
		{"high quality", edit(`,"images":[` + image + `],"quality":"high"`), llm.CodeUnsupported, true, "quality"},
		{"url reply", edit(`,"images":[` + image + `],"response_format":"url"`), llm.CodeUnsupported, true, "response_format"},
		{"transparent background", edit(`,"images":[` + image + `],"background":"transparent"`), llm.CodeUnsupported, true, "background"},
		{"high fidelity", edit(`,"images":[` + image + `],"input_fidelity":"high"`), llm.CodeUnsupported, true, "input_fidelity"},
		{"jpeg output", edit(`,"images":[` + image + `],"output_format":"jpeg"`), llm.CodeUnsupported, true, "output_format"},
		{"low moderation", edit(`,"images":[` + image + `],"moderation":"low"`), llm.CodeUnsupported, true, "moderation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := imageEvents(t, ext, acct, "gemini-3.1-flash-image", llm.FormatOpenAIImagesEdits, tc.body)
			if len(events) != 1 || events[0].Type != llm.EventError || events[0].Error == nil {
				t.Fatalf("events = %+v, want one error", events)
			}
			e := events[0].Error
			if e.Code != tc.code || e.Status != http.StatusBadRequest || e.Retryable != tc.retryable || !strings.Contains(e.Message, tc.says) {
				t.Errorf("error = %+v, want code=%s status=400 retryable=%v naming %q", e, tc.code, tc.retryable, tc.says)
			}
		})
	}
	if requests := srv.Requests(); len(requests) != 0 {
		t.Fatalf("refused calls reached upstream: %d", len(requests))
	}
}

func TestAntigravityImagesEditOverTheInlineLimitIsNotSent(t *testing.T) {
	ext, srv, acct := imageTestExtension(t)

	big := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, maxInlineEditBytes*3/4)...)
	body := `{"model":"gemini-3.1-flash-image","prompt":"make it night","images":[{"image_url":"data:image/png;base64,` + base64.StdEncoding.EncodeToString(big) + `"}]}`
	events := imageEvents(t, ext, acct, "gemini-3.1-flash-image", llm.FormatOpenAIImagesEdits, body)
	if len(events) != 1 || events[0].Error == nil || events[0].Error.Code != llm.CodeUnsupported || !events[0].Error.Retryable || !strings.Contains(events[0].Error.Message, "20 MB") {
		t.Fatalf("events = %+v, want one retryable unsupported error", events)
	}
	if requests := srv.Requests(); len(requests) != 0 {
		t.Fatalf("an edit over the limit reached upstream: %d requests", len(requests))
	}
}
