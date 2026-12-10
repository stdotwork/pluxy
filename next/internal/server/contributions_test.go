package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stdotwork/pluxy/next/internal/contrib"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const planted = "sk-planted-0123456789"

type editStep struct {
	mu     sync.Mutex
	refuse *llm.Error
	gate   *llm.Error
	bodies []contrib.Entry
	parsed []contrib.Request
	tapped map[contrib.Entry]int
}

func (s *editStep) Body(_ context.Context, b *contrib.Body) *llm.Error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bodies = append(s.bodies, b.Entry)
	b.Bytes = bytes.ReplaceAll(b.Bytes, []byte(planted), []byte("[removed]"))
	return s.refuse
}

func (s *editStep) Request(_ context.Context, r *contrib.Request) *llm.Error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.parsed = append(s.parsed, *r)
	return s.gate
}

func (s *editStep) Reply(_ context.Context, r *contrib.Reply) func(llm.Event) {
	return func(llm.Event) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.tapped == nil {
			s.tapped = map[contrib.Entry]int{}
		}
		s.tapped[r.Entry]++
	}
}

type seenRequests struct {
	mu   sync.Mutex
	reqs []llm.Request
}

func (s *seenRequests) add(req llm.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reqs = append(s.reqs, req)
}

func (s *seenRequests) last(t *testing.T) llm.Request {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.reqs) == 0 {
		t.Fatal("no request reached an extension")
	}
	return s.reqs[len(s.reqs)-1]
}

func contributionsHandler(t *testing.T, step *editStep) (http.Handler, *seenRequests, string) {
	t.Helper()
	seen := &seenRequests{}
	generate := func(_ context.Context, _ string, _ protocol.Account, req llm.Request) route.Stream {
		seen.add(req)
		return &events{evs: hello(req)}
	}
	count := func(_ context.Context, _ string, _ protocol.Account, req llm.Request) route.Stream {
		seen.add(req)
		return &events{evs: []llm.Event{{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}, Usage: &llm.Usage{InputTokens: new(int64(3))}}}}
	}
	endpoint := func(_ context.Context, _ string, _ protocol.Account, req llm.Request) route.Stream {
		seen.add(req)
		return &events{evs: bodyReply("application/json", `{"object":"response.compaction","output":[]}`)}
	}
	router, err := route.New(route.Config{}, []route.Account{{ID: "a"}}, generate, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &Config{ClientKeys: []string{"k"}}
	if err := cfg.CORS.prepare(); err != nil {
		t.Fatal(err)
	}
	logs := t.TempDir()
	g := &Generation{Config: cfg, Router: router, Attempt: generate, Count: count, Endpoint: endpoint,
		RequestLog:    &RequestLog{Dir: logs, All: true, Redact: protocol.NewRedactor()},
		Contributions: contrib.New(contrib.Steps{Body: []contrib.BodyStep{step}, Request: []contrib.RequestStep{step}, Reply: []contrib.ReplyStep{step}})}
	t.Cleanup(g.RequestLog.Wait)
	return NewHandler(fixedSource{g}, nil), seen, logs
}

func waitRequestLogs(t *testing.T, dir string, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		files, _ := filepath.Glob(filepath.Join(dir, "*.log"))
		if len(files) >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d of %d request logs were written within 5s", len(files), n)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func loggedText(t *testing.T, dir string) string {
	t.Helper()
	var all strings.Builder
	files := logFilesOnceWritten(dir, 1)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		all.Write(b)
	}
	if all.Len() == 0 {
		t.Fatal("nothing was logged")
	}
	return all.String()
}

func requestText(req llm.Request) string {
	b, _ := json.Marshal(req.Items)
	return string(b)
}

func TestEveryBodyEntryCarriesTheEditedBody(t *testing.T) {
	for _, tc := range []struct {
		name, path, body string
		entry            contrib.Entry
		parsed           bool
	}{
		{"chat", "/v1/chat/completions", `{"model":"m","messages":[{"role":"user","content":"key ` + planted + `"}]}`, contrib.EntryGenerate, true},
		{"messages", "/v1/messages", `{"model":"m","max_tokens":8,"messages":[{"role":"user","content":"key ` + planted + `"}]}`, contrib.EntryGenerate, true},
		{"count", "/v1/messages/count_tokens", `{"model":"m","messages":[{"role":"user","content":"key ` + planted + `"}]}`, contrib.EntryCount, true},
		{"endpoint", "/v1/responses/compact", `{"model":"m","input":"key ` + planted + `"}`, contrib.EntryEndpoint, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			step := &editStep{}
			h, seen, logs := contributionsHandler(t, step)
			w := postEndpoint(h, tc.path, tc.body, nil)
			if w.Code != http.StatusOK {
				t.Fatalf("status %d: %s", w.Code, w.Body)
			}
			req := seen.last(t)
			if req.Native == nil || !bytes.Contains(req.Native.Body, []byte("[removed]")) || bytes.Contains(req.Native.Body, []byte(planted)) {
				t.Fatalf("native body reaching the extension was not the edited one: %+v", req.Native)
			}
			if tc.parsed && (!strings.Contains(requestText(req), "[removed]") || strings.Contains(requestText(req), planted)) {
				t.Fatalf("parsed request was not parsed from the edited body: %s", requestText(req))
			}
			if logged := loggedText(t, logs); strings.Contains(logged, planted) || !strings.Contains(logged, "[removed]") {
				t.Fatalf("the request log does not hold the edited body:\n%s", logged)
			}
			if len(step.bodies) != 1 || step.bodies[0] != tc.entry {
				t.Fatalf("body phase ran at %v, want once at %s", step.bodies, tc.entry)
			}
			if len(step.parsed) != 1 || step.parsed[0].Entry != tc.entry {
				t.Fatalf("request phase ran at %v", step.parsed)
			}
		})
	}
}

func TestABodyRefusalAnswersTheClientAndSendsNothing(t *testing.T) {
	step := &editStep{refuse: &llm.Error{Code: llm.CodePermission, Status: http.StatusForbidden, Message: "refused by acme/guard"}}
	h, seen, logs := contributionsHandler(t, step)
	w := postEndpoint(h, "/v1/chat/completions", `{"model":"m","messages":[{"role":"user","content":"key `+planted+`"}]}`, nil)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "refused by acme/guard") {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if len(seen.reqs) != 0 {
		t.Fatal("a refused request reached an extension")
	}
	if logged := loggedText(t, logs); strings.Contains(logged, planted) {
		t.Fatalf("the log of a refused request kept the unedited body:\n%s", logged)
	}
}

func TestARequestRefusalSeesTheParsedRequestAndSendsNothing(t *testing.T) {
	for _, tc := range []struct {
		path  string
		entry contrib.Entry
	}{
		{"/v1/chat/completions", contrib.EntryGenerate},
		{"/v1/messages/count_tokens", contrib.EntryCount},
	} {
		step := &editStep{gate: &llm.Error{Code: llm.CodePermission, Status: http.StatusForbidden, Message: "refused by acme/gate"}}
		h, seen, _ := contributionsHandler(t, step)
		w := postEndpoint(h, tc.path, `{"model":"m","messages":[{"role":"user","content":"hi"}]}`, nil)
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "refused by acme/gate") {
			t.Fatalf("%s: status %d: %s", tc.path, w.Code, w.Body)
		}
		if len(seen.reqs) != 0 {
			t.Fatalf("%s: a refused request reached an extension", tc.path)
		}
		if len(step.parsed) != 1 || step.parsed[0].Entry != tc.entry || len(step.parsed[0].LLM.Items) == 0 {
			t.Fatalf("%s: request phase saw %+v", tc.path, step.parsed)
		}
	}
}

func TestTheReplyTapSeesEveryEvent(t *testing.T) {
	step := &editStep{}
	h, _, _ := contributionsHandler(t, step)
	if w := postEndpoint(h, "/v1/chat/completions", chatBody, nil); w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if got := step.tapped[contrib.EntryGenerate]; got != len(hello(llm.Request{})) {
		t.Fatalf("tap saw %d events, want %d", got, len(hello(llm.Request{})))
	}
	if w := postEndpoint(h, "/v1/messages/count_tokens", `{"model":"m","messages":[{"role":"user","content":"hi"}]}`, nil); w.Code != http.StatusOK {
		t.Fatalf("count status %d: %s", w.Code, w.Body)
	}
	if got := step.tapped[contrib.EntryCount]; got != 1 {
		t.Fatalf("count tap saw %d events, want 1", got)
	}
}

func TestAWebSocketTurnCarriesTheEditedBody(t *testing.T) {
	step := &editStep{}
	h, seen, logs := contributionsHandler(t, step)
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/v1/responses", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer k"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	msg := `{"type":"response.create","model":"m","input":[{"role":"user","content":[{"type":"input_text","text":"key ` + planted + `"}]}]}`
	if err := c.Write(ctx, websocket.MessageText, []byte(msg)); err != nil {
		t.Fatal(err)
	}
	for {
		_, b, err := c.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), `"response.completed"`) {
			break
		}
	}
	c.Close(websocket.StatusNormalClosure, "")
	req := seen.last(t)
	if strings.Contains(requestText(req), planted) || !strings.Contains(requestText(req), "[removed]") {
		t.Fatalf("turn reaching the extension was not parsed from the edited body: %s", requestText(req))
	}
	if req.Native != nil && bytes.Contains(req.Native.Body, []byte(planted)) {
		t.Fatalf("native body of the turn kept the planted key: %s", req.Native.Body)
	}
	waitRequestLogs(t, logs, 1)
	if logged := loggedText(t, logs); strings.Contains(logged, planted) || !strings.Contains(logged, "[removed]") {
		t.Fatalf("the turn's request log does not hold the edited body:\n%s", logged)
	}
	if len(step.bodies) != 1 || step.bodies[0] != contrib.EntryWebSocket || len(step.parsed) != 1 ||
		step.parsed[0].Entry != contrib.EntryWebSocket {
		t.Fatalf("phases ran: body %v, request %+v", step.bodies, step.parsed)
	}
}

func TestAWebSocketTurnsRequestPhaseSeesTheWholeConversation(t *testing.T) {
	step := &editStep{}
	h, seen, logs := contributionsHandler(t, step)
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/v1/responses", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer k"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	for _, msg := range []string{
		`{"type":"response.create","model":"m","input":[{"role":"user","content":[{"type":"input_text","text":"first-turn"}]}]}`,
		`{"type":"response.create","model":"m","previous_response_id":"r1","input":[{"role":"user","content":[{"type":"input_text","text":"second-turn"}]}]}`,
	} {
		if err := c.Write(ctx, websocket.MessageText, []byte(msg)); err != nil {
			t.Fatal(err)
		}
		for {
			_, b, err := c.Read(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(b), `"response.completed"`) {
				break
			}
		}
	}
	c.Close(websocket.StatusNormalClosure, "")
	waitRequestLogs(t, logs, 2)
	step.mu.Lock()
	defer step.mu.Unlock()
	if len(step.parsed) != 2 {
		t.Fatalf("request phase ran %d times, want once per turn", len(step.parsed))
	}
	checked, sent := requestText(*step.parsed[1].LLM), requestText(seen.last(t))
	if !strings.Contains(sent, "first-turn") || checked != sent {
		t.Fatalf("the second turn's request phase saw %s, the extension got %s", checked, sent)
	}
}

func TestAWebSocketTurnRefusedByAPackageNamesItInTheErrorsHeaders(t *testing.T) {
	step := &editStep{gate: &llm.Error{Code: llm.CodePermission, Status: http.StatusForbidden, Message: "no", RefusedBy: "acme/gate"}}
	h, _, logs := contributionsHandler(t, step)
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/v1/responses", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer k"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer waitRequestLogs(t, logs, 1)
	defer c.CloseNow()
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"response.create","model":"m","input":[{"role":"user","content":[{"type":"input_text","text":"hello"}]}]}`)); err != nil {
		t.Fatal(err)
	}
	_, b, err := c.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Type    string            `json:"type"`
		Status  int               `json:"status"`
		Headers map[string]string `json:"headers"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("%s: %v", b, err)
	}
	if m.Type != "error" || m.Status != http.StatusForbidden || m.Headers["X-Pluxy-Refused-By"] != "acme/gate" {
		t.Fatalf("the refusal reached the client as %s, want an error with status 403 and headers naming acme/gate", b)
	}
}
