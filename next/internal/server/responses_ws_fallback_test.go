package server

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func refusedUpgrade() Stream {
	return &events{evs: []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential,
		Status: 426, ProviderCode: openairesponses.CodeUpstreamWebsocketRefused,
		Message: "the upstream answered the WebSocket upgrade with 426 Upgrade Required; its turns go over HTTP"}}}}
}

func answered() Stream {
	return &events{evs: append(append([]llm.Event{}, replyStart...), replyEnd...)}
}

type fallbackCore struct {
	*requestsCore
	sess   *testSession
	opened atomic.Int64
	conn   *websocket.Conn
}

func newFallbackCore(t *testing.T, reply func(turn int64) Stream) *fallbackCore {
	f := &fallbackCore{}
	f.sess = &testSession{}
	f.sess.reply = func(context.Context) Stream { return reply(f.sess.turns.Load()) }
	f.requestsCore = newRequestsCoreWith(t, "k", false, func(context.Context, string, protocol.Account, protocol.SessionInfo) (Session, *llm.Error) {
		f.opened.Add(1)
		return f.sess, nil
	})
	overHTTP := func(context.Context, llm.Request) route.Stream { return answered() }
	f.reply.Store(&overHTTP)
	conn, _, err := websocket.Dial(context.Background(), "ws"+strings.TrimPrefix(f.URL, "http")+"/v1/responses",
		&websocket.DialOptions{HTTPHeader: map[string][]string{"Authorization": {"Bearer k"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	f.conn = conn
	return f
}

func (f *fallbackCore) turn(t *testing.T) (string, error) {
	t.Helper()
	return f.send(t, `{"type":"response.create","model":"m1","input":[]}`)
}

func (f *fallbackCore) send(t *testing.T, msg string) (string, error) {
	t.Helper()
	if err := f.conn.Write(context.Background(), websocket.MessageText, []byte(msg)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var text strings.Builder
	for {
		_, data, err := f.conn.Read(ctx)
		if err != nil {
			return text.String(), err
		}
		text.Write(data)
		var frame struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal(data, &frame)
		if frame.Type == "response.completed" || frame.Type == "response.failed" || frame.Type == "error" {
			return text.String(), nil
		}
	}
}

func (f *fallbackCore) wantAnswered(t *testing.T, turn int) {
	t.Helper()
	text, err := f.turn(t)
	if err != nil || !strings.Contains(text, `"response.completed"`) || !strings.Contains(text, "first") {
		t.Fatalf("turn %d got %s (%v), want the answer", turn, text, err)
	}
}

func TestWebSocketTurnRefusedBySessionGoesOverHTTP(t *testing.T) {
	f := newFallbackCore(t, func(int64) Stream { return refusedUpgrade() })
	for turn := 1; turn <= 2; turn++ {
		f.wantAnswered(t, turn)
		if f.attempts.Load() != int64(turn) {
			t.Errorf("turn %d: %d HTTP attempts, want %d", turn, f.attempts.Load(), turn)
		}
	}
	if f.opened.Load() != 1 || f.sess.turns.Load() != 1 || !f.sess.closed.Load() {
		t.Errorf("%d sessions opened, %d session turns, closed %v; want the refusing session tried once and closed",
			f.opened.Load(), f.sess.turns.Load(), f.sess.closed.Load())
	}
}

func TestRefusalOnAReusedSessionClosesItAndGoesOverHTTP(t *testing.T) {
	f := newFallbackCore(t, func(turn int64) Stream {
		if turn == 1 {
			return answered()
		}
		return refusedUpgrade()
	})
	f.wantAnswered(t, 1)
	if f.attempts.Load() != 0 || f.sess.closed.Load() {
		t.Fatalf("turn 1: %d HTTP attempts, session closed %v; want it served by the session", f.attempts.Load(), f.sess.closed.Load())
	}
	f.wantAnswered(t, 2)
	f.wantAnswered(t, 3)
	if f.attempts.Load() != 2 || f.opened.Load() != 1 || f.sess.turns.Load() != 2 || !f.sess.closed.Load() {
		t.Errorf("%d HTTP attempts, %d sessions opened, %d session turns, closed %v; want turns 2 and 3 over HTTP and the refusing session closed",
			f.attempts.Load(), f.opened.Load(), f.sess.turns.Load(), f.sess.closed.Load())
	}
}

func TestOtherCredentialRefusalOfASessionTurnIsNotSentOverHTTP(t *testing.T) {
	f := newFallbackCore(t, func(int64) Stream {
		return &events{evs: []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential,
			Message: "this account cannot run the request"}}}}
	})
	text, _ := f.turn(t)
	if strings.Contains(text, `"response.completed"`) || f.attempts.Load() != 0 {
		t.Errorf("got %s with %d HTTP attempts; want the turn to fail without going over HTTP", text, f.attempts.Load())
	}
}

func TestContinuationRefusedBySessionGoesOverHTTPWithTheWholeConversation(t *testing.T) {
	f := newFallbackCore(t, func(turn int64) Stream {
		if turn == 1 {
			return answered()
		}
		return refusedUpgrade()
	})
	f.wantAnswered(t, 1)
	text, err := f.send(t, `{"type":"response.create","model":"m1","previous_response_id":"r1","input":[{"type":"message","role":"user","content":"two"}]}`)
	if err != nil || !strings.Contains(text, `"response.completed"`) {
		t.Fatalf("continuation got %s (%v), want it answered over HTTP", text, err)
	}
	if f.attempts.Load() != 1 || f.sess.turns.Load() != 2 {
		t.Errorf("%d HTTP attempts, %d session turns; want the refused continuation sent once over HTTP", f.attempts.Load(), f.sess.turns.Load())
	}
}

func TestTranscriptPastItsBoundKeepsTheContinuationOnItsSession(t *testing.T) {
	defer func(n int) { wsTranscriptLimit = n }(wsTranscriptLimit)
	wsTranscriptLimit = 16
	f := newFallbackCore(t, func(turn int64) Stream {
		if turn == 1 {
			return answered()
		}
		return refusedUpgrade()
	})
	f.wantAnswered(t, 1)
	text, _ := f.send(t, `{"type":"response.create","model":"m1","previous_response_id":"r1","input":[{"type":"message","role":"user","content":"two"}]}`)
	if strings.Contains(text, `"response.completed"`) || f.attempts.Load() != 0 {
		t.Errorf("continuation got %s with %d HTTP attempts; want no HTTP fallback once the conversation is past the bound", text, f.attempts.Load())
	}
}
