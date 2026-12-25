package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type uploadUpstream struct {
	mu       sync.Mutex
	accounts []string
	calls    []llm.Request
	received map[string][]byte
	status   int
}

func (u *uploadUpstream) reply(account string, req llm.Request) []llm.Event {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.accounts = append(u.accounts, account)
	u.calls = append(u.calls, req)
	var rc llm.GeminiREST
	_ = json.Unmarshal(req.Native.Body, &rc)
	if rc.Upload == nil {
		return []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeInternal, Message: "not an upload"}}}
	}
	data, _ := base64.StdEncoding.DecodeString(rc.Upload.Data)
	reply := llm.GeminiUploadReply{Body: json.RawMessage("null")}
	switch {
	case rc.Upload.URL == "" && req.Native.Headers["x-goog-upload-protocol"] == "resumable":
		reply.Status, reply.URL, reply.ChunkGranularity = "active", "https://google.example/upload/v1beta/files?upload_id=G-"+account, "8388608"
	case rc.Upload.URL == "":
		reply.Status, reply.Body = "final", json.RawMessage(`{"file":{"name":"files/multi-`+account+`"}}`)
	default:
		u.received[rc.Upload.URL] = append(u.received[rc.Upload.URL], data...)
		reply.Status = "active"
		reply.SizeReceived = fmt.Sprint(len(u.received[rc.Upload.URL]))
		if strings.Contains(req.Native.Headers["x-goog-upload-command"], "finalize") {
			reply.Status, reply.Body = "final", json.RawMessage(`{"file":{"name":"files/up-`+account+`","sizeBytes":"`+reply.SizeReceived+`"}}`)
		}
	}
	raw, _ := json.Marshal(reply)
	evs := jsonReply(llm.FormatGeminiREST, string(raw))
	evs[0].Response.Raw, _ = json.Marshal(llm.EndpointReply{ContentType: "application/json", Status: u.status})
	return evs
}

func uploadHandler(t *testing.T, log *RequestLog) (http.Handler, *uploadUpstream, heldNames, *Config) {
	t.Helper()
	up := &uploadUpstream{received: map[string][]byte{}}
	gen := func(context.Context, string, protocol.Account, llm.Request) route.Stream {
		t.Error("an upload went to generate")
		return &events{evs: []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeInternal}}}}
	}
	ep := func(_ context.Context, _ string, a protocol.Account, req llm.Request) route.Stream {
		return &events{evs: up.reply(a.ID, req)}
	}
	accounts := []route.Account{{ID: "g1", Extension: "pluxy/gemini"}, {ID: "g2", Extension: "pluxy/gemini"}}
	res := newHeldNames()
	router, err := route.New(route.Config{Strategy: "fill-first"}, accounts, gen, res.state)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &Config{ClientKeys: []string{"k"}}
	return newHandler(fixedSource{&Generation{Config: cfg, Router: router, Attempt: gen, Endpoint: ep, RequestLog: log}}, res.store, newOpenUploads()), up, res, cfg
}

func uploadRequest(h http.Handler, target, body string, headers map[string]string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	r.RemoteAddr = "192.0.2.7:4000"
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	h.ServeHTTP(w, r)
	return w
}

var ownUploadURL = regexp.MustCompile(`^http://pluxy\.example\.test:8318/upload/v1beta/files\?upload_id=[A-Z2-7]{26}$`)

func TestResumableUploadStaysOnItsAccount(t *testing.T) {
	h, up, res, _ := uploadHandler(t, nil)
	w := uploadRequest(h, "http://pluxy.example.test:8318/upload/v1beta/files?key=k", `{"file":{"displayName":"notes"}}`, map[string]string{
		"X-Pluxy-Account": "g2", "X-Goog-Upload-Protocol": "resumable", "X-Goog-Upload-Command": "start",
		"X-Goog-Upload-Header-Content-Length": "10", "X-Goog-Upload-Header-Content-Type": "text/plain", "Content-Type": "application/json"})
	if w.Code != http.StatusOK || w.Header().Get("X-Goog-Upload-Status") != "active" || w.Header().Get("X-Goog-Upload-Chunk-Granularity") != "8388608" {
		t.Fatalf("start: status %d, headers %v: %s", w.Code, w.Header(), w.Body)
	}
	own := w.Header().Get("X-Goog-Upload-URL")
	if !ownUploadURL.MatchString(own) || strings.Contains(own, "google.example") {
		t.Fatalf("start answered upload URL %q, want core's own with an opaque id", own)
	}
	start := up.calls[0]
	var rc llm.GeminiREST
	_ = json.Unmarshal(start.Native.Body, &rc)
	if rc.Path != "files" || rc.Version != "v1beta" || string(rc.Body) != `{"file":{"displayName":"notes"}}` || rc.Upload == nil || rc.Upload.URL != "" || rc.Query != nil ||
		start.Native.Headers["x-goog-upload-header-content-length"] != "10" || start.Native.Headers["x-goog-upload-command"] != "start" {
		t.Errorf("start call = %s, headers %v", start.Native.Body, start.Native.Headers)
	}

	w = uploadRequest(h, own, "01234", map[string]string{"X-Goog-Api-Key": "k", "X-Pluxy-Account": "g1", "X-Goog-Upload-Command": "upload", "X-Goog-Upload-Offset": "0"})
	if w.Code != http.StatusOK || w.Header().Get("X-Goog-Upload-Status") != "active" || w.Header().Get("X-Goog-Upload-Size-Received") != "5" || w.Body.Len() != 0 {
		t.Fatalf("first chunk: status %d, headers %v: %q", w.Code, w.Header(), w.Body)
	}
	w = uploadRequest(h, own, "56789", map[string]string{"X-Goog-Upload-Command": "upload, finalize", "X-Goog-Upload-Offset": "5"})
	if w.Code != http.StatusOK || w.Header().Get("X-Goog-Upload-Status") != "final" || w.Body.String() != `{"file":{"name":"files/up-g2","sizeBytes":"10"}}` {
		t.Fatalf("last chunk, sent with no client key: status %d, headers %v: %s", w.Code, w.Header(), w.Body)
	}
	if got := string(up.received["https://google.example/upload/v1beta/files?upload_id=G-g2"]); got != "0123456789" {
		t.Errorf("the upstream's upload URL received %q", got)
	}
	if strings.Join(up.accounts, ",") != "g2,g2,g2" {
		t.Errorf("the upload's calls went to %v, want each to g2", up.accounts)
	}
	if res.Account("files/up-g2") != res.on("g2") {
		t.Errorf("the uploaded file is remembered on %q, want g2", res.Account("files/up-g2"))
	}

	w = uploadRequest(h, own, "more", map[string]string{"X-Goog-Api-Key": "k", "X-Goog-Upload-Command": "upload", "X-Goog-Upload-Offset": "10"})
	if w.Code != http.StatusNotFound || len(up.calls) != 3 {
		t.Errorf("a chunk after the upload ended: status %d, %d calls: %s", w.Code, len(up.calls), w.Body)
	}
	w = uploadRequest(h, "http://pluxy.example.test:8318/upload/v1beta/files?upload_id=0123456789abcdef0123456789abcdef", "x",
		map[string]string{"X-Goog-Upload-Command": "upload", "X-Goog-Upload-Offset": "0"})
	if w.Code != http.StatusUnauthorized || len(up.calls) != 3 {
		t.Errorf("a keyless chunk to an upload core never started: status %d, %d calls; want 401 and none", w.Code, len(up.calls))
	}
}

func TestUploadURLBehindATrustedProxy(t *testing.T) {
	h, _, _, cfg := uploadHandler(t, nil)
	start := map[string]string{"X-Goog-Api-Key": "k", "X-Goog-Upload-Protocol": "resumable", "X-Goog-Upload-Command": "start",
		"X-Forwarded-Proto": "https", "X-Forwarded-Host": "ai.example.test"}
	if got := uploadRequest(h, "http://10.0.0.5:8318/upload/v1/files", "", start).Header().Get("X-Goog-Upload-URL"); !strings.HasPrefix(got, "https://10.0.0.5:8318/upload/v1/files?upload_id=") {
		t.Errorf("forwarded headers from an untrusted peer gave %q, want the request's own host and the forwarded https", got)
	}
	cfg.trusted = []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}
	if got := uploadRequest(h, "http://10.0.0.5:8318/upload/v1/files", "", start).Header().Get("X-Goog-Upload-URL"); !strings.HasPrefix(got, "https://ai.example.test/upload/v1/files?upload_id=") {
		t.Errorf("forwarded headers from a trusted proxy gave %q, want https://ai.example.test", got)
	}
}

func TestMultipartUpload(t *testing.T) {
	h, up, res, _ := uploadHandler(t, nil)
	body := "--b\r\nContent-Type: application/json\r\n\r\n{}\r\n--b\r\nContent-Type: image/png\r\n\r\n\x89PNG\x00\xff\r\n--b--\r\n"
	w := uploadRequest(h, "http://pluxy.example.test/upload/v1beta/files", body, map[string]string{
		"X-Goog-Api-Key": "k", "X-Goog-Upload-Protocol": "multipart", "Content-Type": "multipart/related; boundary=b"})
	if w.Code != http.StatusOK || w.Body.String() != `{"file":{"name":"files/multi-g1"}}` {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	var rc llm.GeminiREST
	_ = json.Unmarshal(up.calls[0].Native.Body, &rc)
	if data, _ := base64.StdEncoding.DecodeString(rc.Upload.Data); string(data) != body || up.calls[0].Native.Headers["content-type"] != "multipart/related; boundary=b" {
		t.Errorf("the call carried %q with headers %v, want the client's bytes and content type", data, up.calls[0].Native.Headers)
	}
	if res.Account("files/multi-g1") != res.on("g1") {
		t.Errorf("the uploaded file is remembered on %q", res.Account("files/multi-g1"))
	}
}

func TestUploadRefusals(t *testing.T) {
	h, up, _, _ := uploadHandler(t, nil)
	for _, c := range []struct {
		name    string
		headers map[string]string
		body    string
	}{
		{"no protocol", map[string]string{"X-Goog-Api-Key": "k"}, "x"},
		{"resumable without start", map[string]string{"X-Goog-Api-Key": "k", "X-Goog-Upload-Protocol": "resumable", "X-Goog-Upload-Command": "upload"}, ""},
		{"metadata not JSON", map[string]string{"X-Goog-Api-Key": "k", "X-Goog-Upload-Protocol": "resumable", "X-Goog-Upload-Command": "start"}, "{"},
	} {
		if w := uploadRequest(h, "http://pluxy.example.test/upload/v1beta/files", c.body, c.headers); w.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d: %s, want 400", c.name, w.Code, w.Body)
		}
	}
	if w := uploadRequest(h, "http://pluxy.example.test/upload/v1beta/files", "x", map[string]string{"X-Goog-Upload-Protocol": "multipart"}); w.Code != http.StatusUnauthorized {
		t.Errorf("a keyless multipart upload: status %d, want 401", w.Code)
	}
	if len(up.calls) != 0 {
		t.Errorf("refused uploads made %d calls", len(up.calls))
	}
}

func TestOpenUploadsExpireAndAreBounded(t *testing.T) {
	res := newOpenUploads()
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	res.now = func() time.Time { return now }
	first := res.StartUpload("a", "https://google.example/u0", "k")
	if account, url, ok := res.Upload(first); !ok || account != "a" || url != "https://google.example/u0" {
		t.Fatalf("Upload = %q, %q, %v", account, url, ok)
	}
	now = now.Add(uploadLife + time.Second)
	if _, _, ok := res.Upload(first); ok {
		t.Errorf("an upload started more than %v ago is still open", uploadLife)
	}
	oldest := res.StartUpload("a", "https://google.example/u1", "k")
	for i := range maxUploads {
		now = now.Add(time.Millisecond)
		res.StartUpload("a", fmt.Sprintf("https://google.example/u%d", i+2), "k")
	}
	if _, _, ok := res.Upload(oldest); ok || len(res.uploads) != maxUploads {
		t.Errorf("after %d more uploads: the oldest open %v, %d open", maxUploads, ok, len(res.uploads))
	}
}

func TestUploadIDsAreNotReused(t *testing.T) {
	res := newOpenUploads()
	ids := []string{"SAME", "SAME", "OTHER"}
	res.newID = func() string {
		id := ids[0]
		ids = ids[1:]
		return id
	}
	first := res.StartUpload("a", "https://google.example/ua", "k")
	second := res.StartUpload("b", "https://google.example/ub", "k")
	if first == second {
		t.Errorf("two open uploads share the id %q", first)
	}
	if account, url, ok := res.Upload(first); !ok || account != "a" || url != "https://google.example/ua" {
		t.Errorf("the first upload now resolves to %q, %q, %v; want a and its own URL", account, url, ok)
	}
}

func TestUploadIDsStayOutOfRequestLogs(t *testing.T) {
	dir := t.TempDir()
	l := &RequestLog{Dir: dir, All: true, Redact: protocol.NewRedactor()}
	h, up, _, _ := uploadHandler(t, l)
	w := uploadRequest(h, "http://pluxy.example.test/upload/v1beta/files", `{}`, map[string]string{
		"X-Goog-Api-Key": "k", "X-Goog-Upload-Protocol": "resumable", "X-Goog-Upload-Command": "start", "Content-Type": "application/json"})
	own := w.Header().Get("X-Goog-Upload-URL")
	_, id, _ := strings.Cut(own, "upload_id=")
	if w.Code != http.StatusOK || id == "" {
		t.Fatalf("start: status %d, upload URL %q", w.Code, own)
	}
	if w = uploadRequest(h, own, "01234", map[string]string{"X-Goog-Upload-Command": "upload", "X-Goog-Upload-Offset": "0"}); w.Code != http.StatusOK {
		t.Fatalf("chunk: status %d: %s", w.Code, w.Body)
	}
	if len(up.calls) != 2 {
		t.Fatalf("the upload made %d calls, want 2", len(up.calls))
	}
	l.Wait()
	logs, _ := filepath.Glob(filepath.Join(dir, "*.log"))
	if len(logs) != 2 {
		t.Fatalf("request logs: %v, want the start's and the chunk's", logs)
	}
	for _, name := range logs {
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), id) {
			t.Errorf("%s holds the open upload's id %s:\n%s", filepath.Base(name), id, raw)
		}
	}
}

func TestUploadReplyStatusOutsideTheSuccessRangeIsRefused(t *testing.T) {
	for _, status := range []int{http.StatusInternalServerError, http.StatusFound} {
		h, up, _, _ := uploadHandler(t, nil)
		up.status = status
		w := uploadRequest(h, "http://pluxy.example.test:8318/upload/v1beta/files?key=k", `{"file":{"displayName":"notes"}}`, map[string]string{
			"X-Goog-Upload-Protocol": "resumable", "X-Goog-Upload-Command": "start", "Content-Type": "application/json"})
		if w.Code == http.StatusOK || !strings.Contains(w.Body.String(), "not a 2xx") {
			t.Errorf("status %d: got %d %s", status, w.Code, w.Body)
		}
	}
}

func TestAChunkWithoutAKeyIsHeldToTheKeyThatStartedTheUpload(t *testing.T) {
	h, up, _, cfg := uploadHandler(t, nil)
	cfg.ClientKeys = append(cfg.ClientKeys, "friend")
	cfg.UseKeyFacts(KeyFacts{ID: func(key string) string { return "id-" + key }})
	start := func() string {
		w := uploadRequest(h, "http://pluxy.example.test/upload/v1beta/files", "", map[string]string{
			"X-Goog-Api-Key": "friend", "X-Goog-Upload-Protocol": "resumable", "X-Goog-Upload-Command": "start"})
		if w.Code != http.StatusOK {
			t.Fatalf("start: status %d: %s", w.Code, w.Body)
		}
		return w.Header().Get("X-Goog-Upload-URL")
	}
	chunk := func(to string) int {
		return uploadRequest(h, to, "01234", map[string]string{"X-Goog-Upload-Command": "upload", "X-Goog-Upload-Offset": "0"}).Code
	}
	cfg.ClientKeyLimits = map[string]KeyLimit{"id-friend": {Accounts: &[]string{"g1"}}}
	open := start()
	if got := chunk(open); got != http.StatusOK {
		t.Fatalf("a chunk while the key is good: status %d", got)
	}
	calls := len(up.calls)
	cfg.ClientKeyLimits = map[string]KeyLimit{"id-friend": {Accounts: &[]string{"g2"}}}
	if got := chunk(open); got == http.StatusOK || len(up.calls) != calls {
		t.Errorf("a chunk to an account the key may no longer use: status %d, %d calls", got, len(up.calls)-calls)
	}
	ended := time.Now().Add(-time.Minute)
	cfg.ClientKeyLimits = map[string]KeyLimit{"id-friend": {EndsAt: &ended}}
	if got := chunk(open); got != http.StatusUnauthorized || len(up.calls) != calls {
		t.Errorf("a chunk after the key ended: status %d, %d calls", got, len(up.calls)-calls)
	}
}
