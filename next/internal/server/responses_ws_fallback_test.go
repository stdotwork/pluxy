package server

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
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
	mu     sync.Mutex
	bodies []string
}

func (f *fallbackCore) sentOverHTTP() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.bodies...)
}

func newFallbackCore(t *testing.T, reply func(turn int64) Stream, configure ...func(*Generation)) *fallbackCore {
	f := &fallbackCore{}
	f.sess = &testSession{}
	f.sess.reply = func(context.Context) Stream { return reply(f.sess.turns.Load()) }
	f.requestsCore = newRequestsCoreWith(t, "k", false, func(context.Context, string, protocol.Account, protocol.SessionInfo) (Session, *llm.Error) {
		f.opened.Add(1)
		return f.sess, nil
	})
	overHTTP := func(_ context.Context, req llm.Request) route.Stream {
		if req.Native != nil {
			f.mu.Lock()
			f.bodies = append(f.bodies, string(req.Native.Body))
			f.mu.Unlock()
		}
		return answered()
	}
	f.reply.Store(&overHTTP)
	for _, c := range configure {
		c(f.g)
	}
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

func inputTexts(t *testing.T, body string) []string {
	t.Helper()
	var b struct {
		Input []struct {
			Content json.RawMessage `json:"content"`
		} `json:"input"`
	}
	if err := json.Unmarshal([]byte(body), &b); err != nil {
		t.Fatalf("body %s: %v", body, err)
	}
	var out []string
	for _, it := range b.Input {
		var s string
		if json.Unmarshal(it.Content, &s) == nil {
			out = append(out, s)
			continue
		}
		var parts []struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(it.Content, &parts)
		for _, p := range parts {
			out = append(out, p.Text)
		}
	}
	return out
}

func TestFreshCreateAfterSessionTurnsCarriesOnlyItsOwnConversation(t *testing.T) {
	f := newFallbackCore(t, func(turn int64) Stream {
		if turn == 1 {
			return answered()
		}
		return refusedUpgrade()
	})
	if text, err := f.send(t, `{"type":"response.create","model":"m1","input":[{"type":"message","role":"user","content":"one"}]}`); err != nil || !strings.Contains(text, `"response.completed"`) {
		t.Fatalf("first turn got %s (%v)", text, err)
	}
	if text, err := f.send(t, `{"type":"response.create","model":"m1","input":[{"type":"message","role":"user","content":"two"}]}`); err != nil || !strings.Contains(text, `"response.completed"`) {
		t.Fatalf("fresh create got %s (%v), want it answered over HTTP", text, err)
	}
	bodies := f.sentOverHTTP()
	if len(bodies) != 1 {
		t.Fatalf("%d HTTP requests, want 1", len(bodies))
	}
	if got := inputTexts(t, bodies[0]); len(got) != 1 || got[0] != "two" {
		t.Errorf("fresh create went over HTTP carrying %q; want only its own input, as the session got it", got)
	}
}

const (
	itemDone        = `{"type":"response.output_item.done","sequence_number":1,"output_index":0,"item":{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"answer one","annotations":[]}]}}`
	emptyCompletion = `{"type":"response.completed","sequence_number":2,"response":{"id":"r1","object":"response","status":"completed","output":[]}}`
)

func TestSessionTurnWithAnEmptyFinalOutputKeepsItsItemsForTheReplay(t *testing.T) {
	f := newFallbackCore(t, func(turn int64) Stream {
		if turn == 1 {
			return &events{evs: []llm.Event{
				{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r1", Model: "gpt-test", Format: llm.FormatOpenAIResponses}, Raw: json.RawMessage(codexTurnCreated)},
				{Type: llm.EventNative, Raw: json.RawMessage(itemDone)},
				{Type: llm.EventNative, Raw: json.RawMessage(emptyCompletion)},
				{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
			}}
		}
		return refusedUpgrade()
	}, func(g *Generation) {
		g.Info = func(string) protocol.Info { return protocol.Info{KeepsLiteOutput: true} }
	})
	const lite = `"client_metadata":{"ws_request_header_x_openai_internal_codex_responses_lite":"true"}`
	if text, err := f.send(t, `{"type":"response.create","model":"m1",`+lite+`,"input":[{"type":"message","role":"user","content":"one"}]}`); err != nil || !strings.Contains(text, `"response.completed"`) {
		t.Fatalf("first turn got %s (%v)", text, err)
	}
	if text, err := f.send(t, `{"type":"response.create","model":"m1",`+lite+`,"previous_response_id":"r1","input":[{"type":"message","role":"user","content":"two"}]}`); err != nil || !strings.Contains(text, `"response.completed"`) {
		t.Fatalf("continuation got %s (%v), want it answered over HTTP", text, err)
	}
	bodies := f.sentOverHTTP()
	if len(bodies) != 1 {
		t.Fatalf("%d HTTP requests, want 1", len(bodies))
	}
	if got := inputTexts(t, bodies[0]); strings.Join(got, "|") != "one|answer one|two" {
		t.Errorf("continuation went over HTTP carrying %q; want the first turn's answer between the two inputs", got)
	}
}

func TestARefusedUpgradeThatStartsAPaidUsageHoldIsNotSentOverHTTP(t *testing.T) {
	var f *fallbackCore
	f = newFallbackCore(t, func(int64) Stream {
		reset := time.Now().Add(2 * time.Hour).Unix()
		used, left := 100.0, 50.0
		f.state.NoteReplyQuota("work", &protocol.Quota{Limits: []protocol.QuotaLimit{
			{ID: "five_hour", UsedPercent: &used, ResetsAt: reset, WindowSeconds: 5 * 3600},
			{ID: "credits", Paid: true, Remaining: &left},
		}}, time.Now(), time.Now())
		return refusedUpgrade()
	})
	text, err := f.turn(t)
	if err != nil || strings.Contains(text, `"response.completed"`) {
		t.Fatalf("turn got %s (%v), want it refused", text, err)
	}
	if n := f.attempts.Load(); n != 0 {
		t.Errorf("%d HTTP attempts, want none: the refusal's reading holds the account back from paid usage", n)
	}
}
