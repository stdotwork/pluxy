package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	defaultStrong     = "claude-opus-5-5"
	defaultFast       = "claude-sonnet-5-5"
	defaultLongPrompt = 2000
)

var heavyWork = regexp.MustCompile(`(?i)\b(plan(s|ned|ning)?|design(s|ed|ing)?|debug(s|ged|ging)?|refactor(s|ed|ing)?)\b`)

type settings struct {
	strong, fast string
	longPrompt   int
}

type auto struct {
	mu sync.RWMutex
	s  settings
}

type kept struct {
	Model string `json:"model"`
}

func main() {
	a := &auto{s: settings{strong: defaultStrong, fast: defaultFast, longPrompt: defaultLongPrompt}}
	err := sdk.Serve(sdk.Extension{
		ID:            os.Getenv(protocol.EnvExtensionID),
		Version:       "0.1.0",
		Configure:     a.configure,
		VirtualModels: map[string]sdk.VirtualModelHandler{"auto": a.route},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "auto:", err)
		os.Exit(1)
	}
}

func (a *auto) configure(_ context.Context, raw json.RawMessage) error {
	s, err := parseSettings(raw)
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.s = s
	a.mu.Unlock()
	return nil
}

func parseSettings(raw json.RawMessage) (settings, error) {
	var in struct {
		Strong     *string `json:"strong"`
		Fast       *string `json:"fast"`
		LongPrompt *int    `json:"long_prompt"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return settings{}, err
	}
	s := settings{strong: defaultStrong, fast: defaultFast, longPrompt: defaultLongPrompt}
	if in.Strong != nil {
		s.strong = *in.Strong
	}
	if in.Fast != nil {
		s.fast = *in.Fast
	}
	if in.LongPrompt != nil {
		s.longPrompt = *in.LongPrompt
	}
	for name, model := range map[string]string{"strong": s.strong, "fast": s.fast} {
		if model == "" || strings.TrimSpace(model) != model || strings.ContainsFunc(model, unicode.IsControl) {
			return settings{}, fmt.Errorf("%s is %q; want a model's name", name, model)
		}
	}
	if s.longPrompt < 1 {
		return settings{}, fmt.Errorf("long_prompt is %d; want 1 or more", s.longPrompt)
	}
	return s, nil
}

func (a *auto) route(_ context.Context, call *sdk.VirtualModelCall) (*sdk.VirtualModelResult, error) {
	a.mu.RLock()
	s := a.s
	a.mu.RUnlock()
	pick, other := s.choose(call)
	targets := []string{pick}
	if other != pick {
		targets = append(targets, other)
	}
	state, err := json.Marshal(kept{Model: pick})
	if err != nil {
		return nil, err
	}
	return &sdk.VirtualModelResult{Targets: targets, State: state}, nil
}

func (s settings) choose(call *sdk.VirtualModelCall) (pick, other string) {
	current := s.current(call)
	switch {
	case call.Reason == protocol.RouteContinuation && current != "":
		return current, s.counterpart(current)
	case call.Reason == protocol.RouteRetry && current != "":
		pick = s.counterpart(current)
		return pick, s.counterpart(pick)
	}
	pick = s.fast
	if s.wantsStrong(call.Prompt) {
		pick = s.strong
	}
	return pick, s.counterpart(pick)
}

func (s settings) current(call *sdk.VirtualModelCall) string {
	var k kept
	if len(call.State) > 0 {
		_ = json.Unmarshal(call.State, &k)
	}
	models := []string{k.Model, call.Previous}
	if call.Reason == protocol.RouteRetry {
		models = []string{failedModel(call.Failed), k.Model, call.Previous}
	}
	for _, m := range models {
		if s.known(m) {
			return m
		}
	}
	return ""
}

func failedModel(f *protocol.RouteFailure) string {
	if f == nil {
		return ""
	}
	return f.Model
}

func (s settings) known(model string) bool { return model == s.strong || model == s.fast }

func (s settings) counterpart(model string) string {
	if model == s.strong {
		return s.fast
	}
	return s.strong
}

func (s settings) wantsStrong(prompt string) bool {
	return utf8.RuneCountInString(prompt) > s.longPrompt || heavyWork.MatchString(prompt)
}
