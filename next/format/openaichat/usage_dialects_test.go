package openaichat

import (
	"encoding/json"
	"testing"
)

func TestDecodeUsageVendorDialects(t *testing.T) {
	for name, tc := range map[string]struct {
		usage             string
		cached, reasoning int64
	}{
		"openai nested": {
			`{"prompt_tokens":20,"completion_tokens":9,"prompt_tokens_details":{"cached_tokens":4},"completion_tokens_details":{"reasoning_tokens":3}}`, 4, 3,
		},
		"deepseek flat cache hits": {
			`{"prompt_tokens":20,"completion_tokens":9,"prompt_cache_hit_tokens":12,"prompt_cache_miss_tokens":8,"completion_tokens_details":{"reasoning_tokens":5}}`, 12, 5,
		},
		"sglang flat reasoning": {
			`{"prompt_tokens":20,"completion_tokens":9,"prompt_tokens_details":{"cached_tokens":6},"reasoning_tokens":7}`, 6, 7,
		},
		"nested wins over flat": {
			`{"prompt_tokens":20,"completion_tokens":9,"prompt_tokens_details":{"cached_tokens":4},"prompt_cache_hit_tokens":12,"completion_tokens_details":{"reasoning_tokens":3},"reasoning_tokens":7}`, 4, 3,
		},
	} {
		t.Run(name, func(t *testing.T) {
			u := decodeUsage(json.RawMessage(tc.usage))
			if u.CachedInputTokens == nil || *u.CachedInputTokens != tc.cached {
				t.Errorf("cached input tokens = %v, want %d", u.CachedInputTokens, tc.cached)
			}
			if u.ReasoningTokens == nil || *u.ReasoningTokens != tc.reasoning {
				t.Errorf("reasoning tokens = %v, want %d", u.ReasoningTokens, tc.reasoning)
			}
		})
	}
}

func TestDecodeUsageWithoutVendorFieldsReportsNone(t *testing.T) {
	u := decodeUsage(json.RawMessage(`{"prompt_tokens":20,"completion_tokens":9}`))
	if u.CachedInputTokens != nil || u.ReasoningTokens != nil {
		t.Errorf("cached %v, reasoning %v, want neither reported", u.CachedInputTokens, u.ReasoningTokens)
	}
}
