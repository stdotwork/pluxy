package sdk

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/format"
	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const nativeOnlyChatBody = `{"model":"m","messages":[{"role":"system","content":"s"},{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object"}}}],"user":"u"}`

func nativeOnlyRun(t *testing.T, call protocol.Call) (*Call, []llm.Event) {
	t.Helper()
	return nativeOnlyRunWith(t, Extension{}, call)
}

func nativeOnlyRunWith(t *testing.T, ext Extension, call protocol.Call) (*Call, []llm.Event) {
	t.Helper()
	var got *Call
	handler := func(_ context.Context, c Call, out *Stream) error {
		got = &c
		if err := out.Start(llm.ResponseInfo{ID: "r"}); err != nil {
			return err
		}
		return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
	}
	ext.ID, ext.Version, ext.Generate = "test/sdk", "0.0.0", handler
	socket, stdin, _ := startServe(t, ext)
	defer stdin.Close()
	conn := dial(t, socket)
	defer conn.Close()
	if err := protocol.WriteFrame(conn, call); err != nil {
		t.Fatal(err)
	}
	var evs []llm.Event
	for {
		var r protocol.Reply
		if err := protocol.ReadFrame(conn, &r); err != nil {
			t.Fatalf("after %v: %v", evs, err)
		}
		evs = append(evs, r.Event)
		if r.Event.Terminal() {
			return got, evs
		}
	}
}

func nativeOnlyCall(body string, nativeOnly bool) protocol.Call {
	return protocol.Call{
		Type: protocol.TypeCall, ID: "c-1", Op: protocol.OpGenerate, NativeOnly: nativeOnly,
		Account: &protocol.Account{ID: "a"},
		Request: &llm.Request{
			Model: "renamed", Options: llm.Options{ThinkingSuffix: "high"}, Caller: "caller-1",
			Native: &llm.Native{Format: llm.FormatOpenAIChat, Body: json.RawMessage(body)},
		},
	}
}

func TestDescribeNativeParser(t *testing.T) {
	socket, stdin, _ := startServe(t, Extension{ID: "test/sdk", Version: "0.0.0", Generate: func(context.Context, Call, *Stream) error { return nil }})
	defer stdin.Close()
	conn := dial(t, socket)
	defer conn.Close()
	_ = protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "c-1", Op: protocol.OpDescribe})
	var r protocol.Reply
	if err := protocol.ReadFrame(conn, &r); err != nil || r.Info == nil {
		t.Fatalf("describe: %+v, %v", r, err)
	}
	if r.Info.NativeParser != format.ParserVersion || r.Info.ProtocolMinor < 27 {
		t.Errorf("info = %+v, want native_parser %d and minor >= 27", r.Info, format.ParserVersion)
	}
}

func TestNativeOnlyCallGivesTheParsedRequest(t *testing.T) {
	want, err := openaichat.ParseRequest([]byte(nativeOnlyChatBody))
	if err != nil {
		t.Fatal(err)
	}
	if len(want.Items) == 0 || len(want.Tools) == 0 || want.Origin == nil {
		t.Fatalf("test body parses to %+v", want)
	}
	got, evs := nativeOnlyRun(t, nativeOnlyCall(nativeOnlyChatBody, true))
	if got == nil {
		t.Fatalf("handler did not run: %+v", evs)
	}
	r := got.Request
	if !reflect.DeepEqual(r.Items, want.Items) || !reflect.DeepEqual(r.Tools, want.Tools) || !reflect.DeepEqual(r.Origin, want.Origin) {
		t.Errorf("handler got items/tools/origin %+v, want %+v", r, want)
	}
	if r.Model != "renamed" || r.Options.ThinkingSuffix != "high" || r.Caller != "caller-1" {
		t.Errorf("handler got model %q, options %+v, caller %q; want the frame's", r.Model, r.Options, r.Caller)
	}
}

func TestNativeOnlyCallWithBadBodyIsAnInternalError(t *testing.T) {
	got, evs := nativeOnlyRun(t, nativeOnlyCall(`{"messages":"not a list"}`, true))
	if got != nil {
		t.Errorf("handler ran for a body that does not parse")
	}
	last := evs[len(evs)-1]
	if last.Type != llm.EventError || last.Error == nil || last.Error.Code != llm.CodeInternal {
		t.Errorf("events = %+v, want an internal error", evs)
	}
}

func TestNativeOnlyCallWithoutRequestIsAnInternalError(t *testing.T) {
	call := nativeOnlyCall(nativeOnlyChatBody, true)
	call.Request = nil
	got, evs := nativeOnlyRun(t, call)
	if got != nil {
		t.Errorf("handler ran for a native-only call without a request")
	}
	last := evs[len(evs)-1]
	if last.Type != llm.EventError || last.Error == nil || last.Error.Code != llm.CodeInternal {
		t.Errorf("events = %+v, want an internal error", evs)
	}
}

func TestFullCallIsNotParsed(t *testing.T) {
	got, evs := nativeOnlyRun(t, nativeOnlyCall(nativeOnlyChatBody, false))
	if got == nil {
		t.Fatalf("handler did not run: %+v", evs)
	}
	if r := got.Request; len(r.Items) != 0 || len(r.Tools) != 0 || r.Origin != nil {
		t.Errorf("handler got %+v, want no items, tools or origin (a call that is not native-only is not parsed)", r)
	}
}

func TestNativeOnlyCallInASentFormatIsNotParsed(t *testing.T) {
	got, evs := nativeOnlyRunWith(t, Extension{SendsNative: []string{llm.FormatOpenAIChat}}, nativeOnlyCall(nativeOnlyChatBody, true))
	if got == nil {
		t.Fatalf("handler did not run: %+v", evs)
	}
	r := got.Request
	if len(r.Items) != 0 || len(r.Tools) != 0 || r.Origin != nil {
		t.Errorf("handler got %+v, want no items, tools or origin for a format the extension sends as it came", r)
	}
	if r.Native == nil || string(r.Native.Body) != nativeOnlyChatBody || r.Model != "renamed" || r.Options.ThinkingSuffix != "high" || r.Caller != "caller-1" {
		t.Errorf("handler got %+v, want the frame's native body, model, options and caller", r)
	}
}

func TestNativeOnlyCallInAnotherFormatIsParsed(t *testing.T) {
	got, evs := nativeOnlyRunWith(t, Extension{SendsNative: []string{llm.FormatAnthropicMessages}}, nativeOnlyCall(nativeOnlyChatBody, true))
	if got == nil {
		t.Fatalf("handler did not run: %+v", evs)
	}
	if r := got.Request; len(r.Items) == 0 || len(r.Tools) == 0 || r.Origin == nil {
		t.Errorf("handler got %+v, want the parsed form for a format the extension does not send as it came", r)
	}
}

func agentMessagesBody() string {
	text := strings.Repeat("The agent read the file and found the function it was asked about. ", 12)
	var msgs []string
	for range 32 {
		msgs = append(msgs,
			`{"role":"user","content":[{"type":"text","text":"`+text+`"}]}`,
			`{"role":"assistant","content":[{"type":"text","text":"`+text+`"},{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"ls"}}]}`,
			`{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"`+text+`"}]}`)
	}
	var tools []string
	for i := range 30 {
		tools = append(tools, fmt.Sprintf(`{"name":"tool_%d","description":"Runs a tool for the agent.","input_schema":{"type":"object","properties":{"path":{"type":"string"}}}}`, i))
	}
	return `{"model":"claude-sonnet-4-6","max_tokens":4096,"stream":true,"tools":[` + strings.Join(tools, ",") + `],"messages":[` + strings.Join(msgs, ",") + `]}`
}

func BenchmarkNativeOnlyCall(b *testing.B) {
	body := agentMessagesBody()
	b.Logf("body %d KB", len(body)/1024)
	for _, tc := range []struct {
		name string
		ext  Extension
	}{
		{"parsed", Extension{}},
		{"sends native", Extension{SendsNative: []string{llm.FormatAnthropicMessages}}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			tc.ext.ID, tc.ext.Version = "test/sdk", "0.0.0"
			tc.ext.Generate = func(_ context.Context, _ Call, out *Stream) error {
				if err := out.Start(llm.ResponseInfo{ID: "r"}); err != nil {
					return err
				}
				return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
			}
			socket, stdin, _ := startServe(b, tc.ext)
			defer stdin.Close()
			call := nativeOnlyCall(body, true)
			call.Request.Native.Format = llm.FormatAnthropicMessages
			b.SetBytes(int64(len(body)))
			b.ReportAllocs()
			for b.Loop() {
				conn := dial(b, socket)
				if err := protocol.WriteFrame(conn, call); err != nil {
					b.Fatal(err)
				}
				for {
					var r protocol.Reply
					if err := protocol.ReadFrame(conn, &r); err != nil {
						b.Fatal(err)
					}
					if r.Event.Terminal() {
						break
					}
				}
				conn.Close()
			}
		})
	}
}
