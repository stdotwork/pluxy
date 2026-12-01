package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/conformance"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func startHooks(t *testing.T, settings map[string]any) *host.Extension {
	t.Helper()
	manifest := conformance.BuildExtension(t, "pluxy-extension.json", ".")
	values, _ := json.Marshal(settings)
	ext, err := host.Start(manifest, host.Options{Settings: func(*host.Manifest) (host.Settings, error) {
		return host.Settings{Values: values}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	return ext
}

func call(t *testing.T, ext *host.Extension, hook, phase, mode string, c protocol.HookCall, body []byte) (protocol.HookResult, []byte) {
	t.Helper()
	c.Hook, c.Phase, c.Mode = hook, phase, mode
	res, out, err := ext.Hook(context.Background(), 2*time.Second, c, body)
	if err != nil {
		t.Fatalf("hook %s: %v", hook, err)
	}
	return res, out
}

func TestSettingsSwitchTheHooksOn(t *testing.T) {
	logFile := filepath.Join(t.TempDir(), "calls.jsonl")
	ext := startHooks(t, map[string]any{
		"log_file":           logFile,
		"gate_pass_status":   403,
		"gate_pass_message":  "no",
		"gate_refuse_status": 429,
		"replace_from":       "cat",
		"replace_to":         "dog",
		"skip_account":       "acct-2",
		"header_name":        "X-Test-Hook",
		"header_value":       "on",
	})
	req := protocol.HookRequest{ID: "r-1", Format: llm.FormatOpenAIChat}
	if res, _ := call(t, ext, "gate-pass", "request", "gate", protocol.HookCall{Request: req}, nil); res.Action != protocol.HookRefuse || res.Status != 403 || res.Message != "no" {
		t.Errorf("gate-pass: %+v", res)
	}
	if res, _ := call(t, ext, "gate-refuse", "request", "gate", protocol.HookCall{Request: req}, nil); res.Action != protocol.HookRefuse || res.Status != 429 {
		t.Errorf("gate-refuse: %+v", res)
	}
	if res, out := call(t, ext, "rewrite", "request", "transform", protocol.HookCall{Request: req}, []byte(`{"p":"cat cat"}`)); res.Action != protocol.HookReplace || string(out) != `{"p":"dog dog"}` {
		t.Errorf("rewrite: %+v %q", res, out)
	}
	if res, out := call(t, ext, "rewrite", "request", "transform", protocol.HookCall{Request: req}, []byte(`{"p":"fish"}`)); res.Action != protocol.HookContinue || out != nil {
		t.Errorf("rewrite of a body without the string: %+v %q", res, out)
	}
	if res, _ := call(t, ext, "skip-account", "attempt", "gate", protocol.HookCall{Request: req, Account: &protocol.HookAccount{ID: "acct-2"}}, nil); res.Action != protocol.HookRefuse {
		t.Errorf("skip-account for the configured account: %+v", res)
	}
	if res, _ := call(t, ext, "skip-account", "attempt", "gate", protocol.HookCall{Request: req, Account: &protocol.HookAccount{ID: "acct-1"}}, nil); res.Action != protocol.HookContinue {
		t.Errorf("skip-account for another account: %+v", res)
	}
	if res, _ := call(t, ext, "set-header", "attempt", "transform", protocol.HookCall{Request: req, Account: &protocol.HookAccount{ID: "acct-1"}}, nil); res.Headers["X-Test-Hook"] != "on" {
		t.Errorf("set-header: %+v", res)
	}
	call(t, ext, "observe-last", "request", "observe", protocol.HookCall{Request: req, Fields: map[string]json.RawMessage{"messages.last": json.RawMessage(`{}`)}}, nil)
	call(t, ext, "tap-reply", "reply", "observe", protocol.HookCall{Request: req, Events: []llm.Event{{Type: llm.EventTextDelta}, {Type: llm.EventFinish}}}, nil)

	b, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 9 {
		t.Fatalf("%d log lines, want 9:\n%s", len(lines), b)
	}
	for _, want := range []string{
		`{"hook":"gate-pass","request":"r-1"}`,
		`{"hook":"observe-last","request":"r-1","fields":["messages.last"]}`,
		`{"hook":"tap-reply","request":"r-1","events":2}`,
		`{"hook":"skip-account","request":"r-1","account":"acct-2"}`,
		`{"hook":"rewrite","request":"r-1","body":15}`,
	} {
		if !strings.Contains(string(b), want+"\n") {
			t.Errorf("the log lacks %s:\n%s", want, b)
		}
	}
}

func TestHooksContinueAtOnceWhenNothingIsSwitchedOn(t *testing.T) {
	ext := startHooks(t, map[string]any{})
	start := time.Now()
	for _, h := range []struct{ id, phase, mode string }{
		{"gate-pass", "request", "gate"}, {"gate-refuse", "request", "gate"}, {"observe-last", "request", "observe"},
		{"skip-account", "attempt", "gate"}, {"set-header", "attempt", "transform"}, {"tap-reply", "reply", "observe"},
	} {
		if res, out := call(t, ext, h.id, h.phase, h.mode, protocol.HookCall{Account: &protocol.HookAccount{ID: "a"}}, nil); res.Action != protocol.HookContinue || len(res.Headers) > 0 || out != nil {
			t.Errorf("%s: %+v", h.id, res)
		}
	}
	if res, out := call(t, ext, "rewrite", "request", "transform", protocol.HookCall{}, []byte("body")); res.Action != protocol.HookContinue || out != nil {
		t.Errorf("rewrite: %+v", res)
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("the calls took %v", took)
	}
}

func TestGateSleepsAsConfiguredAndEndsWithItsBudget(t *testing.T) {
	ext := startHooks(t, map[string]any{"gate_pass_sleep_ms": 400})
	start := time.Now()
	_, _, err := ext.Hook(context.Background(), 100*time.Millisecond, protocol.HookCall{Hook: "gate-pass", Phase: "request", Mode: "gate"}, nil)
	if err == nil {
		t.Fatal("a gate that sleeps past its budget answered")
	}
	if took := time.Since(start); took < 90*time.Millisecond || took > 350*time.Millisecond {
		t.Errorf("the call ended after %v, want about its 100ms budget", took)
	}
}
