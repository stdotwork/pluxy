package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/claude/claudetest"
	"github.com/stdotwork/pluxy/next/llm"
)

const searchHistory = `{"model":"claude-opus-4-6","max_tokens":10,"messages":[{"role":"user","content":"find it"},{"role":"assistant","content":[` +
	`{"type":"server_tool_use","id":"srvtoolu_1","name":"web_search","input":{"query":"q"}},` +
	`{"type":"web_search_tool_result","tool_use_id":"srvtoolu_1","content":[{"type":"web_search_result","url":"https://example.com","title":"t","encrypted_content":"enc-unseen"}]},` +
	`{"type":"text","text":"Found.","citations":[{"type":"web_search_result_location","url":"https://example.com","title":"t","encrypted_index":"idx-unseen","cited_text":"c"}]}]},` +
	`{"role":"user","content":"and?"}]}`

func refuse(w http.ResponseWriter, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	b, _ := json.Marshal(map[string]any{"type": "error", "error": map[string]string{"type": "invalid_request_error", "message": message}})
	_, _ = w.Write(b)
}

func answer(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-4-6","content":[{"type":"text","text":"Hello"}],`+
		`"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":11,"output_tokens":7}}`)
}

func TestForeignSearchRefusalIsSentAgainOnceWithoutSearch(t *testing.T) {
	for _, tc := range []struct {
		name        string
		message     string
		body        string
		policy      string
		stubborn    bool
		wantSent    int
		wantAnswer  bool
		wantDropped bool
	}{
		{name: "encrypted_content", message: "messages.1.content.1: Invalid `encrypted_content` in `search_result` block", body: searchHistory, wantSent: 2, wantAnswer: true, wantDropped: true},
		{name: "encrypted_index", message: "messages.1.content.2.citations.0: Invalid `encrypted_index` in `text` block", body: searchHistory, wantSent: 2, wantAnswer: true, wantDropped: true},
		{name: "decrypt", message: "Failed to decrypt web search result content", body: searchHistory, wantSent: 2, wantAnswer: true, wantDropped: true},
		{name: "another 400", message: "messages.1.content.1: some other problem", body: searchHistory, wantSent: 1},
		{name: "code execution output", message: "Invalid `encrypted_stdout` in `encrypted_code_execution_result` block", body: searchHistory, wantSent: 1},
		{name: "refused again", message: "Invalid `encrypted_content` in `search_result` block", body: searchHistory, stubborn: true, wantSent: 2},
		{name: "reject policy", message: "Invalid `encrypted_content` in `search_result` block", body: searchHistory, policy: llm.DropReject, wantSent: 1},
		{name: "nothing to drop", message: "Invalid `encrypted_content` in `search_result` block",
			body: `{"model":"claude-opus-4-6","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`, wantSent: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := claudetest.New(t)
			srv.Messages = func(w http.ResponseWriter, r *http.Request, req claudetest.Request) {
				if tc.stubborn || strings.Contains(string(req.Body), "encrypted_") || !strings.Contains(string(req.Body), "find it") {
					refuse(w, tc.message)
					return
				}
				answer(w)
			}
			req := claudeRequest("claude-opus-4-6", tc.body)
			req.DropPolicy = tc.policy
			evs := events(t, startExtension(t).Generate(context.Background(), fakeAccount(srv), req))
			last := evs[len(evs)-1]
			if got := last.Type == llm.EventFinish; got != tc.wantAnswer {
				t.Fatalf("call ended with %+v, want answered = %v", last, tc.wantAnswer)
			}
			if !tc.wantAnswer && (last.Error == nil || last.Error.Status != http.StatusBadRequest) {
				t.Errorf("error = %+v, want the upstream's 400", last.Error)
			}
			sent := srv.Requests()
			if len(sent) != tc.wantSent {
				t.Fatalf("upstream got %d requests, want %d", len(sent), tc.wantSent)
			}
			if tc.wantSent == 2 && tc.wantAnswer {
				for _, left := range []string{"encrypted_", "web_search_tool_result", "server_tool_use", "Found."} {
					if strings.Contains(string(sent[1].Body), left) != (left == "Found.") {
						t.Errorf("second request holds %q = %v: %s", left, !(left == "Found."), sent[1].Body)
					}
				}
			}
			dropped := slices.ContainsFunc(translationLosses(evs), func(l string) bool { return strings.HasPrefix(l, llm.LossDropped+" messages[1].content") })
			if dropped != tc.wantDropped {
				t.Errorf("dropped search reported = %v, want %v (%v)", dropped, tc.wantDropped, translationLosses(evs))
			}
		})
	}
}

func TestForeignSearchRefusalOfATokenCountIsSentAgainWithoutSearch(t *testing.T) {
	var bodies []string
	old := client.Transport
	client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		message := "messages.1.content.1: Invalid `encrypted_content` in `search_result` block"
		if len(bodies) > 1 {
			message = "stopped here"
		}
		return &http.Response{StatusCode: http.StatusBadRequest, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(`{"type":"error","error":{"type":"invalid_request_error","message":"` + message + `"}}`)), Request: r}, nil
	})
	t.Cleanup(func() { client.Transport = old })
	call := countCall(nil)
	call.Request = claudeRequest("claude-opus-4-6", searchHistory)
	e := llmError(t, countTokens(context.Background(), call, nil))
	if !strings.Contains(e.Message, "stopped here") {
		t.Errorf("error = %+v, want the second request's refusal", e)
	}
	if len(bodies) != 2 {
		t.Fatalf("upstream got %d count requests, want 2", len(bodies))
	}
	if !strings.Contains(bodies[0], "encrypted_content") {
		t.Errorf("the first count request lost the search content: %s", bodies[0])
	}
	for _, left := range []string{"encrypted_", "web_search_tool_result", "server_tool_use"} {
		if strings.Contains(bodies[1], left) {
			t.Errorf("the second count request still holds %q: %s", left, bodies[1])
		}
	}
}
