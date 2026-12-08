package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/wirecase"
)

func runVideos(format, baseURL, wire, model, body string) (*compactRecorder, string, error) {
	call := restTestCall(baseURL, wire, model, false, llm.OpenAIREST{})
	call.Request.Native = &llm.Native{Format: format, Body: json.RawMessage(body)}
	var rec compactRecorder
	var reply restReplyBody
	err := videosTo(context.Background(), call, &rec, &reply)
	return &rec, reply.String(), err
}

func TestVideosSendTheCallToItsURL(t *testing.T) {
	base, seen := restUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"id":"job-1","polling_url":"https://host.example/api/v1/videos/job-1"}`)
	})
	for _, wire := range []string{"chat", "responses"} {
		for _, c := range []struct{ format, model, body, method, path, sent string }{
			{llm.FormatXAIVideosRetrieve, "", `{"request_id":"job 1?x"}`, http.MethodGet, "/v1/videos/job%201%3Fx", ""},
			{llm.FormatXAIVideosEdits, "", `{"video":{"id":"job-1"}, "prompt":"rain"}`, http.MethodPost, "/v1/videos/edits", `{"video":{"id":"job-1"}, "prompt":"rain"}`},
			{llm.FormatXAIVideosExtensions, "vendor/sora", `{"model":"sora","seconds":"4"}`, http.MethodPost, "/v1/videos/extensions", `{"model":"vendor/sora","seconds":"4"}`},
			{llm.FormatXAIVideosEdits, "sora", `{"model":"sora","extra": 1}`, http.MethodPost, "/v1/videos/edits", `{"model":"sora","extra": 1}`},
		} {
			rec, reply, err := runVideos(c.format, base+"/v1", wire, c.model, c.body)
			got := seen()
			if err != nil || len(got) != 1 {
				t.Fatalf("%s %s: %v, upstream got %+v", wire, c.format, err, got)
			}
			s := got[0]
			if s.method != c.method || s.path != c.path || string(s.body) != c.sent || s.auth != "Bearer made-up-rest-key" || c.sent != "" && s.contentType != "application/json" {
				t.Fatalf("%s %s: upstream got %s %s %q %q %q", wire, c.format, s.method, s.path, s.body, s.contentType, s.auth)
			}
			if rec.format != c.format || !wirecase.IsMediaType(rec.contentType, "application/json") || rec.finish == nil || !strings.Contains(reply, `"polling_url":"https://host.example/api/v1/videos/job-1"`) {
				t.Fatalf("%s %s: reply %q %q %s", wire, c.format, rec.format, rec.contentType, reply)
			}
		}
	}
}

func TestVideosNotHere(t *testing.T) {
	status := 0
	base, _ := restUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"error":{"message":"no such video","code":404}}`)
	})
	for _, c := range []struct {
		format, body string
		status       int
		notHere      bool
	}{
		{llm.FormatXAIVideosRetrieve, `{"request_id":"job-1"}`, http.StatusNotFound, true},
		{llm.FormatXAIVideosEdits, `{"video":{"id":"job-1"}}`, http.StatusNotFound, true},
		{llm.FormatXAIVideosExtensions, `{"video":{"id":"job-1"}}`, http.StatusNotFound, true},
		{llm.FormatXAIVideosEdits, `{}`, http.StatusMethodNotAllowed, true},
		{llm.FormatXAIVideosRetrieve, `{"request_id":"job-1"}`, http.StatusMethodNotAllowed, false},
		{llm.FormatXAIVideosRetrieve, `{"request_id":"job-1"}`, http.StatusBadRequest, false},
		{llm.FormatXAIVideosEdits, `{}`, http.StatusInternalServerError, false},
	} {
		status = c.status
		_, _, err := runVideos(c.format, base+"/v1", "chat", "", c.body)
		var e *llm.Error
		if !errors.As(err, &e) || e.Status != c.status {
			t.Fatalf("%s %d: %v", c.format, c.status, err)
		}
		notHere := e.Code == llm.CodeUnsupported && e.Scope == llm.ScopeCredential && e.Retryable
		if notHere != c.notHere || !strings.Contains(string(e.Raw), "no such video") {
			t.Fatalf("%s %d: %+v, want not here %v with the host's body", c.format, c.status, e, c.notHere)
		}
	}
}

func TestVideosRefuseWithoutCalling(t *testing.T) {
	base, seen := restUpstream(t, func(http.ResponseWriter, *http.Request) {})
	for _, id := range []string{"", ".", "..", "a/b", "../files"} {
		body, _ := json.Marshal(map[string]string{"request_id": id})
		_, _, err := runVideos(llm.FormatXAIVideosRetrieve, base+"/v1", "chat", "", string(body))
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeInvalidRequest {
			t.Fatalf("request_id %q: %v", id, err)
		}
	}
	for _, wire := range []string{"messages", "gemini"} {
		_, _, err := runVideos(llm.FormatXAIVideosEdits, base+"/v1", wire, "", `{}`)
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeUnsupported || !e.Retryable || e.Status != 0 {
			t.Fatalf("%s wire: %v", wire, err)
		}
	}
	call := restTestCall(base+"/v1", "chat", "", false, llm.OpenAIREST{})
	call.Request.Native.Format = llm.FormatXAIVideosGenerations
	var e *llm.Error
	if err := endpointCall(context.Background(), call, nil); !errors.As(err, &e) || e.Code != llm.CodeUnsupported || !e.Retryable {
		t.Fatalf("xai.videos.generations: %v", err)
	}
	if got := seen(); len(got) != 0 {
		t.Fatalf("refused calls reached the upstream: %+v", got)
	}
}
