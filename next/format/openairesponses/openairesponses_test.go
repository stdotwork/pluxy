package openairesponses

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/format/sse"
	"github.com/stdotwork/pluxy/next/llm"
)

func TestTranslationToChatReportsLosses(t *testing.T) {
	in := `{"model":"m","previous_response_id":"resp_1","store":true,"metadata":{"k":"v"},
	"text":{"format":{"type":"json_schema","name":"r","schema":{"type":"object"},"x_schema":true}},
	"tools":[{"type":"function","name":"f","parameters":{"type":"object"},"strict":true},{"type":"web_search"}],
	"input":[
	 {"type":"message","role":"user","content":[{"type":"input_text","text":"Read this."},{"type":"input_file","file_url":"https://example.com/a.pdf"}]},
	 {"type":"reasoning","id":"rs_1","summary":[{"type":"summary_text","text":"Use f."}],"encrypted_content":"opaque"},
	 {"type":"function_call","id":"fc_1","call_id":"call_1","name":"f","arguments":"{}","status":"completed"},
	 {"type":"function_call_output","call_id":"call_1","output":"ok"},
	 {"type":"item_reference","id":"msg_9"}
	]}`
	req, err := ParseRequest([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	body, losses, err := openaichat.EncodeRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range losses {
		got = append(got, l.Kind+" "+l.Path)
	}
	slices.Sort(got)
	want := []string{
		"approximated input[1]",
		"dropped input[0].content[1]",
		"dropped input[1].encrypted_content",
		"dropped input[4]",
		"dropped metadata",
		"dropped previous_response_id",
		"dropped store",
		"dropped text",
		"dropped tools[1]",
	}
	slices.Sort(want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("losses:\n got %q\nwant %q", got, want)
	}
	wantBody := `{"model":"m","messages":[
	 {"role":"user","content":[{"type":"text","text":"Read this."}]},
	 {"role":"assistant","reasoning_content":"Use f.","tool_calls":[{"id":"call_1","type":"function","function":{"name":"f","arguments":"{}"}}]},
	 {"role":"tool","content":"ok","tool_call_id":"call_1"}],
	 "stream":false,"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object"},"strict":true}}],
	 "response_format":{"type":"json_schema","json_schema":{"name":"r","schema":{"type":"object"}}}}`
	var g, w any
	_ = json.Unmarshal(body, &g)
	_ = json.Unmarshal([]byte(wantBody), &w)
	if !reflect.DeepEqual(g, w) {
		t.Errorf("body:\n got %s\nwant %s", body, wantBody)
	}
}

func TestInputAudioPart(t *testing.T) {
	in := `{"model":"m","input":[{"role":"user","content":[
		{"type":"input_text","text":"Transcribe this."},
		{"type":"input_audio","input_audio":{"data":"UklGRg==","format":"wav"}}]}]}`
	req, err := ParseRequest([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	if p := req.Items[0].Content[1]; p.Type != llm.PartFile || p.FileData != "data:audio/wav;base64,UklGRg==" {
		t.Errorf("input_audio became part %q with data %q, want a file part holding inline audio", p.Type, p.FileData)
	}

	body, losses, err := EncodeRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	if len(losses) != 0 {
		t.Errorf("same-format encode reported losses: %+v", losses)
	}
	var back struct {
		Input []struct {
			Content []json.RawMessage `json:"content"`
		} `json:"input"`
	}
	if err := json.Unmarshal(body, &back); err != nil {
		t.Fatal(err)
	}
	if len(back.Input) != 1 || len(back.Input[0].Content) != 2 {
		t.Fatalf("Responses body = %s, want the text and the audio part", body)
	}
	if got, want := string(back.Input[0].Content[1]), `{"input_audio":{"data":"UklGRg==","format":"wav"},"type":"input_audio"}`; got != want {
		t.Errorf("Responses part\n got %s\nwant %s", got, want)
	}

	chat, chatLosses, err := openaichat.EncodeRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	if len(chatLosses) != 0 {
		t.Errorf("Chat encode reported losses: %+v", chatLosses)
	}
	var chatBody struct {
		Messages []struct {
			Content []json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(chat, &chatBody); err != nil {
		t.Fatal(err)
	}
	if len(chatBody.Messages) != 1 || len(chatBody.Messages[0].Content) != 2 {
		t.Fatalf("Chat body = %s, want the text and the audio part", chat)
	}
	samePart(t, "Chat part", chatBody.Messages[0].Content[1], `{"type":"input_audio","input_audio":{"data":"UklGRg==","format":"wav"}}`)

	for name, in := range map[string]string{
		"flat input_audio": `{"type":"input_audio","data":"UklGRg==","format":"wav"}`,
		"input_file":       `{"type":"input_file","file_data":"data:audio/wav;base64,UklGRg==","filename":"a.wav"}`,
	} {
		req, err := ParseRequest([]byte(`{"model":"m","input":[{"role":"user","content":[` + in + `]}]}`))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if p := req.Items[0].Content[0]; p.Type != llm.PartFile || p.FileData != "data:audio/wav;base64,UklGRg==" {
			t.Errorf("%s became part %q with data %q, want the audio file part", name, p.Type, p.FileData)
			continue
		}
		body, _, err := EncodeRequest(req)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var out struct {
			Input []struct {
				Content []json.RawMessage `json:"content"`
			} `json:"input"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(out.Input) != 1 || len(out.Input[0].Content) != 1 {
			t.Fatalf("%s: body %s", name, body)
		}
		samePart(t, name, out.Input[0].Content[0], `{"type":"input_audio","input_audio":{"data":"UklGRg==","format":"wav"}}`)
	}
}

func samePart(t *testing.T, what string, got []byte, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("%s: %v: %s", what, err, got)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("%s: bad want: %v", what, err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("%s:\n got %s\nwant %s", what, got, want)
	}
}

func TestStreamDecoderKeepsUpstreamEvents(t *testing.T) {
	stream := []string{
		`{"type":"response.created","sequence_number":0,"response":{"id":"resp_1","object":"response","created_at":7,"status":"in_progress","model":"up","output":[]}}`,
		`{"type":"response.in_progress","sequence_number":1,"response":{"id":"resp_1","status":"in_progress"}}`,
		`{"type":"response.output_item.added","sequence_number":2,"output_index":0,"item":{"id":"ws_1","type":"web_search_call","status":"in_progress"}}`,
		`{"type":"response.output_item.done","sequence_number":3,"output_index":0,"item":{"id":"ws_1","type":"web_search_call","status":"completed"}}`,
		`{"type":"response.output_item.added","sequence_number":4,"output_index":1,"item":{"id":"fc_1","type":"function_call","call_id":"call_1","name":"f","arguments":""}}`,
		`{"type":"response.function_call_arguments.delta","sequence_number":5,"output_index":1,"item_id":"fc_1","delta":"{}"}`,
		`{"type":"response.function_call_arguments.done","sequence_number":6,"output_index":1,"item_id":"fc_1","arguments":"{}"}`,
		`{"type":"response.output_item.done","sequence_number":7,"output_index":1,"item":{"id":"fc_1","type":"function_call","call_id":"call_1","name":"f","arguments":"{}"}}`,
		`{"type":"response.completed","sequence_number":8,"response":{"id":"resp_1","status":"completed","output":[{"type":"web_search_call"},{"type":"function_call","call_id":"call_1","name":"f","arguments":"{}"}],"usage":{"input_tokens":3,"output_tokens":2,"input_tokens_details":{"cached_tokens":1},"output_tokens_details":{"reasoning_tokens":0}}}}`,
	}
	wantTypes := []string{llm.EventResponseStart, llm.EventNative, llm.EventNative, llm.EventNative, llm.EventItemStart,
		llm.EventToolInputDelta, llm.EventNative, llm.EventItemEnd, llm.EventFinish}
	dec := NewStreamDecoder()
	var seq llm.Sequence
	var last llm.Event
	for i, data := range stream {
		evs, err := dec.Decode([]byte(data))
		if err != nil {
			t.Fatalf("event %d: %v", i, err)
		}
		if len(evs) != 1 {
			t.Fatalf("event %d gave %d model events, want 1", i, len(evs))
		}
		ev := evs[0]
		if ev.Type != wantTypes[i] {
			t.Errorf("event %d: type %q, want %q", i, ev.Type, wantTypes[i])
		}
		if string(ev.Raw) != data {
			t.Errorf("event %d: raw %s, want the upstream event", i, ev.Raw)
		}
		if err := seq.Check(ev); err != nil {
			t.Fatalf("event %d: %v", i, err)
		}
		last = ev
	}
	if last.Finish.Reason != llm.FinishToolCalls {
		t.Errorf("finish reason %q, want tool_calls", last.Finish.Reason)
	}
	if u := last.Usage; u == nil || *u.InputTokens != 3 || *u.OutputTokens != 2 || *u.CachedInputTokens != 1 {
		t.Errorf("usage %+v", last.Usage)
	}
}

func TestStreamDecoderFailures(t *testing.T) {
	dec := NewStreamDecoder()
	if _, err := dec.Decode([]byte(`{"type":"response.created","sequence_number":0,"response":{"id":"r"}}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := dec.Close(); err == nil {
		t.Error("Close before a terminal event: no error")
	}

	dec = NewStreamDecoder()
	if _, err := dec.Decode([]byte(`{"type":"response.created","sequence_number":0,"response":{"id":"r"}}`)); err != nil {
		t.Fatal(err)
	}
	failed := `{"type":"response.failed","sequence_number":1,"response":{"id":"r","status":"failed","error":{"code":"server_error","message":"boom"}}}`
	_, err := dec.Decode([]byte(failed))
	e, ok := err.(*llm.Error)
	if !ok || e.Message != "boom" || e.ProviderCode != "server_error" || string(e.Raw) != failed {
		t.Errorf("response.failed gave %v", err)
	}

	dec = NewStreamDecoder()
	_, err = dec.Decode([]byte(`{"type":"response.failed","response":{"id":"r","status":"failed","usage":{"input_tokens":9,"output_tokens":2},"error":{"code":"server_error","message":"boom"}}}`))
	if e, ok := err.(*llm.Error); !ok || e.Usage == nil || e.Usage.InputTokens == nil || *e.Usage.InputTokens != 9 || e.Usage.OutputTokens == nil || *e.Usage.OutputTokens != 2 {
		t.Errorf("response.failed with usage gave %#v, want an error carrying 9 input and 2 output tokens", err)
	}
}

func TestStreamWriterRebuildsEvents(t *testing.T) {
	req, err := ParseRequest([]byte(`{"model":"m","input":"hi","stream":true}`))
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	w := NewStreamWriter(&out, req)
	start := llm.ItemStart{Kind: llm.ItemMessage}
	for _, ev := range []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "c1", Created: 5, Format: llm.FormatOpenAIChat, Raw: json.RawMessage(`{"system_fingerprint":"fp"}`)}},
		{Type: llm.EventItemStart, Index: 0, Item: &start},
		{Type: llm.EventTextDelta, Index: 0, Delta: "Hel"},
		{Type: llm.EventItemEnd, Index: 0},
		{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishLength}},
	} {
		if err := w.Write(ev); err != nil {
			t.Fatal(err)
		}
	}
	var types []string
	for _, line := range strings.Split(out.String(), "\n") {
		if typ, ok := strings.CutPrefix(line, "event: "); ok {
			types = append(types, typ)
		}
	}
	want := []string{"response.created", "response.in_progress", "response.output_item.added", "response.content_part.added",
		"response.output_text.delta", "response.output_text.done", "response.content_part.done", "response.output_item.done",
		"response.incomplete"}
	if !reflect.DeepEqual(types, want) {
		t.Errorf("events:\n got %q\nwant %q", types, want)
	}
	if !strings.Contains(out.String(), `"incomplete_details":{"reason":"max_output_tokens"}`) {
		t.Errorf("no incomplete_details in %s", out.String())
	}
	if l := w.Losses(); len(l) != 1 || l[0].Path != "response.system_fingerprint" {
		t.Errorf("losses %+v, want system_fingerprint dropped", l)
	}
}

func TestStreamWriterErrorEvent(t *testing.T) {
	req, _ := ParseRequest([]byte(`{"model":"m","input":"hi","stream":true}`))
	var out strings.Builder
	w := NewStreamWriter(&out, req)
	for _, ev := range []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "c1", Format: llm.FormatOpenAIChat}},
		{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUpstream, Message: "boom", ProviderCode: "server_error"}},
	} {
		if err := w.Write(ev); err != nil {
			t.Fatal(err)
		}
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	data, _ := strings.CutPrefix(lines[len(lines)-1], "data: ")
	var e struct {
		Type    string  `json:"type"`
		Code    string  `json:"code"`
		Message string  `json:"message"`
		Param   *string `json:"param"`
	}
	if err := json.Unmarshal([]byte(data), &e); err != nil {
		t.Fatal(err)
	}
	if e.Type != "error" || e.Message != "boom" || e.Code != "server_error" || !strings.Contains(data, `"param":null`) {
		t.Errorf("error event %s", data)
	}
}

func TestNativeStreamPassesThrough(t *testing.T) {
	for name, stream := range map[string][]string{
		"no response.created": {
			`{"type":"response.in_progress","sequence_number":0,"response":{"id":"r","status":"in_progress","output":[]}}`,
			`{"type":"response.output_item.added","sequence_number":1,"output_index":0,"item":{"id":"ws_1","type":"web_search_call","status":"in_progress"}}`,
			`{"type":"response.output_item.done","sequence_number":2,"output_index":0,"item":{"id":"ws_1","type":"web_search_call","status":"completed"}}`,
			`{"type":"response.completed","sequence_number":3,"response":{"id":"r","status":"completed","output":[{"id":"ws_1","type":"web_search_call","status":"completed"}]}}`,
		},
		"only response.completed": {
			`{"type":"response.completed","sequence_number":0,"response":{"id":"r","status":"completed","output":[{"id":"m","type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}]}}`,
		},
		"only response.failed": {
			`{"type":"response.failed","sequence_number":0,"response":{"id":"r","status":"failed","error":{"code":"server_error","message":"boom"}}}`,
		},
	} {
		t.Run(name, func(t *testing.T) { checkPassthrough(t, stream) })
	}
}

func checkPassthrough(t *testing.T, stream []string) {
	req, _ := ParseRequest([]byte(`{"model":"m","input":"hi","stream":true}`))
	var out strings.Builder
	w := NewStreamWriter(&out, req)
	dec := NewStreamDecoder()
	var seq llm.Sequence
	for _, data := range stream {
		evs, err := dec.Decode([]byte(data))
		if e, ok := err.(*llm.Error); ok {
			evs, err = append(evs, llm.Event{Type: llm.EventError, Error: e}), nil
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range evs {
			if err := seq.Check(ev); err != nil {
				t.Fatal(err)
			}
			if err := w.Write(ev); err != nil {
				t.Fatal(err)
			}
		}
	}
	var want strings.Builder
	for _, data := range stream {
		var e struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal([]byte(data), &e)
		want.WriteString("event: " + e.Type + "\ndata: " + data + "\n\n")
	}
	if out.String() != want.String() {
		t.Errorf("client got:\n%s\nwant:\n%s", out.String(), want.String())
	}
}

func TestUpstreamFrameBeforeResponseCreatedKeepsUpstreamResponse(t *testing.T) {
	stream := []string{
		`{"type":"codex.rate_limits","plan_type":"plus"}`,
		`{"type":"response.created","sequence_number":0,"response":{"id":"resp_1","object":"response","created_at":7,"status":"in_progress","model":"up","output":[]}}`,
		`{"type":"response.output_item.added","sequence_number":1,"output_index":0,"item":{"id":"msg_1","type":"message","role":"assistant","content":[]}}`,
		`{"type":"response.output_text.delta","sequence_number":2,"output_index":0,"item_id":"msg_1","content_index":0,"delta":"Hi"}`,
		`{"type":"response.output_item.done","sequence_number":3,"output_index":0,"item":{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"Hi"}]}}`,
		`{"type":"response.completed","sequence_number":4,"response":{"id":"resp_1","object":"response","status":"completed","model":"up","output":[{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"Hi"}]}]}}`,
	}
	dec := NewStreamDecoder()
	var events []llm.Event
	for i, data := range stream {
		evs, err := dec.Decode([]byte(data))
		if err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
		events = append(events, evs...)
	}
	var start *llm.Event
	for i := range events {
		if events[i].Type == llm.EventResponseStart {
			start = &events[i]
			break
		}
	}
	if start == nil || start.Response == nil || start.Response.ID != "resp_1" {
		t.Fatalf("response start %+v, want the upstream response resp_1", start)
	}
	if got := upstreamEvent(start.Raw); got != "response.created" {
		t.Fatalf("response start raw %s, want the response.created frame", start.Raw)
	}
	want := strings.Join([]string{stream[1], stream[0], stream[2], stream[3], stream[4], stream[5]}, "\n")
	if got := strings.Join(messageFrames(t, stream), "\n"); got != want {
		t.Errorf("client got:\n%s\nwant:\n%s", got, want)
	}
}

func TestCodexRateLimitsReachMessageClientsOnly(t *testing.T) {
	stream := []string{
		`{"type":"response.created","sequence_number":0,"response":{"id":"resp_1","object":"response","created_at":7,"status":"in_progress","model":"up","output":[]}}`,
		`{"type":"codex.rate_limits","plan_type":"plus","rate_limits":{"primary":{"used_percent":12}}}`,
		`{"type":"response.completed","sequence_number":1,"response":{"id":"resp_1","object":"response","status":"completed","model":"up","output":[]}}`,
	}
	if got := strings.Join(messageFrames(t, stream), "\n"); got != strings.Join(stream, "\n") {
		t.Errorf("message client got:\n%s\nwant:\n%s", got, strings.Join(stream, "\n"))
	}
	if out := strings.Join(writeNative(t, stream), "\n"); strings.Contains(out, "codex.rate_limits") {
		t.Errorf("SSE client got a codex.rate_limits frame:\n%s", out)
	}
}

func TestMetadataBeforeResponseCreatedKeepsUpstreamResponse(t *testing.T) {
	stream := []string{
		`{"type":"response.metadata","headers":{"x-codex-turn-state":"ts"}}`,
		`{"type":"response.created","sequence_number":0,"response":{"id":"resp_1","object":"response","created_at":7,"status":"in_progress","model":"up","output":[]}}`,
		`{"type":"response.completed","sequence_number":1,"response":{"id":"resp_1","object":"response","status":"completed","model":"up","output":[]}}`,
	}
	dec := NewStreamDecoder()
	var events []llm.Event
	for i, data := range stream {
		evs, err := dec.Decode([]byte(data))
		if err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
		events = append(events, evs...)
	}
	if len(events) == 0 || events[0].Type != llm.EventResponseStart || events[0].Response.ID != "resp_1" {
		t.Fatalf("events %+v, want the upstream response resp_1 to start first", events)
	}
	if got := upstreamEvent(events[0].Raw); got != "response.created" {
		t.Fatalf("response start raw %s, want the response.created frame", events[0].Raw)
	}
	want := strings.Join([]string{stream[1], stream[0], stream[2]}, "\n")
	if got := strings.Join(messageFrames(t, stream), "\n"); got != want {
		t.Errorf("client got:\n%s\nwant:\n%s", got, want)
	}
}

func TestFramesHeldBeforeResponseCreatedAreBounded(t *testing.T) {
	dec := NewStreamDecoder()
	for i := range maxHeldFrames {
		evs, err := dec.Decode([]byte(`{"type":"codex.rate_limits","plan_type":"plus"}`))
		if err != nil || len(evs) != 0 {
			t.Fatalf("frame %d: %v %v, want it held", i, evs, err)
		}
	}
	evs, err := dec.Decode([]byte(`{"type":"codex.rate_limits","plan_type":"plus"}`))
	if err != nil || len(evs) == 0 || evs[0].Type != llm.EventResponseStart || len(evs) != maxHeldFrames+1 {
		t.Fatalf("frame past the limit gave %d events (%v), want the response started with the held frames", len(evs), err)
	}
}

func messageFrames(t *testing.T, stream []string) []string {
	t.Helper()
	req, _ := ParseRequest([]byte(`{"model":"m","input":"hi","stream":true}`))
	dec := NewStreamDecoder()
	var frames []string
	w := NewMessageWriter(func(typ string, data []byte) error {
		frames = append(frames, string(data))
		return nil
	}, req)
	for _, data := range stream {
		evs, err := dec.Decode([]byte(data))
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range evs {
			if err := w.Write(ev); err != nil {
				t.Fatal(err)
			}
		}
	}
	return frames
}

func TestOpaqueOutput(t *testing.T) {
	item := `{"type":"response.output_item.done","output_index":2,"item":{"type":"reasoning","encrypted_content":"gAAA","summary":[]}}`
	if got := OpaqueOutput(json.RawMessage(item)); !reflect.DeepEqual(got, []string{"output[2].encrypted_content"}) {
		t.Errorf("item event: %q", got)
	}
	resp := `{"object":"response","output":[{"type":"reasoning","encrypted_content":""},
	 {"type":"message","content":[{"type":"output_text","text":"x","annotations":[{"type":"url_citation"}]},{"type":"output_text","annotations":[]}]}]}`
	if got := OpaqueOutput(json.RawMessage(resp)); !reflect.DeepEqual(got, []string{"output[1].content[0].annotations"}) {
		t.Errorf("response: %q", got)
	}
}

func TestOpaqueOutputPhase(t *testing.T) {
	item := `{"type":"response.output_item.done","output_index":1,"item":{"type":"message","role":"assistant","phase":"commentary","content":[{"type":"output_text","text":"Looking."}]}}`
	if got := OpaqueOutput(json.RawMessage(item)); !reflect.DeepEqual(got, []string{"output[1].phase"}) {
		t.Errorf("item event: %q", got)
	}
	resp := `{"object":"response","output":[{"type":"message","content":[]},{"type":"message","phase":"final_answer","content":[]}]}`
	if got := OpaqueOutput(json.RawMessage(resp)); !reflect.DeepEqual(got, []string{"output[1].phase"}) {
		t.Errorf("response: %q", got)
	}
}

func TestPhaseSurvivesEncoding(t *testing.T) {
	reply := `{"id":"r1","object":"response","model":"m","status":"completed","output":[{"type":"message","role":"assistant","phase":"commentary","content":[{"type":"output_text","text":"Looking."}]}]}`
	evs, err := DecodeResponse([]byte(reply))
	if err != nil {
		t.Fatal(err)
	}
	var finishRaw json.RawMessage
	for _, ev := range evs {
		if ev.Type == llm.EventFinish {
			finishRaw = ev.Raw
		}
	}
	if got := OpaqueOutput(finishRaw); !reflect.DeepEqual(got, []string{"output[0].phase"}) {
		t.Errorf("OpaqueOutput(decoded reply) = %q, want [output[0].phase]", got)
	}

	req, err := ParseRequest([]byte(`{"model":"m","input":[{"role":"user","content":"go"},{"type":"message","role":"assistant","phase":"commentary","content":[{"type":"output_text","text":"Looking."}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Native = nil
	body, losses, err := EncodeRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Input []map[string]any `json:"input"`
	}
	if err := json.Unmarshal(body, &out); err != nil || len(out.Input) != 2 || out.Input[1]["phase"] != "commentary" || len(losses) != 0 {
		t.Errorf("input %v, losses %v", out.Input, losses)
	}
}

func TestAggregatorSizeCountsOpaque(t *testing.T) {
	req, err := ParseRequest([]byte(`{"model":"m","input":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	a := NewAggregator(req)
	a.Add(llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r", Format: llm.FormatAnthropicMessages}})
	a.Add(llm.Event{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemReasoning}})
	before := a.Size()
	a.Add(llm.Event{Type: llm.EventItemEnd, Index: 0, Opaque: &llm.Opaque{Format: llm.FormatAnthropicMessages, Data: strings.Repeat("E", 1<<20)}})
	if got := a.Size() - before; got < 1<<20 {
		t.Errorf("size grew by %d for 1 MiB of opaque data", got)
	}
}

func TestAggregatorSizeCountsSearchInput(t *testing.T) {
	req, err := ParseRequest([]byte(`{"model":"m","input":"hi","tools":[{"type":"web_search"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	a := NewAggregator(req)
	a.Add(llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r", Format: llm.FormatAnthropicMessages}})
	native := func(s string) { a.Add(llm.Event{Type: llm.EventNative, Raw: json.RawMessage(s)}) }
	native(`{"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"srvtoolu_1","name":"web_search","input":{}}}`)
	before := a.Size()
	native(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"query\":\""}}`)
	chunk := strings.Repeat("q", 1<<17)
	for range 8 {
		native(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"` + chunk + `"}}`)
	}
	native(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"\"}"}}`)
	native(`{"type":"content_block_stop","index":0}`)
	if got := a.Size() - before; got < 1<<20 {
		t.Errorf("size grew by %d for a 1 MiB search query", got)
	}
}

func TestStreamWriterBoundsLosses(t *testing.T) {
	raw := map[string]int{}
	for i := range 150 {
		raw[fmt.Sprintf("k%03d", i)] = i
	}
	rb, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	w := NewStreamWriter(&out, llm.Request{})
	if err := w.Write(llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r1", Model: "m", Format: llm.FormatOpenAIChat, Raw: rb}}); err != nil {
		t.Fatal(err)
	}
	losses := w.Losses()
	if len(losses) != llm.MaxLosses+1 {
		t.Fatalf("got %d losses, want %d: %d listed and one saying more were left out", len(losses), llm.MaxLosses+1, llm.MaxLosses)
	}
	if losses[0].Path != "response.k000" {
		t.Errorf("first loss is at %q, want response.k000", losses[0].Path)
	}
	want := llm.Loss{Kind: llm.LossDropped, Path: "...", Detail: "more losses not listed"}
	if got := losses[len(losses)-1]; got != want {
		t.Errorf("last loss is %+v, want %+v", got, want)
	}
}

func TestDecodeResponseJoinsTextPartsInLinearBytes(t *testing.T) {
	const parts, size = 2000, 100
	const maxAlloc = 32 << 20
	part := func(i int) string { return fmt.Sprintf("%0*d", size, i) }
	var joined strings.Builder
	list := make([]string, parts)
	for i := range parts {
		joined.WriteString(part(i))
		list[i] = fmt.Sprintf(`{"type":"output_text","text":%q}`, part(i))
	}
	want := joined.String()
	summaries := strings.ReplaceAll(strings.Join(list, ","), "output_text", "summary_text")
	cases := map[string]struct{ item, delta string }{
		"message":   {`{"type":"message","role":"assistant","content":[` + strings.Join(list, ",") + `]}`, llm.EventTextDelta},
		"reasoning": {`{"type":"reasoning","summary":[` + summaries + `]}`, llm.EventReasoningDelta},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			body := []byte(`{"id":"r1","status":"completed","model":"m","output":[` + c.item + `]}`)
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			evs, err := DecodeResponse(body)
			runtime.ReadMemStats(&after)
			if err != nil {
				t.Fatal(err)
			}
			alloc := after.TotalAlloc - before.TotalAlloc
			t.Logf("allocated %d bytes for %d parts of %d bytes", alloc, parts, size)
			var got string
			for _, ev := range evs {
				if ev.Type == c.delta {
					got = ev.Delta
				}
			}
			if got != want {
				t.Errorf("delta is %d bytes, want the %d joined bytes", len(got), len(want))
			}
			if alloc > maxAlloc {
				t.Errorf("allocated %d bytes (over the %d limit) for %d parts of %d bytes; the joined text is %d bytes", alloc, maxAlloc, parts, size, len(want))
			}
		})
	}
}

func writeStream(t *testing.T, stream []string) string {
	t.Helper()
	req, _ := ParseRequest([]byte(`{"model":"m","input":"hi","stream":true}`))
	var out strings.Builder
	w := NewStreamWriter(&out, req)
	dec := NewStreamDecoder()
	for _, data := range stream {
		evs, err := dec.Decode([]byte(data))
		if e, ok := err.(*llm.Error); ok {
			evs, err = append(evs, llm.Event{Type: llm.EventError, Error: e}), nil
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range evs {
			if err := w.Write(ev); err != nil {
				t.Fatal(err)
			}
		}
	}
	return out.String()
}

func writeNative(t *testing.T, stream []string) []string {
	t.Helper()
	var datas []string
	for _, line := range strings.Split(writeStream(t, stream), "\n") {
		if d, ok := strings.CutPrefix(line, "data: "); ok {
			datas = append(datas, d)
		}
	}
	return datas
}

func TestNativeStreamRepairsEmptyOutput(t *testing.T) {
	done := []string{
		`{"type":"response.output_item.done","sequence_number":1,"output_index":1,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"f","arguments":"{}"}}`,
		`{"type":"response.output_item.done","sequence_number":2,"item":{"type":"message","id":"m_1","role":"assistant","content":[]}}`,
		`{"type":"response.output_item.done","sequence_number":3,"output_index":0,"item":{"type":"reasoning","id":"rs_1","summary":[]}}`,
		`{"type":"response.output_item.done","sequence_number":4,"output_index":2,"item":{"id":"no_type"}}`,
	}
	rebuilt := `[{"type":"reasoning","id":"rs_1","summary":[]},{"type":"function_call","id":"fc_1","call_id":"call_1","name":"f","arguments":"{}"},{"type":"message","id":"m_1","role":"assistant","content":[]}]`
	for _, c := range []struct{ name, last, want string }{
		{"empty", `{"type":"response.completed","sequence_number":5,"response":{"id":"r","status":"completed","output":[]}}`, rebuilt},
		{"null", `{"type":"response.completed","sequence_number":5,"response":{"id":"r","status":"completed","output":null}}`, rebuilt},
		{"absent", `{"type":"response.completed","sequence_number":5,"response":{"id":"r","status":"completed"}}`, rebuilt},
		{"present", `{"type":"response.completed","sequence_number":5,"response":{"id":"r","status":"completed","output":[{"type":"message","id":"m_2"}]}}`, `[{"type":"message","id":"m_2"}]`},
		{"incomplete", `{"type":"response.incomplete","sequence_number":5,"response":{"id":"r","status":"incomplete","output":[]}}`, rebuilt},
	} {
		t.Run(c.name, func(t *testing.T) {
			stream := append([]string{`{"type":"response.created","sequence_number":0,"response":{"id":"r","status":"in_progress","output":[]}}`}, done...)
			got := writeNative(t, append(stream, c.last))
			var ev struct {
				Response struct {
					Output json.RawMessage `json:"output"`
				} `json:"response"`
			}
			if err := json.Unmarshal([]byte(got[len(got)-1]), &ev); err != nil {
				t.Fatal(err)
			}
			if c.name == "absent" || c.want != rebuilt {
				for i, d := range append(stream[:0:0], stream...) {
					if got[i] != d {
						t.Errorf("event %d = %s, want %s", i, got[i], d)
					}
				}
			}
			var gotOut, wantOut any
			_ = json.Unmarshal(ev.Response.Output, &gotOut)
			_ = json.Unmarshal([]byte(c.want), &wantOut)
			if !reflect.DeepEqual(gotOut, wantOut) {
				t.Errorf("output = %s, want %s", ev.Response.Output, c.want)
			}
		})
	}
}

func TestUpstreamKeepaliveNeverReachesResponsesClient(t *testing.T) {
	events := []string{
		`{"type":"response.created","sequence_number":0,"response":{"id":"resp_1","object":"response","created_at":7,"status":"in_progress","model":"up","output":[]}}`,
		`{"type":"response.output_item.added","sequence_number":1,"output_index":0,"item":{"id":"msg_1","type":"message","role":"assistant","content":[]}}`,
		`{"type":"response.output_text.delta","sequence_number":2,"output_index":0,"item_id":"msg_1","content_index":0,"delta":"Hel"}`,
		`{"type":"response.output_text.delta","sequence_number":3,"output_index":0,"item_id":"msg_1","content_index":0,"delta":"lo"}`,
		`{"type":"response.output_item.done","sequence_number":4,"output_index":0,"item":{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"Hello"}]}}`,
		`{"type":"response.completed","sequence_number":6,"response":{"id":"resp_1","object":"response","status":"completed","model":"up","output":[{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"Hello"}]}]}}`,
	}
	const keepalive = `{"type":"keepalive","sequence_number":5}`
	upstream := func(at int, named bool) string {
		var b strings.Builder
		frame := func(name, data string) {
			if name != "" {
				b.WriteString("event: " + name + "\n")
			}
			b.WriteString("data: " + data + "\n\n")
		}
		for i := 0; i <= len(events); i++ {
			if i == at {
				name := ""
				if named {
					name = "keepalive"
				}
				frame(name, keepalive)
			}
			if i < len(events) {
				var e struct {
					Type string `json:"type"`
				}
				_ = json.Unmarshal([]byte(events[i]), &e)
				frame(e.Type, events[i])
			}
		}
		return b.String()
	}
	for _, c := range []struct {
		name  string
		at    int
		named bool
	}{
		{"named, between deltas", 3, true},
		{"data only, between deltas", 3, false},
		{"first frame, before response.created", 0, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := sse.NewReader(strings.NewReader(upstream(c.at, c.named)))
			var stream []string
			for {
				ev, err := r.Next()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				stream = append(stream, ev.Data)
			}
			if len(stream) != len(events)+1 {
				t.Fatalf("the upstream stream has %d frames, want %d: the keepalive frame did not come through the reader", len(stream), len(events)+1)
			}
			out := writeStream(t, stream)
			var types []string
			var text strings.Builder
			for _, line := range strings.Split(out, "\n") {
				if strings.Contains(line, "keepalive") {
					t.Errorf("client line carries keepalive: %s", line)
				}
				if typ, ok := strings.CutPrefix(line, "event: "); ok {
					types = append(types, typ)
				}
				if d, ok := strings.CutPrefix(line, "data: "); ok {
					var e struct {
						Type  string `json:"type"`
						Delta string `json:"delta"`
					}
					if json.Unmarshal([]byte(d), &e) == nil && e.Type == "response.output_text.delta" {
						text.WriteString(e.Delta)
					}
				}
			}
			if len(types) == 0 || types[0] != "response.created" || types[len(types)-1] != "response.completed" {
				t.Errorf("client events %q, want response.created first and response.completed last", types)
			}
			if got := text.String(); got != "Hello" {
				t.Errorf("client text %q, want %q", got, "Hello")
			}
		})
	}
}

func TestDecodeUsageCacheWrite(t *testing.T) {
	checkUsage := func(t *testing.T, u *llm.Usage) {
		t.Helper()
		if u == nil {
			t.Fatal("usage is nil")
		}
		if u.InputTokens == nil || *u.InputTokens != 12000 {
			t.Errorf("InputTokens = %v, want 12000", u.InputTokens)
		}
		if u.CachedInputTokens == nil || *u.CachedInputTokens != 4000 {
			t.Errorf("CachedInputTokens = %v, want 4000", u.CachedInputTokens)
		}
		if u.CacheWriteInputTokens == nil || *u.CacheWriteInputTokens != 7000 {
			t.Errorf("CacheWriteInputTokens = %v, want 7000", u.CacheWriteInputTokens)
		}
		if u.OutputTokens == nil || *u.OutputTokens != 50 {
			t.Errorf("OutputTokens = %v, want 50", u.OutputTokens)
		}
	}

	t.Run("non-stream response", func(t *testing.T) {
		body := `{
			"id": "resp_cw1",
			"object": "response",
			"created_at": 1700000000,
			"status": "completed",
			"model": "gpt-5",
			"output": [{"id": "msg_1", "type": "message", "role": "assistant", "content": [{"type": "output_text", "text": "ok"}]}],
			"usage": {
				"input_tokens": 12000,
				"input_tokens_details": {"cached_tokens": 4000, "cache_write_tokens": 7000},
				"output_tokens": 50,
				"output_tokens_details": {"reasoning_tokens": 0},
				"total_tokens": 12050
			}
		}`
		evs, err := DecodeResponse([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		var finish *llm.Event
		for i := range evs {
			if evs[i].Type == llm.EventFinish {
				finish = &evs[i]
			}
		}
		if finish == nil {
			t.Fatal("missing finish event")
		}
		checkUsage(t, finish.Usage)
	})

	t.Run("stream response.completed event", func(t *testing.T) {
		stream := []string{
			`{"type":"response.created","sequence_number":0,"response":{"id":"resp_cw2","object":"response","created_at":1700000000,"status":"in_progress","model":"gpt-5","output":[]}}`,
			`{"type":"response.output_item.added","sequence_number":1,"output_index":0,"item":{"id":"msg_1","type":"message","role":"assistant","content":[]}}`,
			`{"type":"response.output_text.delta","sequence_number":2,"output_index":0,"item_id":"msg_1","content_index":0,"delta":"ok"}`,
			`{"type":"response.output_item.done","sequence_number":3,"output_index":0,"item":{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}}`,
			`{"type":"response.completed","sequence_number":4,"response":{"id":"resp_cw2","status":"completed","output":[{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":12000,"input_tokens_details":{"cached_tokens":4000,"cache_write_tokens":7000},"output_tokens":50,"output_tokens_details":{"reasoning_tokens":0},"total_tokens":12050}}}`,
		}
		dec := NewStreamDecoder()
		var finish *llm.Event
		for _, frame := range stream {
			evs, err := dec.Decode([]byte(frame))
			if err != nil {
				t.Fatal(err)
			}
			for i := range evs {
				if evs[i].Type == llm.EventFinish {
					ev := evs[i]
					finish = &ev
				}
			}
		}
		if finish == nil {
			t.Fatal("missing finish event")
		}
		checkUsage(t, finish.Usage)
	})
}

func TestRenderUsageCacheWrite(t *testing.T) {
	req, err := ParseRequest([]byte(`{"model":"m","input":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	render := func(u *llm.Usage) string {
		a := NewAggregator(req)
		a.Add(llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r1", Model: "m", Format: llm.FormatAnthropicMessages}})
		a.Add(llm.Event{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}})
		a.Add(llm.Event{Type: llm.EventTextDelta, Index: 0, Delta: "ok"})
		a.Add(llm.Event{Type: llm.EventItemEnd, Index: 0})
		a.Add(llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}, Usage: u})
		b, err := a.Response()
		if err != nil {
			t.Fatal(err)
		}
		var out struct {
			Usage json.RawMessage `json:"usage"`
		}
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		return string(out.Usage)
	}

	got := render(&llm.Usage{
		InputTokens:           llm.Int64(12000),
		OutputTokens:          llm.Int64(50),
		CachedInputTokens:     llm.Int64(4000),
		CacheWriteInputTokens: llm.Int64(7000),
	})
	var g, w any
	_ = json.Unmarshal([]byte(got), &g)
	want := `{"input_tokens":12000,"input_tokens_details":{"cached_tokens":4000,"cache_write_tokens":7000},"output_tokens":50,"output_tokens_details":{"reasoning_tokens":0},"total_tokens":12050}`
	_ = json.Unmarshal([]byte(want), &w)
	if !reflect.DeepEqual(g, w) {
		t.Errorf("usage with cache write:\n got %s\nwant %s", got, want)
	}

	zero := render(&llm.Usage{
		InputTokens:           llm.Int64(10),
		OutputTokens:          llm.Int64(5),
		CachedInputTokens:     llm.Int64(0),
		CacheWriteInputTokens: llm.Int64(0),
	})
	var gz, wz any
	_ = json.Unmarshal([]byte(zero), &gz)
	wantZero := `{"input_tokens":10,"input_tokens_details":{"cached_tokens":0},"output_tokens":5,"output_tokens_details":{"reasoning_tokens":0},"total_tokens":15}`
	_ = json.Unmarshal([]byte(wantZero), &wz)
	if !reflect.DeepEqual(gz, wz) {
		t.Errorf("usage with zero cache write:\n got %s\nwant %s", zero, wantZero)
	}
}

func TestRenderUsageUnknownStaysAbsent(t *testing.T) {
	req, err := ParseRequest([]byte(`{"model":"m","input":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	render := func(u *llm.Usage) string {
		a := NewAggregator(req)
		a.Add(llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r1", Model: "m", Format: llm.FormatOpenAIChat}})
		a.Add(llm.Event{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}})
		a.Add(llm.Event{Type: llm.EventTextDelta, Index: 0, Delta: "ok"})
		a.Add(llm.Event{Type: llm.EventItemEnd, Index: 0})
		a.Add(llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}, Usage: u})
		b, err := a.Response()
		if err != nil {
			t.Fatal(err)
		}
		var out struct {
			Usage json.RawMessage `json:"usage"`
		}
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		return string(out.Usage)
	}
	same := func(t *testing.T, got, want string) {
		t.Helper()
		var g, w any
		if err := json.Unmarshal([]byte(got), &g); err != nil {
			t.Fatalf("got %s: %v", got, err)
		}
		if err := json.Unmarshal([]byte(want), &w); err != nil {
			t.Fatalf("want %s: %v", want, err)
		}
		if !reflect.DeepEqual(g, w) {
			t.Errorf("usage:\n got %s\nwant %s", got, want)
		}
	}

	same(t, render(&llm.Usage{OutputTokens: llm.Int64(5)}),
		`{"input_tokens":0,"output_tokens":5,"total_tokens":5,"input_tokens_details":{"cached_tokens":0},"output_tokens_details":{"reasoning_tokens":0}}`)
	same(t, render(&llm.Usage{InputTokens: llm.Int64(7)}),
		`{"input_tokens":7,"output_tokens":0,"total_tokens":7,"input_tokens_details":{"cached_tokens":0},"output_tokens_details":{"reasoning_tokens":0}}`)
	if got := render(&llm.Usage{}); got != "" {
		t.Errorf("usage = %s, want none", got)
	}
	same(t, render(&llm.Usage{InputTokens: llm.Int64(0), OutputTokens: llm.Int64(0)}),
		`{"input_tokens":0,"output_tokens":0,"total_tokens":0,"input_tokens_details":{"cached_tokens":0},"output_tokens_details":{"reasoning_tokens":0}}`)
}

func strayEvents() []llm.Event {
	return []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r1", Model: "m", Format: llm.FormatOpenAIChat}},
		{Type: llm.EventTextDelta, Index: 3, Delta: "stray"},
		{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
		{Type: llm.EventTextDelta, Index: 0, Delta: "ok"},
		{Type: llm.EventItemEnd, Index: 0},
		{Type: llm.EventItemEnd, Index: 5},
		{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
	}
}

func wantStrayLosses(t *testing.T, losses []llm.Loss) {
	t.Helper()
	paths := map[string]bool{}
	for _, l := range losses {
		paths[l.Path] = true
	}
	if len(losses) != 2 || !paths["output[3]"] || !paths["output[5]"] {
		t.Errorf("losses = %+v, want one each for the delta for item 3 and the end of item 5, neither of which started", losses)
	}
}

func TestAggregatorReportsEventsForItemsThatNeverStarted(t *testing.T) {
	req, err := ParseRequest([]byte(`{"model":"m","input":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	a := NewAggregator(req)
	for _, ev := range strayEvents() {
		a.Add(ev)
	}
	wantStrayLosses(t, a.Losses())
	body, err := a.Response()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"text":"ok"`) || strings.Contains(string(body), "stray") {
		t.Errorf("body = %s, want the started item's text only", body)
	}
	lossBytes := 0
	for _, l := range a.Losses() {
		lossBytes += len(l.Path) + len(l.Detail)
	}
	if a.Size() < lossBytes {
		t.Errorf("Size() = %d, want at least the %d bytes of the losses", a.Size(), lossBytes)
	}
}

func TestStreamWriterSkipsEventsForItemsThatNeverStarted(t *testing.T) {
	req, err := ParseRequest([]byte(`{"model":"m","input":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	w := NewStreamWriter(&out, req)
	for _, ev := range strayEvents() {
		if err := w.Write(ev); err != nil {
			t.Fatalf("Write(%s for item %d) = %v, want the stream to go on", ev.Type, ev.Index, err)
		}
	}
	wantStrayLosses(t, w.Losses())
	for _, want := range []string{"event: response.created", `"delta":"ok"`, "event: response.completed"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("stream lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "stray") {
		t.Errorf("stream carries the stray delta:\n%s", out.String())
	}
}
