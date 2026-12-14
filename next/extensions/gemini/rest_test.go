package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/conformance"
	"github.com/stdotwork/pluxy/next/extensions/gemini/geminitest"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type restFixture struct {
	ext  *host.Extension
	srv  *geminitest.Server
	a, b protocol.Account
}

func newRESTFixture(t *testing.T, settings map[string]any) restFixture {
	t.Helper()
	srv := geminitest.New(t)
	ext, err := host.Start(conformance.BuildExtension(t, "pluxy-extension.json", "."), host.Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	if settings == nil {
		settings = map[string]any{}
	}
	settings["base_url"] = srv.URL
	raw, _ := json.Marshal(settings)
	account := func(id string) protocol.Account {
		return protocol.Account{ID: id, Settings: raw, Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: srv.IssueKey()}}
	}
	return restFixture{ext: ext, srv: srv, a: account("gemini-a"), b: account("gemini-b")}
}

type restReply struct {
	contentType string
	body        string
	err         *llm.Error
}

func (f restFixture) call(t *testing.T, acct protocol.Account, model string, rc llm.GeminiREST, headers map[string]string) restReply {
	t.Helper()
	if rc.Body == nil {
		rc.Body = json.RawMessage("null")
	}
	raw, _ := json.Marshal(rc)
	req := llm.Request{Model: model, Native: &llm.Native{Format: llm.FormatGeminiREST, Body: raw, Headers: headers}}
	s := f.ext.Endpoint(context.Background(), acct, req)
	defer s.Close()
	var out restReply
	for {
		ev := s.Next()
		switch ev.Type {
		case llm.EventError:
			out.err = ev.Error
			return out
		case llm.EventResponseStart:
			if ev.Response.Format != llm.FormatGeminiREST {
				t.Fatalf("response.start format %q, want %q", ev.Response.Format, llm.FormatGeminiREST)
			}
			var start llm.EndpointReply
			_ = json.Unmarshal(ev.Response.Raw, &start)
			out.contentType = start.ContentType
		case llm.EventNative:
			var piece string
			if err := json.Unmarshal(ev.Raw, &piece); err != nil {
				t.Fatal(err)
			}
			out.body += piece
		case llm.EventFinish:
			if ev.Usage != nil {
				t.Errorf("a gemini.rest reply reported usage %+v", ev.Usage)
			}
			return out
		default:
			t.Fatalf("unexpected event %+v", ev)
		}
	}
}

func (r restReply) ok(t *testing.T) map[string]any {
	t.Helper()
	if r.err != nil {
		t.Fatalf("call failed: %+v", r.err)
	}
	if r.contentType != "application/json" {
		t.Fatalf("content type %q, want application/json", r.contentType)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(r.body), &m); err != nil {
		t.Fatalf("reply %q is not a JSON object: %v", r.body, err)
	}
	return m
}

func (r restReply) notHere(t *testing.T, status int) {
	t.Helper()
	e := r.err
	if e == nil {
		t.Fatalf("call answered %q, want the account to say it does not hold the resource", r.body)
	}
	if e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential || !e.Retryable || e.Status != status {
		t.Fatalf("error = %+v, want retryable credential-scoped unsupported with status %d", e, status)
	}
	var g struct {
		Error struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(e.Raw, &g) != nil || g.Error.Code != status {
		t.Errorf("raw = %s, want Google's own error body", e.Raw)
	}
}

func TestGeminiRESTCachedContentsLiveOnTheKeyThatMadeThem(t *testing.T) {
	f := newRESTFixture(t, nil)
	made := f.call(t, f.a, "gemini-2.5-flash", llm.GeminiREST{Method: "POST", Version: "v1beta", Path: "cachedContents",
		Body: json.RawMessage(`{"model":"models/flash-alias","contents":[{"role":"user","parts":[{"text":"a long document"}]}],"ttl":"300s"}`)}, nil).ok(t)
	name, _ := made["name"].(string)
	if !strings.HasPrefix(name, "cachedContents/") || made["model"] != "models/gemini-2.5-flash" {
		t.Fatalf("created %v, want a cachedContents name and the account's model name", made)
	}

	got := f.call(t, f.a, "", llm.GeminiREST{Method: "GET", Version: "v1beta", Path: name}, nil).ok(t)
	if got["name"] != name {
		t.Errorf("GET on the key that made it = %v", got)
	}
	f.call(t, f.b, "", llm.GeminiREST{Method: "GET", Version: "v1beta", Path: name}, nil).notHere(t, http.StatusForbidden)
	f.call(t, f.b, "", llm.GeminiREST{Method: "PATCH", Version: "v1beta", Path: name, Body: json.RawMessage(`{"ttl":"600s"}`)}, nil).notHere(t, http.StatusForbidden)

	patched := f.call(t, f.a, "", llm.GeminiREST{Method: "PATCH", Version: "v1beta", Path: name, Query: map[string]string{"updateMask": "ttl"},
		Body: json.RawMessage(`{"ttl":"600s"}`)}, nil).ok(t)
	if patched["expireTime"] != "2027-01-31T00:00:00Z" {
		t.Errorf("PATCH = %v", patched)
	}
	listA := f.call(t, f.a, "", llm.GeminiREST{Method: "GET", Version: "v1beta", Path: "cachedContents"}, nil).ok(t)
	listB := f.call(t, f.b, "", llm.GeminiREST{Method: "GET", Version: "v1beta", Path: "cachedContents"}, nil).ok(t)
	if a, _ := listA["cachedContents"].([]any); len(a) != 1 {
		t.Errorf("list on the key that made it = %v, want the one cache", listA)
	}
	if b, _ := listB["cachedContents"].([]any); len(b) != 0 {
		t.Errorf("list on another key = %v, want none", listB)
	}
	if del := f.call(t, f.a, "", llm.GeminiREST{Method: "DELETE", Version: "v1beta", Path: name}, nil).ok(t); len(del) != 0 {
		t.Errorf("DELETE = %v, want {}", del)
	}
	f.call(t, f.a, "", llm.GeminiREST{Method: "GET", Version: "v1beta", Path: name}, nil).notHere(t, http.StatusForbidden)

	for _, c := range f.srv.ResourceCalls() {
		if c.Key != f.a.Credential.APIKey && c.Key != f.b.Credential.APIKey {
			t.Errorf("call %+v carried a key that is neither account's", c)
		}
	}
}

func TestGeminiRESTBatches(t *testing.T) {
	f := newRESTFixture(t, nil)
	op := f.call(t, f.a, "gemini-2.5-flash", llm.GeminiREST{Method: "POST", Version: "v1beta", Path: "models/flash-alias:batchGenerateContent",
		Body: json.RawMessage(`{"batch":{"model":"models/flash-alias","displayName":"b","inputConfig":{"requests":{"requests":[{"request":{"contents":[{"parts":[{"text":"hi"}]}]}}]}}}}`)}, nil).ok(t)
	name, _ := op["name"].(string)
	meta, _ := op["metadata"].(map[string]any)
	if !strings.HasPrefix(name, "batches/") || meta["model"] != "models/gemini-2.5-flash" {
		t.Fatalf("batch = %v, want a batches name made on the account's model", op)
	}
	calls := f.srv.ResourceCalls()
	if last := calls[len(calls)-1]; last.Path != "models/gemini-2.5-flash:batchGenerateContent" {
		t.Errorf("upstream path = %q, want the account's model in it", last.Path)
	}

	f.call(t, f.b, "", llm.GeminiREST{Method: "GET", Version: "v1beta", Path: name}, nil).notHere(t, http.StatusNotFound)
	f.call(t, f.b, "", llm.GeminiREST{Method: "POST", Version: "v1beta", Path: name + ":cancel"}, nil).notHere(t, http.StatusNotFound)
	if got := f.call(t, f.a, "", llm.GeminiREST{Method: "POST", Version: "v1beta", Path: name + ":cancel"}, nil).ok(t); len(got) != 0 {
		t.Errorf("cancel = %v, want {}", got)
	}
	list := f.call(t, f.a, "", llm.GeminiREST{Method: "GET", Version: "v1", Path: "batches"}, nil).ok(t)
	if ops, _ := list["operations"].([]any); len(ops) != 1 {
		t.Errorf("list = %v, want the one batch", list)
	}

	embed := f.call(t, f.a, "gemini-embedding-001", llm.GeminiREST{Method: "POST", Version: "v1beta", Path: "models/gemini-embedding-001:asyncBatchEmbedContent",
		Body: json.RawMessage(`{"batch":{"displayName":"e","inputConfig":{"requests":{"requests":[]}}}}`)}, nil).ok(t)
	if n, _ := embed["name"].(string); !strings.HasPrefix(n, "batches/") {
		t.Errorf("embedding batch = %v", embed)
	}
}

func TestGeminiRESTInteractionsByID(t *testing.T) {
	f := newRESTFixture(t, map[string]any{"interactions": true})
	created := f.call(t, f.a, "", llm.GeminiREST{Method: "POST", Version: "v1beta", Path: "interactions",
		Body: json.RawMessage(`{"model":"gemini-2.5-flash","input":"hi","background":true}`)}, nil).ok(t)
	id, _ := created["id"].(string)
	if id == "" || created["status"] != "in_progress" {
		t.Fatalf("created %v", created)
	}
	got := f.call(t, f.a, "", llm.GeminiREST{Method: "GET", Version: "v1beta", Path: "interactions/" + id}, map[string]string{"api-revision": "2026-01-15"}).ok(t)
	if got["id"] != id {
		t.Errorf("GET = %v", got)
	}
	f.call(t, f.b, "", llm.GeminiREST{Method: "GET", Version: "v1beta", Path: "interactions/" + id}, nil).notHere(t, http.StatusNotFound)

	stream := f.call(t, f.a, "", llm.GeminiREST{Method: "GET", Version: "v1beta", Path: "interactions/" + id, Query: map[string]string{"stream": "true"}}, nil)
	if stream.err != nil || stream.contentType != "text/event-stream" ||
		!strings.HasPrefix(stream.body, "event: interaction.start\n") || !strings.Contains(stream.body, "event: interaction.complete\n") {
		t.Errorf("stream = %+v, want the events relayed with their names", stream)
	}
	cancelled := f.call(t, f.a, "", llm.GeminiREST{Method: "POST", Version: "v1beta", Path: "interactions/" + id + "/cancel"}, nil).ok(t)
	if cancelled["status"] != "cancelled" {
		t.Errorf("cancel = %v", cancelled)
	}
	if del := f.call(t, f.a, "", llm.GeminiREST{Method: "DELETE", Version: "v1beta", Path: "interactions/" + id}, nil).ok(t); len(del) != 0 {
		t.Errorf("DELETE = %v, want {}", del)
	}

	off := newRESTFixture(t, map[string]any{"interactions": false})
	r := off.call(t, off.a, "", llm.GeminiREST{Method: "GET", Version: "v1beta", Path: "interactions/" + id}, nil)
	if r.err == nil || r.err.Code != llm.CodeUnsupported || r.err.Scope != llm.ScopeCredential || !r.err.Retryable {
		t.Errorf("an account with interactions off answered %+v, want retryable credential-scoped unsupported", r)
	}
	if n := len(off.srv.ResourceCalls()); n != 0 {
		t.Errorf("an account with interactions off made %d upstream calls", n)
	}
}

func TestGeminiRESTRefusals(t *testing.T) {
	ts := geminitest.New(t)
	key := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: ts.IssueKey()}
	run := func(settings string, rc llm.GeminiREST) *llm.Error {
		t.Helper()
		if rc.Body == nil {
			rc.Body = json.RawMessage("null")
		}
		raw, _ := json.Marshal(rc)
		call := endpointCall(settings, llm.FormatGeminiREST, string(raw))
		call.Account.Credential = key
		err := endpoint(context.Background(), call, nil)
		var e *llm.Error
		if !errors.As(err, &e) {
			t.Fatalf("err = %v, want an *llm.Error", err)
		}
		return e
	}
	plain := `{"base_url":"` + ts.URL + `"}`
	for _, rc := range []llm.GeminiREST{
		{Method: "PUT", Version: "v1beta", Path: "files/f1"},
		{Method: "GET", Version: "v2", Path: "files/f1"},
		{Method: "GET", Version: "v1beta", Path: "../models"},
		{Method: "GET", Version: "v1beta", Path: "/files"},
		{Method: "GET", Version: "v1beta", Path: "files//f1"},
	} {
		if e := run(plain, rc); e.Code != llm.CodeInvalidRequest || e.Scope != llm.ScopeRequest {
			t.Errorf("%+v: error %+v, want an invalid request", rc, e)
		}
	}
	if e := run(`{"base_url":"`+ts.URL+`","vertex":{}}`, llm.GeminiREST{Method: "GET", Version: "v1beta", Path: "files/f1"}); e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential || !e.Retryable {
		t.Errorf("Vertex account: error %+v, want retryable credential-scoped unsupported", e)
	}
	if n := len(ts.ResourceCalls()); n != 0 {
		t.Errorf("refused calls reached the upstream %d times", n)
	}
}

func TestRESTURL(t *testing.T) {
	u, e := restURL("https://gl.example.test/base", llm.GeminiREST{Version: "v1", Path: "files", Query: map[string]string{"pageSize": "2", "pageToken": "a b"}}, "files")
	if e != nil || u != "https://gl.example.test/base/v1/files?pageSize=2&pageToken=a+b" {
		t.Errorf("restURL = %q, %v", u, e)
	}
}

func TestGeminiRESTResumableUpload(t *testing.T) {
	f := newRESTFixture(t, nil)
	upload := func(acct protocol.Account, url string, data []byte, headers map[string]string) restReply {
		t.Helper()
		rc := llm.GeminiREST{Method: "POST", Version: "v1beta", Path: "files", Upload: &llm.GeminiUpload{URL: url, Data: base64.StdEncoding.EncodeToString(data)}}
		if url == "" && data == nil {
			rc.Body = json.RawMessage(`{"file":{"displayName":"notes"}}`)
		}
		return f.call(t, acct, "", rc, headers)
	}
	reply := func(r restReply) llm.GeminiUploadReply {
		t.Helper()
		if r.err != nil {
			t.Fatalf("upload call failed: %+v", r.err)
		}
		var u llm.GeminiUploadReply
		if err := json.Unmarshal([]byte(r.body), &u); err != nil {
			t.Fatalf("reply %q is not an upload reply: %v", r.body, err)
		}
		return u
	}
	started := reply(upload(f.a, "", nil, map[string]string{"x-goog-upload-protocol": "resumable", "x-goog-upload-command": "start",
		"x-goog-upload-header-content-length": "10", "x-goog-upload-header-content-type": "text/plain", "content-type": "application/json"}))
	if started.Status != "active" || !strings.HasPrefix(started.URL, f.srv.URL+"/upload/v1beta/files?upload_id=") {
		t.Fatalf("start = %+v", started)
	}
	first := reply(upload(f.a, started.URL, []byte("01234"), map[string]string{"x-goog-upload-command": "upload", "x-goog-upload-offset": "0"}))
	if first.Status != "active" || string(first.Body) != "null" {
		t.Errorf("first chunk = %+v", first)
	}
	last := reply(upload(f.a, started.URL, []byte("56789"), map[string]string{"x-goog-upload-command": "upload, finalize", "x-goog-upload-offset": "5"}))
	var made struct {
		File struct{ Name, DisplayName, MimeType string }
	}
	if err := json.Unmarshal(last.Body, &made); err != nil || last.Status != "final" || made.File.DisplayName != "notes" || made.File.MimeType != "text/plain" {
		t.Fatalf("last chunk = %+v (%s)", last, last.Body)
	}
	if got := string(f.srv.UploadedBytes(made.File.Name)); got != "0123456789" {
		t.Errorf("the upstream holds %q", got)
	}
	if got := f.call(t, f.a, "", llm.GeminiREST{Method: "GET", Version: "v1beta", Path: made.File.Name}, nil).ok(t); got["name"] != made.File.Name {
		t.Errorf("GET of the uploaded file = %v", got)
	}

	calls := len(f.srv.ResourceCalls())
	for _, u := range []string{
		"https://elsewhere.example.test/upload/v1beta/files?upload_id=x",
		f.srv.URL + "/upload/../v1beta/models/gemini-2.5-flash:generateContent",
		f.srv.URL + "/upload/%2e%2e/v1beta/files",
		f.srv.URL + "/upload/./v1beta/files?upload_id=x",
		f.srv.URL + "/upload//v1beta/files?upload_id=x",
	} {
		off := upload(f.a, u, []byte("x"), map[string]string{"x-goog-upload-command": "upload, finalize", "x-goog-upload-offset": "0"})
		if off.err == nil || off.err.Code != llm.CodeInvalidRequest {
			t.Errorf("a chunk for the upload URL %s: %+v, want an invalid request", u, off)
		}
	}
	if n := len(f.srv.ResourceCalls()); n != calls {
		t.Errorf("chunks for upload URLs off the account's upload path reached the upstream %d times", n-calls)
	}
}

func TestGeminiRESTMultipartUpload(t *testing.T) {
	f := newRESTFixture(t, nil)
	body := "--b\r\nContent-Type: application/json\r\n\r\n{\"file\":{\"displayName\":\"pic\"}}\r\n--b\r\nContent-Type: image/png\r\n\r\n\x89PNG\x00\xff\r\n--b--\r\n"
	rc := llm.GeminiREST{Method: "POST", Version: "v1", Path: "files", Upload: &llm.GeminiUpload{Data: base64.StdEncoding.EncodeToString([]byte(body))}}
	r := f.call(t, f.a, "", rc, map[string]string{"x-goog-upload-protocol": "multipart", "content-type": "multipart/related; boundary=b"})
	if r.err != nil {
		t.Fatalf("multipart: %+v", r.err)
	}
	var u llm.GeminiUploadReply
	_ = json.Unmarshal([]byte(r.body), &u)
	var made struct {
		File struct{ Name, DisplayName, MimeType string }
	}
	if json.Unmarshal(u.Body, &made) != nil || u.Status != "final" || made.File.DisplayName != "pic" || made.File.MimeType != "image/png" {
		t.Fatalf("multipart = %s", r.body)
	}
	if got := f.srv.UploadedBytes(made.File.Name); string(got) != "\x89PNG\x00\xff" {
		t.Errorf("the upstream holds %q", got)
	}
}
