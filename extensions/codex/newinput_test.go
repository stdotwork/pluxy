package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"weak"

	"github.com/coder/websocket"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
	"github.com/stdotwork/pluxy/sdk/wirecase/wirecasetest"
)

type sentTurn struct {
	socket       int
	bytes        int
	continued    bool
	conversation []json.RawMessage
	fields       map[string]json.RawMessage
}

type upstreamReply struct {
	status int
	body   string
	header http.Header
	frames []string
	then   func(ctx context.Context, c *websocket.Conn)
}

type statefulUpstream struct {
	*httptest.Server
	t             *testing.T
	upgrade       int
	upgradeHeader http.Header
	readLimit     int64
	script        func(n int) *upstreamReply
	mu            sync.Mutex
	handshakes    int
	turns         []sentTurn
	closed        chan int
	connections   []*websocket.Conn
}

func newStatefulUpstream(t *testing.T) *statefulUpstream {
	t.Helper()
	u := &statefulUpstream{t: t, closed: make(chan int, 100)}
	u.Server = httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(u.serve)))
	t.Cleanup(u.Close)
	return u
}

func (u *statefulUpstream) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		body, _ := io.ReadAll(r.Body)
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(body, &fields)
		n := u.record(sentTurn{bytes: len(body), conversation: inputItems(fields), fields: fields})
		reply := u.reply(n)
		if reply.status != 0 {
			maps.Copy(w.Header(), reply.header)
			w.WriteHeader(reply.status)
			_, _ = io.WriteString(w, reply.body)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, frame := range reply.frames {
			fmt.Fprintf(w, "data: %s\n\n", strings.ReplaceAll(frame, "\n", " "))
		}
		w.(http.Flusher).Flush()
		if reply.then != nil {
			reply.then(r.Context(), nil)
		}
		return
	}
	u.mu.Lock()
	u.handshakes++
	socket := u.handshakes
	u.mu.Unlock()
	if u.upgrade != 0 {
		maps.Copy(w.Header(), u.upgradeHeader)
		w.WriteHeader(u.upgrade)
		return
	}
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	c.SetReadLimit(1 << 24)
	if u.readLimit > 0 {
		c.SetReadLimit(u.readLimit)
	}
	u.mu.Lock()
	u.connections = append(u.connections, c)
	u.mu.Unlock()
	defer func() {
		c.CloseNow()
		u.closed <- socket
	}()
	var previous string
	var held []json.RawMessage
	for {
		_, message, err := c.Read(context.Background())
		if err != nil {
			return
		}
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(message, &fields)
		conversation := inputItems(fields)
		var continues string
		_ = json.Unmarshal(fields["previous_response_id"], &continues)
		if continues != "" {
			if continues != previous {
				u.record(sentTurn{socket: socket, bytes: len(message), continued: true, fields: fields})
				_ = c.Write(context.Background(), websocket.MessageText, []byte(notFoundFrame))
				continue
			}
			conversation = append(slices.Clone(held), conversation...)
		}
		n := u.record(sentTurn{socket: socket, bytes: len(message), continued: continues != "", conversation: conversation, fields: fields})
		reply := u.reply(n)
		previous, held = "", conversation
		for _, frame := range reply.frames {
			var f struct {
				Type     string          `json:"type"`
				Item     json.RawMessage `json:"item"`
				Response struct {
					ID string `json:"id"`
				} `json:"response"`
			}
			_ = json.Unmarshal([]byte(frame), &f)
			switch f.Type {
			case "response.output_item.done":
				held = append(held, f.Item)
			case "response.completed":
				previous = f.Response.ID
			}
			if c.Write(context.Background(), websocket.MessageText, []byte(frame)) != nil {
				return
			}
		}
		if reply.then != nil {
			ctx, cancel := context.WithCancel(c.CloseRead(context.Background()))
			reply.then(ctx, c)
			cancel()
			return
		}
	}
}

const (
	notFoundFrame = `{"type":"error","status":400,"error":{"type":"invalid_request_error","code":"previous_response_not_found","message":"Previous response with id 'resp' not found.","param":"previous_response_id"}}`
	limitFrame    = `{"type":"error","status":400,"error":{"type":"invalid_request_error","code":"websocket_connection_limit_reached","message":"Responses websocket connection limit reached (60 minutes)."}}`
)

func inputItems(fields map[string]json.RawMessage) []json.RawMessage {
	var items []json.RawMessage
	_ = json.Unmarshal(fields["input"], &items)
	return items
}

func (u *statefulUpstream) record(s sentTurn) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.turns = append(u.turns, s)
	return len(u.turns)
}

func (u *statefulUpstream) reply(n int) *upstreamReply {
	if u.script != nil {
		if r := u.script(n); r != nil {
			return r
		}
	}
	return &upstreamReply{frames: turnFrames(n)}
}

func (u *statefulUpstream) sent() []sentTurn {
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Clone(u.turns)
}

func (u *statefulUpstream) kinds() string {
	var out []string
	for _, s := range u.sent() {
		switch {
		case s.socket == 0:
			out = append(out, "http")
		case s.continued:
			out = append(out, "new")
		default:
			out = append(out, "whole")
		}
	}
	return strings.Join(out, " ")
}

func replyItems(n int) []map[string]any {
	return []map[string]any{
		{"type": "reasoning", "id": fmt.Sprintf("rs_%d", n), "status": "completed", "encrypted_content": sealedReasoning(n),
			"summary": []any{map[string]any{"type": "summary_text", "text": "thinking"}}},
		{"type": "message", "id": fmt.Sprintf("msg_%d", n), "status": "completed", "role": "assistant", "phase": "commentary",
			"content": []any{map[string]any{"type": "output_text", "text": fmt.Sprintf("step %d: <looking> & \"reading\"", n), "annotations": []any{}, "logprobs": []any{}}}},
		{"type": "function_call", "id": fmt.Sprintf("fc_%d", n), "status": "completed", "call_id": fmt.Sprintf("call_%d", n), "name": "Bash",
			"arguments": fmt.Sprintf(`{"command": "ls %d && echo <ok>", "timeout": 1e3}`, n)},
	}
}

func sealedReasoning(n int) string {
	return base64.URLEncoding.EncodeToString(append([]byte{0x80, 0, 0, 0}, fmt.Sprintf("%0*d", 57+16*4-4, n)...))
}

func framesFor(n int, items []map[string]any) []string {
	id := fmt.Sprintf("resp_%d", n)
	frame := func(v map[string]any) string { return string(raw(v)) }
	out := []string{frame(map[string]any{"type": "response.created", "response": map[string]any{"id": id, "object": "response", "status": "in_progress", "model": "gpt-test", "output": []any{}}})}
	for i, item := range items {
		started := maps.Clone(item)
		started["status"] = "in_progress"
		delete(started, "encrypted_content")
		switch item["type"] {
		case "message":
			started["content"] = []any{}
		case "function_call":
			started["arguments"] = ""
		}
		out = append(out, frame(map[string]any{"type": "response.output_item.added", "output_index": i, "item": started}))
		switch item["type"] {
		case "message":
			out = append(out, frame(map[string]any{"type": "response.output_text.delta", "output_index": i, "content_index": 0, "item_id": item["id"],
				"delta": item["content"].([]any)[0].(map[string]any)["text"]}))
		case "function_call":
			out = append(out, frame(map[string]any{"type": "response.function_call_arguments.delta", "output_index": i, "item_id": item["id"], "delta": item["arguments"]}))
		}
		out = append(out, frame(map[string]any{"type": "response.output_item.done", "output_index": i, "item": item}))
	}
	return append(out, frame(map[string]any{"type": "response.completed", "response": map[string]any{"id": id, "object": "response", "status": "completed", "model": "gpt-test", "output": []any{},
		"usage": map[string]any{"input_tokens": 1000 + n, "output_tokens": 10, "total_tokens": 1010 + n, "input_tokens_details": map[string]any{"cached_tokens": 900}}}}))
}

func turnFrames(n int) []string { return framesFor(n, replyItems(n)) }

type claudeConversation struct {
	system   string
	effort   string
	tools    []any
	messages []any
	session  string
	caller   string
}

func newClaudeConversation() *claudeConversation {
	return &claudeConversation{system: "You are a coding agent.", effort: "high", session: "11111111-2222-3333-4444-555555555555", caller: "caller-a",
		tools:    []any{map[string]any{"name": "Bash", "description": "Run a command", "input_schema": map[string]any{"type": "object", "properties": map[string]any{"command": map[string]any{"type": "string"}, "timeout": map[string]any{"type": "number"}}}}},
		messages: []any{map[string]any{"role": "user", "content": "List the files."}}}
}

func (c *claudeConversation) answered(n int, result string) {
	c.messages = append(c.messages,
		map[string]any{"role": "assistant", "content": []any{
			map[string]any{"type": "thinking", "thinking": "thinking", "signature": sealedReasoning(n)},
			map[string]any{"type": "text", "text": fmt.Sprintf("step %d: <looking> & \"reading\"", n)},
			map[string]any{"type": "tool_use", "id": fmt.Sprintf("call_%d", n), "name": "Bash", "input": map[string]any{"timeout": json.Number("1e3"), "command": fmt.Sprintf("ls %d && echo <ok>", n)}},
		}},
		map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": fmt.Sprintf("call_%d", n), "content": result}}})
}

func (c *claudeConversation) request(t *testing.T) llm.Request {
	t.Helper()
	body, err := json.Marshal(map[string]any{"model": "gpt-test", "max_tokens": 32000, "stream": true, "system": c.system, "tools": c.tools, "messages": c.messages,
		"output_config": map[string]any{"effort": c.effort}})
	if err != nil {
		t.Fatal(err)
	}
	req, err := anthropicmessages.ParseRequest(body)
	if err != nil {
		t.Fatal(err)
	}
	req.Caller = c.caller
	if req.Native == nil {
		req.Native = &llm.Native{Format: llm.FormatAnthropicMessages, Body: body}
	}
	req.Native.Headers = map[string]string{"user-agent": "claude-cli/2.1.0", "x-claude-code-session-id": c.session}
	return req
}

func newInputAccount(u *statefulUpstream, on bool) protocol.Account {
	return protocol.Account{ID: "codex", Settings: raw(map[string]any{"base_url": u.URL, "websockets": true, "send_only_new_input": on}),
		Credential: subscription("access", "")}
}

var testLimits = socketLimits{held: 8, life: time.Minute, idle: time.Minute, evictAfter: 0, pingAfter: time.Minute, ping: 200 * time.Millisecond,
	dial: 5 * time.Second, refused: time.Minute, slowDial: time.Minute, slowPause: time.Minute}

func testSockets(t *testing.T, change func(*socketLimits)) *sockets {
	t.Helper()
	l := testLimits
	if change != nil {
		change(&l)
	}
	p := newSockets(l)
	t.Cleanup(func() {
		p.mu.Lock()
		held := slices.Collect(maps.Values(p.held))
		p.mu.Unlock()
		for _, c := range held {
			c.close()
		}
	})
	return p
}

func runTurnOn(ctx context.Context, p *sockets, acct protocol.Account, req llm.Request) ([]llm.Event, error) {
	ctx, s, a, err := accountFor(ctx, acct)
	if err != nil {
		return nil, err
	}
	ur, err := buildRequest(req, acct.ID, s, a, false)
	if err != nil {
		return nil, err
	}
	out := &sdk.Stream{}
	var resp *http.Response
	sent := false
	if turn, ok := newTurn(ctx, sdk.Call{Account: acct, Request: req}, ur, ur.body, s, a); ok {
		resp, sent, err = p.send(ctx, req, turn, ur, s, a, out)
	}
	if !sent {
		resp, err = post(ctx, req, ur, ur.body, s, a)
	}
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if failed(resp) {
		return nil, replyError(resp, ur.model, s.ModelLevelCooling)
	}
	rep := ur.repairs()
	rep.req = &req
	events := &collected{}
	err = relay(ctx, resp, renamer{events, ur.names}, rep)
	return events.events, err
}

func mustTurn(t *testing.T, p *sockets, acct protocol.Account, c *claudeConversation) []llm.Event {
	t.Helper()
	events, err := runTurnOn(context.Background(), p, acct, c.request(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(events) == 0 || !events[len(events)-1].Terminal() {
		t.Fatalf("the turn ended without a terminal event: %+v", events)
	}
	return events
}

func sameConversation(t *testing.T, name string, got, overHTTP sentTurn) {
	t.Helper()
	if len(got.conversation) != len(overHTTP.conversation) {
		t.Fatalf("%s: the upstream holds %d items, HTTP carries %d", name, len(got.conversation), len(overHTTP.conversation))
	}
	for i, item := range got.conversation {
		want := overHTTP.conversation[i]
		if string(item) == string(want) {
			continue
		}
		g, gok := outputDigest(item)
		w, wok := outputDigest(want)
		if !gok || !wok || g != w {
			t.Errorf("%s: item %d is\n%s\nHTTP carries\n%s", name, i, item, want)
		}
	}
	fields := maps.Clone(got.fields)
	whole := maps.Clone(overHTTP.fields)
	for _, m := range []map[string]json.RawMessage{fields, whole} {
		delete(m, "input")
		delete(m, "type")
		delete(m, "previous_response_id")
	}
	if !reflect.DeepEqual(fields, whole) {
		t.Errorf("%s: fields\n%s\nHTTP carries\n%s", name, raw(fields), raw(whole))
	}
}

func TestNewInputTurnsRebuildWhatHTTPCarries(t *testing.T) {
	on, off := newStatefulUpstream(t), newStatefulUpstream(t)
	p := testSockets(t, nil)
	c := newClaudeConversation()
	for n := 1; n <= 6; n++ {
		got := mustTurn(t, p, newInputAccount(on, true), c)
		want := mustTurn(t, p, newInputAccount(off, false), c)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("turn %d: the client gets %+v, over HTTP %+v", n, got, want)
		}
		c.answered(n, fmt.Sprintf("file%d.go", n))
	}
	if got := on.kinds(); got != "whole new new new new new" {
		t.Fatalf("sent %s", got)
	}
	if got := off.kinds(); got != "http http http http http http" {
		t.Fatalf("with the setting off, sent %s", got)
	}
	if on.handshakes != 1 {
		t.Errorf("%d handshakes, want 1", on.handshakes)
	}
	overHTTP := off.sent()
	for i, s := range on.sent() {
		sameConversation(t, fmt.Sprintf("turn %d", i+1), s, overHTTP[i])
	}
}

func TestSettingOffSendsTodaysRequests(t *testing.T) {
	u := newStatefulUpstream(t)
	acct := newInputAccount(u, false)
	c := newClaudeConversation()
	p := testSockets(t, nil)
	for n := 1; n <= 2; n++ {
		req := c.request(t)
		mustTurn(t, p, acct, c)
		_, s, a, _ := accountFor(context.Background(), acct)
		ur, err := buildRequest(req, acct.ID, s, a, false)
		if err != nil {
			t.Fatal(err)
		}
		if got := u.sent()[n-1]; got.socket != 0 || got.bytes != len(ur.body) || string(raw(got.fields)) != string(ur.body) {
			t.Errorf("turn %d went as %s, want %s over HTTP", n, raw(got.fields), ur.body)
		}
		c.answered(n, "a")
	}
	if u.handshakes != 0 || len(p.held) != 0 {
		t.Errorf("%d handshakes and %d held conversations with the setting off", u.handshakes, len(p.held))
	}
}

func TestNotFoundSendsTheWholeConversationOnce(t *testing.T) {
	for name, frame := range map[string]string{
		"not found":                notFoundFrame,
		"not found without status": `{"type":"error","error":{"type":"invalid_request_error","code":"previous_response_not_found","message":"gone"}}`,
		"not found, bare":          `{"type":"error","code":"previous_response_not_found","message":"gone","param":"previous_response_id"}`,
		"not found with a 404":     strings.Replace(notFoundFrame, "400", "404", 1),
		"not found with a 409":     strings.Replace(notFoundFrame, "400", "409", 1),
		"not found with a 500":     strings.Replace(notFoundFrame, "400", "500", 1),
		"60 minutes are up":        limitFrame,
	} {
		t.Run(name, func(t *testing.T) {
			u, plain := newStatefulUpstream(t), newStatefulUpstream(t)
			u.script = func(n int) *upstreamReply {
				if n == 2 {
					return &upstreamReply{frames: []string{rateLimitsFrame, frame}}
				}
				return nil
			}
			plain.script = func(n int) *upstreamReply { return &upstreamReply{frames: turnFrames(max(n, 2*n-1))} }
			p := testSockets(t, nil)
			c := newClaudeConversation()
			mustTurn(t, p, newInputAccount(u, true), c)
			mustTurn(t, p, newInputAccount(plain, false), c)
			c.answered(1, "a")
			got := mustTurn(t, p, newInputAccount(u, true), c)
			want := mustTurn(t, p, newInputAccount(plain, false), c)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("the client gets %+v, over HTTP %+v", got, want)
			}
			c.answered(3, "b")
			mustTurn(t, p, newInputAccount(u, true), c)
			if got := u.kinds(); got != "whole new whole new" {
				t.Errorf("sent %s", got)
			}
		})
	}
}

func TestSecondAttemptAtTheConnectionLimitGoesOverHTTP(t *testing.T) {
	u := newStatefulUpstream(t)
	u.script = func(n int) *upstreamReply {
		if n == 2 || n == 3 {
			return &upstreamReply{frames: []string{limitFrame}}
		}
		return nil
	}
	p := testSockets(t, nil)
	c := newClaudeConversation()
	mustTurn(t, p, newInputAccount(u, true), c)
	c.answered(1, "a")
	mustTurn(t, p, newInputAccount(u, true), c)
	if got := u.kinds(); got != "whole new whole http" {
		t.Errorf("sent %s", got)
	}
}

func TestRefusedWholeConversationIsNotSentAgain(t *testing.T) {
	u := newStatefulUpstream(t)
	u.script = func(n int) *upstreamReply {
		return &upstreamReply{frames: []string{`{"type":"error","status":400,"error":{"type":"invalid_request_error","message":"bad tool"}}`}}
	}
	_, err := runTurnOn(context.Background(), testSockets(t, nil), newInputAccount(u, true), newClaudeConversation().request(t))
	var e *llm.Error
	if !errors.As(err, &e) || e.Code != llm.CodeInvalidRequest || e.Status != http.StatusBadRequest {
		t.Errorf("error %+v", err)
	}
	if got := u.kinds(); got != "whole" {
		t.Errorf("sent %s", got)
	}
}

func TestOtherRefusalsOfAContinuationReachTheClient(t *testing.T) {
	refusal := func(status int, fields string) string {
		return fmt.Sprintf(`{"type":"error","status":%d,"error":{"message":"no"%s}}`, status, fields)
	}
	for name, tc := range map[string]struct {
		frame  string
		status int
	}{
		"plain 400":                    {refusal(400, ""), 400},
		"400 for a tool call it lacks": {refusal(400, `,"type":"invalid_request_error","param":"input"`), 400},
		"400 with another code":        {refusal(400, `,"code":"context_length_exceeded"`), 400},
		"400 naming only the param":    {refusal(400, `,"param":"previous_response_id"`), 400},
		"404":                          {refusal(404, ""), 404},
		"409":                          {refusal(409, ""), 409},
		"429":                          {refusal(429, ""), 429},
		"500":                          {refusal(500, ""), 500},
	} {
		t.Run(name, func(t *testing.T) {
			u := newStatefulUpstream(t)
			u.script = func(n int) *upstreamReply {
				if n == 2 {
					return &upstreamReply{frames: []string{tc.frame}}
				}
				return nil
			}
			p := testSockets(t, nil)
			c := newClaudeConversation()
			mustTurn(t, p, newInputAccount(u, true), c)
			c.answered(1, "a")
			_, err := runTurnOn(context.Background(), p, newInputAccount(u, true), c.request(t))
			var e *llm.Error
			if !errors.As(err, &e) || e.Status != tc.status {
				t.Errorf("the client got %+v, want the upstream's %d", err, tc.status)
			}
			if got := u.kinds(); got != "whole new" {
				t.Errorf("sent %s, want no second attempt", got)
			}
			mustTurn(t, p, newInputAccount(u, true), c)
			if got := u.kinds(); got != "whole new whole" {
				t.Errorf("sent %s, want the next turn whole", got)
			}
		})
	}
}

func TestResponseIDStaysWithTheKeyAndAccountThatGotIt(t *testing.T) {
	turn := func(n int) string {
		input := []any{map[string]any{"role": "user", "content": "hi"}}
		for i := 1; i < n; i++ {
			for _, item := range replyItems(1) {
				input = append(input, item)
			}
			input = append(input, map[string]any{"type": "function_call_output", "call_id": "call_1", "output": "ok"})
		}
		return string(raw(map[string]any{"model": "gpt-test", "prompt_cache_key": "shared", "store": false, "input": input}))
	}
	u, elsewhere := newStatefulUpstream(t), newStatefulUpstream(t)
	for _, up := range []*statefulUpstream{u, elsewhere} {
		up.script = func(n int) *upstreamReply {
			return &upstreamReply{frames: framesFor(n, replyItems(1))}
		}
	}
	own := newInputAccount(u, true)
	other := own
	other.ID = "other"
	moved := newInputAccount(elsewhere, true)
	p := testSockets(t, nil)
	send := func(up *statefulUpstream, acct protocol.Account, caller string, n int) string {
		t.Helper()
		req := wsRequest(t, turn(n))
		req.Caller = caller
		if _, err := runTurnOn(context.Background(), p, acct, req); err != nil {
			t.Fatal(err)
		}
		sent := up.sent()
		last := sent[len(sent)-1]
		if string(last.fields["prompt_cache_key"]) != `"shared"` {
			t.Fatalf("prompt_cache_key %s, want the client's own", last.fields["prompt_cache_key"])
		}
		var id string
		_ = json.Unmarshal(last.fields["previous_response_id"], &id)
		return id
	}
	for _, step := range []struct {
		name   string
		up     *statefulUpstream
		acct   protocol.Account
		caller string
		turn   int
		want   string
	}{
		{"first turn", u, own, "key-a", 1, ""},
		{"another client key", u, own, "key-b", 2, ""},
		{"another account", u, other, "key-a", 2, ""},
		{"the same account at another address", elsewhere, moved, "key-a", 2, ""},
		{"the first key and account again", u, own, "key-a", 2, "resp_1"},
		{"the other key again", u, own, "key-b", 3, "resp_2"},
		{"the other account again", u, other, "key-a", 3, "resp_3"},
	} {
		if got := send(step.up, step.acct, step.caller, step.turn); got != step.want {
			t.Errorf("%s: previous_response_id %q, want %q", step.name, got, step.want)
		}
	}
}

func TestChangedTurnsAreSentWhole(t *testing.T) {
	bash := func(name string) []any {
		return []any{map[string]any{"name": name, "description": "Run it", "input_schema": map[string]any{"type": "object"}}}
	}
	lastAssistant := func(c *claudeConversation, i int) map[string]any {
		return c.messages[1].(map[string]any)["content"].([]any)[i].(map[string]any)
	}
	for name, tc := range map[string]struct {
		change func(c *claudeConversation, acct *protocol.Account)
		want   string
		dials  int
	}{
		"nothing":       {func(*claudeConversation, *protocol.Account) {}, "whole new", 1},
		"tools":         {func(c *claudeConversation, _ *protocol.Account) { c.tools = append(c.tools, bash("Read")...) }, "whole whole", 1},
		"effort":        {func(c *claudeConversation, _ *protocol.Account) { c.effort = "low" }, "whole whole", 1},
		"system prompt": {func(c *claudeConversation, _ *protocol.Account) { c.system = "Other." }, "whole whole", 1},
		"caller":        {func(c *claudeConversation, _ *protocol.Account) { c.caller = "caller-b" }, "whole whole", 2},
		"session":       {func(c *claudeConversation, _ *protocol.Account) { c.session = "99999999-2222-3333-4444-555555555555" }, "whole whole", 2},
		"account":       {func(_ *claudeConversation, a *protocol.Account) { a.ID = "other" }, "whole whole", 2},
		"renewed token": {func(_ *claudeConversation, a *protocol.Account) { a.Credential = subscription("renewed", "") }, "whole whole", 2},
		"first message": {func(c *claudeConversation, _ *protocol.Account) { c.messages[0].(map[string]any)["content"] = "Other." }, "whole whole", 1},
		"reasoning": {func(c *claudeConversation, _ *protocol.Account) {
			lastAssistant(c, 0)["signature"] = sealedReasoning(7)
		}, "whole whole", 1},
		"reply text":     {func(c *claudeConversation, _ *protocol.Account) { lastAssistant(c, 1)["text"] = "step 1:" }, "whole whole", 1},
		"tool call name": {func(c *claudeConversation, _ *protocol.Account) { lastAssistant(c, 2)["name"] = "Read" }, "whole whole", 1},
		"tool arguments": {func(c *claudeConversation, _ *protocol.Account) {
			lastAssistant(c, 2)["input"] = map[string]any{"command": "ls 1", "timeout": 1000}
		}, "whole whole", 1},
		"reply left out": {func(c *claudeConversation, _ *protocol.Account) {
			c.messages = append(c.messages[:1], c.messages[2:]...)
		}, "whole whole", 1},
		"nothing new": {func(c *claudeConversation, _ *protocol.Account) { c.messages = c.messages[:1] }, "whole whole", 1},
	} {
		t.Run(name, func(t *testing.T) {
			u, plain := newStatefulUpstream(t), newStatefulUpstream(t)
			p := testSockets(t, nil)
			c := newClaudeConversation()
			acct := newInputAccount(u, true)
			mustTurn(t, p, acct, c)
			c.answered(1, "a")
			tc.change(c, &acct)
			mustTurn(t, p, acct, c)
			if got := u.kinds(); got != tc.want {
				t.Errorf("sent %s, want %s", got, tc.want)
			}
			if u.handshakes != tc.dials {
				t.Errorf("%d handshakes, want %d", u.handshakes, tc.dials)
			}
			mustTurn(t, p, newInputAccount(plain, false), c)
			want := plain.sent()[0]
			if name == "account" {
				want.fields["prompt_cache_key"] = u.sent()[1].fields["prompt_cache_key"]
			}
			sameConversation(t, name, u.sent()[1], want)
		})
	}
}

func TestParallelTurnOfAConversationGoesOverHTTP(t *testing.T) {
	u := newStatefulUpstream(t)
	started, release := make(chan struct{}), make(chan struct{})
	u.script = func(n int) *upstreamReply {
		if n == 2 {
			close(started)
			<-release
		}
		return nil
	}
	p := testSockets(t, nil)
	acct := newInputAccount(u, true)
	c := newClaudeConversation()
	mustTurn(t, p, acct, c)
	c.answered(1, "a")
	req := c.request(t)
	first := make(chan error, 1)
	go func() {
		_, err := runTurnOn(context.Background(), p, acct, req)
		first <- err
	}()
	<-started
	mustTurn(t, p, acct, c)
	close(release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	c.answered(2, "b")
	mustTurn(t, p, acct, c)
	if got := u.kinds(); got != "whole new http new" {
		t.Errorf("sent %s", got)
	}
	if u.handshakes != 1 {
		t.Errorf("%d handshakes, want 1", u.handshakes)
	}
}

func TestManyConversationsAtOnce(t *testing.T) {
	u := newStatefulUpstream(t)
	u.script = func(int) *upstreamReply { return &upstreamReply{frames: turnFrames(1)} }
	p := testSockets(t, func(l *socketLimits) { l.held = 40 })
	acct := newInputAccount(u, true)
	var wg sync.WaitGroup
	for i := range 30 {
		wg.Go(func() {
			c := newClaudeConversation()
			c.session = fmt.Sprintf("%08d-2222-3333-4444-555555555555", i)
			for range 4 {
				if _, err := runTurnOn(context.Background(), p, acct, c.request(t)); err != nil {
					t.Error(err)
					return
				}
				c.answered(1, "a")
			}
		})
	}
	wg.Wait()
	kinds := u.kinds()
	if whole, continued := strings.Count(kinds, "whole"), strings.Count(kinds, "new"); whole != 30 || continued != 90 || u.handshakes != 30 {
		t.Errorf("%d whole, %d continued and %d handshakes; want 30, 90 and 30", whole, continued, u.handshakes)
	}
}

func TestCancelledTurnClosesItsSocket(t *testing.T) {
	u := newStatefulUpstream(t)
	hanging := make(chan struct{})
	u.script = func(n int) *upstreamReply {
		if n == 2 {
			return &upstreamReply{frames: turnFrames(2)[:4], then: func(ctx context.Context, _ *websocket.Conn) { close(hanging); <-ctx.Done() }}
		}
		return nil
	}
	p := testSockets(t, nil)
	acct := newInputAccount(u, true)
	c := newClaudeConversation()
	mustTurn(t, p, acct, c)
	c.answered(1, "a")
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-hanging; cancel() }()
	if _, err := runTurnOn(ctx, p, acct, c.request(t)); !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled turn ended with %v", err)
	}
	select {
	case <-u.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the upstream socket stayed open after the client left")
	}
	mustTurn(t, p, acct, c)
	if got := u.kinds(); got != "whole new whole" {
		t.Errorf("sent %s", got)
	}
}

func TestLostConnectionIsNotRetried(t *testing.T) {
	for name, frames := range map[string][]string{"before any frame": nil, "after the start": turnFrames(2)[:2], "mid-reply": turnFrames(2)[:5]} {
		t.Run(name, func(t *testing.T) {
			errorOn := func(on bool) (*statefulUpstream, *llm.Error) {
				u := newStatefulUpstream(t)
				u.script = func(n int) *upstreamReply {
					if n != 2 {
						return nil
					}
					return &upstreamReply{frames: frames, then: func(_ context.Context, c *websocket.Conn) {
						if c == nil {
							panic(http.ErrAbortHandler)
						}
						c.CloseNow()
					}}
				}
				p := testSockets(t, nil)
				c := newClaudeConversation()
				mustTurn(t, p, newInputAccount(u, on), c)
				c.answered(1, "a")
				_, err := runTurnOn(context.Background(), p, newInputAccount(u, on), c.request(t))
				var e *llm.Error
				if !errors.As(err, &e) {
					t.Fatalf("a lost connection ended with %v", err)
				}
				return u, e
			}
			u, got := errorOn(true)
			_, want := errorOn(false)
			if kinds := u.kinds(); kinds != "whole new" {
				t.Errorf("sent %s", kinds)
			}
			if got.Retryable {
				t.Errorf("a turn that may have run is retryable: %+v", got)
			}
			if frames != nil && (got.Code != want.Code || got.Scope != want.Scope || got.Status != want.Status || got.Retryable != want.Retryable) {
				t.Errorf("error %+v, over HTTP %+v", got, want)
			}
		})
	}
}

type frozenProxy struct {
	net.Listener
	mu     sync.Mutex
	frozen bool
}

func newFrozenProxy(t *testing.T, to string) *frozenProxy {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &frozenProxy{Listener: l}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", to)
			if err != nil {
				in.Close()
				return
			}
			p.mu.Lock()
			p.frozen = false
			p.mu.Unlock()
			pass := func(dst, src net.Conn) {
				defer dst.Close()
				buf := make([]byte, 32<<10)
				dead := false
				for {
					n, err := src.Read(buf)
					if err != nil {
						return
					}
					p.mu.Lock()
					dead = dead || p.frozen
					p.mu.Unlock()
					if !dead {
						_, _ = dst.Write(buf[:n])
					}
				}
			}
			go pass(in, out)
			go pass(out, in)
		}
	}()
	return p
}

type timingOutConn struct {
	net.Conn
	dead *atomic.Bool
}

func (c timingOutConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if c.dead.Load() {
		return 0, &net.OpError{Op: "read", Net: "tcp", Err: syscall.ETIMEDOUT}
	}
	return n, err
}

func TestTimedOutSocketSaysWhetherTheUpstreamHadAnswered(t *testing.T) {
	for name, frames := range map[string][]string{"no frame": nil, "a quota frame": {rateLimitsFrame}} {
		t.Run(name, func(t *testing.T) {
			var dead, answered atomic.Bool
			old := wsClient
			wsClient = sdk.NewClient(sdk.TuneTransport(func(tr *http.Transport) {
				dial := tr.DialContext
				tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
					c, err := dial(ctx, network, addr)
					return timingOutConn{c, &dead}, err
				}
			}))
			t.Cleanup(func() { wsClient = old })
			u := newStatefulUpstream(t)
			u.script = func(n int) *upstreamReply {
				if n == 1 {
					return nil
				}
				return &upstreamReply{frames: frames, then: func(context.Context, *websocket.Conn) {
					time.Sleep(100 * time.Millisecond)
					dead.Store(true)
				}}
			}
			p := testSockets(t, nil)
			c := newClaudeConversation()
			mustTurn(t, p, newInputAccount(u, true), c)
			c.answered(1, "a")
			ctx, s, a, err := accountFor(context.Background(), newInputAccount(u, true))
			if err != nil {
				t.Fatal(err)
			}
			req := c.request(t)
			ur, err := buildRequest(req, "codex", s, a, false)
			if err != nil {
				t.Fatal(err)
			}
			turn, ok := newTurn(ctx, sdk.Call{Account: protocol.Account{ID: "codex"}, Request: req}, ur, ur.body, s, a)
			held := p.claim(turn)
			if !ok || held == nil || !turn.follows(held.last) {
				t.Fatal("the second turn does not continue the first")
			}
			ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotFirstResponseByte: func() { answered.Store(true) }})
			_, _, err = p.exchange(ctx, turn, held, held.last, a, &sdk.Stream{})
			var op *net.OpError
			if !errors.As(err, &op) || !errors.Is(op, syscall.ETIMEDOUT) {
				t.Errorf("the turn ended with %v, which hides the connection's timeout", err)
			}
			if answered.Load() != (frames != nil) {
				t.Errorf("the trace says answered: %v", answered.Load())
			}
		})
	}
}

func TestSocketThatTimesOutDuringTheUploadSaysWhetherTheUpstreamHadAnswered(t *testing.T) {
	for _, frame := range []bool{false, true} {
		t.Run(fmt.Sprintf("frame=%v", frame), func(t *testing.T) {
			uploads := dieDuringUploads(t)
			u := newStatefulUpstream(t)
			p := testSockets(t, nil)
			acct := newInputAccount(u, true)
			c := newClaudeConversation()
			mustTurn(t, p, acct, c)
			c.answered(1, "a")
			ctx, s, a, err := accountFor(context.Background(), acct)
			if err != nil {
				t.Fatal(err)
			}
			req := c.request(t)
			ur, err := buildRequest(req, "codex", s, a, false)
			if err != nil {
				t.Fatal(err)
			}
			turn, ok := newTurn(ctx, sdk.Call{Account: protocol.Account{ID: "codex"}, Request: req}, ur, ur.body, s, a)
			held := p.claim(turn)
			if !ok || held == nil {
				t.Fatal("the second turn does not continue the first")
			}
			if frame {
				uploads.answer = func() {
					_ = u.connections[0].Write(context.Background(), websocket.MessageText, []byte(rateLimitsFrame))
				}
			}
			uploads.dead.Store(true)
			var answered atomic.Bool
			ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotFirstResponseByte: func() { answered.Store(true) }})
			_, _, err = p.exchange(ctx, turn, held, held.last, a, &sdk.Stream{})
			var op *net.OpError
			if !errors.As(err, &op) || !errors.Is(op, syscall.ETIMEDOUT) {
				t.Errorf("the turn ended with %v, which hides the connection's timeout", err)
			}
			if answered.Load() != frame {
				t.Errorf("the trace says answered: %v", answered.Load())
			}
		})
	}
}

func TestDeadIdleSocketIsReplacedBeforeTheTurn(t *testing.T) {
	t.Run("closed by the upstream", func(t *testing.T) {
		u := newStatefulUpstream(t)
		p := testSockets(t, nil)
		acct := newInputAccount(u, true)
		c := newClaudeConversation()
		mustTurn(t, p, acct, c)
		var socket *wsConn
		for _, held := range p.held {
			socket = held.socket
		}
		u.connections[0].CloseNow()
		<-socket.ended
		c.answered(1, "a")
		mustTurn(t, p, acct, c)
		if got := u.kinds(); got != "whole whole" {
			t.Errorf("sent %s", got)
		}
	})
	t.Run("silent", func(t *testing.T) {
		u := newStatefulUpstream(t)
		proxy := newFrozenProxy(t, u.Listener.Addr().String())
		p := testSockets(t, func(l *socketLimits) { l.pingAfter = 0 })
		acct := newInputAccount(u, true)
		acct.Settings = raw(map[string]any{"base_url": "http://" + proxy.Addr().String(), "websockets": true, "send_only_new_input": true})
		c := newClaudeConversation()
		mustTurn(t, p, acct, c)
		c.answered(1, "a")
		mustTurn(t, p, acct, c)
		proxy.mu.Lock()
		proxy.frozen = true
		proxy.mu.Unlock()
		c.answered(2, "b")
		mustTurn(t, p, acct, c)
		if got := u.kinds(); got != "whole new whole" {
			t.Errorf("sent %s", got)
		}
	})
}

func TestSocketsAreRetiredByAgeAndIdleness(t *testing.T) {
	t.Run("age", func(t *testing.T) {
		u := newStatefulUpstream(t)
		p := testSockets(t, nil)
		acct := newInputAccount(u, true)
		c := newClaudeConversation()
		mustTurn(t, p, acct, c)
		for _, held := range p.held {
			held.dialed = held.dialed.Add(-testLimits.life)
		}
		c.answered(1, "a")
		mustTurn(t, p, acct, c)
		if got := u.kinds(); got != "whole whole" || u.handshakes != 2 {
			t.Errorf("sent %s on %d sockets", got, u.handshakes)
		}
	})
	for name, change := range map[string]func(*socketLimits){
		"idle":           func(l *socketLimits) { l.idle = 50 * time.Millisecond },
		"old while idle": func(l *socketLimits) { l.life = 50 * time.Millisecond },
	} {
		t.Run(name, func(t *testing.T) {
			u := newStatefulUpstream(t)
			p := testSockets(t, change)
			mustTurn(t, p, newInputAccount(u, true), newClaudeConversation())
			select {
			case <-u.closed:
			case <-time.After(5 * time.Second):
				t.Fatal("the socket stayed open")
			}
			p.mu.Lock()
			defer p.mu.Unlock()
			if len(p.held) != 0 {
				t.Errorf("%d conversations still held", len(p.held))
			}
		})
	}
	if heldSockets.limits.life >= time.Hour {
		t.Errorf("a socket is kept for %s; OpenAI closes it at 60 minutes", heldSockets.limits.life)
	}
}

func TestSocketUnusedThroughASleepIsCheckedBeforeTheTurn(t *testing.T) {
	u := newStatefulUpstream(t)
	proxy := newFrozenProxy(t, u.Listener.Addr().String())
	p := testSockets(t, nil)
	acct := newInputAccount(u, true)
	acct.Settings = raw(map[string]any{"base_url": "http://" + proxy.Addr().String(), "websockets": true, "send_only_new_input": true})
	c := newClaudeConversation()
	mustTurn(t, p, acct, c)
	proxy.mu.Lock()
	proxy.frozen = true
	proxy.mu.Unlock()
	for _, held := range p.held {
		if strings.Contains(held.used.String(), " m=") || strings.Contains(held.dialed.String(), " m=") {
			t.Errorf("used %s, dialed %s: the monotonic clock stops while the machine sleeps", held.used, held.dialed)
		}
		held.used = held.used.Add(-2 * testLimits.pingAfter)
	}
	c.answered(1, "a")
	mustTurn(t, p, acct, c)
	if got := u.kinds(); got != "whole whole" || u.handshakes != 2 {
		t.Errorf("sent %s on %d sockets, want both whole on a socket each", got, u.handshakes)
	}
}

func TestFullTableMakesRoomOnlyFromIdleConversations(t *testing.T) {
	for name, tc := range map[string]struct {
		evictAfter time.Duration
		want       string
	}{"idle long enough": {0, "whole whole"}, "used just now": {time.Minute, "whole http"}} {
		t.Run(name, func(t *testing.T) {
			u := newStatefulUpstream(t)
			p := testSockets(t, func(l *socketLimits) { l.held, l.evictAfter = 1, tc.evictAfter })
			c := newClaudeConversation()
			mustTurn(t, p, newInputAccount(u, true), c)
			c.session = "99999999-2222-3333-4444-555555555555"
			mustTurn(t, p, newInputAccount(u, true), c)
			if got := u.kinds(); got != tc.want {
				t.Errorf("sent %s, want %s", got, tc.want)
			}
		})
	}
}

func TestUpstreamWithoutWebSocketsGetsHTTP(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusUpgradeRequired, http.StatusNotImplemented} {
		u := newStatefulUpstream(t)
		u.upgrade = status
		p := testSockets(t, nil)
		c := newClaudeConversation()
		for n := 1; n <= 3; n++ {
			mustTurn(t, p, newInputAccount(u, true), c)
			c.answered(n, "a")
		}
		if got := u.kinds(); got != "http http http" || u.handshakes != 1 {
			t.Errorf("upgrade answered %d: sent %s after %d handshakes, want HTTP after 1", status, got, u.handshakes)
		}
	}
}

func TestChallengedUpgradeIsRememberedAsARefusal(t *testing.T) {
	u := newStatefulUpstream(t)
	u.upgrade, u.upgradeHeader = http.StatusForbidden, http.Header{"Cf-Mitigated": {"challenge"}}
	p := testSockets(t, nil)
	c := newClaudeConversation()
	for n := 1; n <= 2; n++ {
		mustTurn(t, p, newInputAccount(u, true), c)
		c.answered(n, "a")
	}
	if got := u.kinds(); got != "http http" || u.handshakes != 1 {
		t.Errorf("sent %s after %d handshakes, want HTTP after 1", got, u.handshakes)
	}
}

func TestFailedDialIsTriedAgainOnTheNextTurn(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		u := newStatefulUpstream(t)
		u.upgrade = status
		p := testSockets(t, nil)
		c := newClaudeConversation()
		acct := newInputAccount(u, true)
		mustTurn(t, p, acct, c)
		u.upgrade = 0
		acct.Credential = subscription("renewed", "")
		for n := 1; n <= 2; n++ {
			c.answered(n, "a")
			mustTurn(t, p, acct, c)
		}
		if got := u.kinds(); got != "http whole new" || u.handshakes != 2 {
			t.Errorf("upgrade answered %d once: sent %s after %d handshakes", status, got, u.handshakes)
		}
	}
}

func dialingThrough(t *testing.T, before func(ctx context.Context) error) {
	t.Helper()
	old := wsClient
	wsClient = sdk.NewClient(sdk.TuneTransport(func(tr *http.Transport) {
		dial := tr.DialContext
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			if err := before(ctx); err != nil {
				return nil, err
			}
			return dial(ctx, network, addr)
		}
	}))
	t.Cleanup(func() { wsClient = old })
}

func TestNetworkDropDuringADialIsTriedAgainOnTheNextTurn(t *testing.T) {
	var dials atomic.Int32
	dialingThrough(t, func(context.Context) error {
		if dials.Add(1) == 1 {
			return &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ENETUNREACH}
		}
		return nil
	})
	u := newStatefulUpstream(t)
	p := testSockets(t, nil)
	c := newClaudeConversation()
	for n := 1; n <= 3; n++ {
		mustTurn(t, p, newInputAccount(u, true), c)
		c.answered(n, "a")
	}
	if got := u.kinds(); got != "http whole new" {
		t.Errorf("sent %s", got)
	}
}

func TestSwallowedDialIsNotPaidForByEveryTurn(t *testing.T) {
	var dials atomic.Int32
	dialingThrough(t, func(ctx context.Context) error {
		dials.Add(1)
		<-ctx.Done()
		return ctx.Err()
	})
	u := newStatefulUpstream(t)
	p := testSockets(t, func(l *socketLimits) {
		l.dial, l.slowDial, l.slowPause = 100*time.Millisecond, 50*time.Millisecond, 2*time.Second
	})
	c := newClaudeConversation()
	for n := 1; n <= 3; n++ {
		mustTurn(t, p, newInputAccount(u, true), c)
		c.answered(n, "a")
	}
	if got := u.kinds(); got != "http http http" || dials.Load() != 1 {
		t.Errorf("sent %s after %d dials, want one dial for the three turns", got, dials.Load())
	}
	time.Sleep(2 * time.Second)
	mustTurn(t, p, newInputAccount(u, true), c)
	if dials.Load() != 2 {
		t.Errorf("%d dials once the pause was over, want 2", dials.Load())
	}
}

func TestMessageTooBigForASocketGoesOverHTTP(t *testing.T) {
	u := newStatefulUpstream(t)
	u.readLimit = 64 << 10
	p := testSockets(t, nil)
	c := newClaudeConversation()
	mustTurn(t, p, newInputAccount(u, true), c)
	c.answered(1, strings.Repeat("large output ", 40<<10))
	mustTurn(t, p, newInputAccount(u, true), c)
	c.answered(2, "b")
	mustTurn(t, p, newInputAccount(u, true), c)
	if got := u.kinds(); got != "whole http http" || u.handshakes != 1 {
		t.Errorf("sent %s on %d sockets", got, u.handshakes)
	}
}

func TestTurnsThatCannotContinueGoOverHTTP(t *testing.T) {
	native := func(body string) llm.Request { return wsRequest(t, body) }
	key := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"}
	for name, tc := range map[string]struct {
		req      llm.Request
		settings map[string]any
		want     string
	}{
		"a native client":       {native(`{"model":"gpt-test","prompt_cache_key":"k","input":[{"role":"user","content":"hi"}]}`), nil, "whole"},
		"no cache key":          {native(`{"model":"gpt-test","input":[{"role":"assistant","content":"hi"}]}`), nil, "http"},
		"stored response":       {native(`{"model":"gpt-test","prompt_cache_key":"k","previous_response_id":"resp_x","input":[{"role":"user","content":"hi"}]}`), nil, "http"},
		"background":            {native(`{"model":"gpt-test","prompt_cache_key":"k","background":true,"input":[{"role":"user","content":"hi"}]}`), nil, "http"},
		"item reference":        {native(`{"model":"gpt-test","prompt_cache_key":"k","input":[{"type":"item_reference","id":"msg_1"}]}`), nil, "http"},
		"WebSockets turned off": {native(`{"model":"gpt-test","prompt_cache_key":"k","input":[{"role":"user","content":"hi"}]}`), map[string]any{"websockets": false}, "http"},
		"WebSockets not chosen": {native(`{"model":"gpt-test","prompt_cache_key":"k","input":[{"role":"user","content":"hi"}]}`), map[string]any{"websockets": nil}, "http"},
	} {
		t.Run(name, func(t *testing.T) {
			u := newStatefulUpstream(t)
			acct := newInputAccount(u, true)
			acct.Credential = key
			var s map[string]any
			_ = json.Unmarshal(acct.Settings, &s)
			maps.Copy(s, tc.settings)
			acct.Settings = raw(s)
			if _, err := runTurnOn(context.Background(), testSockets(t, nil), acct, tc.req); err != nil {
				t.Fatal(err)
			}
			if got := u.kinds(); got != tc.want {
				t.Errorf("sent %s, want %s", got, tc.want)
			}
		})
	}
	t.Run("the Codex CLI", func(t *testing.T) {
		u := newStatefulUpstream(t)
		req := native(`{"model":"gpt-test","prompt_cache_key":"k","input":[{"role":"user","content":"hi"}]}`)
		req.Native.Headers = map[string]string{"user-agent": "codex_cli_rs/0.170.0"}
		if _, err := runTurnOn(context.Background(), testSockets(t, nil), newInputAccount(u, true), req); err != nil {
			t.Fatal(err)
		}
		if got := u.kinds(); got != "http" {
			t.Errorf("sent %s", got)
		}
	})
}

func TestReplyThatCannotBeMatchedIsSentWholeNextTime(t *testing.T) {
	search := map[string]any{"type": "web_search_call", "id": "ws_1", "status": "completed", "action": map[string]any{"type": "search", "query": "q"}}
	open := map[string]any{"type": "reasoning", "id": "rs_1", "summary": []any{}}
	for name, frames := range map[string][]string{
		"hosted tool":                 framesFor(1, append([]map[string]any{search}, replyItems(1)...)),
		"reasoning without its seal":  framesFor(1, append([]map[string]any{open}, replyItems(1)...)),
		"output that was never whole": slices.DeleteFunc(turnFrames(1), func(f string) bool { return strings.Contains(f, "output_item.done") }),
		"a gap in the output": slices.DeleteFunc(turnFrames(1), func(f string) bool {
			return strings.Contains(f, "output_item.done") && strings.Contains(f, `"output_index":1`)
		}),
	} {
		t.Run(name, func(t *testing.T) {
			u := newStatefulUpstream(t)
			u.script = func(n int) *upstreamReply {
				if n == 1 {
					return &upstreamReply{frames: frames}
				}
				return nil
			}
			p := testSockets(t, nil)
			c := newClaudeConversation()
			for n := 1; n <= 3; n++ {
				mustTurn(t, p, newInputAccount(u, true), c)
				c.answered(n, "a")
			}
			if got := u.kinds(); got != "whole whole new" {
				t.Errorf("sent %s", got)
			}
		})
	}
}

func TestReplyItemsMatchOnWhatAClientSendsBack(t *testing.T) {
	for _, tc := range []struct {
		name, sent, replayed string
		same                 bool
	}{
		{"argument order and spacing", `{"type":"function_call","id":"fc","call_id":"c","name":"f","arguments":"{\"a\": 1, \"b\": \"<\"}"}`, `{"type":"function_call","call_id":"c","name":"f","arguments":"{\"b\":\"\\u003c\",\"a\":1}"}`, true},
		{"no arguments", `{"type":"function_call","call_id":"c","name":"f","arguments":""}`, `{"type":"function_call","call_id":"c","name":"f","arguments":"{}"}`, true},
		{"large numbers", `{"type":"function_call","call_id":"c","name":"f","arguments":"{\"a\":9007199254740993}"}`, `{"type":"function_call","call_id":"c","name":"f","arguments":"{\"a\":9007199254740992}"}`, false},
		{"other call", `{"type":"function_call","call_id":"c","name":"f","arguments":"{}"}`, `{"type":"function_call","call_id":"d","name":"f","arguments":"{}"}`, false},
		{"custom tool", `{"type":"custom_tool_call","id":"x","call_id":"c","name":"f","input":"*** a"}`, `{"type":"custom_tool_call","call_id":"c","name":"f","input":"*** a"}`, true},
		{"custom tool input", `{"type":"custom_tool_call","call_id":"c","name":"f","input":"*** a"}`, `{"type":"custom_tool_call","call_id":"c","name":"f","input":"*** b"}`, false},
		{"text as a string", `{"type":"message","id":"m","role":"assistant","content":[{"type":"output_text","text":"hi"}]}`, `{"role":"assistant","content":"hi"}`, true},
		{"text split in two", `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}`, `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"h"},{"type":"output_text","text":"i"}]}`, false},
		{"refusal", `{"type":"message","role":"assistant","content":[{"type":"refusal","refusal":"no"}]}`, `{"type":"message","role":"assistant","content":[{"type":"refusal","refusal":"no"}]}`, false},
		{"a user's words", `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}`, `{"type":"message","role":"user","content":"hi"}`, false},
	} {
		a, aok := outputDigest(json.RawMessage(tc.sent))
		b, bok := outputDigest(json.RawMessage(tc.replayed))
		if same := aok && bok && a == b; same != tc.same {
			t.Errorf("%s: same %v, want %v", tc.name, same, tc.same)
		}
	}
}

func TestIdleConversationHoldsNoContent(t *testing.T) {
	u := newStatefulUpstream(t)
	p := testSockets(t, nil)
	acct := newInputAccount(u, true)
	req := newClaudeConversation().request(t)
	ctx, s, a, err := accountFor(context.Background(), acct)
	if err != nil {
		t.Fatal(err)
	}
	ur, err := buildRequest(req, acct.ID, s, a, false)
	if err != nil {
		t.Fatal(err)
	}
	sent := func() weak.Pointer[turn] {
		turn, ok := newTurn(ctx, sdk.Call{Account: acct, Request: req}, ur, ur.body, s, a)
		if !ok {
			t.Fatal("the turn cannot continue")
		}
		resp, _, err := p.send(ctx, req, turn, ur, s, a, &sdk.Stream{})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return weak.Make(turn)
	}()
	for range 50 {
		runtime.GC()
		if sent.Value() == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if sent.Value() != nil {
		t.Error("the idle conversation keeps the request it sent")
	}
	if len(p.held) != 1 {
		t.Fatalf("%d conversations held, want 1", len(p.held))
	}
}

func TestBytesSentPerTurn(t *testing.T) {
	for _, size := range []int{100 << 10, 800 << 10} {
		on, off := newStatefulUpstream(t), newStatefulUpstream(t)
		p := testSockets(t, nil)
		c := newClaudeConversation()
		c.system = strings.Repeat("Follow the project's rules. ", 20<<10/28)
		c.tools = []any{map[string]any{"name": "Bash", "description": strings.Repeat("Run a command. ", 40<<10/15), "input_schema": map[string]any{"type": "object"}}}
		c.messages[0].(map[string]any)["content"] = strings.Repeat("file contents ", (size-60<<10)/14)
		for n := 1; n <= 3; n++ {
			mustTurn(t, p, newInputAccount(on, true), c)
			mustTurn(t, p, newInputAccount(off, false), c)
			c.answered(n, strings.Repeat("tool output line\n", 2<<10/17))
		}
		a, b := on.sent(), off.sent()
		fixed := len(raw(a[2].fields)) - len(a[2].fields["input"])
		t.Logf("%d KB conversation, third turn: %d bytes over HTTP, %d with the setting on (%d of them the instructions, tools and other fields)", size>>10, b[2].bytes, a[2].bytes, fixed)
		if a[2].bytes-fixed > 4<<10 || b[2].bytes < size {
			t.Errorf("%d KB: the third turn sent %d bytes, %d of them fixed; HTTP sent %d", size>>10, a[2].bytes, fixed, b[2].bytes)
		}
	}
}
