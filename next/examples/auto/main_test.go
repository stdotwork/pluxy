package main

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

var defaults = settings{strong: "strong-m", fast: "fast-m", longPrompt: 100}

func call(reason, prompt, previous, state string) *sdk.VirtualModelCall {
	c := &sdk.VirtualModelCall{Model: "auto", Reason: reason, Prompt: prompt, Previous: previous}
	if state != "" {
		c.State = json.RawMessage(state)
	}
	return c
}

func TestChoose(t *testing.T) {
	long := strings.Repeat("x", 101)
	exact := strings.Repeat("x", 100)
	for _, tc := range []struct {
		name         string
		call         *sdk.VirtualModelCall
		pick, second string
	}{
		{"a short prompt goes to the fast model", call(protocol.RouteUser, "what time is it", "", ""), "fast-m", "strong-m"},
		{"an empty prompt goes to the fast model", call(protocol.RouteUser, "", "", ""), "fast-m", "strong-m"},
		{"a prompt of exactly long_prompt characters is not long", call(protocol.RouteUser, exact, "", ""), "fast-m", "strong-m"},
		{"a prompt over long_prompt characters goes to the strong model", call(protocol.RouteUser, long, "", ""), "strong-m", "fast-m"},
		{"it counts characters, not bytes", call(protocol.RouteUser, strings.Repeat("é", 100), "", ""), "fast-m", "strong-m"},
		{"plan", call(protocol.RouteUser, "Plan the migration", "", ""), "strong-m", "fast-m"},
		{"design in capitals", call(protocol.RouteUser, "DESIGN a cache", "", ""), "strong-m", "fast-m"},
		{"debugging", call(protocol.RouteUser, "help me with debugging this", "", ""), "strong-m", "fast-m"},
		{"refactor with punctuation", call(protocol.RouteUser, "ok, refactor.", "", ""), "strong-m", "fast-m"},
		{"a word that only starts like one", call(protocol.RouteUser, "the planet has a designation", "", ""), "fast-m", "strong-m"},
		{"a user request ignores state", call(protocol.RouteUser, "hi", "strong-m", `{"model":"strong-m"}`), "fast-m", "strong-m"},
		{"a continuation keeps the model in state", call(protocol.RouteContinuation, "plan it", "", `{"model":"fast-m"}`), "fast-m", "strong-m"},
		{"a continuation keeps the strong model whatever the prompt", call(protocol.RouteContinuation, "hi", "", `{"model":"strong-m"}`), "strong-m", "fast-m"},
		{"a continuation without state keeps the previous model", call(protocol.RouteContinuation, "plan it", "fast-m", ""), "fast-m", "strong-m"},
		{"a continuation whose state names a model no longer set falls back to the previous one", call(protocol.RouteContinuation, "hi", "strong-m", `{"model":"old-m"}`), "strong-m", "fast-m"},
		{"a continuation with nothing to keep picks by the prompt", call(protocol.RouteContinuation, "debug this", "", "not json"), "strong-m", "fast-m"},
		{"a retry switches from the fast model", call(protocol.RouteRetry, "hi", "fast-m", `{"model":"fast-m"}`), "strong-m", "fast-m"},
		{"a retry switches from the strong model", call(protocol.RouteRetry, "plan it", "", `{"model":"strong-m"}`), "fast-m", "strong-m"},
		{"a retry switches away from the model that failed", func() *sdk.VirtualModelCall {
			c := call(protocol.RouteRetry, "hi", "", `{"model":"fast-m"}`)
			c.Failed = &protocol.RouteFailure{Model: "strong-m"}
			return c
		}(), "fast-m", "strong-m"},
		{"a retry with nothing known picks by the prompt", call(protocol.RouteRetry, "hi", "", ""), "fast-m", "strong-m"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pick, second := defaults.choose(tc.call)
			if pick != tc.pick || second != tc.second {
				t.Errorf("chose %q then %q, want %q then %q", pick, second, tc.pick, tc.second)
			}
		})
	}
}

func TestRouteAnswersThePickFirstAndKeepsItInState(t *testing.T) {
	a := &auto{s: defaults}
	res, err := a.route(context.Background(), call(protocol.RouteUser, "design a thing", "", ""))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Targets, []string{"strong-m", "fast-m"}) || string(res.State) != `{"model":"strong-m"}` {
		t.Errorf("targets %v, state %s", res.Targets, res.State)
	}
	next, err := a.route(context.Background(), call(protocol.RouteContinuation, "hi", "", string(res.State)))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(next.Targets, []string{"strong-m", "fast-m"}) || string(next.State) != string(res.State) {
		t.Errorf("the next request: targets %v, state %s; want the same model kept", next.Targets, next.State)
	}
	retry, err := a.route(context.Background(), call(protocol.RouteRetry, "hi", "", string(next.State)))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(retry.Targets, []string{"fast-m", "strong-m"}) || string(retry.State) != `{"model":"fast-m"}` {
		t.Errorf("the retry: targets %v, state %s; want the other model first and kept", retry.Targets, retry.State)
	}
}

func TestRouteWithOneModelForBothNamesItOnce(t *testing.T) {
	a := &auto{s: settings{strong: "same", fast: "same", longPrompt: 10}}
	res, err := a.route(context.Background(), call(protocol.RouteRetry, "plan", "same", ""))
	if err != nil || !slices.Equal(res.Targets, []string{"same"}) {
		t.Errorf("targets %v, error %v; want the one model once", res.Targets, err)
	}
}

func TestConfigure(t *testing.T) {
	a := &auto{}
	for _, tc := range []struct {
		name     string
		settings string
		want     settings
		err      string
	}{
		{"empty settings take the defaults", `{}`, settings{defaultStrong, defaultFast, defaultLongPrompt}, ""},
		{"every setting", `{"strong":"a","fast":"b","long_prompt":5}`, settings{"a", "b", 5}, ""},
		{"one setting", `{"fast":"b"}`, settings{defaultStrong, "b", defaultLongPrompt}, ""},
		{"an empty model", `{"strong":""}`, settings{}, "strong is"},
		{"a model with a space around it", `{"fast":" b"}`, settings{}, "fast is"},
		{"a zero long_prompt", `{"long_prompt":0}`, settings{}, "long_prompt is 0"},
		{"settings that are not an object", `[1]`, settings{}, "cannot unmarshal"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := a.configure(context.Background(), json.RawMessage(tc.settings))
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("error %v, want one containing %q", err, tc.err)
				}
				return
			}
			if err != nil || a.s != tc.want {
				t.Errorf("settings %+v, error %v; want %+v", a.s, err, tc.want)
			}
		})
	}
}

func TestConfigureKeepsTheSettingsWhenRefused(t *testing.T) {
	a := &auto{}
	if err := a.configure(context.Background(), json.RawMessage(`{"fast":"b"}`)); err != nil {
		t.Fatal(err)
	}
	if err := a.configure(context.Background(), json.RawMessage(`{"fast":""}`)); err == nil {
		t.Fatal("empty fast model accepted")
	}
	if a.s.fast != "b" {
		t.Errorf("fast is %q after a refused change, want b", a.s.fast)
	}
}
