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
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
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

type accountSession struct {
	testSession
	account string
}

func (s *accountSession) AccountID() string { return s.account }

func TestReplayedTurnWhoseReasoningTheSessionRefusesGoesOverHTTP(t *testing.T) {
	refusal := llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeInvalidRequest, Scope: llm.ScopeRequest, Status: 400,
		ProviderCode: openairesponses.CodeInvalidEncryptedContent, Message: "the encrypted content could not be verified"}}
	for _, tc := range []struct {
		name     string
		policy   string
		refusal  []llm.Event
		answered bool
	}{
		{name: "refused before any output", refusal: []llm.Event{refusal}, answered: true},
		{name: "drop policy reject", policy: llm.DropReject, refusal: []llm.Event{refusal}},
		{name: "refused after output began", refusal: append(append([]llm.Event{}, replyStart...), refusal)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first, second := &accountSession{account: "first"}, &accountSession{account: "second"}
			first.reply = func(context.Context) Stream {
				if first.turns.Load() == 1 {
					return answered()
				}
				return failedTurn(&llm.Error{Code: llm.CodeRateLimit, Status: 429, Scope: llm.ScopeCredential, Retryable: true, Message: "limited"})
			}
			second.reply = func(context.Context) Stream { return &events{evs: tc.refusal} }
			var opened atomic.Int64
			f := newFallbackCore(t, nil, func(g *Generation) {
				g.Config.DropPolicy = tc.policy
				g.OpenSession = func(_ context.Context, _ string, a protocol.Account, _ protocol.SessionInfo) (Session, *llm.Error) {
					if a.ID == "first" {
						return first, nil
					}
					opened.Add(1)
					second.closed.Store(false)
					return second, nil
				}
				router, err := route.New(route.Config{}, []route.Account{{ID: "first", Extension: "test-ext", Priority: 10}, {ID: "second", Extension: "test-ext"}}, g.Attempt, nil)
				if err != nil {
					t.Fatal(err)
				}
				g.Router = router
			})
			turn := func(text, previous string) string {
				got, _ := f.send(t, `{"type":"response.create","model":"m1",`+previous+`"input":[{"type":"message","role":"user","content":"`+text+`"}]}`)
				return got
			}
			if got := turn("one", ""); !strings.Contains(got, `"response.completed"`) {
				t.Fatalf("first turn got %s", got)
			}
			const continuing = `"previous_response_id":"r1",`
			got := turn("two", continuing)
			if !tc.answered {
				if strings.Contains(got, `"response.completed"`) || f.attempts.Load() != 0 || second.turns.Load() != 1 {
					t.Errorf("got %s with %d HTTP attempts and %d turns on the second account; want the refusal and no second attempt", got, f.attempts.Load(), second.turns.Load())
				}
				return
			}
			if !strings.Contains(got, `"response.completed"`) || f.attempts.Load() != 1 || second.turns.Load() != 1 {
				t.Fatalf("got %s with %d HTTP attempts and %d turns on the second account; want one answer over HTTP", got, f.attempts.Load(), second.turns.Load())
			}
			if texts := strings.Join(inputTexts(t, f.sentOverHTTP()[0]), "|"); !strings.HasPrefix(texts, "one|") || !strings.HasSuffix(texts, "|two") {
				t.Errorf("HTTP got %s, want the whole conversation", texts)
			}
			second.reply = func(context.Context) Stream { return answered() }
			if got := turn("three", continuing); !strings.Contains(got, `"response.completed"`) || f.attempts.Load() != 1 || second.turns.Load() != 2 || opened.Load() != 2 {
				t.Errorf("third turn got %s with %d HTTP attempts, %d turns and %d sessions on the second account; want it on a new session", got, f.attempts.Load(), second.turns.Load(), opened.Load())
			}
		})
	}
}

func TestHTTPContinuationRejectsAnotherResponseID(t *testing.T) {
	f := newFallbackCore(t, func(int64) Stream { return refusedUpgrade() })
	f.wantAnswered(t, 1)
	text, err := f.send(t, `{"type":"response.create","previous_response_id":"different-response","input":[]}`)
	if err != nil || !strings.Contains(text, openairesponses.CodePreviousResponseNotFound) || len(f.sentOverHTTP()) != 1 {
		t.Fatalf("stale continuation: %s (%v), %d HTTP requests", text, err, len(f.sentOverHTTP()))
	}
	text, err = f.send(t, `{"type":"response.create","previous_response_id":"r1","input":[]}`)
	if err != nil || !strings.Contains(text, `"response.completed"`) || len(f.sentOverHTTP()) != 2 {
		t.Fatalf("matching continuation: %s (%v)", text, err)
	}
}

func TestWebSocketTurnsAfterChangingHomes(t *testing.T) {
	for _, tc := range []string{"fresh", "continuation", "HTTP fallback"} {
		t.Run(tc, func(t *testing.T) {
			old := &testSession{reply: func(context.Context) Stream { return answered() }}
			current := &testSession{reply: func(context.Context) Stream { return answered() }}
			if tc == "HTTP fallback" {
				old.reply = func(context.Context) Stream { return refusedUpgrade() }
			}
			var opened atomic.Int64
			f := newFallbackCore(t, nil, func(g *Generation) {
				g.OpenSession = func(context.Context, string, protocol.Account, protocol.SessionInfo) (Session, *llm.Error) {
					if opened.Add(1) == 1 {
						return old, nil
					}
					return current, nil
				}
			})
			f.link.Store(1)
			if text, err := f.send(t, `{"type":"response.create","model":"m1","input":[{"role":"user","content":"one"}]}`); err != nil || !strings.Contains(text, `"response.completed"`) {
				t.Fatalf("first turn got %s (%v)", text, err)
			}
			calls := f.attempts.Load()
			if tc == "HTTP fallback" && calls != 1 {
				t.Fatalf("first turn made %d HTTP attempts, want 1", calls)
			}
			f.link.Add(1)
			if tc != "fresh" {
				text, err := f.send(t, `{"type":"response.create","previous_response_id":"r1","input":[{"role":"user","content":"two"}]}`)
				if err != nil || !strings.Contains(text, openairesponses.CodePreviousResponseNotFound) {
					t.Errorf("old conversation got %s (%v), want a request for fresh input", text, err)
				}
			}
			f.wantAnswered(t, 2)
			f.wantAnswered(t, 3)
			if !old.closed.Load() || old.turns.Load() != 1 || opened.Load() != 2 || current.turns.Load() != 2 || f.attempts.Load() != calls {
				t.Errorf("old session closed %v, old turns %d, new turns %d, opens %d, extra HTTP attempts %d", old.closed.Load(), old.turns.Load(), current.turns.Load(), opened.Load(), f.attempts.Load()-calls)
			}
		})
	}
}

func TestChangingHomesFinishesAnActiveWebSocketTurnButRejectsItsQueuedContinuation(t *testing.T) {
	h := newHold()
	release := sync.OnceFunc(func() { close(h.release) })
	defer release()
	f := newFallbackCore(t, func(turn int64) Stream {
		if turn == 1 {
			return &held{ctx: t.Context(), h: h, pre: replyStart, post: replyEnd}
		}
		return answered()
	})
	f.link.Store(1)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	write := func(message string) {
		t.Helper()
		if err := f.conn.Write(ctx, websocket.MessageText, []byte(message)); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"type":"response.create","model":"m1","input":[]}`)
	waitEntered(t, h, 1)
	write(`{"type":"response.create","previous_response_id":"r1","input":[]}`)
	if got, err := f.send(t, `{"type":"response.interrupt"}`); err != nil || !strings.Contains(got, "requires response_id") {
		t.Fatalf("the socket did not read past the queued turn: %s (%v)", got, err)
	}
	f.link.Add(1)
	release()
	for {
		_, data, err := f.conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), `"response.completed"`) {
			break
		}
	}
	_, data, err := f.conn.Read(ctx)
	if err != nil || !strings.Contains(string(data), openairesponses.CodePreviousResponseNotFound) || f.sess.turns.Load() != 1 || !f.sess.closed.Load() {
		t.Fatalf("queued turn got %s (%v), old session closed %v after %d turns", data, err, f.sess.closed.Load(), f.sess.turns.Load())
	}
}

func TestEndedSessionReplaysOnlyMatchingHistory(t *testing.T) {
	f := newFallbackCore(t, func(turn int64) Stream {
		if turn == 1 {
			return answered()
		}
		return refusedUpgrade()
	})
	if text, err := f.send(t, `{"type":"response.create","model":"m1","input":[{"role":"user","content":"one"}]}`); err != nil || !strings.Contains(text, `"response.completed"`) {
		t.Fatalf("first turn: %s (%v)", text, err)
	}
	f.sess.Close()
	text, err := f.send(t, `{"type":"response.create","previous_response_id":"different-response","input":[]}`)
	if err != nil || !strings.Contains(text, openairesponses.CodePreviousResponseNotFound) || f.opened.Load() != 1 {
		t.Fatalf("stale continuation: %s (%v)", text, err)
	}
	text, err = f.send(t, `{"type":"response.create","previous_response_id":"r1","input":[{"role":"user","content":"two"}]}`)
	bodies := f.sentOverHTTP()
	if err != nil || !strings.Contains(text, `"response.completed"`) || len(bodies) != 1 || f.opened.Load() != 2 {
		t.Fatalf("matching continuation: %s (%v), HTTP bodies %v, sessions %d", text, err, bodies, f.opened.Load())
	}
	if got := strings.Join(inputTexts(t, bodies[0]), "|"); got != "one|first last|two" || strings.Contains(bodies[0], "previous_response_id") {
		t.Fatalf("replayed %s", bodies[0])
	}
}

func TestHTTPInterruptOnlyCancelsTheActiveResponseID(t *testing.T) {
	f := newFallbackCore(t, func(int64) Stream { return refusedUpgrade() })
	h := f.holding(replyStart, replyEnd)
	defer close(h.release)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	send := func(body string) {
		t.Helper()
		if err := f.conn.Write(ctx, websocket.MessageText, []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	send(`{"type":"response.create","model":"m1","input":[]}`)
	select {
	case <-h.entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	send(`{"type":"response.interrupt","response_id":"some-old-id"}`)
	for {
		_, data, err := f.conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var frame struct {
			Type     string
			Status   int
			Response struct{ ID string }
		}
		if err := json.Unmarshal(data, &frame); err != nil {
			t.Fatal(err)
		}
		switch frame.Type {
		case "response.incomplete":
			t.Fatalf("stale interrupt cancelled active turn: %s", data)
		case "error":
			if frame.Status != 400 {
				t.Fatalf("interrupt error: %s", data)
			}
			send(`{"type":"response.interrupt","response_id":"r1"}`)
			_, data, err = f.conn.Read(ctx)
			if err != nil || json.Unmarshal(data, &frame) != nil || frame.Type != "response.incomplete" || frame.Response.ID != "r1" {
				t.Fatalf("matching interrupt: %s (%v)", data, err)
			}
			return
		}
	}
}
