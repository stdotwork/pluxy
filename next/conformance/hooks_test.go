package conformance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/hooks"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const fakeHooks = `[
	{"id":"gate","phase":"request","mode":"gate","on_error":"pass"},
	{"id":"observe","phase":"request","mode":"observe","fields":["messages.last","params"]},
	{"id":"rewrite","phase":"request","mode":"transform","formats":["openai.chat","anthropic.messages","openai.images.edits"]},
	{"id":"skip","phase":"attempt","mode":"gate","on_error":"refuse"},
	{"id":"headers","phase":"attempt","mode":"transform"},
	{"id":"tap","phase":"reply","mode":"observe"}
]`

func serveFakeHooks() {
	flaw := os.Getenv("PLUXY_CONFORMANCE_HOOK_FLAW")
	hook, kind, _ := strings.Cut(flaw, ":")
	var calls atomic.Int64
	handle := func(id string, fine func(*sdk.HookCall) *sdk.HookResult) sdk.HookHandler {
		return func(_ context.Context, call *sdk.HookCall) (*sdk.HookResult, error) {
			if id != hook {
				return fine(call), nil
			}
			n := calls.Add(1)
			switch kind {
			case "closes-after-first":
				if n > 1 {
					return nil, errors.New("only one call per connection")
				}
			case "panics":
				panic("flaw")
			case "replace":
				return sdk.Replace([]byte("x")), nil
			case "empty-replace":
				return sdk.Replace(nil), nil
			case "refuse":
				return sdk.Refuse(451, "legal", "no"), nil
			case "refuse-status":
				return sdk.Refuse(200, "", "no"), nil
			case "refuse-no-message":
				return sdk.Refuse(403, "", ""), nil
			case "headers":
				return sdk.SetHeaders(map[string]string{"x-a": "b"}), nil
			case "secret-header":
				return sdk.SetHeaders(map[string]string{"Authorization": "Bearer x"}), nil
			case "continue-with-body":
				return &sdk.HookResult{Action: protocol.HookContinue, Body: []byte("x")}, nil
			case "unknown-action":
				return &sdk.HookResult{Action: "maybe"}, nil
			case "hangs":
				time.Sleep(10 * time.Second)
			}
			return fine(call), nil
		}
	}
	proceed := func(*sdk.HookCall) *sdk.HookResult { return sdk.Continue() }
	err := sdk.Serve(sdk.Extension{ID: "test/hooks", Version: "0.1.0", Hooks: map[string]sdk.HookHandler{
		"gate":    handle("gate", proceed),
		"observe": handle("observe", proceed),
		"rewrite": handle("rewrite", func(call *sdk.HookCall) *sdk.HookResult { return sdk.Replace(append([]byte(nil), call.Body...)) }),
		"skip":    handle("skip", proceed),
		"headers": handle("headers", func(*sdk.HookCall) *sdk.HookResult { return sdk.SetHeaders(map[string]string{"x-a": "b", "x-b": ""}) }),
		"tap":     handle("tap", proceed),
	}})
	if err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func fakeHooksManifest(t *testing.T, flaw string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script := fmt.Sprintf("#!/bin/sh\nexport PLUXY_CONFORMANCE_TEST_MODE=hooks PLUXY_CONFORMANCE_HOOK_FLAW=%q\nexec %q\n", flaw, self)
	if err := os.WriteFile(filepath.Join(dir, "ext.sh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := fmt.Sprintf(`{"manifest_version":2,"id":"test/hooks","version":"0.1.0","title":"Fake hooks","summary":"Hooks for the conformance kit's tests.",
		"protocol":[0],"programs":{%q:"ext.sh"},"contributes":{"hooks":%s}}`, runtime.GOOS+"/"+runtime.GOARCH, fakeHooks)
	mpath := filepath.Join(dir, host.ManifestFile)
	if err := os.WriteFile(mpath, []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	return mpath
}

func startFakeHooks(t *testing.T, flaw string) (*kit, *host.Extension) {
	t.Helper()
	manifest := fakeHooksManifest(t, flaw)
	m, err := host.LoadManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	k := &kit{manifest: m, target: Target{Manifest: manifest}}
	return k, k.start(t)
}

func declOf(t *testing.T, k *kit, id string) hooks.Decl {
	t.Helper()
	for _, d := range k.manifest.Contributions().Hooks {
		if d.ID == id {
			return d
		}
	}
	t.Fatalf("no hook %s", id)
	return hooks.Decl{}
}

func TestHooksCheckPassesAHookProgramThatFollowsTheProtocol(t *testing.T) {
	k, ext := startFakeHooks(t, "")
	for _, d := range k.manifest.Contributions().Hooks {
		if err := checkHook(ext, d); err != nil {
			t.Errorf("hook %s: %v", d.ID, err)
		}
	}
	t.Run("hooks", k.hooks)
}

func TestHooksCheckFailsWhatBreaksTheProtocol(t *testing.T) {
	for _, tc := range []struct{ flaw, want string }{
		{"gate:closes-after-first", "did not keep working for a second call"},
		{"gate:panics", "hook gate"},
		{"gate:replace", "only a request transform hook may"},
		{"gate:headers", "headers, which only an attempt transform hook may"},
		{"gate:continue-with-body", "continue with a body"},
		{"gate:refuse-status", "status 200"},
		{"gate:refuse-no-message", "needs a message"},
		{"gate:unknown-action", `"maybe"`},
		{"observe:refuse", "only a gate may"},
		{"rewrite:empty-replace", "replace without a body"},
		{"rewrite:refuse", "only a gate may"},
		{"rewrite:headers", "headers, which only an attempt transform hook may"},
		{"headers:secret-header", "carries credentials"},
		{"headers:replace", "only a request transform hook may"},
		{"skip:replace", "only a request transform hook may"},
		{"tap:refuse", "only a gate may"},
		{"tap:closes-after-first", "did not keep working for a second call"},
	} {
		t.Run(tc.flaw, func(t *testing.T) {
			hook, _, _ := strings.Cut(tc.flaw, ":")
			k, ext := startFakeHooks(t, tc.flaw)
			err := checkHook(ext, declOf(t, k, hook))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("checkHook = %v, want an error saying %q", err, tc.want)
			}
		})
	}
}

func TestHooksCheckFailsAProgramThatNeverAnswers(t *testing.T) {
	if testing.Short() {
		t.Skip("waits out the hook budget")
	}
	k, ext := startFakeHooks(t, "gate:hangs")
	start := time.Now()
	err := checkHook(ext, declOf(t, k, "gate"))
	if err == nil || !strings.Contains(err.Error(), "did not answer") {
		t.Fatalf("checkHook = %v, want a timeout", err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("the check took %v", took)
	}
}

type recordingCaller struct {
	calls  []protocol.HookCall
	bodies [][]byte
	answer func(n int, call protocol.HookCall) (protocol.HookResult, []byte, *hooks.Error)
}

func (r *recordingCaller) Hook(_ context.Context, _ time.Duration, call protocol.HookCall, body []byte) (protocol.HookResult, []byte, *hooks.Error) {
	r.calls = append(r.calls, call)
	r.bodies = append(r.bodies, body)
	if r.answer != nil {
		return r.answer(len(r.calls), call)
	}
	return protocol.HookResult{Type: protocol.TypeHookResult, Action: protocol.HookContinue}, nil, nil
}

func TestHookProbesSendEachHookWhatItDeclares(t *testing.T) {
	req := func(phase, mode string, fields ...string) hooks.Decl {
		return hooks.Decl{ID: "h", Phase: phase, Mode: mode, Fields: fields}
	}
	t.Run("a request transform hook gets a body in each declared format", func(t *testing.T) {
		formats := []string{llm.FormatOpenAIChat, llm.FormatAnthropicMessages, llm.FormatOpenAIImagesEdits}
		c := &recordingCaller{}
		d := hooks.Decl{ID: "h", Phase: protocol.HookPhaseRequest, Mode: protocol.HookTransform, Formats: formats}
		if err := checkHook(c, d); err != nil {
			t.Fatal(err)
		}
		if len(c.calls) != 2*len(formats) {
			t.Fatalf("%d calls, want two for each of %d formats", len(c.calls), len(formats))
		}
		for i, f := range formats {
			for j := range 2 {
				call, body := c.calls[2*i+j], c.bodies[2*i+j]
				if call.Request.Format != f || call.Request.Size != len(body) || len(body) == 0 || call.Hook != "h" || call.Phase != "request" || call.Mode != "transform" {
					t.Errorf("call for %s: %+v with a %d-byte body", f, call, len(body))
				}
				if f != llm.FormatOpenAIImagesEdits && !json.Valid(body) {
					t.Errorf("the %s body is not JSON: %s", f, body)
				}
				if f == llm.FormatOpenAIImagesEdits && !strings.HasPrefix(call.Request.Headers["content-type"], "multipart/form-data; boundary=") {
					t.Errorf("the multipart body's content type is %q", call.Request.Headers["content-type"])
				}
			}
		}
	})
	t.Run("a gate or observe hook gets exactly its declared fields and no body", func(t *testing.T) {
		c := &recordingCaller{}
		if err := checkHook(c, req(protocol.HookPhaseRequest, protocol.HookObserve, "messages.last", "tools", "params", "request", "system", "messages", "tool_results")); err != nil {
			t.Fatal(err)
		}
		got := slices.Sorted(func(yield func(string) bool) {
			for k := range c.calls[0].Fields {
				if !yield(k) {
					return
				}
			}
		})
		if !slices.Equal(got, []string{"messages", "messages.last", "params", "request", "system", "tool_results", "tools"}) || c.bodies[0] != nil {
			t.Errorf("fields %v, body %q", got, c.bodies[0])
		}
		for name, raw := range c.calls[0].Fields {
			if !json.Valid(raw) || string(raw) == "null" {
				t.Errorf("field %s = %s", name, raw)
			}
		}
		c = &recordingCaller{}
		if err := checkHook(c, req(protocol.HookPhaseRequest, protocol.HookGate)); err != nil || c.calls[0].Fields != nil {
			t.Errorf("a gate with no fields: %v, fields %v", err, c.calls[0].Fields)
		}
	})
	t.Run("an attempt hook gets an account", func(t *testing.T) {
		c := &recordingCaller{}
		if err := checkHook(c, req(protocol.HookPhaseAttempt, protocol.HookGate)); err != nil {
			t.Fatal(err)
		}
		if a := c.calls[0].Account; a == nil || a.ID == "" || a.Provider == "" || a.Model == "" {
			t.Errorf("account %+v", a)
		}
	})
	t.Run("a reply hook gets events ending in finish", func(t *testing.T) {
		c := &recordingCaller{}
		if err := checkHook(c, req(protocol.HookPhaseReply, protocol.HookObserve)); err != nil {
			t.Fatal(err)
		}
		var all []llm.Event
		for _, call := range c.calls {
			all = append(all, call.Events...)
		}
		if len(c.calls) != 2 || len(c.calls[0].Events) == 0 || len(c.calls[1].Events) == 0 || all[len(all)-1].Type != llm.EventFinish || all[0].Type != llm.EventResponseStart {
			t.Errorf("calls %+v", c.calls)
		}
		for _, ev := range all[:len(all)-1] {
			if ev.Terminal() {
				t.Errorf("event %+v ends the reply early", ev)
			}
		}
	})
}

func TestHookBodiesCoverEveryClientFormat(t *testing.T) {
	for _, f := range hooks.Formats {
		body, contentType, ok := hookBody(f)
		if !ok || len(body) == 0 || contentType == "" {
			t.Errorf("no request body for %s", f)
		}
	}
	if _, _, ok := hookBody("not.a.format"); ok {
		t.Error("a body for a format that does not exist")
	}
	d := hooks.Decl{ID: "h", Phase: protocol.HookPhaseRequest, Mode: protocol.HookTransform, Formats: []string{"not.a.format"}}
	if err := checkHook(&recordingCaller{}, d); err == nil || !strings.Contains(err.Error(), "no request body") {
		t.Errorf("checkHook for an unknown format = %v", err)
	}
}

func TestCheckHookFailureSurfacesTheCallersError(t *testing.T) {
	d := hooks.Decl{ID: "h", Phase: protocol.HookPhaseRequest, Mode: protocol.HookGate, OnError: "pass"}
	c := &recordingCaller{answer: func(n int, _ protocol.HookCall) (protocol.HookResult, []byte, *hooks.Error) {
		if n == 2 {
			return protocol.HookResult{}, nil, hooks.Errorf(hooks.Failed, "connection reset")
		}
		return protocol.HookResult{Type: protocol.TypeHookResult, Action: protocol.HookContinue}, nil, nil
	}}
	if err := checkHook(c, d); err == nil || !strings.Contains(err.Error(), "second call") || !strings.Contains(err.Error(), "connection reset") {
		t.Errorf("checkHook = %v", err)
	}
	c = &recordingCaller{answer: func(int, protocol.HookCall) (protocol.HookResult, []byte, *hooks.Error) {
		return protocol.HookResult{}, nil, hooks.Errorf(hooks.Failed, "no connection")
	}}
	if err := checkHook(c, d); err == nil || strings.Contains(err.Error(), "second call") || !strings.Contains(err.Error(), "no connection") {
		t.Errorf("checkHook = %v", err)
	}
}

func TestCheckHookResult(t *testing.T) {
	decl := func(phase, mode string) hooks.Decl { return hooks.Decl{ID: "h", Phase: phase, Mode: mode} }
	res := func(action string) protocol.HookResult {
		return protocol.HookResult{Type: protocol.TypeHookResult, ID: "1", Action: action}
	}
	refusal := func(status int, message string) protocol.HookResult {
		r := res(protocol.HookRefuse)
		r.Status, r.Message = status, message
		return r
	}
	withHeaders := func(h map[string]string) protocol.HookResult {
		r := res(protocol.HookContinue)
		r.Headers = h
		return r
	}
	for _, tc := range []struct {
		name string
		d    hooks.Decl
		res  protocol.HookResult
		body []byte
		want string
	}{
		{"observe continues", decl("request", "observe"), res("continue"), nil, ""},
		{"reply observe continues", decl("reply", "observe"), res("continue"), nil, ""},
		{"gate continues", decl("request", "gate"), res("continue"), nil, ""},
		{"gate refuses", decl("request", "gate"), refusal(403, "no"), nil, ""},
		{"gate refuses at 599", decl("attempt", "gate"), refusal(599, "no"), nil, ""},
		{"transform replaces", decl("request", "transform"), res("replace"), []byte("{}"), ""},
		{"transform continues", decl("request", "transform"), res("continue"), nil, ""},
		{"attempt transform sets headers", decl("attempt", "transform"), withHeaders(map[string]string{"x-a": "b", "x-b": ""}), nil, ""},
		{"wrong frame type", decl("request", "gate"), protocol.HookResult{Type: "hook.call", Action: "continue"}, nil, "type"},
		{"no action", decl("request", "gate"), res(""), nil, `answered ""`},
		{"continue with a body", decl("request", "transform"), res("continue"), []byte("x"), "continue with a body"},
		{"replace by an observe hook", decl("request", "observe"), res("replace"), []byte("x"), "only a request transform"},
		{"replace by an attempt transform hook", decl("attempt", "transform"), res("replace"), []byte("x"), "only a request transform"},
		{"replace without a body", decl("request", "transform"), res("replace"), nil, "without a body"},
		{"refuse by a transform hook", decl("request", "transform"), refusal(403, "no"), nil, "only a gate"},
		{"refuse by an observe hook", decl("request", "observe"), refusal(403, "no"), nil, "only a gate"},
		{"refuse with status 399", decl("request", "gate"), refusal(399, "no"), nil, "status 399"},
		{"refuse with status 600", decl("request", "gate"), refusal(600, "no"), nil, "status 600"},
		{"refuse without a status", decl("request", "gate"), refusal(0, "no"), nil, "status 0"},
		{"refuse without a message", decl("request", "gate"), refusal(403, ""), nil, "message"},
		{"refuse with a long message", decl("request", "gate"), refusal(403, strings.Repeat("x", 1001)), nil, "message"},
		{"refuse with a body", decl("request", "gate"), refusal(403, "no"), []byte("x"), "with a body"},
		{"headers from a gate", decl("attempt", "gate"), withHeaders(map[string]string{"x-a": "b"}), nil, "only an attempt transform"},
		{"headers from a request transform", decl("request", "transform"), withHeaders(map[string]string{"x-a": "b"}), nil, "only an attempt transform"},
		{"a credential header", decl("attempt", "transform"), withHeaders(map[string]string{"Authorization": "x"}), nil, "credentials"},
		{"an api key header", decl("attempt", "transform"), withHeaders(map[string]string{"x-api-key": "x"}), nil, "credentials"},
		{"a header named wrongly", decl("attempt", "transform"), withHeaders(map[string]string{"bad name": "x"}), nil, "not a valid header name"},
		{"a header value that reads the environment", decl("attempt", "transform"), withHeaders(map[string]string{"x-a": "$HOME"}), nil, "fixed value"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkHookResult(tc.d, tc.res, tc.body)
			switch {
			case tc.want == "" && err != nil:
				t.Errorf("error %v, want none", err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
				t.Errorf("error %v, want one saying %q", err, tc.want)
			}
		})
	}
}
