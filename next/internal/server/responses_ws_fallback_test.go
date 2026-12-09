package server

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestWebSocketTurnRefusedBySessionGoesOverHTTP(t *testing.T) {
	sess := &testSession{reply: func(context.Context) Stream {
		return &events{evs: []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential,
			Status: 426, Message: "the upstream answered the WebSocket upgrade with 426 Upgrade Required; its turns go over HTTP"}}}}
	}}
	var opened atomic.Int64
	c := newRequestsCoreWith(t, "k", false, func(context.Context, string, protocol.Account, protocol.SessionInfo) (Session, *llm.Error) {
		opened.Add(1)
		return sess, nil
	})
	answer := func(context.Context, llm.Request) route.Stream {
		return &events{evs: append(append([]llm.Event{}, replyStart...), replyEnd...)}
	}
	c.reply.Store(&answer)
	conn, _, err := websocket.Dial(context.Background(), "ws"+strings.TrimPrefix(c.URL, "http")+"/v1/responses",
		&websocket.DialOptions{HTTPHeader: map[string][]string{"Authorization": {"Bearer k"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	for turn := 1; turn <= 2; turn++ {
		if err := conn.Write(context.Background(), websocket.MessageText, []byte(`{"type":"response.create","model":"m1","input":[]}`)); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		var text strings.Builder
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				cancel()
				t.Fatalf("turn %d: the socket ended before the answer: %v (read %s)", turn, err, text.String())
			}
			text.Write(data)
			var frame struct {
				Type string `json:"type"`
			}
			_ = json.Unmarshal(data, &frame)
			if frame.Type == "response.completed" || frame.Type == "response.failed" || frame.Type == "error" {
				break
			}
		}
		cancel()
		if !strings.Contains(text.String(), `"response.completed"`) || !strings.Contains(text.String(), "first") {
			t.Fatalf("turn %d got %s, want the answer sent over HTTP", turn, text.String())
		}
		if c.attempts.Load() != int64(turn) {
			t.Errorf("turn %d: %d HTTP attempts, want %d", turn, c.attempts.Load(), turn)
		}
	}
	if opened.Load() != 1 || sess.turns.Load() != 1 {
		t.Errorf("%d sessions opened, %d session turns; want the refusing session tried once", opened.Load(), sess.turns.Load())
	}
}
