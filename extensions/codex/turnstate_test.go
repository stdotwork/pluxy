package main

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const inbandMetadataFrame = `{"type":"response.metadata","headers":{"x-codex-turn-state":"inband"}}`

func codexRequest(t *testing.T, client string) llm.Request {
	t.Helper()
	req := wsRequest(t, `{"model":"gpt-test","input":[]}`)
	req.Native.Headers = map[string]string{"user-agent": client}
	return req
}

func metadataTurnStates(evs []llm.Event) []string {
	var got []string
	for _, ev := range evs {
		if ev.Type != llm.EventNative {
			continue
		}
		var f struct {
			Type    string            `json:"type"`
			Headers map[string]string `json:"headers"`
		}
		if json.Unmarshal(ev.Raw, &f) == nil && f.Type == "response.metadata" {
			got = append(got, f.Headers[turnStateKey])
		}
	}
	return got
}

var turnStateClients = []struct {
	name   string
	client string
	want   []string
}{
	{"codex client", "codex-rs", []string{"ts"}},
	{"other client", "curl/8.0", nil},
}

func TestTurnStateReachesCodexClientOverHTTP(t *testing.T) {
	ext := startCodex(t)
	headers := http.Header{"X-Codex-Turn-State": {"ts"}}
	for _, c := range turnStateClients {
		t.Run(c.name, func(t *testing.T) {
			s := ext.Generate(context.Background(), sseUpstream(t, headers, http.StatusOK, createdFrame, completedFrame), codexRequest(t, c.client))
			evs := ext.until(t, s.Next)
			if got := metadataTurnStates(evs); !slices.Equal(got, c.want) {
				t.Fatalf("response.metadata turn states %q, want %q; events %+v", got, c.want, evs)
			}
			if len(c.want) > 0 && (len(evs) < 2 || evs[0].Type != llm.EventResponseStart || evs[1].Type != llm.EventNative) {
				t.Fatalf("turn state not right after the response start: %+v", evs)
			}
		})
	}
}

func TestInbandTurnStateStandsInForTheReplyHeader(t *testing.T) {
	ext := startCodex(t)
	headers := http.Header{"X-Codex-Turn-State": {"ts"}}
	s := ext.Generate(context.Background(), sseUpstream(t, headers, http.StatusOK, inbandMetadataFrame, createdFrame, completedFrame), codexRequest(t, "codex-rs"))
	if got := metadataTurnStates(ext.until(t, s.Next)); !slices.Equal(got, []string{"inband"}) {
		t.Fatalf("response.metadata turn states %q, want only the in-band one", got)
	}
}

func answerTurns(f *fakeWS) {
	f.replies = func(c *websocket.Conn, _ []byte) {
		for _, m := range []string{createdFrame, completedFrame} {
			_ = c.Write(context.Background(), websocket.MessageText, []byte(m))
		}
	}
}

func TestTurnStateReachesCodexClientOnTheDialingTurn(t *testing.T) {
	f := newFakeWS(t)
	f.handshake = http.Header{"X-Codex-Turn-State": {"ts"}}
	answerTurns(f)
	ext := startCodex(t)
	ctx := context.Background()
	acct := protocol.Account{ID: "ws", Settings: json.RawMessage(`{"websockets":true,"base_url":"` + f.URL + `"}`),
		Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"}}
	for _, c := range turnStateClients {
		t.Run(c.name, func(t *testing.T) {
			sess, e := ext.OpenSession(ctx, acct, protocol.SessionInfo{Format: protocol.SessionOpenAIResponses})
			if e != nil {
				t.Fatalf("OpenSession: %+v", e)
			}
			defer sess.Close()
			first := sess.Turn(ctx, acct, codexRequest(t, c.client))
			if got := metadataTurnStates(ext.until(t, first.Next)); !slices.Equal(got, c.want) {
				t.Fatalf("dialing turn: response.metadata turn states %q, want %q", got, c.want)
			}
			second := sess.Turn(ctx, acct, codexRequest(t, c.client))
			if got := metadataTurnStates(ext.until(t, second.Next)); len(got) != 0 {
				t.Fatalf("second turn on the open socket: response.metadata turn states %q, want none", got)
			}
		})
	}
}

func TestClientMetadataTurnStateBecomesTheHTTPHeader(t *testing.T) {
	ur := &upstreamRequest{body: []byte(`{"model":"gpt-test","client_metadata":{"x-codex-turn-state":"ts-meta"}}`), model: "gpt-test"}
	h := http.Header{}
	setHeaders(h, llm.Request{}, ur, settings{}, account{})
	if got := h.Get("X-Codex-Turn-State"); got != "ts-meta" {
		t.Fatalf("x-codex-turn-state header %q, want the client_metadata value", got)
	}
	req := llm.Request{Native: &llm.Native{Format: llm.FormatOpenAIResponses, Headers: map[string]string{"x-codex-turn-state": "ts-header"}}}
	h = http.Header{}
	setHeaders(h, req, ur, settings{}, account{})
	if got := h.Get("X-Codex-Turn-State"); got != "ts-header" {
		t.Fatalf("x-codex-turn-state header %q, want the client's own header to win", got)
	}
}

type startingEvents struct {
	collected
	started chan struct{}
}

func (s *startingEvents) Send(ev llm.Event) error {
	if ev.Type == llm.EventResponseStart {
		close(s.started)
	}
	return s.collected.Send(ev)
}

func TestTurnStateMetadataAsBootstrapExpires(t *testing.T) {
	out := &startingEvents{started: make(chan struct{})}
	rep := newRepairs()
	rep.turnState = "header"
	b := holdBootstrap(&turnStateSender{eventSender: out, rep: rep})
	if err := b.Send(llm.Event{Type: llm.EventResponseStart}); err != nil {
		t.Fatal(err)
	}
	b.timer.Reset(0)
	select {
	case <-out.started:
	case <-time.After(5 * time.Second):
		t.Fatal("bootstrap did not release the start")
	}
	rep.frameTurnState([]byte(inbandMetadataFrame))
	if err := b.end(nil); err != nil {
		t.Fatal(err)
	}
	next := &collected{}
	sender := turnStateSender{eventSender: next, rep: rep}
	if err := sender.Send(llm.Event{Type: llm.EventResponseStart}); err != nil {
		t.Fatal(err)
	}
	if got := metadataTurnStates(next.events); len(got) != 0 {
		t.Fatalf("sent header after in-band metadata: %v", got)
	}
}
