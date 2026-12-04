package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestGeminiStreamWithoutAltSSEIsAJSONArray(t *testing.T) {
	h := testHandler(t, &Config{ClientKeys: []string{"k"}}, hello)
	post := func(path string) (status int, contentType, body string) {
		w := do(h, http.MethodPost, path, geminiHiBody, map[string]string{"X-Goog-Api-Key": "k"})
		return w.Code, w.Header().Get("Content-Type"), w.Body.String()
	}
	for _, path := range []string{
		"/v1beta/models/m:streamGenerateContent",
		"/v1/models/m:streamGenerateContent",
		"/v1beta/models/m:streamGenerateContent?alt=json",
	} {
		status, contentType, body := post(path)
		var elements []map[string]any
		if status != http.StatusOK || contentType != "application/json" || json.Unmarshal([]byte(body), &elements) != nil || len(elements) != 2 {
			t.Errorf("%s: status %d, %s: %s", path, status, contentType, body)
		}
	}
	for _, path := range []string{
		"/v1beta/models/m:streamGenerateContent?alt=sse",
		"/v1beta/models/m:streamGenerateContent?$alt=sse",
		"/v1/models/m:streamGenerateContent?alt=sse",
	} {
		status, contentType, body := post(path)
		if status != http.StatusOK || contentType != "text/event-stream" || !strings.HasPrefix(body, "data: {") {
			t.Errorf("%s: status %d, %s: %s", path, status, contentType, body)
		}
	}
}

func TestGeminiArrayStreamErrors(t *testing.T) {
	failed := llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUpstream, Message: "broke off"}}
	for _, c := range []struct {
		name   string
		events []llm.Event
		status int
		want   func(body []byte) bool
	}{
		{"before the stream starts", []llm.Event{failed}, http.StatusBadGateway, func(body []byte) bool {
			var reply map[string]any
			return json.Unmarshal(body, &reply) == nil && reply["error"] != nil
		}},
		{"after the stream started", append(hello(llm.Request{})[:3], failed), http.StatusOK, func(body []byte) bool {
			var elements []map[string]any
			return json.Unmarshal(body, &elements) == nil && len(elements) == 2 && elements[0]["candidates"] != nil && elements[1]["error"] != nil
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := testHandler(t, &Config{ClientKeys: []string{"k"}}, func(llm.Request) []llm.Event { return c.events })
			w := do(h, http.MethodPost, "/v1beta/models/m:streamGenerateContent", geminiHiBody, map[string]string{"X-Goog-Api-Key": "k"})
			if w.Code != c.status || !c.want(w.Body.Bytes()) {
				t.Errorf("status %d: %s", w.Code, w.Body)
			}
		})
	}
}
