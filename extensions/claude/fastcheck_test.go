package main

import (
	"bytes"
	"testing"
)

var cacheBodies = []string{
	`{"system":[{"type":"text","text":"s","cache_control":{"type":"ephemeral"}}],"messages":[{"role":"user","content":"hi"}]}`,
	`{"system":"s","messages":[{"role":"user","content":"hi"}]}`,
	`{"system":[{"type":"text","text":"s","cache_control":null}],"messages":[{"role":"user","content":"hi"}]}`,
	`{"cache_control":{"type":"ephemeral"},"messages":[{"role":"user","content":"hi"}]}`,
	`{"cache_control":null,"messages":[{"role":"user","content":"hi"}]}`,
	`{"tools":[{"name":"a","cache_control":{"type":"ephemeral"}},{"name":"b","cache_control":{"type":"ephemeral"}}],"system":[{"type":"text","text":"s","cache_control":{"type":"ephemeral"}}],"messages":[{"role":"user","content":[{"type":"text","text":"a","cache_control":{"type":"ephemeral"}},{"type":"text","text":"b","cache_control":{"type":"ephemeral"}}]}]}`,
	`{"cache_control":{"type":"ephemeral"},"system":[{"type":"text","text":"a","cache_control":{"type":"ephemeral"}},{"type":"text","text":"b","cache_control":{"type":"ephemeral"}},{"type":"text","text":"c","cache_control":{"type":"ephemeral"}}],"messages":[{"role":"user","content":[{"type":"text","text":"d","cache_control":{"type":"ephemeral"}}]}]}`,
	`{"system":[{"type":"text","text":"a","cache_control":{"type":"ephemeral"}},{"type":"text","text":"b","cache_control":{"type":"ephemeral","ttl":"1h"}}],"messages":[{"role":"user","content":"hi"}]}`,
	`{"system":[{"type":"text","text":"a","cache_control":{"type":"ephemeral","ttl":"1h"}},{"type":"text","text":"b","cache_control":{"type":"ephemeral"}}],"messages":[{"role":"user","content":"hi"}]}`,
	`{"cache_control":{"type":"ephemeral","ttl":"1h"},"system":[{"type":"text","text":"a","cache_control":{"type":"ephemeral"}}],"messages":[{"role":"user","content":"hi"}]}`,
	`{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":[{"type":"text","text":"x","cache_control":{"type":"ephemeral"}}]}]}]}`,
	`{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":[{"type":"text","text":"x","cache_control":{"type":"ephemeral"}},"y"]}]}]}`,
	`{"messages":[{"role":"user","content":[{"type":"text","text":"x","cache_control":{"type":"ephemeral"}},"y"]}]}`,
	`{"messages":[{"role":"user","content":[{"type":"text","text":"x","cache_control":{"type":"ephemeral"}}]},"y"]}`,
	`{"messages":[null,{"role":"user","content":[null,{"type":"text","text":"x","cache_control":{"type":"ephemeral"}}]}]}`,
	`{"messages":[{"role":"user","content":[{"type":"text","text":"x","cache_control":{"type":"ephemeral"}}],"content":"y"}]}`,
	`{"messages":[{"role":"user","content":[{"type":"text","text":"x","cache\u005fcontrol":{"type":"ephemeral"}}]}]}`,
	`{"messages":[{"role":"user","cache_control":{"type":"ephemeral"},"content":"x"}]}`,
	`{"messages":[{"role":"user","content":[{"type":"text","text":"x","cache_control":{"type":"ephemeral"},"cache_control":null}]}]}`,
	`{"\u0073ystem":[{"type":"text","text":"s","cache_control":{"type":"ephemeral"}}],"messages":[]}`,
	`{"messages":[}`,
	`{"messages":[],"x":tru}`,
	`[]`,
	`{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","cache_control":{"type":"ephemeral","ttl":"1h"},"content":[{"type":"text","text":"x","cache_control":{"type":"ephemeral"}}]}]}]}`,
	`{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":[{"type":"text","text":"x","cache_control":{"type":"ephemeral","ttl":"1h"}}],"cache_control":{"type":"ephemeral"}}]}]}`,
	`{"tools":[{"name":"a","cache_control":{"type":"ephemeral"}}],"system":[{"type":"text","text":"s","cache_control":{"type":"ephemeral","ttl":"1h"}}],"messages":[]}`,
	`{"system":[{"type":"text","text":"s","cache_control":{"type":"ephemeral","ttl":"1h"}}],"tools":[{"name":"a","cache_control":{"type":"ephemeral"}}],"messages":[]}`,
	`{"max_tokens":200000,"messages":[]}`,
	`{"max_tokens":1000,"messages":[]}`,
	`{"max_tokens":null,"messages":[]}`,
	`{"max_tokens":"200000","messages":[]}`,
	`{"max_\u0074okens":200000,"messages":[]}`,
	`{"max_tokens":200000,"max_tokens":1000}`,
	`{"max_tokens":200000,"thinking":{"type":"enabled","budget_tokens":190000}}`,
}

func TestFastChecksSkipOnlyBodiesLeftAsTheyAre(t *testing.T) {
	bodies := append(cacheBodies, string(bigClaudeBody(2)))
	for _, body := range bodies {
		b := []byte(body)
		for _, add := range []bool{true, false} {
			out, losses, err := refitCacheBreakpoints(b, cacheTTL1h, add)
			if (err != nil || len(losses) > 0 || !bytes.Equal(out, b)) && !mayRefitCache(b, add) {
				t.Errorf("cache check skipped a body the full step changes (add %v): %s", add, body)
			}
		}
		out, losses, err := clampTo(b, 64000)
		if (err != nil || len(losses) > 0 || !bytes.Equal(out, b)) && !mayExceed(b, 64000) {
			t.Errorf("max_tokens check skipped a body the full step changes: %s", body)
		}
	}
}

func TestFastChecksPassBodiesThatNeedNothing(t *testing.T) {
	b := bigClaudeBody(2)
	if mayRefitCache(b, true) || mayExceed(b, 64000) || !sameConversation(b, b) {
		t.Fatal("a body that needs no fitting took the full path")
	}
}
