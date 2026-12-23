package anthropicmessages

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk/format/geminigenerate"
	"github.com/stdotwork/pluxy/sdk/format/openaichat"
	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
)

const (
	askItem      = `{"type":"message","role":"user","content":"go"}`
	thoughtItem1 = `{"type":"reasoning","summary":[{"type":"summary_text","text":"t1"}],"encrypted_content":"EqQB"}`
	thoughtItem2 = `{"type":"reasoning","summary":[{"type":"summary_text","text":"t2"}],"encrypted_content":"ErQB"}`
	hookItem     = `{"type":"message","role":"developer","content":"note"}`

	askTurn     = `{"role":"user","content":[{"type":"text","text":"go"}]}`
	interrupted = `"is_error":true,"content":"Tool call was interrupted before any output was recorded."`
)

func sayItem(role, text string) string {
	return fmt.Sprintf(`{"type":"message","role":%q,"content":%q}`, role, text)
}

func callItem(id string) string {
	return fmt.Sprintf(`{"type":"function_call","call_id":%q,"name":"shell","arguments":"{}"}`, id)
}

func outputItem(id string) string {
	return fmt.Sprintf(`{"type":"function_call_output","call_id":%q,"output":"out %s"}`, id, id)
}

func textOf(text string) string { return fmt.Sprintf(`{"type":"text","text":%q}`, text) }

func useOf(id string) string {
	return fmt.Sprintf(`{"type":"tool_use","id":%q,"name":"shell","input":{}}`, id)
}

func resultOf(id string) string {
	return fmt.Sprintf(`{"type":"tool_result","tool_use_id":%q,"content":"out %s"}`, id, id)
}

func turnWith(role string, blocks ...string) string {
	return fmt.Sprintf(`{"role":%q,"content":[%s]}`, role, strings.Join(blocks, ","))
}

func encodeResponsesItems(t *testing.T, model string, items ...string) (messages []byte, losses []llm.Loss) {
	t.Helper()
	req, err := openairesponses.ParseRequest([]byte(`{"model":"` + model + `","input":[` + strings.Join(items, ",") + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	body, losses, err := EncodeRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	return fieldOf(t, body, "messages"), losses
}

func TestResponsesItemsBecomeWholeTurns(t *testing.T) {
	const reminder = "<system-reminder>\nnote\n</system-reminder>"
	for _, c := range []struct {
		name, model string
		items       []string
		want        []string
		losses      []string
	}{
		{"parallel calls", "claude-opus-5-5",
			[]string{askItem, sayItem("assistant", "Looking."), callItem("c1"), callItem("c2"), callItem("c3"), outputItem("c1"), outputItem("c2"), outputItem("c3"), sayItem("user", "and?")},
			[]string{askTurn, turnWith("assistant", textOf("Looking."), useOf("c1"), useOf("c2"), useOf("c3")), turnWith("user", resultOf("c1"), resultOf("c2"), resultOf("c3")), turnWith("user", textOf("and?"))}, nil},
		{"text between calls", "claude-opus-5-5",
			[]string{askItem, callItem("c1"), sayItem("assistant", "And also."), callItem("c2"), outputItem("c1"), outputItem("c2")},
			[]string{askTurn, turnWith("assistant", useOf("c1"), textOf("And also."), useOf("c2")), turnWith("user", resultOf("c1"), resultOf("c2"))}, nil},
		{"signed thinking between calls", "claude-opus-5-5",
			[]string{askItem, thoughtItem1, callItem("c1"), thoughtItem2, callItem("c2"), outputItem("c1"), outputItem("c2")},
			[]string{askTurn, turnWith("assistant", `{"type":"thinking","thinking":"t1","signature":"EqQB"}`, useOf("c1"), `{"type":"thinking","thinking":"t2","signature":"ErQB"}`, useOf("c2")), turnWith("user", resultOf("c1"), resultOf("c2"))}, nil},
		{"calls one after the other", "claude-opus-5-5",
			[]string{askItem, callItem("c1"), outputItem("c1"), callItem("c2"), outputItem("c2")},
			[]string{askTurn, turnWith("assistant", useOf("c1")), turnWith("user", resultOf("c1")), turnWith("assistant", useOf("c2")), turnWith("user", resultOf("c2"))}, nil},
		{"a user message between results", "claude-opus-5-5",
			[]string{askItem, callItem("c1"), callItem("c2"), outputItem("c1"), sayItem("user", "wait"), outputItem("c2")},
			[]string{askTurn, turnWith("assistant", useOf("c1"), useOf("c2")), turnWith("user", resultOf("c1"), resultOf("c2"), textOf("wait"))},
			[]string{"approximated input[5]"}},
		{"a developer message between calls", "claude-opus-5-5",
			[]string{askItem, callItem("c1"), hookItem, callItem("c2"), outputItem("c1"), outputItem("c2")},
			[]string{askTurn, turnWith("assistant", useOf("c1"), useOf("c2")), turnWith("user", resultOf("c1"), resultOf("c2")), turnWith("system", textOf("note"))},
			[]string{"approximated input[2]"}},
		{"a developer message between calls, older Claude", "claude-sonnet-4-5",
			[]string{askItem, callItem("c1"), hookItem, callItem("c2"), outputItem("c1"), outputItem("c2")},
			[]string{askTurn, turnWith("assistant", useOf("c1"), useOf("c2")), turnWith("user", resultOf("c1"), resultOf("c2"), textOf(reminder))},
			[]string{"approximated input[2]"}},
		{"a developer message between replies", "claude-sonnet-4-5",
			[]string{askItem, sayItem("assistant", "one"), hookItem, sayItem("assistant", "two"), sayItem("user", "and?")},
			[]string{askTurn, turnWith("assistant", textOf("one")), turnWith("user", textOf(reminder)), turnWith("assistant", textOf("two")), turnWith("user", textOf("and?"))},
			[]string{"approximated input[2]"}},
		{"an interrupted call among answered ones", "claude-opus-5-5",
			[]string{askItem, callItem("c1"), callItem("c2"), callItem("c3"), outputItem("c1"), outputItem("c3"), sayItem("user", "go on")},
			[]string{askTurn, turnWith("assistant", useOf("c1"), useOf("c2"), useOf("c3")), turnWith("user", resultOf("c1"), resultOf("c3"), `{"type":"tool_result","tool_use_id":"c2",`+interrupted+`}`, textOf("go on"))},
			[]string{"approximated input[2]"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, losses := encodeResponsesItems(t, c.model, c.items...)
			sameJSON(t, "messages", got, "["+strings.Join(c.want, ",")+"]")
			if got := lossList(losses); !slices.Equal(got, c.losses) {
				t.Errorf("losses %v, want %v", got, c.losses)
			}
		})
	}
}

func TestGrowingResponsesHistoryKeepsItsPrefix(t *testing.T) {
	steps := [][]string{
		{askItem},
		{thoughtItem1, sayItem("assistant", "Looking."), callItem("c1"), callItem("c2"), outputItem("c1"), outputItem("c2")},
		{callItem("c3"), outputItem("c3")},
		{thoughtItem2, callItem("c4"), callItem("c5"), callItem("c6"), outputItem("c5"), outputItem("c4"), outputItem("c6")},
		{sayItem("assistant", "Done."), sayItem("user", "and?")},
		{sayItem("assistant", "Yes."), sayItem("user", "thanks")},
	}
	var items []string
	var before []json.RawMessage
	for i, step := range steps {
		items = append(items, step...)
		raw, _ := encodeResponsesItems(t, "claude-opus-5-5", items...)
		var now []json.RawMessage
		if err := json.Unmarshal(raw, &now); err != nil {
			t.Fatal(err)
		}
		if len(now) <= len(before) {
			t.Fatalf("step %d: %d messages after %d", i, len(now), len(before))
		}
		for j, m := range before {
			if !bytes.Equal(m, now[j]) {
				t.Errorf("step %d: message %d was %s, now %s", i, j, m, now[j])
			}
		}
		before = now
	}
}

func TestSplitToolResultsBecomeOneUserMessage(t *testing.T) {
	calls := func(blocks string) string { return `{"role":"assistant","content":[` + blocks + `]}` }
	for _, c := range []struct {
		name  string
		parse func([]byte) (llm.Request, error)
		body  string
		want  string
	}{
		{"chat", openaichat.ParseRequest,
			`{"model":"claude-opus-5-5","messages":[{"role":"user","content":"go"},
			 {"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"shell","arguments":"{}"}},{"id":"c2","type":"function","function":{"name":"shell","arguments":"{}"}}]},
			 {"role":"tool","tool_call_id":"c1","content":"out c1"},{"role":"tool","tool_call_id":"c2","content":"out c2","cache_control":{"type":"ephemeral"}},{"role":"user","content":"and?"}]}`,
			"[" + askTurn + "," + calls(useOf("c1")+","+useOf("c2")) + "," +
				turnWith("user", resultOf("c1"), `{"type":"tool_result","tool_use_id":"c2","content":"out c2","cache_control":{"type":"ephemeral"}}`) + "," + turnWith("user", textOf("and?")) + "]"},
		{"gemini", func(b []byte) (llm.Request, error) { return geminigenerate.ParseRequest("claude-opus-5-5", false, b) },
			`{"contents":[{"role":"user","parts":[{"text":"go"}]},
			 {"role":"model","parts":[{"functionCall":{"id":"c1","name":"shell","args":{}}},{"functionCall":{"id":"c2","name":"shell","args":{}}}]},
			 {"role":"user","parts":[{"functionResponse":{"id":"c1","name":"shell","response":{"output":"out c1"}}}]},
			 {"role":"user","parts":[{"functionResponse":{"id":"c2","name":"shell","response":{"output":"out c2"}}}]}]}`,
			"[" + askTurn + "," + calls(useOf("c1")+","+useOf("c2")) + "," +
				turnWith("user", `{"type":"tool_result","tool_use_id":"c1","content":"{\"output\":\"out c1\"}"}`, `{"type":"tool_result","tool_use_id":"c2","content":"{\"output\":\"out c2\"}"}`) + "]"},
	} {
		t.Run(c.name, func(t *testing.T) {
			req, err := c.parse([]byte(c.body))
			if err != nil {
				t.Fatal(err)
			}
			body, losses, err := EncodeRequest(req)
			if err != nil {
				t.Fatal(err)
			}
			sameJSON(t, "messages", fieldOf(t, body, "messages"), c.want)
			if len(losses) > 0 {
				t.Errorf("losses %v, want none", lossList(losses))
			}
		})
	}
}

func TestMessagesTurnsStayAsSent(t *testing.T) {
	const messages = `[{"role":"user","content":[{"type":"text","text":"go"}]},
	 {"role":"assistant","content":[{"type":"text","text":"one"}]},{"role":"assistant","content":[{"type":"tool_use","id":"c1","name":"shell","input":{}},{"type":"tool_use","id":"c2","name":"shell","input":{}}]},
	 {"role":"user","content":[{"type":"tool_result","tool_use_id":"c1","content":"out c1"}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"c2","content":"out c2"}]}]`
	req, err := ParseRequest([]byte(`{"model":"claude-opus-5-5","max_tokens":10,"messages":` + messages + `}`))
	if err != nil {
		t.Fatal(err)
	}
	body, losses, err := EncodeRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	sameJSON(t, "messages", fieldOf(t, body, "messages"), messages)
	if len(losses) > 0 {
		t.Errorf("losses %v, want none", lossList(losses))
	}
}
