package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestWithReplyModelCopiesWhatItChanges(t *testing.T) {
	response := &llm.ResponseInfo{ID: "r", Model: "up"}
	failure := &llm.Error{Code: llm.CodeUpstream, Raw: json.RawMessage(`{"response":{"model":"up"}}`)}
	raw := json.RawMessage(`{"model":"up"}`)
	got := withReplyModel(llm.Event{Type: llm.EventError, Response: response, Raw: raw, Error: failure}, "alias")
	if got.Response.Model != "alias" || got.Response.ID != "r" || string(got.Raw) != `{"model":"alias"}` || string(got.Error.Raw) != `{"response":{"model":"alias"}}` {
		t.Errorf("renamed event: %+v %s %s", got.Response, got.Raw, got.Error.Raw)
	}
	if response.Model != "up" || string(raw) != `{"model":"up"}` || string(failure.Raw) != `{"response":{"model":"up"}}` {
		t.Errorf("the event others hold changed: %+v %s %s", response, raw, failure.Raw)
	}
}

func TestEndpointReplyUsesTheReplyModel(t *testing.T) {
	for _, c := range []struct {
		name, contentType string
		pieces            []string
		end               llm.Event
		want              string
	}{
		{"a JSON body in pieces", "application/json; charset=utf-8", []string{`{"data":[1],"mod`, `el":"up"}`},
			llm.Event{Type: llm.EventFinish}, `{"data":[1],"model":"alias"}`},
		{"a stream with lines split across pieces", "text/event-stream",
			[]string{"event: x\ndata: {\"mod", "el\":\"up\"}\r\n\r\ndata:{\"response\":{\"model\":\"up\"}}\n\ndata: [DONE]"},
			llm.Event{Type: llm.EventFinish}, "event: x\ndata: {\"model\":\"alias\"}\r\n\r\ndata:{\"response\":{\"model\":\"alias\"}}\n\ndata: [DONE]"},
		{"a JSON body that breaks off", "application/json", []string{`{"model":"up",`},
			llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUpstream}}, `{"model":"up",`},
		{"a text body", "text/plain", []string{`{"model":"up"}`}, llm.Event{Type: llm.EventFinish}, `{"model":"up"}`},
	} {
		events := []llm.Event{{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{
			Format: llm.FormatOpenAIEmbeddings, Raw: json.RawMessage(`{"content_type":"` + c.contentType + `"}`)}}}
		for _, p := range c.pieces {
			raw, _ := json.Marshal(p)
			events = append(events, llm.Event{Type: llm.EventNative, Raw: raw})
		}
		w := httptest.NewRecorder()
		r, tr := requestTrace(httptest.NewRequest(http.MethodPost, "/v1/embeddings", strings.NewReader("")))
		tr.attempt(route.Attempt{ReplyModel: "alias"})
		writeEndpointReply(w, r, &eventsStream{evs: append(events, c.end)}, llm.FormatOpenAIEmbeddings, chatFormat, nil, false)
		if got := w.Body.String(); got != c.want {
			t.Errorf("%s: body %q, want %q", c.name, got, c.want)
		}
	}
}

func TestReplyBodyPastTheLimitPassesAsItCame(t *testing.T) {
	t.Parallel()
	b := newReplyBody("alias", nil, "application/json")
	head, tail := `{"model":"up","x":"`+strings.Repeat("a", replyLimit), `"}`
	if got := string(b.add([]byte(head))) + string(b.add([]byte(tail))) + string(b.rest()); got != head+tail {
		t.Errorf("%d bytes came out changed, want the %d that went in", len(got), len(head+tail))
	}
}
