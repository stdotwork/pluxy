package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/conformance"
	"github.com/stdotwork/pluxy/next/extensions/xai/xaitest"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func videoCall(t *testing.T, ext *host.Extension, account protocol.Account, req llm.Request) (string, *llm.Error) {
	t.Helper()
	s := ext.Endpoint(t.Context(), account, req)
	defer s.Close()
	var body strings.Builder
	for {
		ev := s.Next()
		switch ev.Type {
		case llm.EventError:
			return "", ev.Error
		case llm.EventResponseStart:
			if ev.Response.Format != req.Native.Format {
				t.Errorf("reply format = %q, want %q", ev.Response.Format, req.Native.Format)
			}
		case llm.EventNative:
			var chunk string
			if err := json.Unmarshal(ev.Raw, &chunk); err != nil {
				t.Fatal(err)
			}
			body.WriteString(chunk)
		}
		if ev.Terminal() {
			return body.String(), nil
		}
	}
}

func TestVideos(t *testing.T) {
	fake := xaitest.New(t)
	fake.VideoPending = 1
	manifest := conformance.BuildExtension(t, "pluxy-extension.json", ".")
	ext, err := host.Start(manifest, host.Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	maker := protocol.Account{ID: "maker", Settings: fake.Settings(), Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: fake.Key()}}
	other := protocol.Account{ID: "other", Settings: fake.Settings(), Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: fake.Key()}}

	create := llm.Request{Model: "grok-imagine-video", Native: &llm.Native{Format: llm.FormatXAIVideosGenerations,
		Body:    json.RawMessage(`{"model":"my-alias","prompt":"a lake","duration":6,"image":{"image_url":{"url":"https://example.com/a.png"}},"keyframes":[{"image":{"image_url":"https://example.com/b.png"},"timestamp_s":2}]}`),
		Headers: map[string]string{"x-idempotency-key": "idem-1"}}}
	reply, e := videoCall(t, ext, maker, create)
	if e != nil {
		t.Fatalf("create: %+v", e)
	}
	var created struct {
		RequestID string `json:"request_id"`
	}
	if json.Unmarshal([]byte(reply), &created) != nil || created.RequestID == "" {
		t.Fatalf("create reply = %s", reply)
	}
	sent := fake.Requests()[len(fake.Requests())-1]
	if sent.Method != http.MethodPost || sent.Path != "/v1/videos/generations" || sent.Header.Get("x-idempotency-key") != "idem-1" ||
		sent.Header.Get("User-Agent") != "pluxy-xai/"+version || sent.Header.Get("X-XAI-Token-Auth") != "" {
		t.Errorf("create sent %s %s %v", sent.Method, sent.Path, sent.Header)
	}
	sameJSON(t, "create body", sent.Body, `{"model":"grok-imagine-video","prompt":"a lake","duration":6,"image":{"url":"https://example.com/a.png"},"keyframes":[{"image":{"url":"https://example.com/b.png"},"timestamp_s":2}]}`)

	retrieve := llm.Request{Native: &llm.Native{Format: llm.FormatXAIVideosRetrieve, Body: json.RawMessage(`{"request_id":"` + created.RequestID + `"}`)}}
	for _, want := range []string{"pending", "done"} {
		reply, e := videoCall(t, ext, maker, retrieve)
		if e != nil {
			t.Fatalf("retrieve: %+v", e)
		}
		var got struct {
			Status string `json:"status"`
			Video  struct {
				URL string `json:"url"`
			} `json:"video"`
		}
		if json.Unmarshal([]byte(reply), &got) != nil || got.Status != want || (want == "done") != (got.Video.URL != "") {
			t.Errorf("retrieve reply = %s, want status %s", reply, want)
		}
	}
	sent = fake.Requests()[len(fake.Requests())-1]
	if sent.Method != http.MethodGet || sent.Path != "/v1/videos/"+created.RequestID || len(sent.Body) != 0 {
		t.Errorf("retrieve sent %s %s %q", sent.Method, sent.Path, sent.Body)
	}

	_, e = videoCall(t, ext, other, retrieve)
	if e == nil || e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential || !e.Retryable || e.Status != http.StatusNotFound ||
		!strings.Contains(string(e.Raw), `"not-found"`) {
		t.Errorf("another account's retrieve error = %+v", e)
	}

	for format, path := range map[string]string{llm.FormatXAIVideosEdits: "/v1/videos/edits", llm.FormatXAIVideosExtensions: "/v1/videos/extensions"} {
		req := llm.Request{Model: "grok-imagine-video", Native: &llm.Native{Format: format, Body: json.RawMessage(`{"prompt":"more","video":{"url":"https://example.com/v.mp4"}}`)}}
		if _, e := videoCall(t, ext, maker, req); e != nil {
			t.Fatalf("%s: %+v", format, e)
		}
		sent := fake.Requests()[len(fake.Requests())-1]
		if sent.Path != path || sent.Header.Get("x-idempotency-key") != "" {
			t.Errorf("%s sent %s %v", format, sent.Path, sent.Header)
		}
		sameJSON(t, format+" body", sent.Body, `{"model":"grok-imagine-video","prompt":"more","video":{"url":"https://example.com/v.mp4"}}`)
	}

	access, _ := fake.Grant()
	signIn := protocol.Account{ID: "sign-in", Settings: fake.Settings(), Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: access}}
	if _, e := videoCall(t, ext, signIn, create); e != nil {
		t.Fatalf("sign-in create: %+v", e)
	}
	sent = fake.Requests()[len(fake.Requests())-1]
	if sent.Header.Get("Authorization") != "Bearer "+access || sent.Header.Get("X-XAI-Token-Auth") != "xai-grok-cli" {
		t.Errorf("sign-in create headers = %v", sent.Header)
	}
}

func TestVideoErrors(t *testing.T) {
	fake := xaitest.New(t)
	fake.Answer = func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasPrefix(r.URL.Path, "/v1/videos/") {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		body, _ := io.ReadAll(r.Body)
		switch {
		case strings.Contains(string(body), "video_gone"):
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"code":"not-found","error":"Video video_gone not found"}`)
			return true
		case strings.Contains(string(body), "model_gone"):
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"code":"not-found","error":"The model grok-imagine-video does not exist or your team does not have access to it."}`)
			return true
		}
		switch r.URL.Path {
		case "/v1/videos/generations":
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"code":"not-found","error":"The model grok-imagine-video does not exist or your team does not have access to it."}`)
		case "/v1/videos/edits":
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"code":"invalid-argument","error":"video is required"}`)
		default:
			io.WriteString(w, `not JSON`)
		}
		return true
	}
	manifest := conformance.BuildExtension(t, "pluxy-extension.json", ".")
	ext, err := host.Start(manifest, host.Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	account := protocol.Account{ID: "a", Settings: fake.Settings(), Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: fake.Key()}}
	for _, tc := range []struct {
		format, body string
		code, scope  string
		retry        bool
	}{
		{llm.FormatXAIVideosGenerations, `{"prompt":"x"}`, llm.CodeNotFound, llm.ScopeModel, true},
		{llm.FormatXAIVideosEdits, `{"prompt":"x"}`, llm.CodeInvalidRequest, llm.ScopeRequest, false},
		{llm.FormatXAIVideosExtensions, `{"prompt":"x"}`, llm.CodeUpstream, llm.ScopeEndpoint, false},
		{llm.FormatXAIVideosGenerations, `[1]`, llm.CodeInvalidRequest, llm.ScopeRequest, false},
		{llm.FormatXAIVideosRetrieve, `{}`, llm.CodeInvalidRequest, llm.ScopeRequest, false},
		{llm.FormatXAIVideosEdits, `{"prompt":"x","video":{"id":"video_gone"}}`, llm.CodeUnsupported, llm.ScopeCredential, true},
		{llm.FormatXAIVideosExtensions, `{"prompt":"x","video":{"id":"video_gone"}}`, llm.CodeUnsupported, llm.ScopeCredential, true},
		{llm.FormatXAIVideosEdits, `{"prompt":"model_gone","video":{"id":"video_1"}}`, llm.CodeNotFound, llm.ScopeModel, true},
	} {
		_, e := videoCall(t, ext, account, llm.Request{Model: "grok-imagine-video", Native: &llm.Native{Format: tc.format, Body: json.RawMessage(tc.body)}})
		if e == nil || e.Code != tc.code || e.Scope != tc.scope || e.Retryable != tc.retry {
			t.Errorf("%s %s: error = %+v", tc.format, tc.body, e)
		}
	}
}

func TestVideoFailuresBeforeAReply(t *testing.T) {
	fake := xaitest.New(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	fake.Answer = func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasPrefix(r.URL.Path, "/v1/videos/") {
			return false
		}
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
		case <-release:
		}
		return true
	}
	manifest := conformance.BuildExtension(t, "pluxy-extension.json", ".")
	ext, err := host.Start(manifest, host.Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	headerMS := int64(200)
	slow := protocol.Account{ID: "slow", Settings: fake.Settings(), Timeouts: &protocol.Timeouts{HeaderMS: &headerMS},
		Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: fake.Key()}}
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	refused := slow
	refused.Settings, _ = json.Marshal(map[string]string{"base_url": closed.URL + "/v1"})

	create := llm.Request{Model: "grok-imagine-video", Native: &llm.Native{Format: llm.FormatXAIVideosGenerations, Body: json.RawMessage(`{"prompt":"a lake"}`)}}
	retrieve := llm.Request{Native: &llm.Native{Format: llm.FormatXAIVideosRetrieve, Body: json.RawMessage(`{"request_id":"vid-1"}`)}}
	for _, tc := range []struct {
		name    string
		account protocol.Account
		req     llm.Request
		retry   bool
		says    string
	}{
		{"a create that timed out after it was sent", slow, create, false, "the video may have been created"},
		{"a create whose dial was refused", refused, create, true, "upstream unreachable"},
		{"a poll that timed out", slow, retrieve, true, "upstream unreachable"},
	} {
		_, e := videoCall(t, ext, tc.account, tc.req)
		if e == nil || e.Retryable != tc.retry || !strings.Contains(e.Message, tc.says) {
			t.Errorf("%s: error = %+v, want retryable %v saying %q", tc.name, e, tc.retry, tc.says)
		}
	}
}
