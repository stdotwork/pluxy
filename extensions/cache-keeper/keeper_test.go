package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/extensions/cache-keeper/windowstart"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	model   = "claude-test"
	account = "claude-1"
	public  = "acc_1a2b3c4d"
	system  = `[{"type":"text","text":"You are terse.","cache_control":{"type":"ephemeral","ttl":"1h"}}]`
)

var nativeHeaders = map[string]string{"anthropic-version": "2023-06-01", "anthropic-beta": "prompt-caching-2024-07-31", "x-claude-code-session-id": "s-1"}

type harness struct {
	t   *testing.T
	k   *keeper
	at  time.Time
	ids int
}

func newHarness(t *testing.T, settings string) *harness {
	t.Helper()
	h := &harness{t: t, at: time.Date(2026, 12, 2, 9, 0, 0, 0, time.Local)}
	h.k = newKeeper(func() time.Time { return h.at })
	if err := h.k.configure(context.Background(), json.RawMessage(settings)); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *harness) wait(d time.Duration) { h.at = h.at.Add(d) }

type turn struct {
	headers map[string]string
	body    string
	public  string
}

func chatBodyWith(user string) string {
	return `{"model":"claude-test","max_tokens":32000,"stream":true,"system":` + system + `,"messages":[{"role":"user","content":"` + user + `"}]}`
}

func sessionTurn(session, user string) turn {
	return turn{headers: map[string]string{"x-claude-code-session-id": session}, body: chatBodyWith(user)}
}

func (h *harness) attempt(id string, tr turn) {
	h.t.Helper()
	native, err := json.Marshal(llm.Native{Format: llm.FormatAnthropicMessages, Body: json.RawMessage(tr.body), Headers: nativeHeaders})
	if err != nil {
		h.t.Fatal(err)
	}
	res, err := h.k.hook(context.Background(), &sdk.HookCall{ID: "call-" + id, Hook: captureHook, Phase: protocol.HookPhaseAttempt, Mode: protocol.HookObserve,
		Request: protocol.HookRequest{ID: id, Entry: "generate", Format: llm.FormatAnthropicMessages, Model: model, Headers: tr.headers},
		Account: &protocol.HookAccount{ID: cmp.Or(tr.public, public), Provider: "pluxy/claude", Model: model},
		Fields:  map[string]json.RawMessage{fieldNative: native}})
	if err != nil || res.Action != protocol.HookContinue {
		h.t.Fatalf("the capture hook answered %+v, %v; want continue", res, err)
	}
}

func (h *harness) finish(rec protocol.UsageRecord) {
	h.t.Helper()
	data, err := json.Marshal(rec)
	if err != nil {
		h.t.Fatal(err)
	}
	h.k.event(context.Background(), protocol.Event{ID: 1, Type: protocol.EventRequestFinished, Data: data})
}

func (h *harness) send(tr turn) {
	h.t.Helper()
	h.ids++
	id := fmt.Sprintf("trace-%d", h.ids)
	h.attempt(id, tr)
	h.finish(protocol.UsageRecord{ID: id, Model: model, Provider: "pluxy/claude", Account: account})
}

func (h *harness) card() []protocol.ListItem {
	h.t.Helper()
	d, err := h.k.piece(context.Background(), &sdk.PieceCall{Piece: keptPiece})
	if err != nil {
		h.t.Fatal(err)
	}
	return d.(protocol.List).Items
}

func (h *harness) wantEmptyCard() {
	h.t.Helper()
	if items := h.card(); len(items) != 1 || items[0].Title != "No chat to keep warm yet" || items[0].Detail != "Only Claude chats that ask for the 1-hour prompt cache are kept warm." {
		h.t.Fatalf("the card lists %+v, want only the line that no chat is kept yet", items)
	}
}

type generator struct {
	calls []protocol.GenerateCall
	usage *llm.Usage
	err   error
}

func (g *generator) generate(_ context.Context, c protocol.GenerateCall) (protocol.Generated, error) {
	g.calls = append(g.calls, c)
	if g.err != nil {
		return protocol.Generated{}, g.err
	}
	return protocol.Generated{Account: c.Account, Provider: "pluxy/claude", Model: model, Text: "O", Usage: g.usage}, nil
}

func tokens(read, write int64) *llm.Usage {
	return &llm.Usage{CachedInputTokens: &read, CacheWriteInputTokens: &write}
}

var hit, miss = tokens(48000, 12), tokens(0, 48000)

func (h *harness) warm(g *generator) int {
	h.t.Helper()
	before := len(g.calls)
	h.k.warm(context.Background(), g.generate)
	return len(g.calls) - before
}

func TestAnHourCachedChatIsKeptOnceItsRequestFinishes(t *testing.T) {
	h := newHarness(t, `{}`)
	h.attempt("trace-1", sessionTurn("s-1", "Plan the release"))
	h.wantEmptyCard()
	h.finish(protocol.UsageRecord{ID: "trace-1", Model: model, Provider: "pluxy/claude", Account: account})
	items := h.card()
	want := protocol.ListItem{Title: "claude-test", Detail: "Account claude-1 · last message 09:00 · next warm-up 09:50", Badge: "Kept", Tone: protocol.ToneGood, Href: "#/accounts/claude-1"}
	if len(items) != 1 || items[0] != want {
		t.Fatalf("the card lists %+v, want %+v", items, want)
	}
	shown, _ := json.Marshal(items)
	for _, prompt := range []string{"Plan the release", "You are terse."} {
		if strings.Contains(string(shown), prompt) {
			t.Errorf("the card shows the prompt text %q: %s", prompt, shown)
		}
	}
}

func TestTheCardNamesTheAccountByItsLabel(t *testing.T) {
	h := newHarness(t, `{}`)
	h.send(sessionTurn("s-1", "Plan the release"))
	detail := func(accounts []protocol.HostAccount) string {
		t.Helper()
		items := h.k.card(accounts).Items
		if len(items) != 1 {
			t.Fatalf("the card lists %+v, want one chat", items)
		}
		return items[0].Detail
	}
	cases := []struct {
		name     string
		accounts []protocol.HostAccount
		want     string
	}{
		{"a label", []protocol.HostAccount{{ID: account, Label: "Work Max"}}, "Account Work Max · last message 09:00 · next warm-up 09:50"},
		{"a label found by the public ID", []protocol.HostAccount{{ID: "other", Label: "Other"}, {ID: "x", PublicID: account, Label: "Work Max"}}, "Account Work Max · last message 09:00 · next warm-up 09:50"},
		{"no label", []protocol.HostAccount{{ID: account}}, "Account claude-1 · last message 09:00 · next warm-up 09:50"},
		{"the account is not listed", []protocol.HostAccount{{ID: "other", Label: "Other"}}, "Account claude-1 · last message 09:00 · next warm-up 09:50"},
		{"no list", nil, "Account claude-1 · last message 09:00 · next warm-up 09:50"},
	}
	for _, c := range cases {
		if got := detail(c.accounts); got != c.want {
			t.Errorf("%s: the card says %q, want %q", c.name, got, c.want)
		}
	}
	if href := h.k.card([]protocol.HostAccount{{ID: account, Label: "Work Max"}}).Items[0].Href; href != "#/accounts/claude-1" {
		t.Errorf("the card links to %q, want the account's ID", href)
	}
}

func TestTheFinishedEventMayArriveBeforeTheAttempt(t *testing.T) {
	h := newHarness(t, `{}`)
	h.finish(protocol.UsageRecord{ID: "trace-1", Model: model, Account: account})
	h.attempt("trace-1", sessionTurn("s-1", "Plan the release"))
	if items := h.card(); len(items) != 1 || items[0].Badge != "Kept" {
		t.Fatalf("the card lists %+v, want the chat kept", items)
	}
}

func TestTheAttemptThatServedTheRequestIsKept(t *testing.T) {
	h := newHarness(t, `{}`)
	first, second := sessionTurn("s-1", "first account's body"), sessionTurn("s-1", "second account's body")
	first.public, second.public = "acc_aaaaaaaa", "acc_bbbbbbbb"
	h.attempt("trace-1", first)
	h.attempt("trace-1", second)
	h.finish(protocol.UsageRecord{ID: "trace-1", Model: model, Account: "claude-2", Attempts: 2,
		Tried: []llm.Tried{{Account: "acc_aaaaaaaa", Provider: "pluxy/claude", Result: "rate_limit"}, {Account: "acc_bbbbbbbb", Provider: "pluxy/claude", Result: "ok"}}})
	h.wait(50 * time.Minute)
	g := &generator{usage: hit}
	if n := h.warm(g); n != 1 {
		t.Fatalf("%d warm-ups, want 1", n)
	}
	if c := g.calls[0]; c.Account != "claude-2" || !strings.Contains(string(c.Request.Native.Body), "second account's body") {
		t.Errorf("the warm-up went to %q with %s; want claude-2 with the body the second account was sent", c.Account, c.Request.Native.Body)
	}
}

func TestRequestsThatAreNotKept(t *testing.T) {
	plain := sessionTurn("s-1", "hi")
	with := func(change func(*turn)) turn {
		tr := sessionTurn("s-1", "hi")
		tr.headers = map[string]string{"x-claude-code-session-id": "s-1"}
		change(&tr)
		return tr
	}
	for name, c := range map[string]struct {
		tr  turn
		rec func(*protocol.UsageRecord)
	}{
		"a 5-minute cache": {tr: with(func(tr *turn) { tr.body = strings.Replace(tr.body, `"ttl":"1h"`, `"ttl":"5m"`, 1) })},
		"no cache ttl":     {tr: with(func(tr *turn) { tr.body = strings.Replace(tr.body, `,"ttl":"1h"`, "", 1) })},
		"1h only in text": {tr: with(func(tr *turn) {
			tr.body = strings.Replace(chatBodyWith(`\"ttl\":\"1h\"`), `"ttl":"1h"`, `"ttl":"5m"`, 1)
		})},
		"no max_tokens": {tr: with(func(tr *turn) { tr.body = strings.Replace(tr.body, `"max_tokens":32000,`, "", 1) })},
		"a thinking budget": {tr: with(func(tr *turn) {
			tr.body = strings.Replace(tr.body, `"stream":true,`, `"stream":true,"thinking":{"type":"enabled","budget_tokens":16000},`, 1)
		})},
		"a subagent":       {tr: with(func(tr *turn) { tr.headers["x-claude-code-agent-id"] = "agent-7" })},
		"a child agent":    {tr: with(func(tr *turn) { tr.headers["x-claude-code-parent-agent-id"] = "agent-1" })},
		"a background run": {tr: with(func(tr *turn) { tr.headers["x-app"] = "CLI-BG" })},
		"a task budget": {tr: with(func(tr *turn) {
			tr.body = strings.Replace(tr.body, `"stream":true,`, `"stream":true,"task_budget":{"tokens":5000},`, 1)
		})},
		"a subagent's system": {tr: with(func(tr *turn) {
			tr.body = strings.Replace(tr.body, "You are terse.", "You are terse. cc_is_subagent=true", 1)
		})},
		"a failed request":      {tr: plain, rec: func(r *protocol.UsageRecord) { r.Failed, r.Status, r.ErrorCode = true, 429, "rate_limit" }},
		"a package's request":   {tr: plain, rec: func(r *protocol.UsageRecord) { r.Package = "pluxy/cache-keeper" }},
		"served by another one": {tr: plain, rec: func(r *protocol.UsageRecord) { r.Tried = []llm.Tried{{Account: "acc_99999999", Result: "ok"}} }},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, `{}`)
			h.attempt("trace-1", c.tr)
			rec := protocol.UsageRecord{ID: "trace-1", Model: model, Account: account}
			if c.rec != nil {
				c.rec(&rec)
			}
			h.finish(rec)
			h.wantEmptyCard()
		})
	}
	t.Run("another format", func(t *testing.T) {
		h := newHarness(t, `{}`)
		native, _ := json.Marshal(llm.Native{Format: llm.FormatOpenAIChat, Body: json.RawMessage(plain.body)})
		if _, err := h.k.hook(context.Background(), &sdk.HookCall{Request: protocol.HookRequest{ID: "trace-1", Format: llm.FormatOpenAIChat, Model: model},
			Account: &protocol.HookAccount{ID: public}, Fields: map[string]json.RawMessage{fieldNative: native}}); err != nil {
			t.Fatal(err)
		}
		h.finish(protocol.UsageRecord{ID: "trace-1", Model: model, Account: account})
		h.wantEmptyCard()
	})
}

func TestAChatIsWarmedUpEachIntervalWithItsBodyLimitedToOneToken(t *testing.T) {
	h := newHarness(t, `{}`)
	h.send(sessionTurn("s-1", "Plan the release"))
	g := &generator{usage: hit}
	h.wait(49 * time.Minute)
	if n := h.warm(g); n != 0 {
		t.Fatalf("%d warm-ups 49 minutes after the message, want none", n)
	}
	h.wait(time.Minute)
	if n := h.warm(g); n != 1 {
		t.Fatalf("%d warm-ups 50 minutes after the message, want 1", n)
	}
	c := g.calls[0]
	wantBody := `{"model":"claude-test","max_tokens":1,"stream":false,"system":` + system + `,"messages":[{"role":"user","content":"Plan the release"}]}`
	if c.Account != account || c.Request.Model != model || len(c.Request.Items) != 0 || c.Request.Native == nil ||
		c.Request.Native.Format != llm.FormatAnthropicMessages || string(c.Request.Native.Body) != wantBody || fmt.Sprint(c.Request.Native.Headers) != fmt.Sprint(nativeHeaders) {
		t.Fatalf("the warm-up is %+v with native %+v; want account %s, model %s and the body %s with the captured headers", c, c.Request.Native, account, model, wantBody)
	}
	if items := h.card(); len(items) != 1 || items[0].Detail != "Account claude-1 · last message 09:00 · next warm-up 10:40" {
		t.Errorf("after a warm-up at 09:50 the card lists %+v, want the next warm-up at 10:40", items)
	}
	h.wait(49 * time.Minute)
	if n := h.warm(g); n != 0 {
		t.Fatalf("%d warm-ups 49 minutes after the last one, want none", n)
	}
	h.wait(time.Minute)
	if n := h.warm(g); n != 1 {
		t.Fatalf("%d warm-ups 50 minutes after the last one, want 1", n)
	}
	if items := h.card(); len(items) != 1 || items[0].Detail != "Account claude-1 · last message 09:00 · kept until 11:00" {
		t.Errorf("after a warm-up at 10:40 the card lists %+v, want the chat kept until 11:00, before its next warm-up", items)
	}
	h.wait(20 * time.Minute)
	if n := h.warm(g); n != 0 {
		t.Fatalf("%d warm-ups 2 hours after the last message, want none", n)
	}
	h.wantEmptyCard()
}

func TestTwoMissesInARowPauseAChatUntilItsNextMessage(t *testing.T) {
	h := newHarness(t, `{"keep_hours":24}`)
	h.send(sessionTurn("s-1", "Plan the release"))
	g := &generator{}
	for i, u := range []*llm.Usage{miss, hit, miss} {
		h.wait(50 * time.Minute)
		g.usage = u
		if n := h.warm(g); n != 1 {
			t.Fatalf("warm-up %d: %d calls, want 1", i+1, n)
		}
	}
	h.wait(50 * time.Minute)
	if n := h.warm(g); n != 1 {
		t.Fatalf("a miss after a hit paused the chat")
	}
	h.wait(50 * time.Minute)
	if n := h.warm(g); n != 0 {
		t.Fatalf("%d warm-ups after two misses in a row, want none", n)
	}
	if items := h.card(); len(items) != 1 || items[0].Badge != "Paused" || items[0].Tone != protocol.ToneWarn ||
		!strings.HasSuffix(items[0].Detail, "paused: the cache was rebuilt instead of kept; your next message starts it again") {
		t.Fatalf("the card lists %+v, want the chat paused because its cache was rebuilt", items)
	}
	h.send(sessionTurn("s-1", "Plan the release"))
	if items := h.card(); len(items) != 1 || items[0].Badge != "Kept" {
		t.Fatalf("after a new message the card lists %+v, want the chat kept", items)
	}
	h.wait(50 * time.Minute)
	g.usage = hit
	if n := h.warm(g); n != 1 {
		t.Fatalf("%d warm-ups an interval after the new message, want 1", n)
	}
}

func TestTwoFailedWarmupsInARowPauseAChat(t *testing.T) {
	h := newHarness(t, `{"keep_hours":24}`)
	h.send(sessionTurn("s-1", "Plan the release"))
	g := &generator{err: &llm.Error{Code: llm.CodeUpstream, Message: "upstream failed"}}
	h.wait(50 * time.Minute)
	if n := h.warm(g); n != 1 {
		t.Fatalf("%d warm-ups, want 1", n)
	}
	h.wait(tick)
	if n := h.warm(g); n != 0 {
		t.Fatalf("a failed warm-up was tried again %s later, before the next interval", tick)
	}
	h.wait(50*time.Minute - tick)
	g.err = nil
	g.usage = hit
	if n := h.warm(g); n != 1 {
		t.Fatalf("%d warm-ups an interval after the failed one, want 1", n)
	}
	g.err = errors.New("connection reset")
	for i := range 2 {
		h.wait(50 * time.Minute)
		if n := h.warm(g); n != 1 {
			t.Fatalf("failed warm-up %d after a good one: %d calls, want 1", i+1, n)
		}
	}
	h.wait(50 * time.Minute)
	if n := h.warm(g); n != 0 {
		t.Fatalf("%d warm-ups after two failures in a row, want none", n)
	}
	if items := h.card(); len(items) != 1 || items[0].Badge != "Paused" || !strings.HasSuffix(items[0].Detail, "paused: the last two warm-ups failed; your next message starts it again") {
		t.Fatalf("the card lists %+v, want the chat paused after two failed warm-ups", items)
	}
}

func TestTheChatWithTheOldestMessageIsDroppedOverMaxChats(t *testing.T) {
	h := newHarness(t, `{"max_chats":2}`)
	for _, s := range []string{"s-1", "s-2", "s-3"} {
		h.send(sessionTurn(s, "hello from "+s))
		h.wait(time.Minute)
	}
	items := h.card()
	if len(items) != 2 || !strings.Contains(items[0].Detail, "last message 09:02") || !strings.Contains(items[1].Detail, "last message 09:01") {
		t.Fatalf("the card lists %+v, want the chats of 09:02 and 09:01", items)
	}
	if err := h.k.configure(context.Background(), json.RawMessage(`{"max_chats":1}`)); err != nil {
		t.Fatal(err)
	}
	if items := h.card(); len(items) != 1 || !strings.Contains(items[0].Detail, "last message 09:02") {
		t.Fatalf("with max_chats 1 the card lists %+v, want the chat of 09:02", items)
	}
}

func TestChatsAreToldApartBySessionThenMetadataThenContent(t *testing.T) {
	bare := func(body string) turn { return turn{headers: map[string]string{}, body: body} }
	withMeta := func(session, user string) string {
		return strings.Replace(chatBodyWith(user), `"stream":true,`, `"stream":true,"metadata":{"session_id":"`+session+`"},`, 1)
	}
	later := strings.Replace(chatBodyWith("Plan the release"), `"content":"Plan the release"}]`, `"content":"Plan the release"},{"role":"assistant","content":"Done."},{"role":"user","content":"And the notes"}]`, 1)
	for name, c := range map[string]struct {
		turns []turn
		chats int
		last  string
	}{
		"one session header":   {[]turn{sessionTurn("s-1", "first"), sessionTurn("s-1", "second")}, 1, "second"},
		"two session headers":  {[]turn{sessionTurn("s-1", "same"), sessionTurn("s-2", "same")}, 2, "same"},
		"one metadata session": {[]turn{bare(withMeta("m-1", "first")), bare(withMeta("m-1", "second"))}, 1, "second"},
		"the same opening":     {[]turn{bare(chatBodyWith("Plan the release")), bare(later)}, 1, "And the notes"},
		"another opening":      {[]turn{bare(chatBodyWith("Plan the release")), bare(chatBodyWith("Fix the build"))}, 2, "Fix the build"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, `{}`)
			for _, tr := range c.turns {
				h.send(tr)
				h.wait(time.Minute)
			}
			if items := h.card(); len(items) != c.chats {
				t.Fatalf("the card lists %d chats, want %d: %+v", len(items), c.chats, items)
			}
			h.wait(50 * time.Minute)
			g := &generator{usage: hit}
			h.warm(g)
			if len(g.calls) != c.chats || !strings.Contains(string(g.calls[len(g.calls)-1].Request.Native.Body), c.last) {
				t.Errorf("warm-ups %+v; want %d, the last with the newest body", g.calls, c.chats)
			}
		})
	}
}

func TestTurningKeepingOffForgetsChatsAndCapturesNothing(t *testing.T) {
	h := newHarness(t, `{}`)
	h.send(sessionTurn("s-1", "Plan the release"))
	if err := h.k.configure(context.Background(), json.RawMessage(`{"keep_chats_warm":false}`)); err != nil {
		t.Fatal(err)
	}
	if items := h.card(); len(items) != 1 || items[0].Title != "Keeping chats warm is off" {
		t.Fatalf("the card lists %+v, want the line that keeping chats warm is off", items)
	}
	h.send(sessionTurn("s-2", "Fix the build"))
	h.wait(50 * time.Minute)
	g := &generator{usage: hit}
	if n := h.warm(g); n != 0 {
		t.Fatalf("%d warm-ups while off, want none", n)
	}
	if err := h.k.configure(context.Background(), json.RawMessage(`{"keep_chats_warm":true}`)); err != nil {
		t.Fatal(err)
	}
	h.wantEmptyCard()
}

func TestDisablingKeepingStopsQueuedWarmups(t *testing.T) {
	for _, reenable := range []bool{false, true} {
		t.Run(fmt.Sprintf("reenable_before_reply=%t", reenable), func(t *testing.T) {
			h := newHarness(t, `{}`)
			h.send(sessionTurn("s-1", "first"))
			h.wait(time.Second)
			h.send(sessionTurn("s-2", "queued"))
			h.wait(50 * time.Minute)
			started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			g := &generator{usage: hit}
			go func() {
				defer close(done)
				h.k.warm(t.Context(), func(ctx context.Context, c protocol.GenerateCall) (protocol.Generated, error) {
					reply, err := g.generate(ctx, c)
					if len(g.calls) == 1 {
						close(started)
						<-release
					}
					return reply, err
				})
			}()
			select {
			case <-started:
			case <-done:
				t.Fatal("no warm-up started")
			}
			if err := h.k.configure(t.Context(), json.RawMessage(`{"keep_chats_warm":false}`)); err != nil {
				t.Error(err)
			}
			if reenable {
				if err := h.k.configure(t.Context(), json.RawMessage(`{}`)); err != nil {
					t.Error(err)
				}
				h.send(sessionTurn("s-2", "new message"))
				h.wait(50 * time.Minute)
			}
			close(release)
			<-done
			if len(g.calls) != 1 || !strings.Contains(string(g.calls[0].Request.Native.Body), "first") {
				t.Fatalf("%d warm-ups from the old batch, want only the first", len(g.calls))
			}
			if reenable {
				if n := h.warm(g); n != 1 || !strings.Contains(string(g.calls[1].Request.Native.Body), "new message") {
					t.Fatalf("after re-enabling, got %d warm-ups, want only the new message", n)
				}
			}
		})
	}
}

func TestOnlyClaudeCacheBreakpointsRequestAnHour(t *testing.T) {
	const policy = `"cache_control":{"type":"ephemeral","ttl":"1h"}`
	const tool = `"type":"tool_use","id":"t1","name":"set","input":{` + policy + `}`
	for _, tc := range []struct {
		name, fields string
		want         int
	}{
		{"tool input", `"messages":[{"role":"assistant","content":[{` + tool + `}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]}]`, 0},
		{"tool schema", `"tools":[{"name":"set","input_schema":{"type":"object","example":{` + policy + `}}}]`, 0},
		{"metadata", `"metadata":{` + policy + `}`, 0},
		{"automatic", policy, 1},
		{"escaped key", `"cache\u005fcontrol":{"type":"ephemeral","ttl":"1h"}`, 1},
		{"tool", `"tools":[{"name":"set","input_schema":{"type":"object"},` + policy + `}]`, 1},
		{"message block", `"messages":[{"role":"user","content":[{"type":"text","text":"hi",` + policy + `}]}]`, 1},
		{"tool result block", `"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"text","text":"ok",` + policy + `}]}]}]`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, `{}`)
			tr := sessionTurn("s-1", "hi")
			fields := tc.fields
			if !strings.HasPrefix(fields, `"messages"`) {
				fields += `,"messages":[{"role":"user","content":"hi"}]`
			}
			tr.body = `{"model":"claude-test","max_tokens":100,` + fields + `}`
			h.send(tr)
			h.wait(50 * time.Minute)
			if n := h.warm(&generator{usage: hit}); n != tc.want {
				t.Fatalf("%d warm-ups, want %d", n, tc.want)
			}
		})
	}
}

func TestAtMostFiveWarmupsRunEachTickOldestFirst(t *testing.T) {
	h := newHarness(t, `{"max_chats":6}`)
	for i := range 6 {
		h.send(sessionTurn(fmt.Sprintf("s-%d", i), fmt.Sprintf("chat %d", i)))
		h.wait(time.Second)
	}
	h.wait(50 * time.Minute)
	g := &generator{usage: hit}
	if n := h.warm(g); n != warmupsPerTick {
		t.Fatalf("%d warm-ups in one tick, want %d", n, warmupsPerTick)
	}
	for i, c := range g.calls {
		if !strings.Contains(string(c.Request.Native.Body), fmt.Sprintf("chat %d", i)) {
			t.Errorf("warm-up %d is %s, want chat %d", i, c.Request.Native.Body, i)
		}
	}
	h.wait(tick)
	if n := h.warm(g); n != 1 || !strings.Contains(string(g.calls[5].Request.Native.Body), "chat 5") {
		t.Fatalf("the next tick warmed %d chats, want chat 5", n)
	}
}

func TestSettingsOutsideTheirRangesAreRefused(t *testing.T) {
	for _, s := range []string{`{"max_chats":0}`, `{"max_chats":33}`, `{"keep_hours":0.2}`, `{"keep_hours":24.5}`, `{"interval_minutes":0}`, `{"interval_minutes":60}`, `[]`,
		`{"start_hour":24}`, `{"end_hour":-1}`, `{"end_grace_minutes":1441}`, `{"grace_seconds":-1}`, `{"retry_minutes":0.01}`,
		`{"backoff_multiplier":0.5}`, `{"max_failures":0}`, `{"max_failures":11}`, `{"hold_seconds":14}`, `{"window_choices":"{\"accounts\":{\"\":{}}}"}`,
		`{"window_choices":"not json"}`} {
		if _, err := parseSettings(json.RawMessage(s)); err == nil {
			t.Errorf("settings %s were taken", s)
		}
	}
	got, err := parseSettings(json.RawMessage(`{"keep_chats_warm":true,"max_chats":32,"keep_hours":0.25,"interval_minutes":59}`))
	if want := (settings{keepWarm: true, maxChats: 32, keepFor: 15 * time.Minute, interval: 59 * time.Minute, windows: windowstart.Config{}}); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("parseSettings = %+v, %v", got, err)
	}
	if got, err := parseSettings(json.RawMessage(`{}`)); err != nil || !reflect.DeepEqual(got, defaultSettings) || got.windows.Enabled || got.windows.Chosen {
		t.Errorf("the defaults are %+v, %v", got, err)
	}
}

func TestWindowSettingsBecomeThePlannersConfig(t *testing.T) {
	got, err := parseSettings(json.RawMessage(`{"start_windows":false,"start_hour":6,"end_hour":21,"end_grace_minutes":0.5,"grace_seconds":2.5,
		"retry_minutes":0.016666666666666666,"backoff_multiplier":2,"max_failures":4,"hold_seconds":15,
		"window_choices":"{\"extensions\":{\"pluxy/claude\":{\"model\":\"claude-haiku-5-5\"}},\"accounts\":{\"k1\":{\"enabled\":false}}}"}`))
	if err != nil {
		t.Fatal(err)
	}
	w := got.windows
	if w.Enabled || *w.StartHour != 6 || *w.EndHour != 21 || *w.EndGraceMS != 30000 || *w.GraceMS != 2500 || *w.RetryMS != 1000 ||
		*w.BackoffMultiplier != 2 || *w.MaxFailures != 4 || *w.HoldMS != 15000 || !w.Chosen ||
		w.Extensions["pluxy/claude"].Model != "claude-haiku-5-5" || w.Accounts["k1"].Enabled == nil || *w.Accounts["k1"].Enabled {
		t.Fatalf("windows = %+v", w)
	}
	if got, err := parseSettings(json.RawMessage(`{"window_choices":" "}`)); err != nil || got.windows.Chosen {
		t.Fatalf("blank choices: %+v, %v", got.windows, err)
	}
	if got, err := parseSettings(json.RawMessage(`{"window_choices":"{}"}`)); err != nil || !got.windows.Chosen {
		t.Fatalf("empty choices given: %+v, %v", got.windows, err)
	}
}

func TestReplayBodyChangesOnlyTheTopLevelMaxTokensAndStream(t *testing.T) {
	in := `{ "model" : "claude-test",
  "messages":[{"role":"user","content":[{"type":"tool_result","content":"{\"max_tokens\":9,\"stream\":true}"}]}],
  "max_tokens" : 64000 , "thinking":{"type":"adaptive"},"stream":true }`
	want := `{ "model" : "claude-test",
  "messages":[{"role":"user","content":[{"type":"tool_result","content":"{\"max_tokens\":9,\"stream\":true}"}]}],
  "max_tokens" : 1 , "thinking":{"type":"adaptive"},"stream":false }`
	got, err := replayBody(json.RawMessage(in))
	if err != nil || string(got) != want {
		t.Fatalf("replayBody =\n%s, %v\nwant\n%s", got, err, want)
	}
	if got, err := replayBody(json.RawMessage(`{"max_tokens":5,"messages":[]}`)); err != nil || string(got) != `{"max_tokens":1,"messages":[]}` {
		t.Errorf("without stream, replayBody = %s, %v", got, err)
	}
	for _, bad := range []string{`{"messages":[]}`, `[]`, `{"max_tokens":`} {
		if got, err := replayBody(json.RawMessage(bad)); err == nil {
			t.Errorf("replayBody(%s) = %s, want an error", bad, got)
		}
	}
}

func TestAChatPluxyCachedForAnHourIsKept(t *testing.T) {
	for i, written := range []int64{0, 300} {
		h := newHarness(t, `{}`)
		tr := sessionTurn("s-1", "Plan the release")
		tr.body = strings.ReplaceAll(tr.body, `,"ttl":"1h"`, "")
		h.attempt("trace-1", tr)
		h.finish(protocol.UsageRecord{ID: "trace-1", Model: model, Provider: "pluxy/claude", Account: account, Tokens: protocol.UsageTokens{CacheWrite1h: &written}})
		if kept := h.card()[0].Badge == "Kept"; kept != (i == 1) {
			t.Errorf("a chat with %d tokens written to the 1-hour cache: kept %v", written, kept)
		}
	}
}
