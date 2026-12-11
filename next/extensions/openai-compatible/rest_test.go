package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
	"github.com/stdotwork/pluxy/next/wirecase"
	"github.com/stdotwork/pluxy/next/wirecase/wirecasetest"
)

type restSeen struct {
	method, path, query, contentType, accept, auth string
	body                                           []byte
}

func restUpstream(t *testing.T, handler http.HandlerFunc) (string, func() []restSeen) {
	t.Helper()
	var mu sync.Mutex
	var seen []restSeen
	srv := httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, restSeen{method: r.Method, path: r.URL.EscapedPath(), query: r.URL.RawQuery, contentType: r.Header.Get("Content-Type"),
			accept: r.Header.Get("Accept"), auth: r.Header.Get("Authorization"), body: body})
		mu.Unlock()
		handler(w, r)
	})))
	t.Cleanup(srv.Close)
	return srv.URL, func() []restSeen {
		mu.Lock()
		defer mu.Unlock()
		out := seen
		seen = nil
		return out
	}
}

func restTestCall(baseURL, wire, model string, stream bool, call llm.OpenAIREST) sdk.Call {
	body, _ := json.Marshal(call)
	return sdk.Call{
		Account: protocol.Account{
			ID:         "compat-rest",
			Settings:   json.RawMessage(`{"base_url":"` + baseURL + `","wire_api":"` + wire + `"}`),
			Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "made-up-rest-key"},
		},
		Request: llm.Request{Model: model, Stream: stream, Native: &llm.Native{Format: llm.FormatOpenAIREST, Body: body}},
	}
}

type restReplyBody struct{ bytes.Buffer }

func (*restReplyBody) Close() error { return nil }

func runREST(t *testing.T, call sdk.Call) (*compactRecorder, []byte, error) {
	t.Helper()
	var rec compactRecorder
	var body restReplyBody
	err := openAIRESTTo(context.Background(), call, &rec, &body)
	return &rec, body.Bytes(), err
}

func TestOpenAIRESTSendsTheCallToItsURL(t *testing.T) {
	content := []byte("\x00\x01binary\xff\xfe")
	base, seen := restUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/content"):
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(content)
		case r.Header.Get("Accept") == "text/event-stream":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "event: response.created\ndata: {}\n\n")
		default:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"id":"x"}`)
		}
	})
	form := []byte("--b\r\nContent-Disposition: form-data; name=\"purpose\"\r\n\r\nbatch\r\n--b--\r\n")
	for _, tc := range []struct {
		name   string
		model  string
		stream bool
		call   llm.OpenAIREST
		want   restSeen
		reply  []byte
		ctype  string
	}{
		{name: "binary content", call: llm.OpenAIREST{Method: http.MethodGet, Path: "files/file-a%20b/content", Query: "variant=video"},
			want:  restSeen{method: http.MethodGet, path: "/v1/files/file-a%20b/content", query: "variant=video"},
			reply: []byte(base64.StdEncoding.EncodeToString(content)), ctype: "application/octet-stream"},
		{name: "multipart upload", call: llm.OpenAIREST{Method: http.MethodPost, Path: "files", Body: json.RawMessage("null"),
			Raw: &llm.OpenAIRESTRaw{ContentType: "multipart/form-data; boundary=b", Data: base64.StdEncoding.EncodeToString(form)}},
			want:  restSeen{method: http.MethodPost, path: "/v1/files", contentType: "multipart/form-data; boundary=b", body: form},
			reply: []byte(`{"id":"x"}`), ctype: "application/json"},
		{name: "JSON body with the routed model", model: "upstream-model",
			call:  llm.OpenAIREST{Method: http.MethodPost, Path: "batches", Body: json.RawMessage(`{"model":"alias","input_file_id":"file-1"}`)},
			want:  restSeen{method: http.MethodPost, path: "/v1/batches", contentType: "application/json", body: []byte(`{"input_file_id":"file-1","model":"upstream-model"}`)},
			reply: []byte(`{"id":"x"}`), ctype: "application/json"},
		{name: "delete", call: llm.OpenAIREST{Method: http.MethodDelete, Path: "files/file-1", Body: json.RawMessage("null")},
			want:  restSeen{method: http.MethodDelete, path: "/v1/files/file-1"},
			reply: []byte(`{"id":"x"}`), ctype: "application/json"},
		{name: "stream", stream: true, call: llm.OpenAIREST{Method: http.MethodGet, Path: "responses/resp_1", Query: "stream=true"},
			want:  restSeen{method: http.MethodGet, path: "/v1/responses/resp_1", query: "stream=true", accept: "text/event-stream"},
			reply: []byte("event: response.created\ndata: {}\n\n"), ctype: "text/event-stream"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec, reply, err := runREST(t, restTestCall(base+"/v1/", wireResponses, tc.model, tc.stream, tc.call))
			if err != nil {
				t.Fatal(err)
			}
			got := seen()
			tc.want.auth = "Bearer made-up-rest-key"
			if len(got) != 1 || got[0].method != tc.want.method || got[0].path != tc.want.path || got[0].query != tc.want.query ||
				got[0].contentType != tc.want.contentType || got[0].accept != tc.want.accept || got[0].auth != tc.want.auth || !bytes.Equal(got[0].body, tc.want.body) {
				t.Fatalf("upstream got %+v, want %+v", got, tc.want)
			}
			if rec.format != llm.FormatOpenAIREST || !strings.EqualFold(rec.contentType, tc.ctype) || !bytes.Equal(reply, tc.reply) || rec.finish == nil {
				t.Fatalf("reply %q %q %q, want %q %q", rec.format, rec.contentType, reply, tc.ctype, tc.reply)
			}
		})
	}
}

func TestOpenAIRESTNotHere(t *testing.T) {
	for _, tc := range []struct {
		path      string
		status    int
		notHere   bool
		wantCode  string
		wantScope string
	}{
		{"files/file-1", http.StatusNotFound, true, "", ""},
		{"uploads/upload_1/complete", http.StatusNotFound, true, "", ""},
		{"files", http.StatusNotFound, true, "", ""},
		{"batches", http.StatusMethodNotAllowed, true, "", ""},
		{"files/file-1", http.StatusMethodNotAllowed, false, llm.CodeInvalidRequest, llm.ScopeRequest},
		{"uploads/upload_1/parts", http.StatusGone, false, llm.CodeInvalidRequest, llm.ScopeRequest},
		{"batches/batch_1", http.StatusBadRequest, false, llm.CodeInvalidRequest, llm.ScopeRequest},
		{"files/file-1/content", http.StatusInternalServerError, false, llm.CodeUpstream, llm.ScopeEndpoint},
	} {
		raw := `{"error":{"message":"No such File object: file-1","type":"invalid_request_error","param":"id","code":"missing"}}`
		base, seen := restUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(tc.status)
			_, _ = io.WriteString(w, raw)
		})
		_, _, err := runREST(t, restTestCall(base+"/v1", wireChat, "", false, llm.OpenAIREST{Method: http.MethodGet, Path: tc.path}))
		var e *llm.Error
		if !errors.As(err, &e) || len(seen()) != 1 {
			t.Fatalf("%s %d: err = %v", tc.path, tc.status, err)
		}
		if tc.notHere {
			if e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential || !e.Retryable || e.Status != tc.status || string(e.Raw) != raw || e.ProviderCode != "missing" {
				t.Errorf("%s %d: got %+v, want a retryable credential-scoped unsupported keeping the status and body", tc.path, tc.status, e)
			}
		} else if e.Code != tc.wantCode || e.Scope != tc.wantScope || e.Status != tc.status {
			t.Errorf("%s %d: got %+v, want %s/%s", tc.path, tc.status, e, tc.wantCode, tc.wantScope)
		}
	}
}

func TestOpenAIRESTStaysUnderBaseURL(t *testing.T) {
	base, seen := restUpstream(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	for _, p := range []string{"", "/files", "../models", "files/..%2F..%2Fadmin", "files/%2E%2E/%2E%2E/%2E%2E/admin", "files/..%5C..%5Cadmin", "files/..%5c..%5c..%5cadmin/content", "files?purpose=x", "files#x"} {
		_, _, err := runREST(t, restTestCall(base+"/v1", wireChat, "", false, llm.OpenAIREST{Method: http.MethodGet, Path: p}))
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeInvalidRequest || e.Scope != llm.ScopeRequest {
			t.Errorf("path %q: err = %v, want it refused", p, err)
		}
	}
	if got := seen(); len(got) != 0 {
		t.Fatalf("upstream got %+v", got)
	}
	_, _, err := runREST(t, restTestCall(base+"/v1", wireChat, "", false, llm.OpenAIREST{Method: http.MethodPatch, Path: "files"}))
	if err == nil || len(seen()) != 0 {
		t.Fatalf("a PATCH: err = %v", err)
	}
}

func TestOpenAIRESTNeedsAnOpenAIWire(t *testing.T) {
	base, seen := restUpstream(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	for _, wire := range []string{wireMessages, wireGemini} {
		_, _, err := runREST(t, restTestCall(base+"/v1", wire, "", false, llm.OpenAIREST{Method: http.MethodGet, Path: "files"}))
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential || !e.Retryable || e.Status != 0 {
			t.Errorf("%s wire: err = %+v", wire, err)
		}
	}
	if got := seen(); len(got) != 0 {
		t.Fatalf("upstream got %+v", got)
	}
}

func TestGenerateWithAFileThisAccountDoesNotHave(t *testing.T) {
	for _, tc := range []struct {
		status  int
		body    string
		fileID  string
		notHere bool
	}{
		{http.StatusNotFound, `{"error":{"message":"No such File object: file-abc","type":"invalid_request_error","param":null,"code":null}}`, "file-abc", true},
		{http.StatusBadRequest, `{"error":{"message":"Invalid file_id: 'file-abc'","type":"invalid_request_error","param":"messages","code":null}}`, "file-abc", true},
		{http.StatusBadRequest, `{"error":{"message":"max_tokens is too large","type":"invalid_request_error","param":"max_tokens","code":null}}`, "file-abc", false},
		{http.StatusInternalServerError, `{"error":{"message":"file-abc failed","type":"server_error"}}`, "file-abc", false},
		{http.StatusBadRequest, `{"error":{"message":"max_tokens is too large","type":"invalid_request_error","param":"max_tokens","code":null}}`, "e", false},
		{http.StatusBadRequest, `{"error":{"message":"Invalid file_id: 'token'","type":"invalid_request_error","param":"messages","code":null}}`, "token", false},
		{http.StatusNotFound, `{"error":{"message":"No such File object: file-1","type":"invalid_request_error","param":"id","code":null}}`, "file-1", true},
		{http.StatusBadRequest, `{"error":{"message":"max_tokens is too large","type":"invalid_request_error","param":"max_tokens","code":null}}`, "message", false},
		{http.StatusBadRequest, `{"error":{"message":"max_tokens is too large","type":"invalid_request_error","param":"max_tokens","code":null}}`, "invalid_request_error", false},
		{http.StatusNotFound, `{"detail":"No such file: file-abc"}`, "file-abc", true},
		{http.StatusBadRequest, `{"error":{"message":"max_tokens is too large","type":"invalid_request_error","param":"max_tokens","code":null}}`, "max_tok", false},
		{http.StatusBadRequest, `{"error":{"message":"file-abc12 is not a valid purpose for this request","type":"invalid_request_error","param":"messages","code":null}}`, "file-abc", false},
		{http.StatusNotFound, `{"error":{"message":"The model gpt-test does not exist or you do not have access to it.","type":"invalid_request_error","param":null,"code":"model_not_found"}}`, "e", false},
		{http.StatusNotFound, `{"error":{"message":"The model gpt-test cannot read file-abc","type":"invalid_request_error","param":null,"code":"model_not_found"}}`, "file-abc", false},
		{http.StatusNotFound, `{"object":"error","message":"File file-abc not found","type":"NotFoundError","param":null,"code":404}`, "file-abc", true},
		{http.StatusBadRequest, `{"object":"error","message":"max_tokens is too large","type":"BadRequestError","param":null,"code":400}`, "message", false},
		{http.StatusBadRequest, `[{"error":{"code":400,"message":"max_tokens is too large","status":"INVALID_ARGUMENT"}}]`, "INVALID_ARGUMENT", false},
	} {
		base, _ := restUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(tc.status)
			_, _ = io.WriteString(w, tc.body)
		})
		call := restTestCall(base+"/v1", wireChat, "gpt-test", false, llm.OpenAIREST{})
		call.Request = llm.Request{Model: "gpt-test", Items: []llm.Item{{Type: llm.ItemTypeMessage, Role: "user",
			Content: []llm.Part{{Type: llm.PartText, Text: "read it"}, {Type: llm.PartFile, FileID: tc.fileID}}}}}
		err := generate(context.Background(), call, nil)
		var e *llm.Error
		if !errors.As(err, &e) || e.Status != tc.status || string(e.Raw) != tc.body {
			t.Fatalf("%d: err = %+v", tc.status, err)
		}
		if got := e.Code == llm.CodeUnsupported && e.Scope == llm.ScopeCredential && e.Retryable; got != tc.notHere {
			t.Errorf("%d %s: got %+v, want not here %v", tc.status, tc.body, e, tc.notHere)
		}
	}
}

func TestAPreviousResponseThisAccountDoesNotHave(t *testing.T) {
	body := `{"model":"gpt-test","previous_response_id":"resp_abc","input":"more"}`
	runs := map[string]func(base string) error{
		"generate": func(base string) error {
			call := restTestCall(base+"/v1", wireResponses, "gpt-test", false, llm.OpenAIREST{})
			call.Request = llm.Request{Model: "gpt-test", Native: &llm.Native{Format: llm.FormatOpenAIResponses, Body: json.RawMessage(body)}}
			return generate(context.Background(), call, nil)
		},
		"compact": func(base string) error {
			call := restTestCall(base+"/v1", wireResponses, "gpt-test", false, llm.OpenAIREST{})
			call.Request = llm.Request{Model: "gpt-test", Native: &llm.Native{Format: llm.FormatOpenAIResponsesCompact, Body: json.RawMessage(body)}}
			return compactTo(context.Background(), call, &compactRecorder{})
		},
		"input_tokens": func(base string) error {
			call := restTestCall(base+"/v1", wireResponses, "gpt-test", false, llm.OpenAIREST{})
			call.Request = llm.Request{Model: "gpt-test", Native: &llm.Native{Format: llm.FormatOpenAIResponsesInputTokens, Body: json.RawMessage(body)}}
			return inputTokens(context.Background(), call, &compactRecorder{})
		},
		"background create": func(base string) error {
			_, _, err := runREST(t, restTestCall(base+"/v1", wireResponses, "gpt-test", false,
				llm.OpenAIREST{Method: http.MethodPost, Path: "responses", Body: json.RawMessage(body)}))
			return err
		},
	}
	for name, run := range runs {
		for _, tc := range []struct {
			status  int
			body    string
			notHere bool
		}{
			{http.StatusBadRequest, `{"error":{"message":"Previous response with id 'resp_abc' not found.","type":"invalid_request_error","param":"previous_response_id","code":"previous_response_not_found"}}`, true},
			{http.StatusNotFound, `{"error":{"message":"Response resp_abc not found","type":"invalid_request_error","param":null,"code":null}}`, true},
			{http.StatusBadRequest, `{"error":{"message":"Not supported on this proxy","type":"invalid_request_error","param":"previous_response_id","code":null}}`, true},
			{http.StatusBadRequest, `{"error":{"message":"previous_response_id is not supported","code":400}}`, true},
			{http.StatusBadRequest, `{"error":{"message":"max_output_tokens is too large","type":"invalid_request_error","param":"max_output_tokens","code":null}}`, false},
			{http.StatusBadRequest, `{"error":{"message":"max_output_tokens of 1 is too small to continue resp_abc","type":"invalid_request_error","param":"max_output_tokens","code":"invalid_value"}}`, false},
			{http.StatusBadRequest, `{"error":{"message":"previous_response_id and max_output_tokens of 1 cannot be used together","type":"invalid_request_error","param":"max_output_tokens","code":"invalid_value"}}`, false},
			{http.StatusInternalServerError, `{"error":{"message":"resp_abc failed","type":"server_error"}}`, false},
		} {
			base, seen := restUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			})
			err := run(base)
			var e *llm.Error
			if !errors.As(err, &e) || e.Status != tc.status || string(e.Raw) != tc.body || len(seen()) != 1 {
				t.Fatalf("%s %d: err = %+v", name, tc.status, err)
			}
			if got := e.Code == llm.CodeUnsupported && e.Scope == llm.ScopeCredential && e.Retryable; got != tc.notHere {
				t.Errorf("%s %d %s: got %+v, want not here %v", name, tc.status, tc.body, e, tc.notHere)
			}
		}
	}
}

func TestBackgroundResponseNeedsAResponsesWire(t *testing.T) {
	base, seen := restUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"resp_1","object":"response","status":"queued"}`)
	})
	create := llm.OpenAIREST{Method: http.MethodPost, Path: "responses", Body: json.RawMessage(`{"model":"alias","background":true,"input":"hi"}`)}
	_, _, err := runREST(t, restTestCall(base+"/v1", wireChat, "gpt-test", false, create))
	var e *llm.Error
	if !errors.As(err, &e) || e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential || !e.Retryable || e.Status != 0 || len(seen()) != 0 {
		t.Fatalf("a background create on a Chat wire: err = %+v", err)
	}
	if _, _, err := runREST(t, restTestCall(base+"/v1", wireChat, "", false, llm.OpenAIREST{Method: http.MethodGet, Path: "responses/resp_1"})); err != nil {
		t.Fatalf("a retrieve on a Chat wire: %v", err)
	}
	seen()
	rec, reply, err := runREST(t, restTestCall(base+"/v1", wireResponses, "gpt-test", false, create))
	got := seen()
	if err != nil || len(got) != 1 || got[0].method != http.MethodPost || got[0].path != "/v1/responses" ||
		string(got[0].body) != `{"background":true,"input":"hi","model":"gpt-test"}` || !wirecase.IsMediaType(rec.contentType, "application/json") || !strings.Contains(string(reply), "resp_1") {
		t.Fatalf("a background create on a Responses wire: %v, upstream got %+v, reply %q", err, got, reply)
	}
}

func TestAContinuationNeedsAResponsesWire(t *testing.T) {
	body := `{"model":"gpt-test","previous_response_id":"resp_abc","input":"more"}`
	turn := []llm.Item{{Type: llm.ItemTypeMessage, Role: "user", Content: []llm.Part{{Type: llm.PartText, Text: "more"}}}}
	for _, tc := range []struct {
		wire, format string
		run          func(call sdk.Call) error
	}{
		{wireChat, llm.FormatOpenAIResponses, func(call sdk.Call) error { return generate(context.Background(), call, nil) }},
		{wireMessages, llm.FormatOpenAIResponses, func(call sdk.Call) error { return generate(context.Background(), call, nil) }},
		{wireGemini, llm.FormatOpenAIResponses, func(call sdk.Call) error { return generate(context.Background(), call, nil) }},
		{wireChat, llm.FormatOpenAIResponsesCompact, func(call sdk.Call) error { return compactTo(context.Background(), call, &compactRecorder{}) }},
	} {
		for _, policy := range []string{"", llm.DropReject} {
			base, seen := restUpstream(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) })
			call := restTestCall(base+"/v1", tc.wire, "gpt-test", false, llm.OpenAIREST{})
			call.Request = llm.Request{Model: "gpt-test", Items: turn, DropPolicy: policy, Native: &llm.Native{Format: tc.format, Body: json.RawMessage(body)}}
			err := tc.run(call)
			var e *llm.Error
			refused := errors.As(err, &e) && e.Code == llm.CodeUnsupported && e.Scope == llm.ScopeCredential && e.Retryable && e.Status == 0
			if policy == llm.DropReject && (!refused || len(seen()) != 0) {
				t.Errorf("%s %s continuing resp_abc under reject: err = %+v, want a retryable credential unsupported before any upstream call", tc.wire, tc.format, err)
			}
			if policy == "" && (refused || len(seen()) != 1) {
				t.Errorf("%s %s continuing resp_abc under report: err = %+v, want it sent upstream with the loss reported", tc.wire, tc.format, err)
			}
		}
	}
}
