package server

import (
	"slices"
	"testing"
)

func TestMessagesFileIDs(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, body string
		want       []string
	}{
		{"text only", `{"messages":[{"role":"user","content":"file_id"}]}`, nil},
		{"document, image and upload", `{"messages":[{"role":"user","content":[{"type":"document","source":{"type":"file","file_id":"file_a"}},` +
			`{"type":"image","source":{"type":"file","file_id":"file_b"}},{"type":"container_upload","file_id":"file_c"}]}]}`, []string{"file_a", "file_b", "file_c"}},
		{"inside a tool result", `{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":[{"type":"image","source":{"type":"file","file_id":"file_d"}}]}]}]}`, []string{"file_d"}},
		{"named by a tool call", `{"messages":[{"role":"assistant","content":[{"type":"tool_use","id":"t","name":"read","input":{"file_id":"mine"}}]}]}`, nil},
	} {
		if got := messagesFileIDs([]byte(c.body)); !slices.Equal(got, c.want) {
			t.Errorf("%s: messagesFileIDs = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestBatchModelIsTheOneEveryRequestNames(t *testing.T) {
	t.Parallel()
	for body, want := range map[string]string{
		`{"requests":[{"params":{"model":"a"}},{"params":{"model":"a"}}]}`: "a",
		`{"requests":[{"params":{"model":"a"}},{"params":{"model":"b"}}]}`: "",
		`{"requests":[{"params":{"model":"a"}},{"params":{}}]}`:            "",
		`{"requests":[]}`: "",
	} {
		if got := batchModel(readObject([]byte(body))); got != want {
			t.Errorf("batchModel(%s) = %q, want %q", body, got, want)
		}
	}
}

func TestBatchURLsAtCore(t *testing.T) {
	t.Parallel()
	const base = "http://core.test/v1"
	const at = `"http://core.test/v1/messages/batches/msgbatch_1/results"`
	for in, want := range map[string]string{
		`{"id":"msgbatch_1","results_url":"https://api.anthropic.com/v1/messages/batches/msgbatch_1/results", "n":1}`: `{"id":"msgbatch_1","results_url":` + at + `, "n":1}`,
		`{"id":"msgbatch_1","results_url":null}`:                                                  `{"id":"msgbatch_1","results_url":null}`,
		`{"data":[{"results_url":"x","id":"msgbatch_1"},{"id":"msgbatch_2","results_url":null}]}`: `{"data":[{"results_url":` + at + `,"id":"msgbatch_1"},{"id":"msgbatch_2","results_url":null}]}`,
		`{"id":"../x","results_url":"y"}`:                                                         `{"id":"../x","results_url":"y"}`,
	} {
		if got := string(batchURLsAtCore([]byte(in), base)); got != want {
			t.Errorf("batchURLsAtCore(%s) = %s, want %s", in, got, want)
		}
	}
}
