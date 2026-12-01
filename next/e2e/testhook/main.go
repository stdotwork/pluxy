package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/next/sdk"
)

type settings struct {
	LogFile string `json:"log_file"`

	GatePassSleepMS   int    `json:"gate_pass_sleep_ms"`
	GatePassStatus    int    `json:"gate_pass_status"`
	GatePassMessage   string `json:"gate_pass_message"`
	GateRefuseSleepMS int    `json:"gate_refuse_sleep_ms"`
	GateRefuseStatus  int    `json:"gate_refuse_status"`
	GateRefuseMessage string `json:"gate_refuse_message"`

	ReplaceFrom string `json:"replace_from"`
	ReplaceTo   string `json:"replace_to"`

	SkipAccount string `json:"skip_account"`

	HeaderName  string `json:"header_name"`
	HeaderValue string `json:"header_value"`

	TapSleepMS int `json:"tap_sleep_ms"`
}

type entry struct {
	Hook    string   `json:"hook"`
	Request string   `json:"request"`
	Fields  []string `json:"fields,omitempty"`
	Events  int      `json:"events,omitempty"`
	Account string   `json:"account,omitempty"`
	Body    int      `json:"body,omitempty"`
}

var (
	current atomic.Pointer[settings]
	logMu   sync.Mutex
)

func main() {
	current.Store(&settings{})
	err := sdk.Serve(sdk.Extension{
		ID:      "pluxy-test/hooks",
		Version: "0.1.0",
		Configure: func(_ context.Context, raw json.RawMessage) error {
			var s settings
			if err := json.Unmarshal(raw, &s); err != nil {
				return err
			}
			current.Store(&s)
			if line, err := json.Marshal(s); err == nil {
				fmt.Fprintf(os.Stderr, "testhook: configured %s\n", line)
			}
			return nil
		},
		Hooks: map[string]sdk.HookHandler{
			"gate-pass": gate(func(s *settings) (int, int, string) { return s.GatePassSleepMS, s.GatePassStatus, s.GatePassMessage }),
			"gate-refuse": gate(func(s *settings) (int, int, string) {
				return s.GateRefuseSleepMS, s.GateRefuseStatus, s.GateRefuseMessage
			}),
			"observe-last": record(nil),
			"rewrite":      record(rewrite),
			"skip-account": record(skipAccount),
			"set-header":   record(setHeader),
			"tap-reply":    record(tap),
		},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func gate(read func(*settings) (sleepMS, status int, message string)) sdk.HookHandler {
	return record(func(_ context.Context, s *settings, _ *sdk.HookCall) (*sdk.HookResult, error) {
		sleepMS, status, message := read(s)
		sleep(sleepMS)
		if status > 0 {
			return sdk.Refuse(status, "test_hook", message), nil
		}
		return sdk.Continue(), nil
	})
}

func sleep(ms int) {
	if ms > 0 {
		time.Sleep(time.Duration(ms) * time.Millisecond)
	}
}

func tap(_ context.Context, s *settings, _ *sdk.HookCall) (*sdk.HookResult, error) {
	sleep(s.TapSleepMS)
	return sdk.Continue(), nil
}

func rewrite(_ context.Context, s *settings, call *sdk.HookCall) (*sdk.HookResult, error) {
	if s.ReplaceFrom == "" || !bytes.Contains(call.Body, []byte(s.ReplaceFrom)) {
		return sdk.Continue(), nil
	}
	return sdk.Replace(bytes.ReplaceAll(call.Body, []byte(s.ReplaceFrom), []byte(s.ReplaceTo))), nil
}

func skipAccount(_ context.Context, s *settings, call *sdk.HookCall) (*sdk.HookResult, error) {
	if s.SkipAccount != "" && call.Account != nil && call.Account.ID == s.SkipAccount {
		return sdk.Refuse(503, "test_hook", "the test hook skips account "+s.SkipAccount), nil
	}
	return sdk.Continue(), nil
}

func setHeader(_ context.Context, s *settings, _ *sdk.HookCall) (*sdk.HookResult, error) {
	if s.HeaderName == "" {
		return sdk.Continue(), nil
	}
	return sdk.SetHeaders(map[string]string{s.HeaderName: s.HeaderValue}), nil
}

func record(run func(ctx context.Context, s *settings, call *sdk.HookCall) (*sdk.HookResult, error)) sdk.HookHandler {
	return func(ctx context.Context, call *sdk.HookCall) (*sdk.HookResult, error) {
		s := current.Load()
		e := entry{Hook: call.Hook, Request: call.Request.ID, Fields: slices.Sorted(maps.Keys(call.Fields)), Events: len(call.Events), Body: len(call.Body)}
		if call.Account != nil {
			e.Account = call.Account.ID
		}
		appendLog(s.LogFile, e)
		if run == nil {
			return sdk.Continue(), nil
		}
		return run(ctx, s, call)
	}
}

func appendLog(path string, e entry) {
	if path == "" {
		return
	}
	line, err := json.Marshal(e)
	if err != nil {
		return
	}
	logMu.Lock()
	defer logMu.Unlock()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		fmt.Fprintln(os.Stderr, "testhook:", err)
		return
	}
	defer f.Close()
	_, _ = f.Write(append(line, '\n'))
}
