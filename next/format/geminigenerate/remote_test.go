package geminigenerate

import (
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
)

func TestRemoteURLsReachGemini(t *testing.T) {
	chat := func(part string) llm.Request {
		req, err := openaichat.ParseRequest([]byte(`{"model":"gemini-x","messages":[{"role":"user","content":[{"type":"text","text":"look"},` + part + `]}]}`))
		if err != nil {
			t.Fatal(err)
		}
		return req
	}
	responses := func(part string) llm.Request {
		req, err := openairesponses.ParseRequest([]byte(`{"model":"gemini-x","input":[{"role":"user","content":[{"type":"input_text","text":"look"},` + part + `]}]}`))
		if err != nil {
			t.Fatal(err)
		}
		return req
	}
	messages, err := anthropicmessages.ParseRequest([]byte(`{"model":"gemini-x","max_tokens":9,"messages":[{"role":"user","content":[{"type":"text","text":"look"},{"type":"document","source":{"type":"url","url":"https://example.com/report.pdf?sig=abc"}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		req  llm.Request
		want string
	}{
		{"Chat image_url", chat(`{"type":"image_url","image_url":{"url":"https://example.com/cat.PNG"}}`), `{"fileData":{"fileUri":"https://example.com/cat.PNG","mimeType":"image/png"}}`},
		{"Chat file by URL, type from the file name", chat(`{"type":"file","file":{"file_data":"https://example.com/download?id=7","filename":"report.pdf"}}`), `{"fileData":{"fileUri":"https://example.com/download?id=7","mimeType":"application/pdf"}}`},
		{"Responses input_image", responses(`{"type":"input_image","image_url":"https://example.com/a/photo.jpg?X-Amz-Signature=abc"}`), `{"fileData":{"fileUri":"https://example.com/a/photo.jpg?X-Amz-Signature=abc","mimeType":"image/jpeg"}}`},
		{"Responses input_file", responses(`{"type":"input_file","file_url":"https://example.com/report.pdf"}`), `{"fileData":{"fileUri":"https://example.com/report.pdf","mimeType":"application/pdf"}}`},
		{"Chat video_url", chat(`{"type":"video_url","video_url":{"url":"https://example.com/clip.MP4?sig=1"}}`), `{"fileData":{"fileUri":"https://example.com/clip.MP4?sig=1","mimeType":"video/mp4"}}`},
		{"Responses input_video", responses(`{"type":"input_video","video_url":"https://example.com/clip.webm"}`), `{"fileData":{"fileUri":"https://example.com/clip.webm","mimeType":"video/webm"}}`},
		{"YouTube watch URL", chat(`{"type":"video_url","video_url":{"url":"https://www.youtube.com/watch?v=abc123"}}`), `{"fileData":{"fileUri":"https://www.youtube.com/watch?v=abc123","mimeType":"video/mp4"}}`},
		{"YouTube short URL", responses(`{"type":"input_video","video_url":"https://youtu.be/abc123"}`), `{"fileData":{"fileUri":"https://youtu.be/abc123","mimeType":"video/mp4"}}`},
		{"Messages document by URL", messages, `{"fileData":{"fileUri":"https://example.com/report.pdf?sig=abc","mimeType":"application/pdf"}}`},
	} {
		body, losses, err := EncodeRequestWith(c.req, EncodeOptions{RemoteURLs: true})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if len(losses) != 0 || !strings.Contains(string(body), c.want) {
			t.Errorf("%s: body %s, losses %+v; want %s and no loss", c.name, body, losses, c.want)
		}
		_, losses, err = EncodeRequestWith(c.req, EncodeOptions{})
		if err != nil || len(losses) != 1 || losses[0].Kind != llm.LossDropped {
			t.Errorf("%s without RemoteURLs: losses %+v, err %v; want the part dropped", c.name, losses, err)
		}
	}
}

func TestRemoteURLsRefusedWhenGeminiCannotTakeThem(t *testing.T) {
	for _, c := range []struct{ name, url, detail string }{
		{"no type to tell", "https://example.com/render?id=7", "media type"},
		{"plain http", "http://example.com/cat.png", "Files API URI"},
		{"credentials in the URL", "https://user:pass@example.com/cat.png", "https URL"},
		{"Cloud Storage", "gs://bucket/cat.png", "Cloud Storage"},
		{"a media type Gemini does not list", "https://example.com/cat.tiff", "media type"},
	} {
		req, err := openaichat.ParseRequest([]byte(`{"model":"gemini-x","messages":[{"role":"user","content":[{"type":"text","text":"look"},{"type":"image_url","image_url":{"url":"` + c.url + `"}}]}]}`))
		if err != nil {
			t.Fatal(err)
		}
		body, losses, err := EncodeRequestWith(req, EncodeOptions{RemoteURLs: true})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if strings.Contains(string(body), "example.com") || strings.Contains(string(body), "bucket") {
			t.Errorf("%s: the URL reached Gemini: %s", c.name, body)
		}
		if len(losses) != 1 || losses[0].Kind != llm.LossDropped || !strings.Contains(losses[0].Detail, c.detail) {
			t.Errorf("%s: losses %+v, want the image dropped with a reason naming %q", c.name, losses, c.detail)
		}
		if strings.Contains(losses[0].Detail, "pass") {
			t.Errorf("%s: the loss repeats the URL's credentials: %q", c.name, losses[0].Detail)
		}
	}
}

func TestVideoURLsRefusedWhenGeminiCannotTakeThem(t *testing.T) {
	for _, c := range []struct{ name, url, detail string }{
		{"no type to tell", "https://example.com/stream?id=7", "media type"},
		{"plain http", "http://example.com/clip.mp4", "Files API URI"},
		{"credentials in the URL", "https://user:pass@example.com/clip.mp4", "https URL"},
		{"Cloud Storage", "gs://bucket/clip.mp4", "Cloud Storage"},
		{"a type Gemini does not list", "https://example.com/clip.mkv", "media type"},
		{"a look-alike of YouTube", "https://youtube.com.example.net/watch?v=1", "media type"},
	} {
		req, err := openaichat.ParseRequest([]byte(`{"model":"gemini-x","messages":[{"role":"user","content":[{"type":"text","text":"watch"},{"type":"video_url","video_url":{"url":"` + c.url + `"}}]}]}`))
		if err != nil {
			t.Fatal(err)
		}
		body, losses, err := EncodeRequestWith(req, EncodeOptions{RemoteURLs: true})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if strings.Contains(string(body), "example") || strings.Contains(string(body), "bucket") {
			t.Errorf("%s: the URL reached Gemini: %s", c.name, body)
		}
		if len(losses) != 1 || losses[0].Kind != llm.LossDropped || !strings.Contains(losses[0].Detail, c.detail) || strings.Contains(losses[0].Detail, "pass") {
			t.Errorf("%s: losses %+v, want the video dropped with a reason naming %q", c.name, losses, c.detail)
		}
	}
}

func TestInlineVideoStaysDropped(t *testing.T) {
	req, err := openaichat.ParseRequest([]byte(`{"model":"gemini-x","messages":[{"role":"user","content":[{"type":"text","text":"watch"},{"type":"video_url","video_url":{"url":"data:video/mp4;base64,AAAA"}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	body, losses, err := EncodeRequestWith(req, EncodeOptions{RemoteURLs: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "AAAA") || len(losses) != 1 || losses[0].Kind != llm.LossDropped {
		t.Errorf("body %s, losses %+v; want the inline video dropped as before", body, losses)
	}
}
