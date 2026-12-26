package server

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/sdk/format/openaichat"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func pastHeldLimit() string { return strings.Repeat("a", llm.MaxNonStreamedReplyBytes+1) }

type overflowStream struct {
	evs      []llm.Event
	i        int
	readPast atomic.Int64
	closed   atomic.Bool
}

func (s *overflowStream) Next() llm.Event {
	if s.i < len(s.evs) {
		s.i++
		return s.evs[s.i-1]
	}
	if s.readPast.Add(1) > 100 {
		return llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}}
	}
	return llm.Event{Type: llm.EventTextDelta, Index: 0, Delta: "more"}
}

func (s *overflowStream) Close() { s.closed.Store(true) }

func checkHeldLimitFailure(t *testing.T, stream *overflowStream, events []usage.Event, status int) {
	t.Helper()
	if n := stream.readPast.Load(); n != 0 {
		t.Errorf("%d upstream events read after the stream passed its limit, want none", n)
	}
	if !stream.closed.Load() {
		t.Error("the upstream stream was not closed")
	}
	if len(events) != 1 || !events[0].Failed || events[0].ErrorCode != route.UsageCode(&llm.Error{Code: llm.CodeUpstream}) || events[0].Status != status {
		t.Fatalf("usage events %+v, want one failed upstream error with status %d", events, status)
	}
}

func TestStreamPastTheHeldLimitFailsTheRequest(t *testing.T) {
	t.Parallel()
	stream := &overflowStream{evs: []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "c1", Model: "up", Format: llm.FormatOpenAIChat}},
		{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
		{Type: llm.EventItemStart, Index: 1, Item: &llm.ItemStart{Kind: llm.ItemToolCall, CallID: "call_1", Name: "f"}},
		{Type: llm.EventToolInputDelta, Index: 1, Delta: pastHeldLimit()},
	}}
	c := newRequestsCore(t)
	f := func(context.Context, llm.Request) route.Stream { return stream }
	c.reply.Store(&f)
	resp, err := c.post(context.Background(), "/v1/messages", `{"model":"m","max_tokens":5,"stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(body), "event: error\n"); n != 1 || !strings.HasSuffix(strings.TrimSpace(string(body)), `"type":"error"}`) {
		t.Errorf("%d error events, body ends %q, want the stream to end with one error event", n, body[max(0, len(body)-300):])
	}
	checkHeldLimitFailure(t, stream, c.usage.Events(usage.Filter{}, 0, 10).Events, http.StatusOK)
}

func TestWebSocketTurnPastTheHeldLimitFails(t *testing.T) {
	t.Parallel()
	stream := &overflowStream{evs: []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r1", Model: "gpt-test"}},
		{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
		{Type: llm.EventTextDelta, Index: 0, Delta: pastHeldLimit()},
	}}
	store, err := usage.Open(usage.Options{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	attempt := func(context.Context, string, protocol.Account, llm.Request) route.Stream { return stream }
	router, err := route.New(route.Config{}, []route.Account{{ID: "a1"}}, attempt, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &Config{ClientKeys: []string{"k"}}
	if err := cfg.CORS.prepare(); err != nil {
		t.Fatal(err)
	}
	src := turnEndSource{g: &Generation{Config: cfg, Router: router, Attempt: attempt, Usage: store}, armed: &atomic.Bool{}, ended: make(chan struct{}, 1)}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: NewHandler(src, nil)}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws://"+ln.Addr().String()+"/v1/responses", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer k"}}, CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	src.armed.Store(true)
	b, _ := json.Marshal(map[string]any{"type": "response.create", "model": "gpt-test", "input": []any{}})
	if err := conn.Write(ctx, websocket.MessageText, b); err != nil {
		t.Fatal(err)
	}
	var types []string
	for {
		_, frame, err := conn.Read(ctx)
		if err != nil {
			if websocket.CloseStatus(err) == -1 && ctx.Err() != nil {
				t.Fatalf("the socket stayed open after the turn failed: %v", err)
			}
			break
		}
		var f struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal(frame, &f)
		types = append(types, f.Type)
	}
	if n := slices.Index(types, "error"); n < 0 || n != len(types)-1 || slices.Contains(types[:n], "error") || slices.Contains(types, "response.completed") {
		t.Errorf("frames %v, want one error frame, last, and no response.completed", types)
	}
	select {
	case <-src.ended:
	case <-ctx.Done():
		t.Fatal("the turn did not end")
	}
	status, _ := openaichat.ErrorResponse(&llm.Error{Code: llm.CodeUpstream})
	checkHeldLimitFailure(t, stream, store.Events(usage.Filter{}, 0, 10).Events, status)
}
