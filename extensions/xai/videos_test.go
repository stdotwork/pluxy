package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/extensions/xai/xaitest"
	"github.com/stdotwork/pluxy/internal/exttest"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
	"github.com/stdotwork/pluxy/sdk/wirecase"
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
	manifest := exttest.Local(t)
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
	manifest := exttest.Local(t)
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
	manifest := exttest.Local(t)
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

func openAIRESTCall(t *testing.T, ext *host.Extension, account protocol.Account, model string, rest llm.OpenAIREST, headers map[string]string) (string, string, *llm.Error) {
	t.Helper()
	raw, err := json.Marshal(rest)
	if err != nil {
		t.Fatal(err)
	}
	req := llm.Request{Model: model, Native: &llm.Native{Format: llm.FormatOpenAIREST, Body: raw, Headers: headers}}
	s := ext.Endpoint(t.Context(), account, req)
	defer s.Close()
	var body strings.Builder
	var contentType string
	for {
		ev := s.Next()
		switch ev.Type {
		case llm.EventError:
			return "", "", ev.Error
		case llm.EventResponseStart:
			if ev.Response.Format != llm.FormatOpenAIREST {
				t.Errorf("reply format = %q, want %q", ev.Response.Format, llm.FormatOpenAIREST)
			}
			var er llm.EndpointReply
			if err := json.Unmarshal(ev.Response.Raw, &er); err != nil {
				t.Fatal(err)
			}
			contentType = er.ContentType
		case llm.EventNative:
			var chunk string
			if err := json.Unmarshal(ev.Raw, &chunk); err != nil {
				t.Fatal(err)
			}
			body.WriteString(chunk)
		}
		if ev.Terminal() {
			return body.String(), contentType, nil
		}
	}
}

func TestOpenAIVideoImagePrecedence(t *testing.T) {
	for _, tc := range []struct{ fields, image string }{
		{`"image":{"url":"native"}`, `{"url":"native"}`},
		{`"input_reference":{"image_url":"reference","file_id":"file-1"}`, `{"url":"reference"}`},
		{`"input_reference":{"file_id":"file-1"}`, `{"file_id":"file-1"}`},
		{`"image":{"url":"native"},"input_reference":{"image_url":"reference"}`, `{"url":"native"}`},
		{`"input_reference":{"file_id":"file-1"},"image":{"image_url":"native"}`, `{"url":"native"}`},
	} {
		in := llm.OpenAIREST{Body: json.RawMessage(`{"prompt":"check",` + tc.fields + `}`)}
		for range 32 {
			body, _, _, _, _, err := buildOpenAIVideoCreate(in, "")
			if err != nil {
				t.Fatal(err)
			}
			sameJSON(t, tc.fields, body, `{"prompt":"check","model":"grok-imagine-video","image":`+tc.image+`}`)
			if t.Failed() {
				return
			}
		}
	}
}

func TestOpenAIVideos(t *testing.T) {
	fake := xaitest.New(t)
	fake.VideoPending = 1
	manifest := exttest.Local(t)
	ext, err := host.Start(manifest, host.Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	maker := protocol.Account{ID: "maker", Headers: map[string]string{"X-Account-Secret": "s3cret"}, Settings: fake.Settings(), Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: fake.Key()}}
	other := protocol.Account{ID: "other", Settings: fake.Settings(), Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: fake.Key()}}

	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	_ = mw.WriteField("prompt", "a sunset over mountains")
	_ = mw.WriteField("model", "grok-imagine-video")
	_ = mw.WriteField("seconds", "6")
	_ = mw.WriteField("size", "1280x720")
	hdr := textproto.MIMEHeader{}
	hdr.Set("Content-Disposition", `form-data; name="input_reference"; filename="ref.png"`)
	hdr.Set("Content-Type", "image/png")
	pw, err := mw.CreatePart(hdr)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = pw.Write([]byte("png-bytes"))
	_ = mw.Close()

	reply, ct, e := openAIRESTCall(t, ext, maker, "grok-imagine-video", llm.OpenAIREST{
		Method: http.MethodPost,
		Path:   "videos",
		Body:   json.RawMessage("null"),
		Raw:    &llm.OpenAIRESTRaw{ContentType: mw.FormDataContentType(), Data: base64.StdEncoding.EncodeToString(mpBuf.Bytes())},
	}, nil)
	if e != nil {
		t.Fatalf("multipart create: %+v", e)
	}
	if ct != "application/json" {
		t.Errorf("create content-type = %q", ct)
	}
	var created openAIVideo
	if json.Unmarshal([]byte(reply), &created) != nil || !strings.HasPrefix(created.ID, "video_") ||
		created.Object != "video" || created.Status != "queued" || created.Progress != 0 ||
		created.Model != "grok-imagine-video" || created.Prompt != "a sunset over mountains" ||
		created.Seconds != "6" || created.Size != "1280x720" || created.CreatedAt == 0 {
		t.Fatalf("multipart create reply = %s", reply)
	}
	sent := fake.Requests()[len(fake.Requests())-1]
	if sent.Method != http.MethodPost || sent.Path != "/v1/videos/generations" || sent.Header.Get("X-Account-Secret") != "s3cret" {
		t.Errorf("multipart create sent %s %s %v", sent.Method, sent.Path, sent.Header)
	}
	sameJSON(t, "multipart xAI body", sent.Body,
		`{"model":"grok-imagine-video","prompt":"a sunset over mountains","duration":6,"aspect_ratio":"16:9","resolution":"720p","image":{"url":"data:image/png;base64,`+base64.StdEncoding.EncodeToString([]byte("png-bytes"))+`"}}`)

	jsonReply, _, e := openAIRESTCall(t, ext, maker, "", llm.OpenAIREST{
		Method: http.MethodPost,
		Path:   "videos",
		Body:   json.RawMessage(`{"prompt":"a river","seconds":10,"size":"1024x1792","input_reference":{"image_url":"https://example.com/ref.jpg"},"reference_images":[{"image_url":"https://example.com/extra.jpg"}]}`),
	}, nil)
	if e != nil {
		t.Fatalf("json create: %+v", e)
	}
	var jsonCreated openAIVideo
	if json.Unmarshal([]byte(jsonReply), &jsonCreated) != nil || !strings.HasPrefix(jsonCreated.ID, "video_") ||
		jsonCreated.Model != "grok-imagine-video" || jsonCreated.Seconds != "10" || jsonCreated.Size != "1024x1792" {
		t.Fatalf("json create reply = %s", jsonReply)
	}
	sent = fake.Requests()[len(fake.Requests())-1]
	sameJSON(t, "json xAI body", sent.Body,
		`{"model":"grok-imagine-video","prompt":"a river","duration":10,"aspect_ratio":"9:16","resolution":"1080p","image":{"url":"https://example.com/ref.jpg"},"reference_images":[{"url":"https://example.com/extra.jpg"}]}`)

	_, _, e = openAIRESTCall(t, ext, maker, "", llm.OpenAIREST{
		Method: http.MethodPost,
		Path:   "videos",
		Body:   json.RawMessage(`{"prompt":"bad size","size":"640x480"}`),
	}, nil)
	if e == nil || e.Code != llm.CodeInvalidRequest || e.Status != http.StatusBadRequest || e.Scope != llm.ScopeRequest ||
		!strings.Contains(e.Message, "720x1280") || !strings.Contains(e.Message, "1792x1024") {
		t.Fatalf("bad size error = %+v", e)
	}

	retrieveReq := llm.Request{Native: &llm.Native{Format: llm.FormatXAIVideosRetrieve, Body: json.RawMessage(`{"request_id":"` + created.ID + `"}`)}}
	poll1, e := videoCall(t, ext, maker, retrieveReq)
	if e != nil {
		t.Fatalf("retrieve pending: %+v", e)
	}
	var st1 openAIVideo
	if json.Unmarshal([]byte(poll1), &st1) != nil || st1.ID != created.ID || st1.Object != "video" || st1.Status != "in_progress" || st1.Progress != 50 {
		t.Fatalf("pending retrieve = %s", poll1)
	}
	poll2, e := videoCall(t, ext, maker, retrieveReq)
	if e != nil {
		t.Fatalf("retrieve done: %+v", e)
	}
	var st2 openAIVideo
	if json.Unmarshal([]byte(poll2), &st2) != nil || st2.ID != created.ID || st2.Object != "video" || st2.Status != "completed" || st2.Progress != 100 || st2.Seconds != "8" {
		t.Fatalf("done retrieve = %s", poll2)
	}

	rawB64, ct, e := openAIRESTCall(t, ext, maker, "", llm.OpenAIREST{
		Method: http.MethodGet,
		Path:   "videos/" + created.ID + "/content",
		Body:   json.RawMessage("null"),
	}, nil)
	if e != nil {
		t.Fatalf("content: %+v", e)
	}
	if !wirecase.IsMediaType(ct, "video/mp4") {
		t.Errorf("content type = %q, want video/mp4", ct)
	}
	gotBytes, derr := base64.StdEncoding.DecodeString(rawB64)
	if derr != nil || !bytes.Equal(gotBytes, xaitest.VideoBytes) {
		t.Fatalf("content bytes = %q (err %v), want %q", gotBytes, derr, xaitest.VideoBytes)
	}
	downloads := fake.VideoDownloads()
	if len(downloads) != 1 || downloads[0].Header.Get("Authorization") != "" || downloads[0].Header.Get("X-Account-Secret") != "" {
		t.Fatalf("video downloads = %+v, want 1 download without Authorization or the account's headers", downloads)
	}

	_, _, e = openAIRESTCall(t, ext, maker, "", llm.OpenAIREST{
		Method: http.MethodGet,
		Path:   "videos/" + created.ID + "/content",
		Query:  "variant=thumbnail",
		Body:   json.RawMessage("null"),
	}, nil)
	if e == nil || e.Code != llm.CodeUnsupported || e.Status != http.StatusBadRequest || e.Scope != llm.ScopeRequest {
		t.Fatalf("thumbnail variant error = %+v", e)
	}

	remixReply, _, e := openAIRESTCall(t, ext, maker, "", llm.OpenAIREST{
		Method: http.MethodPost,
		Path:   "videos/" + created.ID + "/remix",
		Body:   json.RawMessage(`{"prompt":"make it snow"}`),
	}, nil)
	if e != nil {
		t.Fatalf("remix: %+v", e)
	}
	var remixed openAIVideo
	if json.Unmarshal([]byte(remixReply), &remixed) != nil || !strings.HasPrefix(remixed.ID, "video_") ||
		remixed.Object != "video" || remixed.Status != "queued" || remixed.RemixedFromVideoID != created.ID ||
		remixed.Model != "grok-imagine-video" || remixed.Prompt != "make it snow" {
		t.Fatalf("remix reply = %s", remixReply)
	}
	sent = fake.Requests()[len(fake.Requests())-1]
	if sent.Method != http.MethodPost || sent.Path != "/v1/videos/edits" {
		t.Errorf("remix sent %s %s", sent.Method, sent.Path)
	}
	rid := strings.TrimPrefix(created.ID, "video_")
	sameJSON(t, "remix xAI body", sent.Body,
		`{"model":"grok-imagine-video","prompt":"make it snow","video":{"url":"`+fake.URL+`/video-files/`+rid+`.mp4"}}`)

	delReply, _, e := openAIRESTCall(t, ext, maker, "", llm.OpenAIREST{
		Method: http.MethodDelete,
		Path:   "videos/" + created.ID,
		Body:   json.RawMessage("null"),
	}, nil)
	if e != nil {
		t.Fatalf("delete: %+v", e)
	}
	sameJSON(t, "delete reply", []byte(delReply), `{"id":"`+created.ID+`","object":"video.deleted","deleted":true}`)

	for _, tc := range []struct {
		name string
		rest llm.OpenAIREST
	}{
		{"unknown content", llm.OpenAIREST{Method: http.MethodGet, Path: "videos/" + created.ID + "/content", Body: json.RawMessage("null")}},
		{"unknown delete", llm.OpenAIREST{Method: http.MethodDelete, Path: "videos/" + created.ID, Body: json.RawMessage("null")}},
		{"unknown remix", llm.OpenAIREST{Method: http.MethodPost, Path: "videos/" + created.ID + "/remix", Body: json.RawMessage(`{"prompt":"more"}`)}},
		{"list unsupported", llm.OpenAIREST{Method: http.MethodGet, Path: "videos", Body: json.RawMessage("null")}},
	} {
		_, _, e := openAIRESTCall(t, ext, other, "", tc.rest, nil)
		if e == nil || e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential || !e.Retryable {
			t.Errorf("%s: error = %+v, want retryable credential-scoped unsupported", tc.name, e)
		}
	}
}

func TestOpenAIVideoRetrieveStatuses(t *testing.T) {
	fake := xaitest.New(t)
	replies := map[string]string{
		"/v1/videos/q0":   `{"status":"pending","progress":0,"model":"grok-imagine-video"}`,
		"/v1/videos/p40":  `{"status":"pending","progress":40,"model":"grok-imagine-video"}`,
		"/v1/videos/mod":  `{"status":"done","progress":100,"model":"grok-imagine-video","video":{"url":"","duration":5,"respect_moderation":false}}`,
		"/v1/videos/fail": `{"status":"failed","progress":20,"model":"grok-imagine-video","error":{"code":"generation_error","message":"boom"}}`,
		"/v1/videos/exp":  `{"status":"expired","progress":100,"model":"grok-imagine-video"}`,
	}
	fake.Answer = func(w http.ResponseWriter, r *http.Request) bool {
		body, ok := replies[r.URL.Path]
		if !ok {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
		return true
	}
	manifest := exttest.Local(t)
	ext, err := host.Start(manifest, host.Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	account := protocol.Account{ID: "a", Settings: fake.Settings(), Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: fake.Key()}}

	for _, tc := range []struct {
		id         string
		wantStatus string
		wantProg   int
		wantErr    string
	}{
		{"video_q0", "queued", 0, ""},
		{"video_p40", "in_progress", 40, ""},
		{"video_mod", "failed", 100, "moderation_blocked"},
		{"video_fail", "failed", 20, "generation_error"},
		{"video_exp", "failed", 100, "video_expired"},
	} {
		reply, e := videoCall(t, ext, account, llm.Request{Native: &llm.Native{Format: llm.FormatXAIVideosRetrieve, Body: json.RawMessage(`{"request_id":"` + tc.id + `"}`)}})
		if e != nil {
			t.Fatalf("%s: %+v", tc.id, e)
		}
		var got openAIVideo
		if json.Unmarshal([]byte(reply), &got) != nil {
			t.Fatalf("%s: invalid json %s", tc.id, reply)
		}
		if got.ID != tc.id || got.Object != "video" || got.Status != tc.wantStatus || got.Progress != tc.wantProg {
			t.Errorf("%s: got %+v, want status=%q progress=%d", tc.id, got, tc.wantStatus, tc.wantProg)
		}
		if tc.wantErr == "" && got.Error != nil {
			t.Errorf("%s: unexpected error %+v", tc.id, got.Error)
		}
		if tc.wantErr != "" && (got.Error == nil || got.Error.Code != tc.wantErr) {
			t.Errorf("%s: error = %+v, want code %q", tc.id, got.Error, tc.wantErr)
		}
	}
}
