package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type restUpstream struct {
	mu          sync.Mutex
	n           int
	team        map[string]string
	owner       map[string]string
	tried       []string
	calls       []llm.OpenAIREST
	reqs        []llm.Request
	missing     func(account string) bool
	timeout     func(account string) bool
	content     []byte
	pause       time.Duration
	refuse      func(account string) bool
	cannotCount func(account string) bool
	passthrough bool
}

func newRESTUpstream(team map[string]string) *restUpstream {
	return &restUpstream{team: team, owner: map[string]string{}}
}

type slowEvents struct {
	events
	pause time.Duration
}

func (s *slowEvents) Next() llm.Event {
	time.Sleep(s.pause)
	return s.events.Next()
}

func restFail(e *llm.Error) route.Stream {
	return &events{evs: []llm.Event{{Type: llm.EventError, Error: e}}}
}

func restReply(contentType string, pieces ...string) []llm.Event {
	evs := bodyReply(contentType, pieces...)
	evs[0].Response.Format = llm.FormatOpenAIREST
	return evs
}

func (u *restUpstream) endpoint(_ context.Context, _ string, a protocol.Account, req llm.Request) route.Stream {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.tried = append(u.tried, a.ID)
	u.reqs = append(u.reqs, req)
	if req.Native != nil && (req.Native.Format == llm.FormatOpenAIResponsesCompact || req.Native.Format == llm.FormatOpenAIResponsesInputTokens) {
		if u.cannotCount != nil && u.cannotCount(a.ID) && req.Native.Format == llm.FormatOpenAIResponsesInputTokens {
			return restFail(&llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true,
				Message: "this account's upstream speaks Chat Completions, which has no Responses input token count endpoint"})
		}
		if prev := previousResponse(req.Native.Body); prev != "" && u.owner[prev] != u.team[a.ID] {
			return restFail(previousNotHere(prev))
		}
		evs := bodyReply("application/json", `{"object":"response.compaction"}`)
		evs[0].Response.Format = req.Native.Format
		return &events{evs: evs}
	}
	if u.refuse != nil && u.refuse(a.ID) {
		return restFail(&llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true,
			Message: "this account's upstream speaks Chat Completions, which does not serve background responses"})
	}
	team, serves := u.team[a.ID]
	if !serves || req.Native == nil || req.Native.Format != llm.FormatOpenAIREST {
		return restFail(&llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true, Message: "not served"})
	}
	var call llm.OpenAIREST
	if err := json.Unmarshal(req.Native.Body, &call); err != nil {
		return restFail(&llm.Error{Code: llm.CodeInvalidRequest, Message: err.Error()})
	}
	u.calls = append(u.calls, call)
	if u.missing != nil && u.missing(a.ID) {
		return restFail(&llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true, Status: http.StatusNotFound,
			Message: "Not Found", Raw: json.RawMessage(`{"detail":"Not Found"}`)})
	}
	if u.timeout != nil && u.timeout(a.ID) {
		return restFail(&llm.Error{Code: llm.CodeExtensionTimeout, Status: http.StatusGatewayTimeout, Scope: llm.ScopeEndpoint, Retryable: true, Message: "timed out"})
	}
	reply := func(body string) route.Stream { return &events{evs: restReply("application/json", body)} }
	made := func(prefix string) string {
		u.n++
		id := fmt.Sprintf("%s%d", prefix, u.n)
		u.owner[id] = team
		return id
	}
	segments := strings.Split(call.Path, "/")
	id := ""
	if len(segments) > 1 {
		id = segments[1]
		if u.owner[id] != team {
			return restFail(&llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true, Status: http.StatusNotFound,
				Message: "No such object: " + id, Raw: json.RawMessage(`{"error":{"message":"No such object: ` + id + `","type":"invalid_request_error","param":"id","code":null}}`)})
		}
	}
	op := call.Method + " " + segments[0]
	if id != "" {
		op += "/{id}"
	}
	if len(segments) > 2 {
		op += "/" + strings.Join(segments[2:], "/")
	}
	switch op {
	case "POST files":
		return reply(`{"id":"` + made("file-") + `","object":"file","expires_at":` + fmt.Sprint(time.Now().Add(time.Hour).Unix()) + `}`)
	case "GET files", "GET batches":
		prefix := map[string]string{"files": "file-", "batches": "batch_"}[segments[0]]
		var ids []string
		for id, owner := range u.owner {
			if owner == team && strings.HasPrefix(id, prefix) {
				ids = append(ids, `{"id":"`+id+`"}`)
			}
		}
		sort.Strings(ids)
		return reply(`{"object":"list","data":[` + strings.Join(ids, ",") + `]}`)
	case "GET files/{id}":
		return reply(`{"id":"` + id + `","object":"file"}`)
	case "GET files/{id}/content":
		if u.pause > 0 {
			return &slowEvents{events: events{evs: restReply("text/event-stream", "data: one\n\n", "data: two\n\n")}, pause: u.pause}
		}
		encoded := base64.StdEncoding.EncodeToString(u.content)
		var pieces []string
		for len(encoded) > 7 {
			pieces, encoded = append(pieces, encoded[:7]), encoded[7:]
		}
		return &events{evs: restReply("application/octet-stream", append(pieces, encoded)...)}
	case "DELETE files/{id}":
		delete(u.owner, id)
		return reply(`{"id":"` + id + `","object":"file","deleted":true}`)
	case "POST uploads":
		return reply(`{"id":"` + made("upload_") + `","object":"upload","status":"pending"}`)
	case "POST uploads/{id}/parts":
		return reply(`{"id":"part_1","object":"upload.part","upload_id":"` + id + `"}`)
	case "POST uploads/{id}/complete":
		return reply(`{"id":"` + id + `","object":"upload","status":"completed","file":{"id":"` + made("file-") + `","object":"file"}}`)
	case "POST uploads/{id}/cancel":
		return reply(`{"id":"` + id + `","object":"upload","status":"cancelled"}`)
	case "POST batches":
		var body struct {
			InputFileID string `json:"input_file_id"`
		}
		_ = json.Unmarshal(call.Body, &body)
		return reply(`{"id":"` + made("batch_") + `","object":"batch","input_file_id":"` + body.InputFileID + `","output_file_id":null}`)
	case "POST responses":
		var body struct {
			Stream             bool   `json:"stream"`
			PreviousResponseID string `json:"previous_response_id"`
		}
		_ = json.Unmarshal(call.Body, &body)
		if body.PreviousResponseID != "" && u.owner[body.PreviousResponseID] != team {
			return restFail(previousNotHere(body.PreviousResponseID))
		}
		id := made("resp_")
		if body.Stream {
			return &events{evs: restReply("text/event-stream", `event: response.created`+"\r\n"+`data: {"type":"response.created","sequence_number":0,"response":{"id":"`,
				id+`","object":"response","status":"queued","background":true}}`+"\r\n", "\r\n", "event: response.queued\ndata: {\"sequence_number\":1}\n\n")}
		}
		return reply(`{"id":"` + id + `","object":"response","status":"queued","background":true}`)
	case "GET responses/{id}":
		if strings.Contains(call.Query, "stream=true") {
			return &slowEvents{events: events{evs: restReply("text/event-stream", "data: {\"sequence_number\":3}\n\n", "data: {\"sequence_number\":4}\n\n")}, pause: u.pause}
		}
		return reply(`{"id":"` + id + `","object":"response","status":"completed"}`)
	case "DELETE responses/{id}":
		delete(u.owner, id)
		return reply(`{"id":"` + id + `","object":"response.deleted","deleted":true}`)
	case "POST responses/{id}/cancel":
		return reply(`{"id":"` + id + `","object":"response","status":"cancelled"}`)
	case "GET responses/{id}/input_items":
		return reply(`{"object":"list","data":[{"id":"msg_1","type":"message"}],"has_more":false}`)
	case "GET batches/{id}", "POST batches/{id}/cancel":
		out := "file-out-" + id
		u.owner[out] = team
		return reply(`{"id":"` + id + `","object":"batch","status":"completed","output_file_id":"` + out + `","error_file_id":null}`)
	}
	return restFail(&llm.Error{Code: llm.CodeInternal, Message: "the fake upstream has no route " + call.Method + " " + call.Path})
}

func (u *restUpstream) generate(_ context.Context, _ string, a protocol.Account, req llm.Request) route.Stream {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.tried = append(u.tried, a.ID)
	u.reqs = append(u.reqs, req)
	team := u.team[a.ID]
	if u.refuse != nil && u.refuse(a.ID) && req.DropPolicy == llm.DropReject {
		return restFail(&llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true,
			Message: "this account's upstream speaks Chat Completions, which cannot continue a stored response (previous_response_id)"})
	}
	if prev := previousResponse(req.Native.Body); prev != "" && u.owner[prev] != team {
		return restFail(previousNotHere(prev))
	}
	u.n++
	id := fmt.Sprintf("resp_upstream%d", u.n)
	if !bytes.Contains(req.Native.Body, []byte(`"store":false`)) {
		u.owner[id] = team
	}
	evs := hello(req)
	evs[0].Response = &llm.ResponseInfo{ID: id, Model: req.Model, Format: llm.FormatOpenAIResponses,
		Translation: &llm.Translation{From: llm.FormatOpenAIResponses, To: llm.FormatOpenAIResponses, Passthrough: u.passthrough}}
	return &events{evs: evs}
}

func previousResponse(body []byte) string {
	var req struct {
		PreviousResponseID string `json:"previous_response_id"`
	}
	_ = json.Unmarshal(body, &req)
	return req.PreviousResponseID
}

func previousNotHere(id string) *llm.Error {
	msg := "Previous response with id '" + id + "' not found."
	return &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true, Status: http.StatusBadRequest,
		ProviderCode: "previous_response_not_found", Message: msg,
		Raw: json.RawMessage(`{"error":{"message":"` + msg + `","type":"invalid_request_error","param":"previous_response_id","code":"previous_response_not_found"}}`)}
}

func (u *restUpstream) take() ([]string, []llm.OpenAIREST) {
	u.mu.Lock()
	defer u.mu.Unlock()
	tried, calls := u.tried, u.calls
	u.tried, u.calls, u.reqs = nil, nil, nil
	return tried, calls
}

func restAccount(id string, priority int) route.Account {
	return route.Account{ID: id, Extension: "pluxy/openai-compatible", Kind: protocol.CredentialAPIKey, Priority: priority,
		Models: []route.ModelEntry{{Name: "gpt-test"}}}
}

func restGeneration(t *testing.T, u *restUpstream, gen route.AttemptFunc, state *route.State, accounts ...route.Account) *Generation {
	t.Helper()
	if gen == nil {
		gen = func(context.Context, string, protocol.Account, llm.Request) route.Stream {
			t.Error("a resource request went to generate")
			return restFail(&llm.Error{Code: llm.CodeInternal})
		}
	}
	router, err := route.New(route.Config{}, accounts, gen, state)
	if err != nil {
		t.Fatal(err)
	}
	return &Generation{Config: &Config{ClientKeys: []string{"k"}}, Router: router, Attempt: gen, Endpoint: u.endpoint}
}

func restCall(h http.Handler, method, path, contentType string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(method, path, bytes.NewReader(body))
	r.Header.Set("Authorization", "Bearer k")
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	h.ServeHTTP(w, r)
	return w
}

func replyID(t *testing.T, w *httptest.ResponseRecorder, path ...string) string {
	t.Helper()
	var reply map[string]json.RawMessage
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &reply) != nil {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	for _, field := range path {
		_ = json.Unmarshal(reply[field], &reply)
	}
	var id string
	_ = json.Unmarshal(reply["id"], &id)
	if id == "" {
		t.Fatalf("no id in %s", w.Body)
	}
	return id
}

func multipartBody(t *testing.T, fields map[string]string, file []byte) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	part, err := mw.CreateFormFile("file", "batch.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(file)
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), mw.FormDataContentType()
}

func allBytes() []byte {
	b := make([]byte, 0, 1024)
	for i := range 1024 {
		b = append(b, byte(i*7))
	}
	return b
}

func onlyTried(t *testing.T, u *restUpstream, what string, want string) []llm.OpenAIREST {
	t.Helper()
	tried, calls := u.take()
	if len(tried) != 1 || tried[0] != want {
		t.Fatalf("%s went to %v, want only %s", what, tried, want)
	}
	return calls
}

func TestOpenAIFilesStayOnTheirAccount(t *testing.T) {
	u := newRESTUpstream(map[string]string{"a": "team-a", "b": "team-b"})
	u.content = allBytes()
	state := route.NewState()
	src := &swapSource{}
	src.g.Store(restGeneration(t, u, nil, state, restAccount("a", 0), restAccount("b", 0)))
	h := NewHandler(src, nil)

	for _, maker := range []string{"a", "b"} {
		upload, contentType := multipartBody(t, map[string]string{"purpose": "batch"}, []byte("{\"custom_id\":\"1\"}\n\x00\xff"))
		w := restCall(h, http.MethodPost, "/v1/files", contentType, upload, map[string]string{PinHeader: state.PublicID(maker)})
		id := replyID(t, w)
		calls := onlyTried(t, u, "the upload", maker)
		sent := calls[0]
		if sent.Method != http.MethodPost || sent.Path != "files" || string(sent.Body) != "null" || sent.Raw == nil || sent.Raw.ContentType != contentType {
			t.Fatalf("upload call = %+v", sent)
		}
		if got, err := base64.StdEncoding.DecodeString(sent.Raw.Data); err != nil || !bytes.Equal(got, upload) {
			t.Fatalf("the multipart body did not pass through byte for byte: %v", err)
		}

		for range 2 {
			w = restCall(h, http.MethodGet, "/v1/files/"+id+"?include=x", "", nil, nil)
			calls = onlyTried(t, u, "a retrieve", maker)
			if w.Code != http.StatusOK || calls[0].Path != "files/"+id || calls[0].Query != "include=x" || calls[0].Method != http.MethodGet {
				t.Fatalf("retrieve: %d %s, call %+v", w.Code, w.Body, calls[0])
			}
		}
		w = restCall(h, http.MethodGet, "/v1/files/"+id+"/content", "", nil, nil)
		onlyTried(t, u, "the content", maker)
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/octet-stream" || !bytes.Equal(w.Body.Bytes(), u.content) {
			t.Fatalf("content: %d %q, %d bytes, want the file's %d bytes", w.Code, w.Header().Get("Content-Type"), w.Body.Len(), len(u.content))
		}
		w = restCall(h, http.MethodDelete, "/v1/files/"+id, "", nil, nil)
		onlyTried(t, u, "the delete", maker)
		if w.Code != http.StatusOK {
			t.Fatalf("delete: %d %s", w.Code, w.Body)
		}

		w = restCall(h, http.MethodGet, "/v1/files/"+id, "", nil, nil)
		tried, _ := u.take()
		slices.Sort(tried)
		if w.Code != http.StatusNotFound || !slices.Equal(tried, []string{"a", "b"}) {
			t.Fatalf("a deleted file: %d %s after %v, want 404 after asking every account", w.Code, w.Body, tried)
		}
		var missing struct {
			Error struct {
				Message string `json:"message"`
				Type    string `json:"type"`
				Param   string `json:"param"`
				Code    string `json:"code"`
			} `json:"error"`
		}
		if json.Unmarshal(w.Body.Bytes(), &missing) != nil || missing.Error.Message != "No such object: "+id ||
			missing.Error.Type != "invalid_request_error" || missing.Error.Param != "id" || missing.Error.Code != "not_found" {
			t.Fatalf("not found body = %s, want the upstream's 404 in OpenAI's shape", w.Body)
		}
	}
	if blocks := state.Saved(time.Now()); len(blocks) != 0 {
		t.Fatalf("accounts that answered not found were held back: %+v", blocks)
	}

	id := replyID(t, restCall(h, http.MethodPost, "/v1/files", "text/plain", []byte("x"), map[string]string{PinHeader: state.PublicID("a")}))
	u.take()
	w := restCall(h, http.MethodGet, "/v1/files/"+id, "", nil, map[string]string{PinHeader: state.PublicID("b")})
	if tried, _ := u.take(); w.Code != http.StatusNotFound || len(tried) != 1 || tried[0] != "b" {
		t.Fatalf("a retrieve pinned by the client to b: %d %s after %v", w.Code, w.Body, tried)
	}

	u.owner["file-listed"] = "team-b"
	if w := restCall(h, http.MethodGet, "/v1/files?purpose=batch", "", nil, map[string]string{PinHeader: state.PublicID("b")}); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "file-listed") {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	u.take()
	restCall(h, http.MethodGet, "/v1/files/file-listed", "", nil, nil)
	onlyTried(t, u, "a retrieve of a listed file", "b")
}

func TestOpenAIUploadsAndBatchesStayOnTheirAccount(t *testing.T) {
	u := newRESTUpstream(map[string]string{"a": "team-a", "b": "team-b"})
	state := route.NewState()
	src := &swapSource{}
	src.g.Store(restGeneration(t, u, nil, state, restAccount("a", 10), restAccount("b", 0)))
	h := NewHandler(src, nil)
	pinB := map[string]string{PinHeader: state.PublicID("b")}

	upload := replyID(t, restCall(h, http.MethodPost, "/v1/uploads", "application/json", []byte(`{"filename":"in.jsonl","purpose":"batch","bytes":3,"mime_type":"text/jsonl"}`), pinB))
	if calls := onlyTried(t, u, "the upload create", "b"); string(calls[0].Body) == "null" || calls[0].Raw != nil {
		t.Fatalf("a JSON body went as %+v", calls[0])
	}
	part, contentType := multipartBody(t, nil, []byte("abc"))
	if w := restCall(h, http.MethodPost, "/v1/uploads/"+upload+"/parts", contentType, part, nil); w.Code != http.StatusOK {
		t.Fatalf("part: %d %s", w.Code, w.Body)
	}
	onlyTried(t, u, "the part", "b")
	file := replyID(t, restCall(h, http.MethodPost, "/v1/uploads/"+upload+"/complete", "application/json", []byte(`{"part_ids":["part_1"]}`), nil), "file")
	onlyTried(t, u, "the complete", "b")
	restCall(h, http.MethodGet, "/v1/files/"+file, "", nil, nil)
	onlyTried(t, u, "the completed upload's file", "b")

	batch := replyID(t, restCall(h, http.MethodPost, "/v1/batches", "application/json",
		[]byte(`{"input_file_id":"`+file+`","endpoint":"/v1/chat/completions","completion_window":"24h"}`), nil))
	onlyTried(t, u, "a batch on b's file", "b")
	for _, call := range []struct{ method, path string }{{http.MethodGet, "/v1/batches/" + batch}, {http.MethodPost, "/v1/batches/" + batch + "/cancel"}} {
		w := restCall(h, call.method, call.path, "", nil, nil)
		onlyTried(t, u, call.path, "b")
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", call.path, w.Code, w.Body)
		}
	}
	w := restCall(h, http.MethodGet, "/v1/files/file-out-"+batch+"/content", "", nil, nil)
	onlyTried(t, u, "the batch's output file", "b")
	if w.Code != http.StatusOK {
		t.Fatalf("output file: %d %s", w.Code, w.Body)
	}

	replyID(t, restCall(h, http.MethodPost, "/v1/batches", "application/json", []byte(`{"input_file_id":"file-unknown"}`), nil))
	onlyTried(t, u, "a batch on a file core does not know", "a")
}

func TestOpenAIRESTFindsAResourceCoreDoesNotKnow(t *testing.T) {
	u := newRESTUpstream(map[string]string{"a": "team-a", "b": "team-b"})
	state := route.NewState()
	src := &swapSource{}
	src.g.Store(restGeneration(t, u, nil, state, restAccount("a", 10), restAccount("b", 0),
		route.Account{ID: "chat", Extension: "pluxy/claude", Models: []route.ModelEntry{{Name: "claude-x"}}}))
	h := NewHandler(src, nil)
	u.owner["batch_elsewhere"] = "team-b"

	w := restCall(h, http.MethodGet, "/v1/batches/batch_elsewhere", "", nil, nil)
	tried, _ := u.take()
	if w.Code != http.StatusOK || w.Header().Get(PinHeader) != state.PublicID("b") || tried[len(tried)-1] != "b" {
		t.Fatalf("unknown batch: %d %s from %q after %v", w.Code, w.Body, w.Header().Get(PinHeader), tried)
	}
	if blocks := state.Saved(time.Now()); len(blocks) != 0 {
		t.Fatalf("accounts that answered not found were held back: %+v", blocks)
	}
	restCall(h, http.MethodGet, "/v1/batches/batch_elsewhere", "", nil, nil)
	onlyTried(t, u, "the second retrieve", "b")

	w = restCall(h, http.MethodPost, "/v1/uploads/upload_none/cancel", "", nil, nil)
	if tried, _ := u.take(); w.Code != http.StatusNotFound || len(tried) != 3 || !strings.Contains(w.Body.String(), "No such object: upload_none") {
		t.Fatalf("an upload on no account: %d %s after %v", w.Code, w.Body, tried)
	}
	if blocks := state.Saved(time.Now()); len(blocks) != 0 {
		t.Fatalf("accounts were held back after a 404: %+v", blocks)
	}
}

func TestOpenAIRESTAfterItsAccountIsGone(t *testing.T) {
	u := newRESTUpstream(map[string]string{"old": "team-a", "readded": "team-a", "other": "team-b"})
	state := route.NewState()
	src := &swapSource{}
	src.g.Store(restGeneration(t, u, nil, state, restAccount("old", 0)))
	h := NewHandler(src, nil)
	id := replyID(t, restCall(h, http.MethodPost, "/v1/files", "text/plain", []byte("x"), nil))
	u.take()

	src.g.Store(restGeneration(t, u, nil, state, restAccount("other", 10), restAccount("readded", 0)))
	w := restCall(h, http.MethodGet, "/v1/files/"+id, "", nil, nil)
	tried, _ := u.take()
	if w.Code != http.StatusOK || w.Header().Get(PinHeader) != state.PublicID("readded") || tried[len(tried)-1] != "readded" {
		t.Fatalf("got %d %s from %q after %v", w.Code, w.Body, w.Header().Get(PinHeader), tried)
	}
}

func TestOpenAIRESTCreateOnAHostWithoutTheResource(t *testing.T) {
	u := newRESTUpstream(map[string]string{"a": "team-a", "b": "team-b"})
	u.missing = func(account string) bool { return account == "a" }
	state := route.NewState()
	src := &swapSource{}
	src.g.Store(restGeneration(t, u, nil, state, restAccount("a", 10), restAccount("b", 0)))
	h := NewHandler(src, nil)

	w := restCall(h, http.MethodPost, "/v1/uploads", "application/json", []byte(`{"filename":"f"}`), nil)
	if tried, _ := u.take(); w.Code != http.StatusOK || !slices.Equal(tried, []string{"a", "b"}) {
		t.Fatalf("create: %d %s after %v, want b's after a's 404", w.Code, w.Body, tried)
	}
	if blocks := state.Saved(time.Now()); len(blocks) != 0 {
		t.Fatalf("an account without uploads was held back: %+v", blocks)
	}
	u.missing = func(string) bool { return true }
	w = restCall(h, http.MethodGet, "/v1/batches", "", nil, nil)
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), `"message":"Not Found"`) {
		t.Fatalf("a list no host offers: %d %s, want the host's 404", w.Code, w.Body)
	}
}

func TestOpenAIRESTCreateIsNotSentToASecondAccountAfterATimeout(t *testing.T) {
	for _, tc := range []struct {
		name, method, path string
		body               []byte
		wantTried          []string
		wantOK             bool
	}{
		{"create", http.MethodPost, "/v1/files", []byte("x"), []string{"a"}, false},
		{"retrieve", http.MethodGet, "/v1/files/file-elsewhere", nil, []string{"a", "b"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := newRESTUpstream(map[string]string{"a": "team-a", "b": "team-b"})
			u.owner["file-elsewhere"] = "team-b"
			u.timeout = func(account string) bool { return account == "a" }
			src := &swapSource{}
			src.g.Store(restGeneration(t, u, nil, route.NewState(), restAccount("a", 10), restAccount("b", 0)))
			h := NewHandler(src, nil)
			w := restCall(h, tc.method, tc.path, "text/plain", tc.body, nil)
			tried, _ := u.take()
			if !slices.Equal(tried, tc.wantTried) || (w.Code == http.StatusOK) != tc.wantOK {
				t.Fatalf("%d %s after %v, want ok=%v after %v", w.Code, w.Body, tried, tc.wantOK, tc.wantTried)
			}
		})
	}
}

func TestOpenAIRESTRefusesAnIDThatIsNotOneSegment(t *testing.T) {
	u := newRESTUpstream(map[string]string{"a": "team-a"})
	src := &swapSource{}
	src.g.Store(restGeneration(t, u, nil, nil, restAccount("a", 0)))
	h := NewHandler(src, nil)
	for _, path := range []string{"/v1/files/a%2Fb", "/v1/files/a%2F..%2F..%2Fmodels/content", "/v1/files/..%5c..%5cadmin", "/v1/files/..%5C..%5Cadmin/content", "/v1/batches/a%5Cb", "/v1/batches/" + strings.Repeat("x", 600)} {
		w := restCall(h, http.MethodGet, path, "", nil, nil)
		if tried, _ := u.take(); w.Code != http.StatusBadRequest || len(tried) != 0 {
			t.Errorf("%s: %d %s after %v, want 400 before any account", path, w.Code, w.Body, tried)
		}
	}
}

func TestOpenAIRESTStreamHasNoKeepAliveComments(t *testing.T) {
	shortKeepAlive(t, time.Millisecond)
	u := newRESTUpstream(map[string]string{"a": "team-a"})
	u.pause = 30 * time.Millisecond
	src := &swapSource{}
	src.g.Store(restGeneration(t, u, nil, nil, restAccount("a", 0)))
	h := NewHandler(src, nil)
	u.owner["file-stream"] = "team-a"
	w := restCall(h, http.MethodGet, "/v1/files/file-stream/content?stream=true", "", nil, nil)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "text/event-stream" || w.Body.String() != "data: one\n\ndata: two\n\n" {
		t.Fatalf("got %d %q %q", w.Code, w.Header().Get("Content-Type"), w.Body)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.reqs[0].Stream {
		t.Fatalf("?stream=true did not ask for a stream")
	}
}

func TestGeneratePinsToTheAccountThatHoldsItsFiles(t *testing.T) {
	u := newRESTUpstream(map[string]string{"a": "team-a", "b": "team-b", "c": "team-c"})
	var mu sync.Mutex
	var generated []string
	gen := func(_ context.Context, _ string, a protocol.Account, req llm.Request) route.Stream {
		mu.Lock()
		defer mu.Unlock()
		generated = append(generated, a.ID)
		return &events{evs: hello(req)}
	}
	took := func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := generated
		generated = nil
		return out
	}
	state := route.NewState()
	src := &swapSource{}
	src.g.Store(restGeneration(t, u, gen, state, restAccount("a", 10), restAccount("b", 0)))
	h := NewHandler(src, nil)
	onB := replyID(t, restCall(h, http.MethodPost, "/v1/files", "text/plain", []byte("x"), map[string]string{PinHeader: state.PublicID("b")}))
	onA := replyID(t, restCall(h, http.MethodPost, "/v1/files", "text/plain", []byte("x"), map[string]string{PinHeader: state.PublicID("a")}))
	u.take()

	chat := func(ids ...string) string {
		parts := []string{`{"type":"text","text":"read"}`}
		for _, id := range ids {
			parts = append(parts, `{"type":"file","file":{"file_id":"`+id+`"}}`)
		}
		return `{"model":"gpt-test","messages":[{"role":"user","content":[` + strings.Join(parts, ",") + `]}]}`
	}
	responses := func(id string) string {
		return `{"model":"gpt-test","input":[{"role":"user","content":[{"type":"input_text","text":"read"},{"type":"input_file","file_id":"` + id + `"}]}]}`
	}
	toolOutput := func(id string) string {
		return `{"model":"gpt-test","input":[{"type":"function_call","call_id":"c1","name":"f","arguments":"{}"},{"type":"function_call_output","call_id":"c1","output":[{"type":"input_image","file_id":"` + id + `"}]}]}`
	}
	for _, tc := range []struct {
		name, path, body, pin, want string
	}{
		{"chat file", "/v1/chat/completions", chat(onB), "", "b"},
		{"responses input_file", "/v1/responses", responses(onB), "", "b"},
		{"function_call_output input_image", "/v1/responses", toolOutput(onB), "", "b"},
		{"no file", "/v1/chat/completions", chat(), "", "a"},
		{"an unknown file", "/v1/chat/completions", chat("file-unknown"), "", "a"},
		{"files on two accounts", "/v1/chat/completions", chat(onA, onB), "", "a"},
		{"the client's pin", "/v1/chat/completions", chat(onB), "a", "a"},
	} {
		headers := map[string]string{}
		if tc.pin != "" {
			headers[PinHeader] = state.PublicID(tc.pin)
		}
		w := postEndpoint(h, tc.path, tc.body, headers)
		if got := took(); w.Code != http.StatusOK || len(got) != 1 || got[0] != tc.want {
			t.Errorf("%s: %d %s went to %v, want %s", tc.name, w.Code, w.Body, got, tc.want)
		}
	}

	src.g.Store(restGeneration(t, u, gen, state, restAccount("a", 10), restAccount("c", 0)))
	w := postEndpoint(h, "/v1/chat/completions", chat(onB), nil)
	if got := took(); w.Code != http.StatusOK || len(got) != 1 || got[0] != "a" {
		t.Fatalf("a file whose account is gone: %d %s went to %v, want routing as if unpinned", w.Code, w.Body, got)
	}
}
