package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stdotwork/pluxy/sdk/llm"
)

const (
	codexTurnCreated   = `{"type":"response.created","sequence_number":0,"response":{"id":"r1","object":"response","status":"in_progress","output":[]}}`
	codexTurnRateLimit = `{"type":"codex.rate_limits","plan_type":"plus"}`
	codexTurnMetadata  = `{"type":"response.metadata","headers":{"x-codex-turn-state":"ts"}}`
	codexTurnCompleted = `{"type":"response.completed","sequence_number":1,"response":{"id":"r1","object":"response","status":"completed","output":[]}}`
)

func codexFramesTurn() Stream {
	return &events{evs: []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r1", Model: "gpt-test", Format: llm.FormatOpenAIResponses}, Raw: json.RawMessage(codexTurnCreated)},
		{Type: llm.EventNative, Raw: json.RawMessage(codexTurnRateLimit)},
		{Type: llm.EventNative, Raw: json.RawMessage(codexTurnMetadata)},
		{Type: llm.EventNative, Raw: json.RawMessage(codexTurnCompleted)},
		{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
	}}
}

func dialAs(t *testing.T, f *fallbackCore, userAgent string) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.Dial(context.Background(), "ws"+strings.TrimPrefix(f.URL, "http")+"/v1/responses",
		&websocket.DialOptions{HTTPHeader: map[string][]string{"Authorization": {"Bearer k"}, "User-Agent": {userAgent}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	return conn
}

func turnFrames(t *testing.T, conn *websocket.Conn) []string {
	t.Helper()
	if err := conn.Write(context.Background(), websocket.MessageText, []byte(`{"type":"response.create","model":"m1","input":[]}`)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var frames []string
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("turn ended without response.completed after %q: %v", frames, err)
		}
		frames = append(frames, string(data))
		if strings.Contains(string(data), `"response.completed"`) {
			return frames
		}
	}
}

func TestCodexWebSocketClientGetsRateLimitFrames(t *testing.T) {
	f := newFallbackCore(t, func(int64) Stream { return codexFramesTurn() })
	codexFrames := turnFrames(t, dialAs(t, f, "codex_cli_rs"))
	if !containsFrame(codexFrames, codexTurnRateLimit) || !containsFrame(codexFrames, codexTurnMetadata) {
		t.Errorf("Codex client frames %q, want the codex.rate_limits and response.metadata frames", codexFrames)
	}
	otherFrames := turnFrames(t, f.conn)
	if containsFrame(otherFrames, codexTurnRateLimit) || containsFrame(otherFrames, codexTurnMetadata) {
		t.Errorf("non-Codex client frames %q, want no codex.rate_limits or response.metadata frames", otherFrames)
	}
}

func containsFrame(frames []string, want string) bool {
	for _, f := range frames {
		if f == want {
			return true
		}
	}
	return false
}

func TestOnlyCodexHearsThatAQuietWebSocketTurnStillRuns(t *testing.T) {
	every := keepAliveAfter
	keepAliveAfter = 40 * time.Millisecond
	t.Cleanup(func() { keepAliveAfter = every })
	f := newFallbackCore(t, func(int64) Stream {
		time.Sleep(200 * time.Millisecond)
		return codexFramesTurn()
	})
	codex := dialAs(t, f, "codex_cli_rs")
	for range 2 {
		frames := turnFrames(t, codex)
		if frames[0] != keepAliveMessage || !containsFrame(frames, codexTurnCreated) {
			t.Errorf("Codex got %q for a turn quiet at first, want %s before the reply", frames, keepAliveMessage)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*keepAliveAfter)
	defer cancel()
	if _, data, err := codex.Read(ctx); err == nil {
		t.Errorf("Codex got %s between turns, want nothing", data)
	}
	if frames := turnFrames(t, f.conn); containsFrame(frames, keepAliveMessage) {
		t.Errorf("another client got %q, want no %s", frames, keepAliveMessage)
	}
}
