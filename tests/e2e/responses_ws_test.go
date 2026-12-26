package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/stdotwork/pluxy/internal/testenv"
)

type wsUpstream struct {
	*httptest.Server
	mu       sync.Mutex
	n        int
	conns    []*wsUpstreamConn
	posts    []map[string]any
	postKeys []string
	hold     chan struct{}
	limited  map[string]int
	silent   map[string]bool
	takes    map[string]int64
	policy   string
	sent     []wsSent
}

type wsSent struct {
	key, over string
	bytes     int
}

const foreignReasoningFrame = `{"type":"error","status":400,"error":{"type":"invalid_request_error","code":"invalid_encrypted_content","message":"The encrypted content could not be verified."}}`

const usageLimitFrame = `{"type":"error","status":429,"error":{"type":"usage_limit_reached","message":"The usage limit has been reached","resets_in_seconds":7200}}`

type wsUpstreamConn struct {
	key      string
	header   http.Header
	messages []map[string]any
	closed   chan struct{}
}

func newWSUpstream(t *testing.T) *wsUpstream {
	u := &wsUpstream{}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodGet {
			u.serveWebSocket(w, r)
			return
		}
		var body map[string]any
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		u.mu.Lock()
		u.posts = append(u.posts, body)
		u.postKeys = append(u.postKeys, keyOf(r))
		u.sent = append(u.sent, wsSent{keyOf(r), "http", len(b)})
		posted := 0
		for _, k := range u.postKeys {
			if k == keyOf(r) {
				posted++
			}
		}
		limit, limited := u.limited[keyOf(r)]
		u.mu.Unlock()
		if foreign := encryptedFor(body); foreign != "" && foreign != keyOf(r) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, foreignReasoningFrame)
			return
		}
		if limited && posted > limit {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprint(w, usageLimitFrame)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, ev := range u.reply() {
			fmt.Fprintf(w, "data: %s\n\n", ev)
		}
	}))
	t.Cleanup(u.Close)
	return u
}

func (u *wsUpstream) reply() [][]byte {
	u.mu.Lock()
	u.n++
	n := u.n
	u.mu.Unlock()
	id, text := fmt.Sprintf("resp_%d", n), fmt.Sprintf("reply %d", n)
	item := map[string]any{"id": fmt.Sprintf("msg_%d", n), "type": "message", "status": "completed", "role": "assistant",
		"content": []any{map[string]any{"type": "output_text", "text": text, "annotations": []any{}}}}
	resp := func(status string, output []any) map[string]any {
		return map[string]any{"id": id, "object": "response", "status": status, "model": "gpt-test", "output": output}
	}
	var out [][]byte
	for _, ev := range []map[string]any{
		{"type": "response.created", "sequence_number": 0, "response": resp("in_progress", []any{})},
		{"type": "response.output_text.delta", "sequence_number": 1, "output_index": 0, "item_id": item["id"], "content_index": 0, "delta": text},
		{"type": "response.output_item.done", "sequence_number": 2, "output_index": 0, "item": item},
		{"type": "response.completed", "sequence_number": 3, "response": resp("completed", []any{item})},
	} {
		b, _ := json.Marshal(ev)
		out = append(out, b)
	}
	return out
}

func (u *wsUpstream) serveWebSocket(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(-1)
	if n := u.takes[keyOf(r)]; n > 0 {
		c.SetReadLimit(n)
	}
	conn := &wsUpstreamConn{key: keyOf(r), header: r.Header.Clone(), closed: make(chan struct{})}
	defer close(conn.closed)
	u.mu.Lock()
	u.conns = append(u.conns, conn)
	hold := u.hold
	u.mu.Unlock()
	for {
		_, data, err := c.Read(context.Background())
		if err != nil {
			return
		}
		var m map[string]any
		_ = json.Unmarshal(data, &m)
		u.mu.Lock()
		conn.messages = append(conn.messages, m)
		u.sent = append(u.sent, wsSent{conn.key, "websocket", len(data)})
		limit, limited := u.limited[conn.key]
		refuse := limited && len(conn.messages) > limit
		silent := u.silent[conn.key]
		u.mu.Unlock()
		if silent {
			continue
		}
		if foreign := encryptedFor(m); foreign != "" && foreign != conn.key {
			if c.Write(context.Background(), websocket.MessageText, []byte(foreignReasoningFrame)) != nil {
				return
			}
			continue
		}
		if refuse {
			if c.Write(context.Background(), websocket.MessageText, []byte(usageLimitFrame)) != nil {
				return
			}
			continue
		}
		for i, ev := range u.reply() {
			if c.Write(context.Background(), websocket.MessageText, ev) != nil {
				return
			}
			if i == 0 && hold != nil {
				ended := make(chan struct{})
				go func() {
					_, _, _ = c.Read(context.Background())
					close(ended)
				}()
				select {
				case <-hold:
				case <-ended:
				}
				return
			}
		}
	}
}

func (u *wsUpstream) connections() []wsUpstreamConn {
	u.mu.Lock()
	defer u.mu.Unlock()
	var out []wsUpstreamConn
	for _, c := range u.conns {
		out = append(out, wsUpstreamConn{key: c.key, header: c.header, messages: append([]map[string]any(nil), c.messages...), closed: c.closed})
	}
	return out
}

func startWSCore(t *testing.T, u *wsUpstream, websockets bool, keys ...string) string {
	return startWSCoreAccounts(t, u, websockets, nil, keys...)
}

func startWSCoreAccounts(t *testing.T, u *wsUpstream, websockets bool, configure func(i int, acct map[string]any), keys ...string) string {
	t.Helper()
	var accounts []any
	for i, k := range keys {
		acct := map[string]any{
			"id":         "acct-" + k,
			"models":     []string{"gpt-test"},
			"settings":   map[string]any{"base_url": u.URL + "/v1", "websockets": websockets},
			"credential": map[string]any{"kind": "api_key", "api_key": k},
		}
		if configure != nil {
			configure(i, acct)
		}
		accounts = append(accounts, acct)
	}
	cfg := map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"routing":        map[string]any{"strategy": "round-robin"},
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "codex", "pluxy-extension.json"),
			"accounts": accounts,
		},
	}
	if u.policy != "" {
		cfg["drop_policy"] = u.policy
	}
	return runCore(t, cfg)
}

func dialResponses(t *testing.T, base string, headers ...string) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	h := http.Header{"Authorization": {"Bearer " + clientKey}}
	for i := 0; i+1 < len(headers); i += 2 {
		h.Set(headers[i], headers[i+1])
	}
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(base, "http")+"/v1/responses", &websocket.DialOptions{HTTPHeader: h})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.CloseNow() })
	return c
}

func wsCreate(text, previous string) map[string]any {
	m := map[string]any{"type": "response.create", "model": "gpt-test",
		"input": []any{map[string]any{"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": text}}}}}
	if previous != "" {
		m["previous_response_id"] = previous
	}
	return m
}

func wsTurn(t *testing.T, c *websocket.Conn, msg map[string]any) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	b, _ := json.Marshal(msg)
	if err := c.Write(ctx, websocket.MessageText, b); err != nil {
		t.Fatal(err)
	}
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("reading the turn: %v", err)
		}
		var m map[string]any
		if err := json.Unmarshal(data, &m); err != nil {
			t.Fatalf("message %q: %v", data, err)
		}
		switch m["type"] {
		case "response.completed", "response.incomplete", "response.failed", "error":
			return m
		}
	}
}

func responseID(m map[string]any) string {
	r, _ := m["response"].(map[string]any)
	id, _ := r["id"].(string)
	return id
}

func TestResponsesWebSocketStaysOnOneAccount(t *testing.T) {
	t.Parallel()
	u := newWSUpstream(t)
	base := startWSCore(t, u, true, "sk-a", "sk-b")

	c := dialResponses(t, base)
	first := wsTurn(t, c, wsCreate("one", ""))
	if first["type"] != "response.completed" {
		t.Fatalf("first turn ended with %v", first)
	}
	second := wsTurn(t, c, wsCreate("two", responseID(first)))
	third := wsTurn(t, c, wsCreate("three", ""))
	for i, m := range []map[string]any{second, third} {
		if m["type"] != "response.completed" {
			t.Fatalf("turn %d ended with %v", i+2, m)
		}
	}
	conns := u.connections()
	if len(conns) != 1 || len(conns[0].messages) != 3 {
		t.Fatalf("upstream sockets: %+v; want one carrying the three turns", conns)
	}
	msgs := conns[0].messages
	if msgs[1]["previous_response_id"] != responseID(first) || msgs[1]["type"] != "response.create" {
		t.Errorf("second turn went upstream as %v; want a response.create continuing %s", msgs[1], responseID(first))
	}
	if _, ok := msgs[2]["previous_response_id"]; ok {
		t.Errorf("third turn went upstream as %v; want no previous_response_id", msgs[2])
	}

	other := dialResponses(t, base)
	if m := wsTurn(t, other, wsCreate("hello", "")); m["type"] != "response.completed" {
		t.Fatalf("other socket's turn ended with %v", m)
	}
	conns = u.connections()
	if len(conns) != 2 || conns[0].key == conns[1].key {
		t.Errorf("upstream sockets use keys %v; want the second client socket on the other account", keysOf(conns))
	}
	u.mu.Lock()
	posts := len(u.posts)
	u.mu.Unlock()
	if posts != 0 {
		t.Errorf("upstream got %d HTTP requests, want none", posts)
	}
}

func keysOf(conns []wsUpstreamConn) []string {
	var ks []string
	for _, c := range conns {
		ks = append(ks, c.key)
	}
	return ks
}

func TestResponsesWebSocketOverHTTPCarriesTheConversation(t *testing.T) {
	t.Parallel()
	u := newWSUpstream(t)
	base := startWSCore(t, u, false, "sk-a")

	c := dialResponses(t, base)
	first := wsTurn(t, c, wsCreate("one", ""))
	second := wsTurn(t, c, wsCreate("two", responseID(first)))
	if first["type"] != "response.completed" || second["type"] != "response.completed" {
		t.Fatalf("turns ended with %v and %v", first, second)
	}
	if conns := u.connections(); len(conns) != 0 {
		t.Fatalf("upstream got %d WebSockets, want none", len(conns))
	}
	u.mu.Lock()
	posts := u.posts
	u.mu.Unlock()
	if len(posts) != 2 {
		t.Fatalf("upstream got %d HTTP requests, want 2", len(posts))
	}
	if _, ok := posts[1]["previous_response_id"]; ok {
		t.Errorf("second request has previous_response_id: %v", posts[1])
	}
	var texts []string
	input, _ := posts[1]["input"].([]any)
	for _, it := range input {
		item, _ := it.(map[string]any)
		content, _ := item["content"].([]any)
		for _, p := range content {
			part, _ := p.(map[string]any)
			texts = append(texts, fmt.Sprint(part["text"]))
		}
	}
	if strings.Join(texts, "|") != "one|reply 1|two" {
		t.Errorf("second request's input texts are %q, want one, reply 1, two", texts)
	}
}

func TestResponsesWebSocketDisconnectClosesUpstream(t *testing.T) {
	t.Parallel()
	u := newWSUpstream(t)
	u.hold = make(chan struct{})
	defer close(u.hold)
	base := startWSCore(t, u, true, "sk-a")

	c := dialResponses(t, base)
	b, _ := json.Marshal(wsCreate("one", ""))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := c.Write(ctx, websocket.MessageText, b); err != nil {
		t.Fatal(err)
	}
	if _, data, err := c.Read(ctx); err != nil || !strings.Contains(string(data), "response.created") {
		t.Fatalf("first message %q, %v; want response.created", data, err)
	}
	c.CloseNow()
	conns := u.connections()
	if len(conns) != 1 {
		t.Fatalf("upstream sockets: %d, want 1", len(conns))
	}
	select {
	case <-conns[0].closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the upstream WebSocket stayed open after the client went away")
	}
}

func copyDir(t *testing.T, dir string) string {
	t.Helper()
	out := t.TempDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := testenv.WriteProgram(filepath.Join(out, e.Name()), b); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func TestResponsesWebSocketSessionAcrossReload(t *testing.T) {
	t.Parallel()
	u := newWSUpstream(t)
	config := func(dir string) map[string]any {
		return map[string]any{
			"listen":         "127.0.0.1:0",
			"client_keys":    []string{clientKey},
			"management_key": managementKeyHash,
			"extension": map[string]any{
				"manifest": filepath.Join(dir, "pluxy-extension.json"),
				"accounts": []any{map[string]any{
					"id":         "acct-a",
					"models":     []string{"gpt-test"},
					"settings":   map[string]any{"base_url": u.URL + "/v1", "websockets": true},
					"credential": map[string]any{"kind": "api_key", "api_key": "sk-a"},
				}},
			},
		}
	}
	first, second := copyDir(t, filepath.Join(binDir, "codex")), copyDir(t, filepath.Join(binDir, "codex"))
	base, path, _ := runCoreArgs(t, config(first), noWatch...)

	c := dialResponses(t, base)
	one := wsTurn(t, c, wsCreate("one", ""))
	if one["type"] != "response.completed" {
		t.Fatalf("first turn ended with %v", one)
	}
	writeConfig(t, path, config(second))
	if code, s := reload(t, base); code != http.StatusOK {
		t.Fatalf("reload: status %d, %+v", code, s)
	}
	waitStatus(t, base, "only the new extension", func(s coreStatus) bool { return len(s.Extensions) == 1 })

	refused := wsTurn(t, c, wsCreate("wrong thread", "different-response"))
	if e, _ := refused["error"].(map[string]any); refused["type"] != "error" || e["code"] != "previous_response_not_found" {
		t.Fatalf("stale continuation after the reload: %v; want previous_response_not_found", refused)
	}
	if m := wsTurn(t, c, wsCreate("two", responseID(one))); m["type"] != "response.completed" {
		t.Fatalf("matching continuation after the reload ended with %v", m)
	}
	conns := u.connections()
	if len(conns) != 2 || len(conns[1].messages) != 1 {
		t.Fatalf("want one request on the new socket, got %+v", conns)
	}
	opening := conns[1].messages[0]
	if got := inputTexts(opening); !slices.Equal(got, []string{"one", "reply 1", "two"}) || opening["previous_response_id"] != nil {
		t.Fatalf("replayed %v, want the whole conversation without a previous response ID", opening)
	}
	if m := wsTurn(t, c, wsCreate("three", "")); m["type"] != "response.completed" {
		t.Fatalf("full turn after the reload ended with %v", m)
	}
	if conns := u.connections(); len(conns) != 2 {
		t.Errorf("upstream sockets: %d, want 2 (one per extension process)", len(conns))
	}
}

func TestResponsesWebSocketKeepsItsAccountWhenBusy(t *testing.T) {
	t.Parallel()
	u := newWSUpstream(t)
	base := startWSCoreAccounts(t, u, true, func(i int, acct map[string]any) {
		if i == 0 {
			acct["max_concurrency"] = 1
		}
	}, "sk-a", "sk-b")

	c := dialResponses(t, base)
	if m := wsTurn(t, c, wsCreate("one", "")); m["type"] != "response.completed" {
		t.Fatalf("first turn ended with %v", m)
	}
	if conns := u.connections(); len(conns) != 1 || conns[0].key != "sk-a" {
		t.Fatalf("first turn's upstream sockets use keys %v, want sk-a", keysOf(conns))
	}
	hold := make(chan struct{})
	u.mu.Lock()
	u.hold = hold
	u.mu.Unlock()
	busy := dialResponses(t, base, "X-Pluxy-Account", "acct-sk-a")
	b, _ := json.Marshal(wsCreate("busy", ""))
	if err := busy.Write(context.Background(), websocket.MessageText, b); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, data, err := busy.Read(ctx); err != nil || !strings.Contains(string(data), "response.created") {
		t.Fatalf("busy socket's first message %q, %v", data, err)
	}
	defer close(hold)

	b, _ = json.Marshal(wsCreate("two", ""))
	if err := c.Write(ctx, websocket.MessageText, b); err != nil {
		t.Fatal(err)
	}
	for {
		_, data, err := c.Read(ctx)
		if err != nil || strings.Contains(string(data), `"response.completed"`) || strings.Contains(string(data), `"type":"error"`) {
			break
		}
	}
	if ctx.Err() != nil {
		t.Fatal("the turn neither ended nor was refused while sk-a was busy")
	}
	if keys := keysOf(u.connections()); slices.Contains(keys, "sk-b") {
		t.Errorf("upstream sockets use keys %v; the socket moved to sk-b", keys)
	}
}

func TestResponsesWebSocketLossFencesQueuedInput(t *testing.T) {
	t.Parallel()
	u := newWSUpstream(t)
	u.hold = make(chan struct{})
	base := startWSCore(t, u, true, "sk-a")

	c := dialResponses(t, base)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	send := func(m map[string]any) {
		b, _ := json.Marshal(m)
		if err := c.Write(ctx, websocket.MessageText, b); err != nil {
			t.Fatal(err)
		}
	}
	read := func() map[string]any {
		_, data, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		var m map[string]any
		_ = json.Unmarshal(data, &m)
		return m
	}
	send(wsCreate("one", ""))
	if m := read(); m["type"] != "response.created" {
		t.Fatalf("first message %v, want response.created", m)
	}
	send(wsCreate("two", ""))
	time.Sleep(200 * time.Millisecond)
	close(u.hold)
	code := func(m map[string]any) any {
		e, _ := m["error"].(map[string]any)
		return e["code"]
	}
	if m := read(); code(m) != "upstream_websocket_lost" {
		t.Fatalf("after the loss: %v, want upstream_websocket_lost", m)
	}
	if m := read(); code(m) != "previous_response_not_found" {
		t.Fatalf("queued create: %v, want previous_response_not_found", m)
	}
	if n := len(u.connections()); n != 1 {
		t.Errorf("upstream sockets: %d, want 1", n)
	}
}

func TestResponsesWebSocketAnyOriginWithClientKey(t *testing.T) {
	t.Parallel()
	u := newWSUpstream(t)
	base := startWSCore(t, u, true, "sk-a")
	c := dialResponses(t, base, "Origin", "https://example.test")
	if m := wsTurn(t, c, wsCreate("one", "")); m["type"] != "response.completed" {
		t.Fatalf("turn ended with %v", m)
	}
}

func TestCodexDirectRoutesAliasResponses(t *testing.T) {
	t.Parallel()
	u := newWSUpstream(t)
	base := startWSCore(t, u, true, "sk-a")
	paths := []string{"/v1/responses", "/backend-api/codex/responses"}
	for _, path := range paths {
		resp := postPath(t, context.Background(), base, path, clientKey, `{"model":"gpt-test","input":"hi"}`)
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), "reply") {
			t.Errorf("POST %s: status %d: %s", path, resp.StatusCode, raw)
		}
		resp = postPath(t, context.Background(), base, path, "", `{"model":"gpt-test","input":"hi"}`)
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("POST %s without a key: status %d, want 401", path, resp.StatusCode)
		}
	}
	for _, path := range paths {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(base, "http")+path,
			&websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + clientKey}}})
		cancel()
		if err != nil {
			t.Fatalf("WebSocket %s: %v", path, err)
		}
		if m := wsTurn(t, c, wsCreate("one", "")); m["type"] != "response.completed" {
			t.Errorf("WebSocket %s: turn ended with %v", path, m)
		}
		c.CloseNow()

		ctx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
		_, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(base, "http")+path, nil)
		cancel()
		if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("WebSocket %s without a key: err %v, want a 401", path, err)
		}
	}
}

func TestResponsesWebSocketTurnMovesToAnotherAccountWhenItsSocketRefuses(t *testing.T) {
	t.Parallel()
	u := newWSUpstream(t)
	u.limited = map[string]int{"sk-a": 1, "sk-b": 1, "sk-c": 1}
	base := startWSCoreAccounts(t, u, true, func(i int, acct map[string]any) {
		if i == 0 {
			acct["priority"] = 10
		}
	}, "sk-a", "sk-b", "sk-c")

	c := dialResponses(t, base)
	prev := ""
	for i, text := range []string{"one", "two", "three"} {
		m := wsTurn(t, c, wsCreate(text, prev))
		if m["type"] != "response.completed" {
			t.Fatalf("turn %d ended with %v; want it answered", i+1, m)
		}
		prev = responseID(m)
	}
	conns := u.connections()
	if len(conns) != 3 || conns[0].key != "sk-a" || conns[1].key == "sk-a" || conns[2].key == "sk-a" || conns[1].key == conns[2].key {
		t.Fatalf("upstream sockets use keys %v; want one on each account, sk-a first", keysOf(conns))
	}
	for i, want := range [][]string{{"one", "reply 1", "two"}, {"one", "reply 1", "two", "reply 2", "three"}} {
		opening := conns[i+1].messages[0]
		if got := inputTexts(opening); !slices.Equal(got, want) || opening["previous_response_id"] != nil {
			t.Errorf("the socket on %s opened with %v continuing %v; want the whole conversation continuing nothing",
				conns[i+1].key, got, opening["previous_response_id"])
		}
		if n := len(conns[i].messages); n != 2 {
			t.Errorf("the socket on %s got %d messages, want an answered turn and a refused one", conns[i].key, n)
		}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.posts) != 0 {
		t.Errorf("upstream got HTTP requests on %v, want none", u.postKeys)
	}
}

func TestResponsesWebSocketSendsOnlyNewInputAfterAMove(t *testing.T) {
	t.Parallel()
	u := newWSUpstream(t)
	u.limited = map[string]int{"sk-a": 2}
	base := startWSCoreAccounts(t, u, true, func(i int, acct map[string]any) {
		if i == 0 {
			acct["priority"] = 10
		}
	}, "sk-a", "sk-b")

	c := dialResponses(t, base)
	first := strings.Repeat("x", 800<<10)
	texts, prev := []string{first}, ""
	var conversation []string
	for turn := 1; turn <= 7; turn++ {
		if turn > 1 {
			texts = append(texts, fmt.Sprintf("turn %d ", turn)+strings.Repeat("y", 4<<10))
		}
		u.mu.Lock()
		before := len(u.sent)
		u.mu.Unlock()
		m := wsTurn(t, c, wsCreate(texts[turn-1], prev))
		if m["type"] != "response.completed" {
			t.Fatalf("turn %d ended with %v", turn, m)
		}
		prev = responseID(m)
		conversation = append(conversation, texts[turn-1], fmt.Sprintf("reply %d", turn))
		u.mu.Lock()
		sent := append([]wsSent(nil), u.sent[before:]...)
		u.mu.Unlock()
		for _, r := range sent {
			t.Logf("turn %d: %d bytes to %s over %s", turn, r.bytes, r.key, r.over)
		}
		if last := sent[len(sent)-1]; turn > 3 && (len(sent) != 1 || last.key != "sk-b" || last.bytes > 16<<10) {
			t.Errorf("turn %d, after the move, sent %+v; want one message to sk-b with only the new input", turn, sent)
		}
	}

	conns := u.connections()
	if len(conns) != 2 || conns[1].key != "sk-b" || len(conns[1].messages) != 5 {
		t.Fatalf("upstream sockets use keys %v; want sk-a's and one on sk-b carrying the last five turns", keysOf(conns))
	}
	var held []string
	for i, m := range conns[1].messages {
		answered := i + 3
		if i > 0 && m["previous_response_id"] != fmt.Sprintf("resp_%d", answered-1) {
			t.Errorf("turn %d continues %v, want the response of the turn before it", answered, m["previous_response_id"])
		}
		held = append(append(held, inputTexts(m)...), fmt.Sprintf("reply %d", answered))
	}
	if !slices.Equal(held, conversation) {
		t.Errorf("sk-b's socket holds %d texts that differ from the client's conversation of %d", len(held), len(conversation))
	}
}

func movedConversation(t *testing.T, u *wsUpstream, configure func(i int, acct map[string]any), turns int, item map[string]any) {
	t.Helper()
	base := startWSCoreAccounts(t, u, true, func(i int, acct map[string]any) {
		if i == 0 {
			acct["priority"] = 10
		}
		if configure != nil {
			configure(i, acct)
		}
	}, "sk-a", "sk-b")
	c := dialResponses(t, base)
	prev := ""
	for turn := 1; turn <= turns; turn++ {
		msg := wsCreate(fmt.Sprintf("turn %d", turn), prev)
		if item != nil && turn == 1 {
			msg["input"] = append(msg["input"].([]any), item)
		}
		m := wsTurn(t, c, msg)
		if m["type"] != "response.completed" {
			t.Fatalf("turn %d ended with %v", turn, m)
		}
		prev = responseID(m)
	}
}

func websocketsOffOn(account int) func(i int, acct map[string]any) {
	return func(i int, acct map[string]any) {
		if i == account {
			acct["settings"].(map[string]any)["websockets"] = false
		}
	}
}

func wholeConversation(turn int) []string {
	var texts []string
	for i := 1; i < turn; i++ {
		texts = append(texts, fmt.Sprintf("turn %d", i), fmt.Sprintf("reply %d", i))
	}
	return append(texts, fmt.Sprintf("turn %d", turn))
}

func TestResponsesWebSocketLeavesHTTPWhenItMovesToAnAccountWithWebSockets(t *testing.T) {
	t.Parallel()
	u := newWSUpstream(t)
	u.limited = map[string]int{"sk-a": 2}
	movedConversation(t, u, websocketsOffOn(0), 6, nil)
	conns := u.connections()
	if len(conns) != 1 || conns[0].key != "sk-b" || len(conns[0].messages) != 4 {
		t.Fatalf("upstream sockets use keys %v; want one on sk-b carrying the last four turns", keysOf(conns))
	}
	opening := conns[0].messages[0]
	if got := inputTexts(opening); !slices.Equal(got, wholeConversation(3)) || opening["previous_response_id"] != nil {
		t.Errorf("the socket opened with %v continuing %v; want the whole conversation continuing nothing", got, opening["previous_response_id"])
	}
	for i, m := range conns[0].messages[1:] {
		if got := inputTexts(m); !slices.Equal(got, []string{fmt.Sprintf("turn %d", i+4)}) || m["previous_response_id"] != fmt.Sprintf("resp_%d", i+3) {
			t.Errorf("turn %d went up as %v continuing %v; want only its own input", i+4, got, m["previous_response_id"])
		}
	}
}

func TestResponsesWebSocketStaysOnHTTPWhereTheMovedConversationCannotLeaveIt(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		configure func(i int, acct map[string]any)
		takes     map[string]int64
		item      map[string]any
		sockets   []string
	}{
		{name: "account without WebSockets", configure: websocketsOffOn(1), sockets: []string{"sk-a"}},
		{name: "conversation over the socket's message limit", takes: map[string]int64{"sk-b": 256}, sockets: []string{"sk-a", "sk-b"}},
		{name: "conversation with a reference to a stored item", item: map[string]any{"type": "item_reference", "id": "msg_stored"}, sockets: []string{"sk-a"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			u := newWSUpstream(t)
			u.limited, u.takes = map[string]int{"sk-a": 1}, tc.takes
			movedConversation(t, u, tc.configure, 5, tc.item)
			if got := keysOf(u.connections()); !slices.Equal(got, tc.sockets) {
				t.Errorf("upstream sockets use keys %v, want %v: no new attempt on each turn", got, tc.sockets)
			}
			u.mu.Lock()
			defer u.mu.Unlock()
			if len(u.posts) != 4 {
				t.Fatalf("upstream got %d HTTP requests, want the four turns after the first", len(u.posts))
			}
			for i, body := range u.posts {
				if got := inputTexts(body); u.postKeys[i] != "sk-b" || !slices.Equal(got, wholeConversation(i+2)) {
					t.Errorf("turn %d went to %s with %v; want the whole conversation on sk-b", i+2, u.postKeys[i], got)
				}
			}
		})
	}
}

func encryptedFor(body map[string]any) string {
	items, _ := body["input"].([]any)
	for _, it := range items {
		if m, _ := it.(map[string]any); m["type"] == "reasoning" {
			key, _ := m["encrypted_content"].(string)
			return key
		}
	}
	return ""
}

func TestResponsesWebSocketMovesAConversationWithReasoningOfTheOtherAccount(t *testing.T) {
	t.Parallel()
	u := newWSUpstream(t)
	u.limited = map[string]int{"sk-a": 1}
	movedConversation(t, u, nil, 5, map[string]any{"type": "reasoning", "id": "rs_1", "summary": []any{}, "encrypted_content": "sk-a"})
	conns := u.connections()
	if len(conns) != 3 || len(conns[1].messages) != 1 || len(conns[2].messages) != 4 {
		t.Fatalf("upstream sockets %+v; want sk-b to refuse the reasoning once, then carry the last four turns", conns)
	}
	opening := conns[2].messages[0]
	if got := inputTexts(opening); !slices.Equal(got, wholeConversation(2)) || encryptedFor(opening) != "" || opening["previous_response_id"] != nil {
		t.Errorf("sk-b's socket opened with %v; want the whole conversation without the other account's reasoning", opening)
	}
	for i, m := range conns[2].messages[1:] {
		if got := inputTexts(m); !slices.Equal(got, []string{fmt.Sprintf("turn %d", i+3)}) {
			t.Errorf("turn %d went up as %v; want only its own input", i+3, got)
		}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.posts) != 0 {
		t.Errorf("upstream got %d HTTP requests, want none", len(u.posts))
	}
}

func TestResponsesWebSocketMoveKeepsDropPolicyForReasoningOfTheOtherAccount(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		policy   string
		sent     int
		answered bool
	}{
		{policy: "report", sent: 2, answered: true},
		{policy: "reject", sent: 1},
	} {
		t.Run(tc.policy, func(t *testing.T) {
			t.Parallel()
			u := newWSUpstream(t)
			u.limited, u.policy = map[string]int{"sk-a": 1}, tc.policy
			base := startWSCoreAccounts(t, u, true, func(i int, acct map[string]any) {
				if i == 0 {
					acct["priority"] = 10
				}
			}, "sk-a", "sk-b")
			c := dialResponses(t, base)
			opening := wsCreate("one", "")
			opening["input"] = append(opening["input"].([]any), map[string]any{"type": "reasoning", "id": "rs_1", "summary": []any{}, "encrypted_content": "sk-a"})
			first := wsTurn(t, c, opening)
			second := wsTurn(t, c, wsCreate("two", responseID(first)))
			if tc.answered != (second["type"] == "response.completed") {
				t.Errorf("the turn that moved ended with %v, want it answered: %v", second, tc.answered)
			}
			if e, _ := second["error"].(map[string]any); !tc.answered && (second["status"] != 400.0 || e["code"] != "invalid_encrypted_content") {
				t.Errorf("the turn that moved ended with %v; want the upstream's 400", second)
			}
			u.mu.Lock()
			defer u.mu.Unlock()
			toB := 0
			for _, sent := range u.sent {
				if sent.key == "sk-b" {
					toB++
				}
			}
			if toB != tc.sent {
				t.Errorf("sk-b got the turn %d times, want %d: %+v", toB, tc.sent, u.sent)
			}
		})
	}
}

func inputTexts(body map[string]any) []string {
	var out []string
	items, _ := body["input"].([]any)
	for _, it := range items {
		m, _ := it.(map[string]any)
		parts, _ := m["content"].([]any)
		for _, p := range parts {
			pm, _ := p.(map[string]any)
			if s, ok := pm["text"].(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}
