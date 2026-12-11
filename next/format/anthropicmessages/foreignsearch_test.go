package anthropicmessages

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func ownedBy(account string) func(string) bool {
	return func(enc string) bool {
		return strings.HasPrefix(enc, account+":") || strings.HasPrefix(enc, "unknown:")
	}
}

func searchPair(id, enc string) string {
	return `{"type":"server_tool_use","id":"` + id + `","name":"web_search","input":{"query":"q"}},` +
		`{"type":"web_search_tool_result","tool_use_id":"` + id + `","content":[` +
		`{"type":"web_search_result","url":"https://example.com","title":"t","encrypted_content":"` + enc + `","page_age":null}]}`
}

func citedBlock(text, index string) string {
	return `{"type":"text","text":"` + text + `","citations":[` +
		`{"type":"web_search_result_location","url":"https://example.com","title":"t","encrypted_index":"` + index + `","cited_text":"c"}]}`
}

func dropped(t *testing.T, messages string, owned func(string) bool) (string, []llm.Loss) {
	t.Helper()
	body := `{"model":"claude-opus-4-6","max_tokens":10,"messages":` + messages + `}`
	out, losses, err := DropForeignSearch([]byte(body), owned)
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Messages json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	return normalized(t, m.Messages), losses
}

func normalized(t *testing.T, raw []byte) string {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestDropForeignSearch(t *testing.T) {
	user := func(s string) string { return `{"role":"user","content":"` + s + `"}` }
	assistant := func(blocks ...string) string {
		return `{"role":"assistant","content":[` + strings.Join(blocks, ",") + `]}`
	}
	list := func(msgs ...string) string { return "[" + strings.Join(msgs, ",") + "]" }

	for _, tc := range []struct {
		name     string
		messages string
		want     string
		paths    []string
	}{
		{
			name:     "another account's result, call and citation go; the answer text stays",
			messages: list(user("a"), assistant(`{"type":"text","text":"Searching."}`, searchPair("srvtoolu_1", "b:1"), citedBlock("Answer.", "b:idx")), user("b")),
			want:     list(user("a"), assistant(`{"type":"text","text":"Searching."}`, `{"type":"text","text":"Answer."}`), user("b")),
			paths:    []string{"messages[1].content[1]", "messages[1].content[2]", "messages[1].content[3].citations"},
		},
		{
			name:     "the account's own result and citation stay",
			messages: list(user("a"), assistant(searchPair("srvtoolu_1", "a:1"), citedBlock("Answer.", "a:idx")), user("b")),
			want:     list(user("a"), assistant(searchPair("srvtoolu_1", "a:1"), citedBlock("Answer.", "a:idx")), user("b")),
		},
		{
			name:     "a value nobody recorded stays",
			messages: list(user("a"), assistant(searchPair("srvtoolu_1", "unknown:1"), citedBlock("Answer.", "unknown:idx")), user("b")),
			want:     list(user("a"), assistant(searchPair("srvtoolu_1", "unknown:1"), citedBlock("Answer.", "unknown:idx")), user("b")),
		},
		{
			name: "only the foreign citation of a text block goes",
			messages: list(user("a"), assistant(`{"type":"text","text":"x","citations":[`+
				`{"type":"web_search_result_location","url":"u","title":"t","encrypted_index":"b:idx","cited_text":"c"},`+
				`{"type":"web_search_result_location","url":"u","title":"t","encrypted_index":"a:idx","cited_text":"c"}]}`), user("b")),
			want: list(user("a"), assistant(`{"type":"text","text":"x","citations":[`+
				`{"type":"web_search_result_location","url":"u","title":"t","encrypted_index":"a:idx","cited_text":"c"}]}`), user("b")),
			paths: []string{"messages[1].content[0].citations"},
		},
		{
			name:     "a message with nothing left is removed",
			messages: list(user("a"), assistant(searchPair("srvtoolu_1", "b:1")), user("b")),
			want:     list(user("a"), user("b")),
			paths:    []string{"messages[1].content[0]", "messages[1].content[1]"},
		},
		{
			name: "a call answered in a later message goes with its result",
			messages: list(user("a"),
				assistant(`{"type":"server_tool_use","id":"srvtoolu_1","name":"web_search","input":{"query":"q"}}`, `{"type":"tool_use","id":"toolu_1","name":"run","input":{}}`),
				`{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"ok"}]}`,
				assistant(`{"type":"web_search_tool_result","tool_use_id":"srvtoolu_1","content":[{"type":"web_search_result","url":"u","title":"t","encrypted_content":"b:1"}]}`, `{"type":"text","text":"Done."}`)),
			want: list(user("a"),
				assistant(`{"type":"tool_use","id":"toolu_1","name":"run","input":{}}`),
				`{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"ok"}]}`,
				assistant(`{"type":"text","text":"Done."}`)),
			paths: []string{"messages[1].content[0]", "messages[3].content[0]"},
		},
		{
			name: "a result that is an error has nothing encrypted and stays",
			messages: list(user("a"), assistant(`{"type":"server_tool_use","id":"srvtoolu_1","name":"web_search","input":{"query":"q"}}`,
				`{"type":"web_search_tool_result","tool_use_id":"srvtoolu_1","content":{"type":"web_search_tool_result_error","error_code":"unavailable"}}`), user("b")),
			want: list(user("a"), assistant(`{"type":"server_tool_use","id":"srvtoolu_1","name":"web_search","input":{"query":"q"}}`,
				`{"type":"web_search_tool_result","tool_use_id":"srvtoolu_1","content":{"type":"web_search_tool_result_error","error_code":"unavailable"}}`), user("b")),
		},
		{
			name:     "another search in the same message stays",
			messages: list(user("a"), assistant(searchPair("srvtoolu_1", "b:1"), searchPair("srvtoolu_2", "a:2")), user("b")),
			want:     list(user("a"), assistant(searchPair("srvtoolu_2", "a:2")), user("b")),
			paths:    []string{"messages[1].content[0]", "messages[1].content[1]"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, losses := dropped(t, tc.messages, ownedBy("a"))
			if want := normalized(t, []byte(tc.want)); got != want {
				t.Errorf("messages =\n%s\nwant\n%s", got, want)
			}
			var paths []string
			for _, l := range losses {
				if l.Kind != llm.LossDropped || l.Detail != foreignSearchDetail {
					t.Errorf("loss = %+v, want a dropped loss with the foreign search detail", l)
				}
				paths = append(paths, l.Path)
			}
			if !slices.Equal(paths, tc.paths) {
				t.Errorf("loss paths = %v, want %v", paths, tc.paths)
			}
		})
	}
}

func TestDropForeignSearchLeavesTheBodyAloneWhenThereIsNothingToDrop(t *testing.T) {
	body := []byte(`{"model":"m","max_tokens":1,"messages":[{"role":"user","content":"a"},{"role":"assistant","content":[` +
		searchPair("srvtoolu_1", "b:1") + `]}]}`)
	for name, owned := range map[string]func(string) bool{"no owner check": nil, "owner of everything": func(string) bool { return true }} {
		got, losses, err := DropForeignSearch(body, owned)
		if err != nil || len(losses) != 0 || !bytes.Equal(got, body) {
			t.Errorf("%s: err %v, losses %v, body changed %v", name, err, losses, !bytes.Equal(got, body))
		}
	}
}
