package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/conformance"
	"github.com/stdotwork/pluxy/next/extensions/kimi/kimitest"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const (
	keptThinking = `{"type":"thinking","thinking":"The user wants Oslo's weather.","signature":"sig-oslo"}`
	keptToolUse  = `{"type":"tool_use","id":"toolu_oslo","name":"get_weather","input":{"city":"Oslo"}}`
)

var toolTurnSSE = []string{
	`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","content":[],"model":"k3","usage":{"input_tokens":10,"output_tokens":1}}}`,
	`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
	`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"The user wants "}}`,
	`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Oslo's weather."}}`,
	`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig-oslo"}}`,
	`{"type":"content_block_stop","index":0}`,
	`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_oslo","name":"get_weather","input":{}}}`,
	`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"city\":"}}`,
	`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"\"Oslo\"}"}}`,
	`{"type":"content_block_stop","index":1}`,
	`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":20}}`,
	`{"type":"message_stop"}`,
}

type replayKimi struct {
	*kimitest.Server
	mu          sync.Mutex
	status      int
	streamError bool
}

func newReplayKimi(t *testing.T) *replayKimi {
	k := &replayKimi{Server: kimitest.New(t)}
	k.Generate = func(w http.ResponseWriter, r *http.Request, req kimitest.Request) {
		var in struct {
			Stream   bool              `json:"stream"`
			Messages []json.RawMessage `json:"messages"`
		}
		_ = json.Unmarshal(req.Body, &in)
		k.mu.Lock()
		status, streamError := k.status, k.streamError
		k.mu.Unlock()
		switch {
		case streamError && len(in.Messages) > 1:
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "event: message_start\ndata: "+toolTurnSSE[0]+"\n\n")
			io.WriteString(w, "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"invalid_request_error\",\"message\":\"bad thinking\"}}\n\n")
		case status != 0:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"bad thinking"}}`)
		case len(in.Messages) > 1:
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"id":"msg_2","type":"message","role":"assistant","model":"k3","content":[{"type":"text","text":"4°C"}],"stop_reason":"end_turn","usage":{"input_tokens":30,"output_tokens":3}}`)
		case in.Stream:
			w.Header().Set("Content-Type", "text/event-stream")
			for _, d := range toolTurnSSE {
				var ev struct{ Type string }
				_ = json.Unmarshal([]byte(d), &ev)
				fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, d)
			}
		default:
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"k3","content":[`+keptThinking+`,`+keptToolUse+`],"stop_reason":"tool_use","usage":{"input_tokens":10,"output_tokens":20}}`)
		}
	}
	return k
}

func (k *replayKimi) refuse(status int) {
	k.mu.Lock()
	k.status = status
	k.mu.Unlock()
}

func (k *replayKimi) lastAssistant(t *testing.T) string {
	t.Helper()
	reqs := k.Requests()
	var body struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(reqs[len(reqs)-1].Body, &body); err != nil {
		t.Fatal(err)
	}
	for i := len(body.Messages) - 1; i >= 0; i-- {
		if body.Messages[i].Role == "assistant" {
			return string(body.Messages[i].Content)
		}
	}
	t.Fatal("no assistant message in the request")
	return ""
}

type turnCall struct {
	caller, session, userID, model string
	stream                         bool
}

func messages(t *testing.T, ext *host.Extension, k *replayKimi, c turnCall, msgs string) llm.Event {
	t.Helper()
	if c.model == "" {
		c.model = "kimi-k3"
	}
	body := fmt.Sprintf(`{"model":%q,"max_tokens":256,"stream":%v,"messages":%s`, c.model, c.stream, msgs)
	if c.userID != "" {
		body += fmt.Sprintf(`,"metadata":{"user_id":%q}`, c.userID)
	}
	body += "}"
	headers := map[string]string{}
	if c.session != "" {
		headers["x-claude-code-session-id"] = c.session
	}
	access, _ := k.Grant()
	acct := protocol.Account{ID: "kimi", Settings: k.Settings(), Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: access}}
	req := llm.Request{Model: c.model, Stream: c.stream, Caller: c.caller,
		Native: &llm.Native{Format: llm.FormatAnthropicMessages, Body: json.RawMessage(body), Headers: headers}}
	s := ext.Generate(context.Background(), acct, req)
	defer s.Close()
	for {
		if ev := s.Next(); ev.Terminal() {
			return ev
		}
	}
}

const firstTurn = `[{"role":"user","content":"Weather in Oslo?"}]`

func secondTurn(assistant string) string {
	return `[{"role":"user","content":"Weather in Oslo?"},{"role":"assistant","content":[` + assistant + `]},` +
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_oslo","content":"4°C"}]}]`
}

func sameContent(t *testing.T, got, want string) {
	t.Helper()
	var g, w any
	if json.Unmarshal([]byte(got), &g) != nil || json.Unmarshal([]byte(want), &w) != nil || !reflect.DeepEqual(g, w) {
		t.Errorf("assistant content sent to Kimi:\n got %s\nwant %s", got, want)
	}
}

func TestThinkingReplay(t *testing.T) {
	ext, err := host.Start(conformance.BuildExtension(t, "pluxy-extension.json", "."), host.Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	stripped := secondTurn(keptToolUse)
	full := "[" + keptThinking + "," + keptToolUse + "]"
	asSent := "[" + keptToolUse + "]"

	for _, tc := range []struct {
		name         string
		first, again turnCall
		resend       string
		want         string
	}{
		{name: "streamed reply", first: turnCall{caller: "c1", session: "s-stream", stream: true}, again: turnCall{caller: "c1", session: "s-stream"}, want: full},
		{name: "whole reply", first: turnCall{caller: "c1", session: "s-whole"}, again: turnCall{caller: "c1", session: "s-whole", stream: true}, want: full},
		{name: "session in metadata.user_id", first: turnCall{caller: "c1", userID: "user_ab_account_cd_session_0f1e-2d3c", stream: true},
			again: turnCall{caller: "c1", userID: `{"device_id":"d","session_id":"0f1e-2d3c"}`}, want: full},
		{name: "same model family", first: turnCall{caller: "c1", session: "s-family", model: "kimi-k3", stream: true}, again: turnCall{caller: "c1", session: "s-family", model: "k3-256k"}, want: full},
		{name: "another caller", first: turnCall{caller: "c1", session: "s-caller", stream: true}, again: turnCall{caller: "c2", session: "s-caller"}, want: asSent},
		{name: "another session", first: turnCall{caller: "c1", session: "s-a", stream: true}, again: turnCall{caller: "c1", session: "s-b"}, want: asSent},
		{name: "another model family", first: turnCall{caller: "c1", session: "s-model", model: "kimi-k3", stream: true}, again: turnCall{caller: "c1", session: "s-model", model: "kimi-k2.8"}, want: asSent},
		{name: "no caller", first: turnCall{session: "s-anon", stream: true}, again: turnCall{session: "s-anon"}, want: asSent},
		{name: "no session", first: turnCall{caller: "c1", stream: true}, again: turnCall{caller: "c1"}, want: asSent},
		{name: "turn changed", first: turnCall{caller: "c1", session: "s-changed", stream: true}, again: turnCall{caller: "c1", session: "s-changed"},
			resend: secondTurn(strings.Replace(keptToolUse, "Oslo", "Bergen", 1)), want: strings.Replace(asSent, "Oslo", "Bergen", 1)},
		{name: "thinking kept by the client", first: turnCall{caller: "c1", session: "s-kept", stream: true}, again: turnCall{caller: "c1", session: "s-kept"},
			resend: secondTurn(`{"type":"thinking","thinking":"Mine.","signature":"sig-mine"},` + keptToolUse), want: `[{"type":"thinking","thinking":"Mine.","signature":"sig-mine"},` + keptToolUse + `]`},
		{name: "thinking tagged for Grok", first: turnCall{caller: "c1", session: "s-grok", stream: true}, again: turnCall{caller: "c1", session: "s-grok"},
			resend: secondTurn(`{"type":"thinking","thinking":"Grok's.","signature":"grok#R3JvayBibG9i"},` + keptToolUse), want: full},
		{name: "thinking tagged for Grok, nothing kept", first: turnCall{caller: "c1", session: "s-grok-a", stream: true}, again: turnCall{caller: "c1", session: "s-grok-b"},
			resend: secondTurn(`{"type":"thinking","thinking":"Grok's.","signature":"grok#R3JvayBibG9i"},` + keptToolUse), want: asSent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			k := newReplayKimi(t)
			if ev := messages(t, ext, k, tc.first, firstTurn); ev.Type != llm.EventFinish {
				t.Fatalf("first request: %+v", ev.Error)
			}
			resend := tc.resend
			if resend == "" {
				resend = stripped
			}
			if ev := messages(t, ext, k, tc.again, resend); ev.Type != llm.EventFinish {
				t.Fatalf("second request: %+v", ev.Error)
			}
			sameContent(t, k.lastAssistant(t), tc.want)
		})
	}

	t.Run("thinking tagged for Grok, reject policy", func(t *testing.T) {
		body := `{"model":"kimi-k3","max_tokens":256,"messages":` + secondTurn(`{"type":"thinking","thinking":"Grok's.","signature":"grok#R3JvayBibG9i"},`+keptToolUse) + `}`
		req := llm.Request{Model: "kimi-k3", DropPolicy: llm.DropReject, Native: &llm.Native{Format: llm.FormatAnthropicMessages, Body: json.RawMessage(body)}}
		_, _, err := buildBody(req, upMessages, nil)
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeUnsupported {
			t.Errorf("err %v, want unsupported", err)
		}
	})
	t.Run("refused", func(t *testing.T) {
		k := newReplayKimi(t)
		c := turnCall{caller: "c1", session: "s-refused", stream: true}
		messages(t, ext, k, c, firstTurn)
		k.refuse(http.StatusBadRequest)
		if ev := messages(t, ext, k, c, stripped); ev.Type != llm.EventError {
			t.Fatalf("refused request ended with %s", ev.Type)
		}
		sameContent(t, k.lastAssistant(t), full)
		k.refuse(0)
		messages(t, ext, k, c, stripped)
		sameContent(t, k.lastAssistant(t), asSent)
	})
	t.Run("refused in the stream", func(t *testing.T) {
		k := newReplayKimi(t)
		c := turnCall{caller: "c1", session: "s-refused-stream", stream: true}
		messages(t, ext, k, c, firstTurn)
		k.mu.Lock()
		k.streamError = true
		k.mu.Unlock()
		if ev := messages(t, ext, k, c, stripped); ev.Type != llm.EventError {
			t.Fatalf("refused request ended with %s", ev.Type)
		}
		sameContent(t, k.lastAssistant(t), full)
		k.mu.Lock()
		k.streamError = false
		k.mu.Unlock()
		messages(t, ext, k, c, stripped)
		sameContent(t, k.lastAssistant(t), asSent)
	})
}

func TestReplayCacheBounds(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	c := newReplayCache()
	c.now = func() time.Time { return now }
	c.put("a", []byte("aaaa"))
	now = now.Add(59 * time.Minute)
	if _, ok := c.get("a"); !ok {
		t.Fatal("a turn was gone after 59 minutes")
	}
	now = now.Add(59 * time.Minute)
	if _, ok := c.get("a"); !ok {
		t.Fatal("a turn used 59 minutes ago was gone")
	}
	now = now.Add(time.Hour)
	if _, ok := c.get("a"); ok {
		t.Fatal("a turn unused for an hour was still there")
	}

	c.maxEntries, c.maxBytes = 2, 10
	c.put("1", []byte("1111"))
	c.put("2", []byte("2222"))
	c.get("1")
	c.put("3", []byte("33"))
	if _, ok := c.get("2"); ok {
		t.Error("the least recently used turn stayed past the entry bound")
	}
	c.maxEntries = 3
	c.put("4", []byte("444444"))
	if _, ok := c.get("1"); ok {
		t.Error("the least recently used turn stayed past the size bound")
	}
	if _, ok := c.get("4"); !ok || c.bytes > c.maxBytes || len(c.entries) != c.order.Len() {
		t.Errorf("after eviction: bytes %d, %d entries, %d in order", c.bytes, len(c.entries), c.order.Len())
	}
	if c.put("big", make([]byte, replayMaxEntryBytes+1)); c.entries["big"] != nil {
		t.Error("a turn over the entry size bound was kept")
	}

	c = newReplayCache()
	c.now = func() time.Time { return now }
	c.maxEntries, c.maxBytes = 100, 64
	for i := range 10 {
		c.put(fmt.Sprintf("%030d", i), []byte("x"))
	}
	if c.bytes > c.maxBytes || len(c.entries) != 2 {
		t.Errorf("long keys: bytes %d, %d entries; want at most %d bytes, 2 entries", c.bytes, len(c.entries), c.maxBytes)
	}
	if c.put(strings.Repeat("k", replayMaxEntryBytes), []byte("x")); len(c.entries) != 2 {
		t.Error("a turn whose key is over the entry size bound was kept")
	}
}

func TestStreamedTurnKeptBeforeFinish(t *testing.T) {
	cache := newReplayCache()
	d := replayDecoder{decoders[llm.FormatAnthropicMessages].stream(), newReplayCapture(), &replayTurn{cache: cache, scope: "c\x00kimi\x00s"}}
	finished := false
	for _, e := range toolTurnSSE {
		evs, err := d.Decode([]byte(e))
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range evs {
			if ev.Type == llm.EventFinish {
				finished = true
				if len(cache.entries) != 1 {
					t.Fatalf("the finish left the decoder with %d kept turns, want 1", len(cache.entries))
				}
			}
		}
	}
	if !finished {
		t.Fatal("the stream gave no finish")
	}
}

func TestReplayCaptureGivesUp(t *testing.T) {
	run := func(events []string) bool {
		c := newReplayCapture()
		for _, e := range events {
			c.observe([]byte(e))
		}
		_, ok := c.content()
		return ok
	}
	if !run(toolTurnSSE) {
		t.Fatal("the whole tool turn was not captured")
	}
	unknown := append(append([]string{}, toolTurnSSE[:3]...), `{"type":"content_block_delta","index":0,"delta":{"type":"citations_delta"}}`)
	unknown = append(unknown, toolTurnSSE[3:]...)
	errored := append(append([]string{}, toolTurnSSE[:len(toolTurnSSE)-1]...), `{"type":"error","error":{"type":"overloaded_error"}}`, `{"type":"message_stop"}`)
	for name, events := range map[string][]string{
		"unknown delta": unknown,
		"error event":   errored,
		"no stop":       toolTurnSSE[:len(toolTurnSSE)-1],
		"bad input":     append(append([]string{}, toolTurnSSE[:8]...), toolTurnSSE[9:]...),
	} {
		if run(events) {
			t.Errorf("%s: captured", name)
		}
	}
}
