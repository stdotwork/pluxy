package main

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestOnlyOpenRouterIsTrustedToReportUSD(t *testing.T) {
	for url, want := range map[string]bool{
		"https://openrouter.ai/api/v1":       true,
		"https://OpenRouter.ai/api/v1":       true,
		"openrouter.ai/api/v1":               true,
		"https://api.openai.com/v1":          false,
		"https://openrouter.ai.evil.test/v1": false,
		"https://notopenrouter.ai/v1":        false,
		"https://api.openrouter.ai/v1":       false,
		"http://127.0.0.1:8080/v1":           false,
		"":                                   false,
	} {
		if got := profileOf(url).reportsUSD; got != want {
			t.Errorf("profileOf(%q).reportsUSD = %v, want %v", url, got, want)
		}
	}
}

func TestUsageWithCostReadsTheCostTheUpstreamReported(t *testing.T) {
	tokens := int64(9)
	for name, tc := range map[string]struct {
		raw  string
		want *float64
	}{
		"a cost":        {`{"prompt_tokens":9,"cost":0.25}`, f64(0.25)},
		"free":          {`{"prompt_tokens":9,"cost":0}`, f64(0)},
		"null":          {`{"prompt_tokens":9,"cost":null}`, nil},
		"a string":      {`{"prompt_tokens":9,"cost":"0.25"}`, nil},
		"not a cost":    {`{"prompt_tokens":9,"cost":{"a":1}}`, nil},
		"not given":     {`{"prompt_tokens":9}`, nil},
		"not an object": {`[1]`, nil},
	} {
		in := &llm.Usage{InputTokens: &tokens, Raw: json.RawMessage(tc.raw)}
		got := usageWithCost(in)
		if (got.CostUSD == nil) != (tc.want == nil) || got.CostUSD != nil && *got.CostUSD != *tc.want {
			t.Errorf("%s: cost %v, want %v", name, got.CostUSD, tc.want)
		}
		if got.InputTokens == nil || *got.InputTokens != 9 || in.CostUSD != nil {
			t.Errorf("%s: tokens or the caller's usage changed: %+v, %+v", name, got, in)
		}
	}
	if usageWithCost(nil) != nil {
		t.Error("nil usage became something")
	}
}

func TestOnlyAnAccountTrustedToReportUSDGetsTheCostOfAStreamThatBroke(t *testing.T) {
	broke := func() error {
		return &llm.Error{Code: llm.CodeUpstream, Message: "broke", Usage: &llm.Usage{Raw: json.RawMessage(`{"cost":0.5}`)}}
	}
	var e *llm.Error
	if err := (&reporting{costUSD: true}).costOnError(broke()); !errors.As(err, &e) || e.Message != "broke" || e.Usage.CostUSD == nil || *e.Usage.CostUSD != 0.5 {
		t.Errorf("an OpenRouter account: %v", err)
	}
	if err := (&reporting{}).costOnError(broke()); !errors.As(err, &e) || e.Usage.CostUSD != nil {
		t.Errorf("any other account: %v", err)
	}
	other := errors.New("other")
	if err := (&reporting{costUSD: true}).costOnError(other); err != other {
		t.Errorf("an error with no usage changed: %v", err)
	}
}

func TestWithReportedCostReadsTheCostOfAFinishAndOfAnError(t *testing.T) {
	fin := llm.Event{Type: llm.EventFinish, Usage: &llm.Usage{Raw: json.RawMessage(`{"cost":0.5}`)}}
	if got := withReportedCost(fin).Usage; got.CostUSD == nil || *got.CostUSD != 0.5 {
		t.Errorf("finish usage = %+v, want the cost", got)
	}
	failed := llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUpstream, Message: "x", Usage: fin.Usage}}
	got := withReportedCost(failed)
	if got.Error.Usage.CostUSD == nil || got.Error.Message != "x" || failed.Error.Usage.CostUSD != nil {
		t.Errorf("error = %+v, original %+v", got.Error, failed.Error)
	}
	if got := withReportedCost(llm.Event{Type: llm.EventTextDelta}); got.Usage != nil || got.Error != nil {
		t.Errorf("an event without usage changed: %+v", got)
	}
}

func f64(v float64) *float64 { return &v }

func TestACompactionReplyKeepsTheCostForAnAccountTrustedToReportUSD(t *testing.T) {
	raw := `{"id":"c1","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"summary"},"finish_reason":"stop"}],"usage":{"prompt_tokens":4,"completion_tokens":2,"cost":0.125}}`
	_, usage, err := compactionReply([]byte(raw), "m", 1)
	if err != nil {
		t.Fatal(err)
	}
	if usage == nil || usage.CostUSD != nil {
		t.Fatalf("the decoder gave usage %+v, want none of the cost until the account is known to report USD", usage)
	}
	if got := usageWithCost(usage); got.CostUSD == nil || *got.CostUSD != 0.125 || got.InputTokens == nil || *got.InputTokens != 4 {
		t.Errorf("usage with the cost = %+v", got)
	}
}
