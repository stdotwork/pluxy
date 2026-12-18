package anthropicmessages

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestContextManagementIsModelled(t *testing.T) {
	body := []byte(`{"model":"m","max_tokens":1,"messages":[{"role":"user","content":"hi"}],"context_management":{"edits":[{"type":"clear_tool_uses_20250919"}]},"mcp_servers":[{"type":"url","name":"n","url":"https://example.invalid"}]}`)
	req, err := ParseRequest(body)
	if err != nil {
		t.Fatal(err)
	}
	if req.Origin == nil || !bytes.Contains(req.Origin.Raw, []byte("mcp_servers")) {
		t.Fatalf("origin = %s, want mcp_servers left unmodelled", req.Origin.Raw)
	}
	if bytes.Contains(req.Origin.Raw, []byte("context_management")) {
		t.Fatalf("origin = %s, want context_management modelled", req.Origin.Raw)
	}
}

func TestClearToolUsesKeepsTheNewestAndReportsTheEdit(t *testing.T) {
	const kept = "kept-result-text"
	body := history(clearEdit(0, 1, 0, false, nil), "old-result-one is long enough that replacing it frees input tokens", "old-result-two is long enough that replacing it frees input tokens", kept)
	original := append([]byte(nil), body...)
	req, err := ParseRequest(body)
	if err != nil {
		t.Fatal(err)
	}
	req.Options.ThinkingSuffix = "high"
	req.DropPolicy = llm.DropReject
	req.Caller = "caller"
	req.Native.Headers = map[string]string{"anthropic-beta": "context-management-2025-06-27"}

	got, edits := ApplyContextEditing(req)
	if bytes.Equal(req.Native.Body, got.Native.Body) || !bytes.Equal(req.Native.Body, original) {
		t.Fatal("clearing did not replace the body, or it rewrote the caller's body")
	}
	if got.Native == req.Native || !got.Native.IsParsed() {
		t.Fatal("cleared request does not carry its own parsed body")
	}
	if got.Options.ThinkingSuffix != "high" || got.DropPolicy != llm.DropReject || got.Caller != "caller" || got.Native.Headers["anthropic-beta"] != "context-management-2025-06-27" {
		t.Fatalf("cleared request dropped caller state: %+v headers %v", got.Options, got.Native.Headers)
	}
	text := string(got.Native.Body)
	for _, old := range []string{"old-result-one", "old-result-two", "context_management"} {
		if strings.Contains(text, old) {
			t.Errorf("cleared body still has %q", old)
		}
	}
	if !strings.Contains(text, kept) || strings.Count(text, clearedToolResultText) != 2 {
		t.Fatalf("body = %s, want the newest result and two placeholders", text)
	}
	gotEdits := appliedOf(t, edits)
	if len(gotEdits) != 1 || gotEdits[0].Type != clearToolUsesType || gotEdits[0].ClearedToolUses != 2 || gotEdits[0].ClearedInputTokens <= 0 {
		t.Fatalf("applied = %+v, want one clear_tool_uses edit that freed tokens", edits)
	}
}

func TestClearToolUsesDefaultsDoNotFireOnAShortPrompt(t *testing.T) {
	body := history(fmt.Sprintf(`{"type":%q}`, clearToolUsesType), "one", "two", "three", "four")
	req, err := ParseRequest(body)
	if err != nil {
		t.Fatal(err)
	}
	got, edits := ApplyContextEditing(req)
	if got.Native != req.Native || len(edits) != 0 {
		t.Fatalf("the default trigger cleared a short prompt or reported it: %s", edits)
	}
}

func TestClearToolUsesDefaultKeepIsThree(t *testing.T) {
	body := history(clearEdit(0, -1, 0, false, nil), "a-old", "b-keep", "c-keep", "d-keep")
	got, _ := ApplyContextEditing(mustRequest(t, body))
	text := string(got.Native.Body)
	if strings.Contains(text, "a-old") || strings.Count(text, clearedToolResultText) != 1 {
		t.Fatalf("body = %s, want only the oldest of four results cleared", text)
	}
	for _, kept := range []string{"b-keep", "c-keep", "d-keep"} {
		if !strings.Contains(text, kept) {
			t.Errorf("body lost %q", kept)
		}
	}
}

func TestClearToolUsesSkipsExcludedRunningAndASmallClear(t *testing.T) {
	body := []byte(fmt.Sprintf(`{"model":"m","max_tokens":8,"context_management":{"edits":[%s]},"messages":[
		{"role":"user","content":"go"},
		{"role":"assistant","content":[{"type":"tool_use","id":"old","name":"read","input":{"q":"old"}}]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"old","content":"OLD-RESULT-TEXT"}]},
		{"role":"assistant","content":[{"type":"tool_use","id":"save","name":"memory","input":{"q":"save"}}]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"save","content":"SAVED-RESULT"}]},
		{"role":"assistant","content":[{"type":"tool_use","id":"run","name":"wait","input":{"q":"run"}}]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"run","content":"RUNNING-RESULT","status":"running"}]},
		{"role":"assistant","content":[{"type":"tool_use","id":"new","name":"read","input":{"q":"new"}}]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"new","content":"NEW-RESULT"}]}
	]}`, clearEdit(0, 1, 0, true, []string{"memory"})))
	text := string(mustApply(t, body).Native.Body)
	if strings.Contains(text, "OLD-RESULT-TEXT") || !strings.Contains(text, clearedToolResultText) {
		t.Fatalf("body = %s, want the old read result cleared", text)
	}
	for _, kept := range []string{"SAVED-RESULT", "RUNNING-RESULT", "NEW-RESULT", `"q":"save"`, `"q":"new"`, `"q":"run"`} {
		if !strings.Contains(text, kept) {
			t.Errorf("body lost %q", kept)
		}
	}
	if strings.Contains(text, `"q":"old"`) {
		t.Errorf("body = %s, want the cleared call's input emptied", text)
	}

	small := history(clearEdit(0, 0, 1000000, false, nil), "tiny")
	got, edits := ApplyContextEditing(mustRequest(t, small))
	if !bytes.Equal(got.Native.Body, small) || len(edits) != 0 {
		t.Fatalf("clear_at_least cleared or reported a result it could not free: %s", edits)
	}
}

func TestClearToolUsesTriggerCanCountToolUses(t *testing.T) {
	under := history(fmt.Sprintf(`{"type":%q,"trigger":{"type":"tool_uses","value":2},"keep":{"type":"tool_uses","value":0}}`, clearToolUsesType), "one", "two")
	if got, edits := ApplyContextEditing(mustRequest(t, under)); !bytes.Equal(got.Native.Body, under) || len(edits) != 0 {
		t.Fatal("a tool_uses trigger fired when the count did not exceed it")
	}
	over := history(fmt.Sprintf(`{"type":%q,"trigger":{"type":"tool_uses","value":1},"keep":{"type":"tool_uses","value":1}}`, clearToolUsesType), "old-use", "new-use")
	text := string(mustApply(t, over).Native.Body)
	if strings.Contains(text, "old-use") || !strings.Contains(text, "new-use") || strings.Count(text, clearedToolResultText) != 1 {
		t.Fatalf("body = %s, want the older of two uses cleared", text)
	}
}

func TestClearToolInputsCanNameOneTool(t *testing.T) {
	edit := fmt.Sprintf(`{"type":%q,"trigger":{"type":"input_tokens","value":0},"keep":{"type":"tool_uses","value":0},"clear_tool_inputs":["read"]}`, clearToolUsesType)
	text := string(mustApply(t, history(edit, "gone")).Native.Body)
	if strings.Contains(text, `"q":"t0"`) || !strings.Contains(text, clearedToolResultText) {
		t.Fatalf("body = %s, want the named tool's input cleared with its result", text)
	}
}

func TestAnthropicWireReplyCarriesTheEditsThatRan(t *testing.T) {
	body := history(clearEdit(0, 1, 0, false, nil), "old-result-one is long enough that replacing it frees input tokens", "kept-result-text")
	req := mustRequest(t, body)
	_, edits := ApplyContextEditing(req)
	if len(edits) == 0 {
		t.Fatal("the clear did not run")
	}
	start := []byte(fmt.Sprintf(`{"message":{"content":[],"id":%q,"model":"k","role":"assistant","stop_reason":null,"stop_sequence":null,"type":"message","usage":{"input_tokens":1,"output_tokens":0}},"type":"message_start"}`, "msg_1"))
	delta := []byte(fmt.Sprintf(`{"delta":{"stop_reason":%q,"stop_sequence":null},"type":"message_delta","usage":{"output_tokens":1}}`, "end_turn"))
	message := []byte(fmt.Sprintf(`{"content":[{"text":"ok","type":"text"}],"id":%q,"model":"k","role":"assistant","stop_reason":"end_turn","stop_sequence":null,"type":"message","usage":{"input_tokens":1,"output_tokens":1}}`, "msg_1"))
	events := []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "msg_1", Model: "k", Format: format, ContextEdits: edits}, Raw: start},
		{Type: llm.EventNative, Raw: delta},
		{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}, Raw: message},
	}
	var stream bytes.Buffer
	w := NewStreamWriter(&stream)
	a := NewAggregator()
	for _, ev := range events {
		if err := w.Write(ev); err != nil {
			t.Fatal(err)
		}
		a.Add(ev)
	}
	out, err := a.Response()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stream.String(), `"cleared_tool_uses":1`) && !strings.Contains(stream.String(), `"cleared_tool_uses": 1`) {
		t.Fatalf("stream = %s, want applied_edits on the Anthropic-wire message_delta", stream.String())
	}
	if !bytes.Contains(out, []byte(`"cleared_tool_uses":1`)) && !bytes.Contains(out, []byte(`"cleared_tool_uses": 1`)) {
		t.Fatalf("message = %s, want applied_edits on the Anthropic-wire message", out)
	}
}

func TestDroppedBodyIsNotReportedAsCleared(t *testing.T) {
	body := history(clearEdit(0, 0, 0, false, nil), "old-result-one is long enough that replacing it frees input tokens")
	req := mustRequest(t, body)
	stripped := req
	stripped.Native = nil
	sent, edits := ApplyContextEditing(stripped)
	if sent.Native != nil || len(edits) != 0 {
		t.Fatalf("a dropped body was cleared or reported: native %v edits %s", sent.Native, edits)
	}
	var buf bytes.Buffer
	w := NewStreamWriter(&buf)
	a := NewAggregator()
	events := []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "chatcmpl-1", Model: "gpt", Format: llm.FormatOpenAIChat}},
		{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
		{Type: llm.EventTextDelta, Index: 0, Delta: "ok"},
		{Type: llm.EventItemEnd, Index: 0},
		{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
	}
	for _, ev := range events {
		if err := w.Write(ev); err != nil {
			t.Fatal(err)
		}
		a.Add(ev)
	}
	out, err := a.Response()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "context_management") || bytes.Contains(out, []byte("context_management")) {
		t.Fatalf("a clear that never ran was reported\n%s\n%s", buf.String(), out)
	}
}

func TestUnfiredEditIsOmitted(t *testing.T) {
	body := history(fmt.Sprintf(`{"type":%q}`, clearToolUsesType), "one", "two", "three")
	if _, edits := ApplyContextEditing(mustRequest(t, body)); len(edits) != 0 {
		t.Fatalf("an edit that did not fire was listed: %s", edits)
	}
}

func TestTranslatedReplyCarriesAppliedEdits(t *testing.T) {
	body := history(clearEdit(0, 1, 0, false, nil), "old-result", "new-result")
	_, edits := ApplyContextEditing(mustRequest(t, body))
	events := []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "chatcmpl-1", Model: "gpt", Format: llm.FormatOpenAIChat, ContextEdits: edits}},
		{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
		{Type: llm.EventTextDelta, Index: 0, Delta: "ok"},
		{Type: llm.EventItemEnd, Index: 0},
		{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
	}
	var stream bytes.Buffer
	w := NewStreamWriter(&stream)
	a := NewAggregator()
	for _, ev := range events {
		if err := w.Write(ev); err != nil {
			t.Fatal(err)
		}
		a.Add(ev)
	}
	out, err := a.Response()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"stream", "message"} {
		text := stream.String()
		if name == "message" {
			text = string(out)
		}
		edits := appliedIn(t, text)
		if len(edits) != 1 || edits[0].ClearedToolUses != 1 || edits[0].Type != clearToolUsesType {
			t.Errorf("%s applied = %+v\n%s", name, edits, text)
		}
	}

	var claude bytes.Buffer
	cw := NewStreamWriter(&claude)
	ca := NewAggregator()
	events[0].Response.Format = format
	events[0].Response.ContextEdits = nil
	for _, ev := range events {
		if err := cw.Write(ev); err != nil {
			t.Fatal(err)
		}
		ca.Add(ev)
	}
	cout, err := ca.Response()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(claude.String(), "context_management") || bytes.Contains(cout, []byte("context_management")) {
		t.Fatalf("an Anthropic-format reply gained core edits:\n%s\n%s", claude.String(), cout)
	}
}

func history(edits string, results ...string) []byte {
	msgs := []string{fmt.Sprintf(`{"role":%q,"content":%q}`, "user", "go")}
	for i, result := range results {
		id := fmt.Sprintf("t%d", i)
		msgs = append(msgs, fmt.Sprintf(`{"role":"assistant","content":[{"type":"tool_use","id":%q,"name":"read","input":{"q":%q}}]}`, id, id))
		msgs = append(msgs, fmt.Sprintf(`{"role":"user","content":[{"type":"tool_result","tool_use_id":%q,"content":%q}]}`, id, result))
	}
	edit := ""
	if edits != "" {
		edit = `,"context_management":{"edits":[` + edits + `]}`
	}
	return []byte(fmt.Sprintf(`{"model":"m","max_tokens":8%s,"messages":[%s]}`, edit, strings.Join(msgs, ",")))
}

func clearEdit(trigger, keep, atLeast int, clearInputs bool, exclude []string) string {
	keepJSON := ""
	if keep >= 0 {
		keepJSON = fmt.Sprintf(`,"keep":{"type":"tool_uses","value":%d}`, keep)
	}
	atLeastJSON := ""
	if atLeast > 0 {
		atLeastJSON = fmt.Sprintf(`,"clear_at_least":{"type":"input_tokens","value":%d}`, atLeast)
	}
	inputs := ""
	if clearInputs {
		inputs = `,"clear_tool_inputs":true`
	}
	excluded := ""
	if len(exclude) > 0 {
		names, _ := json.Marshal(exclude)
		excluded = `,"exclude_tools":` + string(names)
	}
	return fmt.Sprintf(`{"type":%q,"trigger":{"type":"input_tokens","value":%d}%s%s%s%s}`, clearToolUsesType, trigger, keepJSON, atLeastJSON, inputs, excluded)
}

func mustApply(t *testing.T, body []byte) llm.Request {
	t.Helper()
	got, edits := ApplyContextEditing(mustRequest(t, body))
	if len(edits) == 0 || got.Native == nil {
		t.Fatalf("the edit did not run: %s", edits)
	}
	return got
}

func mustRequest(t *testing.T, body []byte) llm.Request {
	t.Helper()
	req, err := ParseRequest(body)
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func appliedOf(t *testing.T, raw json.RawMessage) []appliedEdit {
	t.Helper()
	var wrap struct {
		Applied []appliedEdit `json:"applied_edits"`
	}
	if err := json.Unmarshal(raw, &wrap); err != nil {
		t.Fatalf("applied edits %s: %v", raw, err)
	}
	return wrap.Applied
}

func appliedIn(t *testing.T, text string) []appliedEdit {
	t.Helper()
	var wrap struct {
		ContextManagement struct {
			Applied []appliedEdit `json:"applied_edits"`
		} `json:"context_management"`
		Message struct {
			ContextManagement struct {
				Applied []appliedEdit `json:"applied_edits"`
			} `json:"context_management"`
		} `json:"message"`
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimPrefix(strings.TrimSpace(line), "data:")
		line = strings.TrimSpace(line)
		if !strings.Contains(line, "context_management") || !json.Valid([]byte(line)) {
			continue
		}
		if err := json.Unmarshal([]byte(line), &wrap); err != nil {
			t.Fatal(err)
		}
		if len(wrap.ContextManagement.Applied) > 0 {
			return wrap.ContextManagement.Applied
		}
		if len(wrap.Message.ContextManagement.Applied) > 0 {
			return wrap.Message.ContextManagement.Applied
		}
	}
	if json.Valid([]byte(text)) {
		if err := json.Unmarshal([]byte(text), &wrap); err != nil {
			t.Fatal(err)
		}
		return wrap.ContextManagement.Applied
	}
	t.Fatalf("no applied edits in %s", text)
	return nil
}
