package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/xai/xaitest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestImagesGenerations(t *testing.T) {
	r := newMediaRig(t)
	const body = `{"model":"grok-imagine-image","prompt":"a cat","size":"1792x1024","response_format":"b64_json","n":2,"quality":"low","user":"someone"}`
	for _, kind := range []string{protocol.CredentialAPIKey, protocol.CredentialOAuth} {
		t.Run(kind, func(t *testing.T) {
			res := r.call(kind, llm.FormatOpenAIImagesGenerations, "grok-imagine-image", false, body)
			if res.err != nil {
				t.Fatalf("error: %+v", res.err)
			}
			if res.contentType != "application/json" {
				t.Errorf("content type = %q", res.contentType)
			}
			sameJSON(t, "reply", []byte(res.body), `{"created":1700000000,"data":[{"b64_json":"`+xaitest.ImageB64+`"}],"usage":{"input_tokens":12,"output_tokens":1290,"total_tokens":1302,"cost_in_usd_ticks":200000000}}`)
			if res.usage == nil || *res.usage.InputTokens != 12 || *res.usage.OutputTokens != 1290 {
				t.Errorf("usage = %+v", res.usage)
			}
			req := r.lastRequest()
			if req.Method != http.MethodPost || req.Path != "/v1/images/generations" {
				t.Errorf("upstream request = %s %s", req.Method, req.Path)
			}
			sameJSON(t, "upstream body", req.Body, `{"model":"grok-imagine-image","prompt":"a cat","response_format":"b64_json","aspect_ratio":"16:9","resolution":"1k","quality":"low","n":2}`)
			if req.Header.Get("Content-Type") != "application/json" || req.Header.Get("Accept") != "application/json" {
				t.Errorf("headers = %v", req.Header)
			}
			cli := req.Header.Get("X-XAI-Token-Auth") != ""
			if cli != (kind == protocol.CredentialOAuth) {
				t.Errorf("CLI identity sent = %v for %s: %v", cli, kind, req.Header)
			}
			if cli && req.Header.Get("x-grok-client-identifier") != "grok-shell" {
				t.Errorf("CLI headers = %v", req.Header)
			}
			if !cli && req.Header.Get("User-Agent") != "pluxy-xai/"+version {
				t.Errorf("user agent = %q", req.Header.Get("User-Agent"))
			}
		})
	}
}

func TestImagesURLFormatAndDefaults(t *testing.T) {
	r := newMediaRig(t)
	res := r.call(protocol.CredentialAPIKey, llm.FormatOpenAIImagesGenerations, "grok-imagine-image", false, `{"prompt":"a dog","response_format":"url"}`)
	if res.err != nil {
		t.Fatalf("error: %+v", res.err)
	}
	sameJSON(t, "upstream body", r.lastRequest().Body, `{"model":"grok-imagine-image","prompt":"a dog","response_format":"url","aspect_ratio":"1:1","resolution":"1k"}`)
	sameJSON(t, "reply", []byte(res.body), `{"created":1700000000,"data":[{"url":"https://imgen.example/xaitest.png"}],"usage":{"input_tokens":12,"output_tokens":1290,"total_tokens":1302,"cost_in_usd_ticks":200000000}}`)

	res = r.call(protocol.CredentialAPIKey, llm.FormatOpenAIImagesGenerations, "grok-imagine-image", false, `{"prompt":"a dog"}`)
	if res.err != nil {
		t.Fatalf("error: %+v", res.err)
	}
	sameJSON(t, "default response format", r.lastRequest().Body, `{"model":"grok-imagine-image","prompt":"a dog","response_format":"b64_json","aspect_ratio":"1:1","resolution":"1k"}`)
}

func TestImagesURLFromBase64Reply(t *testing.T) {
	r := newMediaRig(t)
	r.srv.Media = func(w http.ResponseWriter, _ *http.Request, _ xaitest.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"b64_json":"QUJD","mime_type":"image/jpeg","revised_prompt":"a better dog"}]}`))
	}
	res := r.call(protocol.CredentialAPIKey, llm.FormatOpenAIImagesGenerations, "grok-imagine-image", false, `{"prompt":"a dog","response_format":"url"}`)
	if res.err != nil {
		t.Fatalf("error: %+v", res.err)
	}
	var reply struct {
		Created int64 `json:"created"`
		Data    []struct {
			URL           string `json:"url"`
			RevisedPrompt string `json:"revised_prompt"`
		} `json:"data"`
		Usage json.RawMessage `json:"usage"`
	}
	if err := json.Unmarshal([]byte(res.body), &reply); err != nil || len(reply.Data) != 1 {
		t.Fatalf("reply %s: %v", res.body, err)
	}
	if reply.Data[0].URL != "data:image/jpeg;base64,QUJD" || reply.Data[0].RevisedPrompt != "a better dog" || reply.Created <= 0 || reply.Usage != nil {
		t.Errorf("reply = %s", res.body)
	}
	if res.usage != nil {
		t.Errorf("usage = %+v, want none", res.usage)
	}
}

func TestImagesEdits(t *testing.T) {
	r := newMediaRig(t)
	const one = `{"model":"grok-imagine-image","prompt":"make it night","images":[{"image_url":"data:image/png;base64,AAAA"}],"size":"1024x1536","n":1}`
	res := r.call(protocol.CredentialAPIKey, llm.FormatOpenAIImagesEdits, "grok-imagine-image", false, one)
	if res.err != nil {
		t.Fatalf("error: %+v", res.err)
	}
	req := r.lastRequest()
	if req.Path != "/v1/images/edits" {
		t.Errorf("path = %s", req.Path)
	}
	sameJSON(t, "one image", req.Body, `{"model":"grok-imagine-image","prompt":"make it night","response_format":"b64_json","aspect_ratio":"2:3","n":1,"image":{"type":"image_url","url":"data:image/png;base64,AAAA"}}`)

	const many = `{"model":"grok-imagine-image","prompt":"blend","images":[{"image_url":"data:image/png;base64,AAAA"},{"image_url":"https://example.com/b.png"}]}`
	if res := r.call(protocol.CredentialAPIKey, llm.FormatOpenAIImagesEdits, "grok-imagine-image", false, many); res.err != nil {
		t.Fatalf("error: %+v", res.err)
	}
	sameJSON(t, "two images", r.lastRequest().Body, `{"model":"grok-imagine-image","prompt":"blend","response_format":"b64_json","images":[{"type":"image_url","url":"data:image/png;base64,AAAA"},{"type":"image_url","url":"https://example.com/b.png"}]}`)

	const nested = `{"model":"grok-imagine-image","prompt":"p","image":{"image_url":{"url":"https://example.com/c.png"}}}`
	if res := r.call(protocol.CredentialAPIKey, llm.FormatOpenAIImagesEdits, "grok-imagine-image", false, nested); res.err != nil {
		t.Fatalf("error: %+v", res.err)
	}
	sameJSON(t, "nested image_url", r.lastRequest().Body, `{"model":"grok-imagine-image","prompt":"p","response_format":"b64_json","image":{"type":"image_url","url":"https://example.com/c.png"}}`)
}

func TestImagesStream(t *testing.T) {
	r := newMediaRig(t)
	for _, tc := range []struct{ format, event, body string }{
		{llm.FormatOpenAIImagesGenerations, "image_generation.completed", `{"prompt":"a cat","stream":true}`},
		{llm.FormatOpenAIImagesEdits, "image_edit.completed", `{"prompt":"a cat","stream":true,"images":[{"image_url":"data:image/png;base64,AAAA"}]}`},
	} {
		t.Run(tc.event, func(t *testing.T) {
			res := r.call(protocol.CredentialAPIKey, tc.format, "grok-imagine-image", true, tc.body)
			if res.err != nil {
				t.Fatalf("error: %+v", res.err)
			}
			if res.contentType != "text/event-stream" {
				t.Errorf("content type = %q", res.contentType)
			}
			head, data, ok := strings.Cut(res.body, "\ndata: ")
			if head != "event: "+tc.event || !ok || !strings.HasSuffix(data, "\n\n") {
				t.Fatalf("stream = %q", res.body)
			}
			sameJSON(t, "event data", []byte(strings.TrimSuffix(data, "\n\n")), `{"type":"`+tc.event+`","b64_json":"`+xaitest.ImageB64+`","usage":{"input_tokens":12,"output_tokens":1290,"total_tokens":1302,"cost_in_usd_ticks":200000000}}`)
			if res.usage == nil || *res.usage.OutputTokens != 1290 {
				t.Errorf("usage = %+v", res.usage)
			}
			if strings.Contains(string(r.lastRequest().Body), "stream") {
				t.Errorf("the upstream was asked to stream: %s", r.lastRequest().Body)
			}
		})
	}
}

func TestImagesRequestErrors(t *testing.T) {
	r := newMediaRig(t)
	for _, tc := range []struct{ name, format, body string }{
		{"no prompt", llm.FormatOpenAIImagesGenerations, `{"prompt":"  "}`},
		{"no image", llm.FormatOpenAIImagesEdits, `{"prompt":"p"}`},
		{"file id only", llm.FormatOpenAIImagesEdits, `{"prompt":"p","images":[{"file_id":"file_1"}]}`},
		{"not an object", llm.FormatOpenAIImagesGenerations, `[1]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantError(t, r.call(protocol.CredentialAPIKey, tc.format, "grok-imagine-image", false, tc.body), llm.CodeInvalidRequest, llm.ScopeRequest, false)
		})
	}
	if n := len(r.srv.Requests()); n != 0 {
		t.Errorf("the upstream got %d requests for refused ones", n)
	}
}

func TestImagesNoOutput(t *testing.T) {
	r := newMediaRig(t)
	for name, reply := range map[string]string{"empty data": `{"data":[]}`, "items without an image": `{"data":[{"revised_prompt":"x"}]}`} {
		t.Run(name, func(t *testing.T) {
			r.srv.Media = func(w http.ResponseWriter, _ *http.Request, _ xaitest.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(reply))
			}
			res := r.call(protocol.CredentialAPIKey, llm.FormatOpenAIImagesGenerations, "grok-imagine-image", false, `{"prompt":"p"}`)
			wantError(t, res, llm.CodeUpstream, llm.ScopeEndpoint, false)
			if res.err.Status != http.StatusBadGateway || res.err.Message != "upstream did not return image output" {
				t.Errorf("error = %+v", res.err)
			}
		})
	}
	r.srv.Media = func(w http.ResponseWriter, _ *http.Request, _ xaitest.Request) { _, _ = w.Write([]byte(`not json`)) }
	wantError(t, r.call(protocol.CredentialAPIKey, llm.FormatOpenAIImagesGenerations, "grok-imagine-image", false, `{"prompt":"p"}`), llm.CodeUpstream, llm.ScopeEndpoint, false)
}

func TestImagesUpstreamErrors(t *testing.T) {
	for _, tc := range []struct {
		name        string
		kind        string
		status      int
		reply       string
		code, scope string
		retry       bool
	}{
		{"bad key", protocol.CredentialAPIKey, 401, `{"code":"x","error":"Incorrect API key provided."}`, llm.CodeAuth, llm.ScopeCredential, true},
		{"spending limit", protocol.CredentialAPIKey, 403, `{"code":"The caller does not have permission","error":"You have run out of credits. [WKE=personal-team-blocked:spending-limit]"}`, llm.CodePermission, llm.ScopeCredential, true},
		{"sign-in without the endpoint", protocol.CredentialOAuth, 404, `<html>404 Not Found</html>`, llm.CodeNotFound, llm.ScopeRequest, false},
		{"model missing", protocol.CredentialAPIKey, 404, `{"error":"The model grok-imagine-image does not exist"}`, llm.CodeNotFound, llm.ScopeModel, true},
		{"rate limit", protocol.CredentialOAuth, 429, `{"error":"slow down"}`, llm.CodeRateLimit, llm.ScopeModel, true},
		{"bad request", protocol.CredentialAPIKey, 400, `{"error":"aspect_ratio is invalid"}`, llm.CodeInvalidRequest, llm.ScopeRequest, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newMediaRig(t)
			r.srv.Media = func(w http.ResponseWriter, _ *http.Request, _ xaitest.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.reply))
			}
			wantError(t, r.call(tc.kind, llm.FormatOpenAIImagesGenerations, "grok-imagine-image", false, `{"prompt":"p"}`), tc.code, tc.scope, tc.retry)
		})
	}
}

func TestImageSizes(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		edit       bool
		ratio, res string
	}{
		{"1024x1024", `{"prompt":"p","size":"1024x1024"}`, false, "1:1", "1k"},
		{"2048x2048", `{"prompt":"p","size":"2048x2048"}`, false, "1:1", "2k"},
		{"1792x1024", `{"prompt":"p","size":"1792x1024"}`, false, "16:9", "1k"},
		{"1024x1792", `{"prompt":"p","size":"1024x1792"}`, false, "9:16", "1k"},
		{"1536x1024", `{"prompt":"p","size":"1536x1024"}`, false, "3:2", "1k"},
		{"1024x1536", `{"prompt":"p","size":"1024x1536"}`, false, "2:3", "1k"},
		{"uppercase", `{"prompt":"p","size":"1792X1024"}`, false, "16:9", "1k"},
		{"size as a ratio", `{"prompt":"p","size":"9:20"}`, false, "9:20", "1k"},
		{"other size, nearest ratio", `{"prompt":"p","size":"1920x1080"}`, false, "16:9", "1k"},
		{"exactly 5:2", `{"prompt":"p","size":"2000x800"}`, false, "5:2", "1k"},
		{"exactly 21:9", `{"prompt":"p","size":"2520x1080"}`, false, "21:9", "1k"},
		{"exactly 2:1", `{"prompt":"p","size":"2000x1000"}`, false, "2:1", "1k"},
		{"exactly 1:2", `{"prompt":"p","size":"1000x2000"}`, false, "1:2", "1k"},
		{"exactly 19.5:9", `{"prompt":"p","size":"1950x900"}`, false, "19.5:9", "1k"},
		{"exactly 9:19.5", `{"prompt":"p","size":"900x1950"}`, false, "9:19.5", "1k"},
		{"small square", `{"prompt":"p","size":"512x512"}`, false, "1:1", "1k"},
		{"auto", `{"prompt":"p","size":"auto"}`, false, "1:1", "1k"},
		{"explicit ratio", `{"prompt":"p","aspect_ratio":"21:9"}`, false, "21:9", "1k"},
		{"named ratio", `{"prompt":"p","aspect_ratio":"landscape"}`, false, "16:9", "1k"},
		{"unknown ratio", `{"prompt":"p","aspect_ratio":"7:3"}`, false, "1:1", "1k"},
		{"size wins over ratio", `{"prompt":"p","aspect_ratio":"4:3","size":"1024x1792"}`, false, "9:16", "1k"},
		{"explicit resolution", `{"prompt":"p","resolution":"2K"}`, false, "1:1", "2k"},
		{"edit without size", `{"prompt":"p","image":"https://example.com/a.png"}`, true, "", ""},
		{"edit with 2048", `{"prompt":"p","image":"https://example.com/a.png","size":"2048x2048"}`, true, "1:1", "2k"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := buildImageRequest(llm.Request{Model: "m", Native: &llm.Native{Body: json.RawMessage(tc.body)}}, tc.edit)
			if err != nil {
				t.Fatal(err)
			}
			if got.AspectRatio != tc.ratio || got.Resolution != tc.res {
				t.Errorf("aspect_ratio %q resolution %q, want %q %q", got.AspectRatio, got.Resolution, tc.ratio, tc.res)
			}
		})
	}
}
