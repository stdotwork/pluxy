package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/extensions/codex/codextest"
	"github.com/stdotwork/pluxy/internal/exttest"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/sdk/conformance"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func replyOverFakeServer(t *testing.T, srv *codextest.Server, stream bool) []llm.Event {
	t.Helper()
	manifest := exttest.Local(t)
	ext, err := host.Start(manifest, host.Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	req := llm.Request{Model: "gpt-6.1-sol", Stream: stream, Items: []llm.Item{
		{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "hi"}}},
	}}
	return collectEvents(ext.Generate(t.Context(), testAccount(srv, subscription(srv.IssueToken("text"), "")), req))
}

func checkFakeReply(t *testing.T, evs []llm.Event, stream bool) {
	t.Helper()
	var text strings.Builder
	for _, ev := range evs {
		if ev.Type == llm.EventTextDelta {
			text.WriteString(ev.Delta)
		}
	}
	last := evs[len(evs)-1]
	if last.Type != llm.EventFinish {
		t.Errorf("stream=%v: reply ended with %s %+v, want a finish", stream, last.Type, last.Error)
	}
	if text.String() != conformance.ReplyText {
		t.Errorf("stream=%v: text %q, want the streamed reply", stream, text.String())
	}
}

func TestCodexReadsAStreamThatNamesNoContentType(t *testing.T) {
	srv := codextest.New(t)
	srv.NoContentType = true
	for _, stream := range []bool{false, true} {
		checkFakeReply(t, replyOverFakeServer(t, srv, stream), stream)
	}
}

func TestCodexReadsACompleteJSONReplyThatNamesNoContentType(t *testing.T) {
	srv := codextest.New(t)
	srv.NoContentType = true
	srv.CompleteJSON = true
	for _, stream := range []bool{false, true} {
		checkFakeReply(t, replyOverFakeServer(t, srv, stream), stream)
	}
}

func TestCodexReadsACompleteJSONReplyThatDeclaresJSON(t *testing.T) {
	srv := codextest.New(t)
	srv.CompleteJSON = true
	for _, stream := range []bool{false, true} {
		checkFakeReply(t, replyOverFakeServer(t, srv, stream), stream)
	}
}

const completeReplyJSON = `{"id":"resp_1","object":"response","status":"completed","model":"gpt-test",` +
	`"output":[{"id":"msg_1","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"Hello","annotations":[]}]}],` +
	`"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`

const sseReply = "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"output_index\":0,\"content_index\":0,\"item_id\":\"msg_1\",\"delta\":\"Hello\"}\n\n" +
	"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"status\":\"completed\",\"model\":\"gpt-test\",\"output\":[]}}\n\n"

func relayBody(header http.Header, body string) ([]llm.Event, error) {
	out := &collected{}
	resp := &http.Response{StatusCode: http.StatusOK, Header: header, Body: io.NopCloser(strings.NewReader(body))}
	err := relay(context.Background(), resp, out, newRepairs())
	return out.events, err
}

func TestRelayReadsAHeaderlessReplyLikeItsDeclaredType(t *testing.T) {
	failedJSON := `{"id":"r","object":"response","status":"failed","model":"gpt-test","output":[],` +
		`"error":{"type":"server_error","code":"server_error","message":"boom"}}`
	cases := []struct {
		name     string
		body     string
		declared string
	}{
		{"complete JSON", completeReplyJSON, "application/json"},
		{"complete JSON after whitespace", "\r\n \t" + completeReplyJSON, "application/json"},
		{"JSON failure", failedJSON, "application/json"},
		{"SSE", sseReply, "text/event-stream"},
		{"SSE after a comment", ": keep-alive\n\n" + sseReply, "text/event-stream"},
		{"empty", "", "text/event-stream"},
		{"whitespace only", " \r\n", "text/event-stream"},
		{"plain text", "upstream unavailable", "text/event-stream"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gotEvs, gotErr := relayBody(http.Header{}, c.body)
			wantEvs, wantErr := relayBody(http.Header{"Content-Type": {c.declared}}, c.body)
			if fmt.Sprint(gotErr) != fmt.Sprint(wantErr) {
				t.Errorf("headerless error %v, declared %s error %v", gotErr, c.declared, wantErr)
			}
			if !reflect.DeepEqual(gotEvs, wantEvs) {
				t.Errorf("headerless events %+v, declared %s events %+v", gotEvs, c.declared, wantEvs)
			}
		})
	}
}

func TestRelayReadsAHeaderlessCompleteJSONReply(t *testing.T) {
	evs, err := relayBody(http.Header{}, "\n"+completeReplyJSON)
	if err != nil {
		t.Fatalf("relay: %v", err)
	}
	var text string
	for _, ev := range evs {
		if ev.Type == llm.EventTextDelta {
			text += ev.Delta
		}
	}
	if text != "Hello" {
		t.Errorf("text %q, want Hello from the complete JSON reply; events %+v", text, evs)
	}
}

func TestStreamIsReadToItsEndSoItsConnectionServesTheNextTurn(t *testing.T) {
	body := strings.NewReader("data: " + createdFrame + "\n\ndata: " + completedFrame + "\n\n" + strings.Repeat(": padding\n\n", 1000))
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(body)}
	if err := relay(context.Background(), resp, &collected{}, newRepairs()); err != nil {
		t.Fatal(err)
	}
	if left := body.Len(); left != 0 {
		t.Errorf("%d bytes after the reply's end were left unread, so net/http closes the connection", left)
	}
}
