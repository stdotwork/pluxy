package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestNewerCodexRefusalSaysWhatToDo(t *testing.T) {
	const refusal = "The 'gpt-7' model requires a newer version of Codex. Please upgrade to the latest app or CLI and try again."
	reply := statusError(http.StatusBadRequest, http.Header{}, []byte(`{"detail":"`+refusal+`"}`), "gpt-7", false)
	streamed, _ := classify(&llm.Error{Code: llm.CodeUpstream, Message: refusal,
		Raw: []byte(`{"type":"response.failed","response":{"error":{"code":"invalid_request_error","message":"` + refusal + `"}}}`)}, "gpt-7", false, "").(*llm.Error)
	for name, e := range map[string]*llm.Error{"reply": reply, "stream": streamed} {
		if !strings.HasPrefix(e.Message, refusal) || strings.Count(e.Message, "codex_client_version") != 1 {
			t.Errorf("%s: message %q", name, e.Message)
		}
	}
	if e := statusError(http.StatusBadRequest, http.Header{}, []byte(`{"detail":"No such model."}`), "gpt-7", false); strings.Contains(e.Message, "codex_client_version") {
		t.Errorf("an unrelated refusal says %q", e.Message)
	}
}
