package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/conformance"
	"github.com/stdotwork/pluxy/next/extensions/antigravity/agtest"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func imageTestExtension(t *testing.T) (*host.Extension, *agtest.Server, protocol.Account) {
	t.Helper()
	srv := agtest.New(t)
	ext, err := host.Start(conformance.BuildExtension(t, "pluxy-extension.json", "."), host.Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	access, refresh := srv.Grant()
	acct := protocol.Account{
		ID:         "antigravity-image",
		Settings:   srv.Settings(),
		Credential: signedIn(access, refresh),
	}
	return ext, srv, acct
}

func imageEvents(t *testing.T, ext *host.Extension, acct protocol.Account, model, format, body string) []llm.Event {
	t.Helper()
	req := llm.Request{Model: model, Native: &llm.Native{Format: format, Body: json.RawMessage(body)}}
	s := ext.Endpoint(context.Background(), acct, req)
	defer s.Close()
	var events []llm.Event
	for {
		ev := s.Next()
		events = append(events, ev)
		if ev.Terminal() {
			return events
		}
	}
}

func decodeImagesReply(t *testing.T, events []llm.Event) struct {
	Created int64 `json:"created"`
	Data    []struct {
		B64JSON string `json:"b64_json"`
	} `json:"data"`
} {
	t.Helper()
	return decodeImagesReplyAs(t, events, llm.FormatOpenAIImagesGenerations)
}

func decodeImagesReplyAs(t *testing.T, events []llm.Event, format string) struct {
	Created int64 `json:"created"`
	Data    []struct {
		B64JSON string `json:"b64_json"`
	} `json:"data"`
} {
	t.Helper()
	if len(events) < 3 || events[0].Type != llm.EventResponseStart || events[len(events)-1].Type != llm.EventFinish {
		t.Fatalf("events = %+v, want response.start, body and finish", events)
	}
	if events[0].Response == nil || events[0].Response.Format != format {
		t.Fatalf("response.start = %+v", events[0].Response)
	}
	var start llm.EndpointReply
	if err := json.Unmarshal(events[0].Response.Raw, &start); err != nil || start.ContentType != "application/json" {
		t.Fatalf("endpoint reply = %+v, err %v", start, err)
	}
	var body string
	for _, ev := range events[1 : len(events)-1] {
		if ev.Type != llm.EventNative {
			t.Fatalf("event = %+v, want a native body piece", ev)
		}
		var part string
		if err := json.Unmarshal(ev.Raw, &part); err != nil {
			t.Fatal(err)
		}
		body += part
	}
	var reply struct {
		Created int64 `json:"created"`
		Data    []struct {
			B64JSON string `json:"b64_json"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(body), &reply); err != nil {
		t.Fatalf("reply %q is not JSON: %v", body, err)
	}
	return reply
}

func TestAntigravityImagesGeneration(t *testing.T) {
	ext, srv, acct := imageTestExtension(t)

	events := imageEvents(t, ext, acct, "gemini-3.1-flash-image", llm.FormatOpenAIImagesGenerations,
		`{"model":"gemini-3.1-flash-image","prompt":"draw a lighthouse","size":"1792x1024","n":1,"response_format":"b64_json"}`)
	reply := decodeImagesReply(t, events)
	if reply.Created <= 0 || len(reply.Data) != 1 || reply.Data[0].B64JSON != agtest.ImageData {
		t.Fatalf("reply = %+v, want created > 0 and b64_json %q", reply, agtest.ImageData)
	}
	last := events[len(events)-1]
	if last.Finish == nil || last.Finish.Reason != llm.FinishStop {
		t.Errorf("finish = %+v, want stop", last.Finish)
	}
	if last.Usage == nil || last.Usage.InputTokens == nil || *last.Usage.InputTokens != 11 || last.Usage.OutputTokens == nil || *last.Usage.OutputTokens != 7 {
		t.Errorf("usage = %+v, want 11 input and 7 output tokens", last.Usage)
	}

	requests := srv.Requests()
	if len(requests) != 1 {
		t.Fatalf("upstream got %d requests, want 1", len(requests))
	}
	up := requests[0]
	if up.Path != "/v1internal:generateContent" {
		t.Fatalf("upstream path = %q, want /v1internal:generateContent", up.Path)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(up.Body, &raw); err != nil {
		t.Fatal(err)
	}
	var env struct {
		Project     string `json:"project"`
		RequestID   string `json:"requestId"`
		Model       string `json:"model"`
		UserAgent   string `json:"userAgent"`
		RequestType string `json:"requestType"`
		Request     struct {
			Contents []struct {
				Role  string `json:"role"`
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"contents"`
			GenerationConfig struct {
				CandidateCount int `json:"candidateCount"`
				ImageConfig    struct {
					AspectRatio string `json:"aspectRatio"`
				} `json:"imageConfig"`
			} `json:"generationConfig"`
		} `json:"request"`
	}
	if err := json.Unmarshal(up.Body, &env); err != nil {
		t.Fatal(err)
	}
	if env.Project != agtest.Project {
		t.Errorf("project = %q, want %q", env.Project, agtest.Project)
	}
	if env.RequestType != "image_gen" {
		t.Errorf("requestType = %q, want image_gen", env.RequestType)
	}
	if !strings.HasPrefix(env.RequestID, "image_gen/") || !strings.HasSuffix(env.RequestID, "/1") || len(strings.Split(env.RequestID, "/")) != 4 {
		t.Errorf("requestId = %q, want image_gen/<ms>/<uuid>/1", env.RequestID)
	}
	if env.Model != "gemini-3.1-flash-image" {
		t.Errorf("model = %q, want gemini-3.1-flash-image", env.Model)
	}
	if env.UserAgent != "antigravity" {
		t.Errorf("userAgent = %q, want antigravity", env.UserAgent)
	}
	if len(env.Request.Contents) != 1 || env.Request.Contents[0].Role != "user" ||
		len(env.Request.Contents[0].Parts) != 1 || env.Request.Contents[0].Parts[0].Text != "draw a lighthouse" {
		t.Errorf("contents = %+v, want one user prompt", env.Request.Contents)
	}
	if env.Request.GenerationConfig.CandidateCount != 1 {
		t.Errorf("candidateCount = %d, want 1", env.Request.GenerationConfig.CandidateCount)
	}
	if env.Request.GenerationConfig.ImageConfig.AspectRatio != "16:9" {
		t.Errorf("aspectRatio = %q, want 16:9", env.Request.GenerationConfig.ImageConfig.AspectRatio)
	}
	var innerMap map[string]json.RawMessage
	if err := json.Unmarshal(raw["request"], &innerMap); err != nil {
		t.Fatal(err)
	}
	if _, ok := innerMap["sessionId"]; ok {
		t.Errorf("request contains sessionId: %s", raw["request"])
	}
	if _, ok := innerMap["safetySettings"]; ok {
		t.Errorf("request contains safetySettings: %s", raw["request"])
	}
}

func TestAntigravityImagesDefaultAspectRatio(t *testing.T) {
	ext, srv, acct := imageTestExtension(t)

	events := imageEvents(t, ext, acct, "gemini-3.1-flash-image", llm.FormatOpenAIImagesGenerations,
		`{"model":"gemini-3.1-flash-image","prompt":"draw a square"}`)
	reply := decodeImagesReply(t, events)
	if len(reply.Data) != 1 || reply.Data[0].B64JSON != agtest.ImageData {
		t.Fatalf("reply = %+v, want %q", reply, agtest.ImageData)
	}
	requests := srv.Requests()
	if len(requests) != 1 {
		t.Fatalf("upstream got %d requests, want 1", len(requests))
	}
	var env struct {
		Request struct {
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
	if env.Request.GenerationConfig.ImageConfig.AspectRatio != "1:1" {
		t.Errorf("aspectRatio = %q, want 1:1", env.Request.GenerationConfig.ImageConfig.AspectRatio)
	}
}

func TestAntigravityImagesSkipsThoughtPart(t *testing.T) {
	ext, srv, acct := imageTestExtension(t)
	srv.Generate = func(w http.ResponseWriter, r *http.Request, req agtest.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"response":{"candidates":[{"content":{"role":"model","parts":[`+
			`{"thought":true,"inlineData":{"mimeType":"image/jpeg","data":"dGhvdWdodC1pbWFnZQ=="}},`+
			`{"inlineData":{"mimeType":"image/jpeg","data":"ZmluYWwtaW1hZ2U="},"thoughtSignature":"sig"}`+
			`]},"finishReason":"STOP","index":0}],"usageMetadata":`+agtest.Usage+`},"traceId":"agtest-trace"}`)
	}

	events := imageEvents(t, ext, acct, "gemini-3.1-flash-image", llm.FormatOpenAIImagesGenerations,
		`{"model":"gemini-3.1-flash-image","prompt":"draw a cat"}`)
	reply := decodeImagesReply(t, events)
	want := []struct {
		B64JSON string `json:"b64_json"`
	}{{B64JSON: "ZmluYWwtaW1hZ2U="}}
	if !reflect.DeepEqual(reply.Data, want) {
		t.Fatalf("reply.Data = %+v, want only non-thought image %+v", reply.Data, want)
	}
}

func TestAntigravityImagesRefusals(t *testing.T) {
	ext, srv, acct := imageTestExtension(t)
	srv.Generate = func(w http.ResponseWriter, r *http.Request, req agtest.Request) {
		t.Errorf("refused call reached upstream: %s", req.Path)
		http.Error(w, "unexpected", http.StatusInternalServerError)
	}

	for _, tc := range []struct {
		name      string
		model     string
		format    string
		body      string
		code      string
		status    int
		scope     string
		retryable bool
	}{
		{"n above one", "gemini-3.1-flash-image", llm.FormatOpenAIImagesGenerations, `{"model":"gemini-3.1-flash-image","prompt":"draw a cat","n":2}`, llm.CodeInvalidRequest, http.StatusBadRequest, llm.ScopeRequest, false},
		{"n below one", "gemini-3.1-flash-image", llm.FormatOpenAIImagesGenerations, `{"model":"gemini-3.1-flash-image","prompt":"draw a cat","n":0}`, llm.CodeInvalidRequest, http.StatusBadRequest, llm.ScopeRequest, false},
		{"blank prompt", "gemini-3.1-flash-image", llm.FormatOpenAIImagesGenerations, `{"model":"gemini-3.1-flash-image","prompt":"  "}`, llm.CodeInvalidRequest, http.StatusBadRequest, llm.ScopeRequest, false},
		{"streaming", "gemini-3.1-flash-image", llm.FormatOpenAIImagesGenerations, `{"model":"gemini-3.1-flash-image","prompt":"draw a cat","stream":true}`, llm.CodeInvalidRequest, http.StatusBadRequest, llm.ScopeRequest, false},
		{"url response_format", "gemini-3.1-flash-image", llm.FormatOpenAIImagesGenerations, `{"model":"gemini-3.1-flash-image","prompt":"draw a cat","response_format":"url"}`, llm.CodeInvalidRequest, http.StatusBadRequest, llm.ScopeRequest, false},
		{"non-image model", "gemini-3-pro", llm.FormatOpenAIImagesGenerations, `{"model":"gemini-3-pro","prompt":"draw a cat"}`, llm.CodeUnsupported, http.StatusBadRequest, llm.ScopeCredential, true},
		{"unsupported format", "gemini-3.1-flash-image", llm.FormatOpenAIEmbeddings, `{"model":"gemini-3.1-flash-image","input":"a cat"}`, llm.CodeUnsupported, 0, llm.ScopeCredential, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := imageEvents(t, ext, acct, tc.model, tc.format, tc.body)
			if len(events) != 1 || events[0].Type != llm.EventError || events[0].Error == nil {
				t.Fatalf("events = %+v, want one error", events)
			}
			e := events[0].Error
			if e.Code != tc.code || e.Status != tc.status || e.Scope != tc.scope || e.Retryable != tc.retryable {
				t.Errorf("error = %+v, want code=%s status=%d scope=%s retryable=%v", e, tc.code, tc.status, tc.scope, tc.retryable)
			}
		})
	}
	if requests := srv.Requests(); len(requests) != 0 {
		t.Fatalf("refused calls reached upstream: %d", len(requests))
	}
}

func TestAntigravityImagesUpstream429(t *testing.T) {
	ext, srv, acct := imageTestExtension(t)
	srv.Generate = func(w http.ResponseWriter, r *http.Request, req agtest.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"Rate limited.","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"RATE_LIMIT_EXCEEDED"},{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"2.5s"}]}}`)
	}

	events := imageEvents(t, ext, acct, "gemini-3.1-flash-image", llm.FormatOpenAIImagesGenerations,
		`{"model":"gemini-3.1-flash-image","prompt":"draw a cat"}`)
	if len(events) != 1 || events[0].Type != llm.EventError || events[0].Error == nil {
		t.Fatalf("events = %+v, want one error", events)
	}
	e := events[0].Error
	if e.Code != llm.CodeRateLimit || e.Scope != llm.ScopeModel || !e.Retryable || e.RetryAfterMS != 2500 {
		t.Fatalf("error = %+v, want rate_limit on model retryable after 2500ms", e)
	}
}

func TestAntigravityImagesNoImageReply(t *testing.T) {
	ext, srv, acct := imageTestExtension(t)
	srv.Generate = func(w http.ResponseWriter, r *http.Request, req agtest.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"response":{"candidates":[{"content":{"role":"model","parts":[{"text":"cannot generate"}]},"finishReason":"IMAGE_SAFETY","finishMessage":"Blocked by safety filter","index":0}],"usageMetadata":{"promptTokenCount":11,"candidatesTokenCount":7,"totalTokenCount":18}},"traceId":"agtest-trace"}`)
	}

	events := imageEvents(t, ext, acct, "gemini-3.1-flash-image", llm.FormatOpenAIImagesGenerations,
		`{"model":"gemini-3.1-flash-image","prompt":"draw something"}`)
	if len(events) != 1 || events[0].Type != llm.EventError || events[0].Error == nil {
		t.Fatalf("events = %+v, want one error", events)
	}
	e := events[0].Error
	if e.Code != llm.CodeUpstream || e.Scope != llm.ScopeRequest {
		t.Fatalf("error = %+v, want CodeUpstream on ScopeRequest", e)
	}
	if e.Usage == nil || e.Usage.InputTokens == nil || *e.Usage.InputTokens != 11 || e.Usage.OutputTokens == nil || *e.Usage.OutputTokens != 7 {
		t.Fatalf("error usage = %+v, want 11 in and 7 out", e.Usage)
	}
	if !strings.Contains(e.Message, "IMAGE_SAFETY") || !strings.Contains(e.Message, "Blocked by safety filter") {
		t.Fatalf("error message = %q, want IMAGE_SAFETY and Blocked by safety filter", e.Message)
	}
}

func TestAntigravityImagesBlockedPromptNamesTheReason(t *testing.T) {
	ext, srv, acct := imageTestExtension(t)
	srv.Generate = func(w http.ResponseWriter, r *http.Request, req agtest.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"response":{"promptFeedback":{"blockReason":"PROHIBITED_CONTENT"}},"traceId":"agtest-trace"}`)
	}

	events := imageEvents(t, ext, acct, "gemini-3.1-flash-image", llm.FormatOpenAIImagesGenerations,
		`{"model":"gemini-3.1-flash-image","prompt":"draw something"}`)
	if len(events) != 1 || events[0].Type != llm.EventError || events[0].Error == nil {
		t.Fatalf("events = %+v, want one error", events)
	}
	if e := events[0].Error; !strings.Contains(e.Message, "PROHIBITED_CONTENT") {
		t.Fatalf("error message = %q, want the block reason PROHIBITED_CONTENT", e.Message)
	}
}

func TestAntigravityImagesUsesPulledImageList(t *testing.T) {
	ext, srv, acct := imageTestExtension(t)
	srv.ModelsReply = `{
		"models": {
			"canvas-1": {"displayName": "Canvas 1"},
			"gemini-image-reader": {"displayName": "Gemini Image Reader"}
		},
		"imageGenerationModelIds": ["canvas-1"]
	}`
	if _, err := ext.Models(context.Background(), acct); err != nil {
		t.Fatalf("ext.Models: %v", err)
	}

	t.Run("listed model without image in id is accepted", func(t *testing.T) {
		events := imageEvents(t, ext, acct, "canvas-1", llm.FormatOpenAIImagesGenerations,
			`{"model":"canvas-1","prompt":"draw a lighthouse"}`)
		reply := decodeImagesReply(t, events)
		if len(reply.Data) != 1 || reply.Data[0].B64JSON != agtest.ImageData {
			t.Fatalf("reply = %+v, want %q", reply, agtest.ImageData)
		}
		var genReqs []agtest.Request
		for _, r := range srv.Requests() {
			if r.Path == "/v1internal:generateContent" {
				genReqs = append(genReqs, r)
			}
		}
		if len(genReqs) != 1 {
			t.Fatalf("generateContent requests = %d, want 1", len(genReqs))
		}
		var env struct {
			Model       string `json:"model"`
			RequestType string `json:"requestType"`
		}
		if err := json.Unmarshal(genReqs[0].Body, &env); err != nil {
			t.Fatal(err)
		}
		if env.Model != "canvas-1" || env.RequestType != "image_gen" {
			t.Errorf("envelope = %+v, want model=canvas-1 requestType=image_gen", env)
		}
	})

	t.Run("unlisted model with image in id is refused", func(t *testing.T) {
		before := len(srv.Requests())
		events := imageEvents(t, ext, acct, "gemini-image-reader", llm.FormatOpenAIImagesGenerations,
			`{"model":"gemini-image-reader","prompt":"draw a lighthouse"}`)
		if len(events) != 1 || events[0].Type != llm.EventError || events[0].Error == nil {
			t.Fatalf("events = %+v, want one error", events)
		}
		e := events[0].Error
		if e.Code != llm.CodeUnsupported || e.Status != http.StatusBadRequest || e.Scope != llm.ScopeCredential || !e.Retryable {
			t.Errorf("error = %+v, want unsupported 400 credential retryable", e)
		}
		if got := len(srv.Requests()); got != before {
			t.Errorf("refused call reached upstream (%d -> %d requests)", before, got)
		}
	})
}
