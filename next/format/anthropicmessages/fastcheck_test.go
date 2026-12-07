package anthropicmessages

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/jsonscan"
	"github.com/stdotwork/pluxy/next/llm"
)

var fastPathBodies = []string{
	`{"messages":[{"role":"assistant","content":[{"type":"thinking","thinking":"x","signature":"sig"}]}]}`,
	`{"messages":[{"role":"assistant","content":[{"type":"thinking","thinking":"x","signature":"EqQBCgIYAhIM"}]}]}`,
	`{"messages":[{"role":"assistant","content":[{"type":"thinking","thinking":"x"}]}]}`,
	`{"messages":[{"role":"assistant","content":[{"type":"thinking","thinking":"x","signature":null}]}]}`,
	`{"messages":[{"role":"assistant","content":[{"type":"thinking","thinking":"x","signature":7}]}]}`,
	`{"messages":[{"role":"assistant","content":[{"type":"thinkin\u0067","signature":"sig"}]}]}`,
	`{"messages":[{"role":"assistant","content":[{"\u0074ype":"thinking","signature":"sig"}]}]}`,
	`{"messages":[{"role":"assistant","content":[{"Type":"thinking","signature":"sig"}]}]}`,
	`{"messages":[{"role":"assistant","content":[{"type":"thinking","Signature":"sig","signature":"EqQBCgIYAhIM"}]}]}`,
	`{"messages":[{"role":"assistant","content":[{"type":"thinking","signature":"EqQBCgIYAhIM","signature":"sig"}]}]}`,
	`{"messages":[{"role":"assistant","content":[{"type":"thinking","signature":"grok#R3Jvaw"}]}]}`,
	`{"messages":[{"role":"assistant","content":[{"type":"thinking","signature":"grok\u0023R3Jvaw"}]}]}`,
	`{"messages":[{"role":"assistant","content":[{"type":"thinking","signature":"grok#R3Jvaw","signature":"EqQBCgIYAhIM"}]}]}`,
	`{"messages":[{"role":"assistant","content":[{"type":"thinking","signature":"sig"}],"content":"x"}]}`,
	`{"messages":[{"role":"assistant","content":"x","content":[{"type":"thinking","signature":"sig"}]}]}`,
	`{"messages":[null,{"role":"assistant","content":[{"type":"thinking","signature":"sig"}]}]}`,
	`{"messages":["x",{"role":"assistant","content":[{"type":"thinking","signature":"sig"}]}]}`,
	`{"messages":[{"role":"assistant","content":["x",null,{"type":"thinking","signature":"sig"}]}]}`,
	`{"\u006dessages":[{"role":"assistant","content":[{"type":"thinking","signature":"sig"}]}]}`,
	`{"messages":[{"role":"user","content":"hi"}],"temperature":0.5,"top_p":0.9}`,
	`{"messages":[{"role":"user","content":"hi"}],"temperature":null,"top_p":null}`,
	`{"messages":[{"role":"user","content":"hi"}],"temp\u0065rature":0.5}`,
	`{"messages":[{"role":"user","content":"hi"}],"top_p":0.5,"top_p":null}`,
	`{"messages":[{"role":"user","content":"hi"}],"temperature":"hot"}`,
	`{"tools":[{"name":"a","input_schema":{"type":"object","properties":{"a b":{"type":"string"}}}}]}`,
	`{"tools":[{"name":"a","input_schema":{"$schema":"x","type":"object","properties":{"ok_name":{"type":"string"}}}}]}`,
	`{"tools":[{"name":"a","input_schema":{"type":"object","properties":{"a\u0020b":{"type":"string"}}}}]}`,
	`{"tools":[{"name":"a","input_schema":{"type":"object","$defs":{"x":{"properties":{"[0]":{}}}}}}]}`,
	`{"tools":[{"name":"a","input_schema":{"type":"object","propert\u0069es":{"a b":{}}}}]}`,
	`{"tools":[{"name":"a","type":"web_search_20250305","input_schema":{"properties":{"a b":{}}}}]}`,
	`{"messages":[{"role":"user","content":[{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"name":"t","input_schema":{"properties":{"a b":{}}}}}}]}]}`,
	`{"messages":[{"role":"user","content":[{"type":"tool_use","id":"t","name":"t","input":{"properties":{"a b":1}}}]}]}`,
	`{"messages":[}`,
	`{"messages":[],"x":tru}`,
	`[]`,
	``,
	` {"messages" : [ { "role" : "assistant" , "content" : [ { "type" : "thinking" , "signature" : "sig" } ] } ] , "temperature" : 0.2 } `,
}

func changes(out []byte, losses []llm.Loss, err error, body []byte) bool {
	return err != nil || len(losses) > 0 || !bytes.Equal(out, body)
}

func TestFastChecksSkipOnlyBodiesLeftAsTheyAre(t *testing.T) {
	bodies := fastPathBodies
	for _, n := range []int{0, 3} {
		bodies = append(bodies, string(claudeCodeBody(n)))
	}
	for _, body := range bodies {
		b := []byte(body)
		for name, drop := range map[string]func(string) bool{"foreign": notClaudeSignature, "tagged": taggedSignature} {
			if out, losses, err := dropThinking(b, drop, ""); changes(out, losses, err, b) && !mayHoldThinking(b, drop) {
				t.Errorf("%s thinking check skipped a body the full step changes: %s", name, body)
			}
		}
		for _, model := range []string{"claude-sonnet-4-5", "claude-opus-4-7", "claude-unknown"} {
			if out, losses, err := dropRefusedSampling(b, model); changes(out, losses, err, b) && !maySetSampling(b) {
				t.Errorf("sampling check skipped a body the full step changes for %s: %s", model, body)
			}
		}
		if out, losses, err := fitToolSchemas(b); changes(out, losses, err, b) && jsonscan.Valid(b) && propertyNamesFit(b) {
			t.Errorf("property name check skipped a body the full step changes: %s", body)
		}
	}
}

func TestFastChecksPassBodiesThatNeedNothing(t *testing.T) {
	b := claudeCodeBody(3)
	if mayHoldThinking(b, notClaudeSignature) || mayHoldThinking(b, taggedSignature) || maySetSampling(b) || !jsonscan.Valid(b) || !propertyNamesFit(b) {
		t.Fatal("a body that needs no fitting took the full path")
	}
}

func claudeCodeBody(turns int) []byte {
	text := strings.Repeat("lorem ipsum ", 20)
	var msgs []any
	for i := range turns {
		msgs = append(msgs,
			map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": text}}},
			map[string]any{"role": "assistant", "content": []any{
				map[string]any{"type": "thinking", "thinking": text, "signature": "EqQBCgIYAhIM"},
				map[string]any{"type": "tool_use", "id": fmt.Sprintf("toolu_%04d", i), "name": "Bash", "input": map[string]any{"command": "ls"}},
			}},
			map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": fmt.Sprintf("toolu_%04d", i), "content": text}}},
		)
	}
	msgs = append(msgs, map[string]any{"role": "user", "content": "go on"})
	tools := []any{map[string]any{"name": "Bash", "input_schema": map[string]any{"$schema": "https://json-schema.org/draft/2020-12/schema", "type": "object", "properties": map[string]any{"command": map[string]any{"type": "string"}}}}}
	b, _ := json.Marshal(map[string]any{"model": "claude-sonnet-4-6", "max_tokens": 32000, "system": []any{map[string]any{"type": "text", "text": text, "cache_control": map[string]any{"type": "ephemeral"}}}, "tools": tools, "messages": msgs})
	return b
}
