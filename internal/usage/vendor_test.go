package usage

import (
	"encoding/json"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestVendorExamples(t *testing.T) {
	for _, c := range []struct {
		name, provider, model, tier        string
		rates                              Rates
		input, output, cached, write, hour int64
		raw, finish                        string
		want                               float64
	}{
		{"Claude mixed cache and search", "anthropic", "claude-sonnet-4-6", "", Rates{Input: 3, Output: 15, CacheRead: f64(.30), CacheWrite: f64(3.75), CacheWrite1h: f64(6)}, 20000, 1000, 10000, 6000, 2000, `{"server_tool_use":{"web_search_requests":2}}`, "", .077},
		{"OpenAI priority", "openai", "gpt-6.2-sol", "priority", Rates{Input: 2, Output: 10, CacheRead: f64(.10)}, 10000, 1000, 5000, 0, 0, "", "", .041},
		{"Batch", "anthropic", "claude-sonnet-4-6", "", Rates{Input: 3, Output: 15}, 10000, 1000, 0, 0, 0, `{"service_tier":"batch"}`, "", .0225},
		{"OpenAI image", "openai", "gpt-image-1", "", Rates{Input: 5, Output: 40, CacheRead: f64(1.25)}, 1200, 1000, 0, 0, 0, `{"input_tokens_details":{"image_tokens":1000}}`, "", .051},
		{"OpenAI audio", "openai", "gpt-audio", "", Rates{Input: 2.5, Output: 10}, 2000, 2000, 0, 0, 0, `{"prompt_tokens_details":{"audio_tokens":1000},"completion_tokens_details":{"audio_tokens":1500}}`, "", .1355},
		{"Search and files", "openai", "gpt-5.4", "", Rates{Input: 2.5, Output: 15}, 1000, 500, 0, 0, 0, "", `{"response":{"output":[{"type":"web_search_call"},{"type":"file_search_call"}]}}`, .0225},
		{"Grok tools", "xai", "grok-4.7", "", Rates{Input: 2, Output: 6}, 1000, 500, 0, 0, 0, "", `{"output":[{"type":"web_search_call"},{"type":"code_interpreter_call"}]}`, .015},
	} {
		t.Run(c.name, func(t *testing.T) {
			u := &llm.Usage{InputTokens: &c.input, OutputTokens: &c.output, CachedInputTokens: &c.cached, CacheWriteInputTokens: &c.write, CacheWrite1hInputTokens: &c.hour, Raw: json.RawMessage(c.raw)}
			e := Event{Account: "paid", Tokens: TokensOf(u), ServiceTier: c.tier}
			e.NoteCharges(u, json.RawMessage(c.finish))
			e.Priced(Price{Provider: c.provider, Model: c.model, Rates: c.rates}, true)
			if e.CostUSD == nil || !near(*e.CostUSD, c.want) {
				t.Fatalf("got %v (%s), want %v", derefPrice(e.CostUSD), e.CostMissing, c.want)
			}
		})
	}
}
func derefPrice(v *float64) float64 {
	if v == nil {
		return -1
	}
	return *v
}

func TestServiceTierCosts(t *testing.T) {
	for _, tc := range []struct {
		model, provider, tier string
		want                  float64
	}{
		{"gemini-3.8-flash", "google", "priority", .027},
		{"gemini-3.8-flash", "google", "flex", .0075},
		{"gemini-3.8-flash", "google", "batch", .0075},
		{"grok-4.7", "xai", "batch", .012},
		{"grok-4.7", "xai", "priority", .03},
	} {
		p := Price{Model: tc.model, Provider: tc.provider, Rates: Rates{Input: .75, Output: 3.75}}
		e := Event{Account: "a", ServiceTier: tc.tier, Tokens: Tokens{Input: i64(10000), Output: i64(2000)}}
		e.Priced(p, true)
		if e.CostUSD == nil || !near(*e.CostUSD, tc.want) {
			t.Errorf("%s %s cost %v, want %v", tc.provider, tc.tier, derefPrice(e.CostUSD), tc.want)
		}
	}
}

func TestReceiptOverridesRequestedService(t *testing.T) {
	e := Event{ServiceTier: "priority"}
	e.NoteResponse(&llm.ResponseInfo{Translation: &llm.Translation{Losses: []llm.Loss{{Kind: llm.LossDropped, Path: "service_tier"}}}})
	if e.ServiceTier != "" {
		t.Error("a dropped service tier was charged")
	}
	e.NoteCharges(&llm.Usage{}, json.RawMessage(`{"response":{"service_tier":"priority"}}`))
	if e.ServiceTier != "priority" {
		t.Error("the provider's tier was ignored")
	}
}
