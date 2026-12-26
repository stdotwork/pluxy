package anthropicmessages

import (
	"bytes"
	"encoding/json"
	"maps"
	"math/rand/v2"
	"strings"
	"testing"
)

var checkModels = []string{"claude-opus-4-6", "claude-sonnet-4-5", "claude-opus-4-5", "claude-haiku-4-5", "claude-opus-5-5"}

func pick[T any](r *rand.Rand, list []T) T { return list[r.IntN(len(list))] }

func randomConversation(r *rand.Rand) []byte {
	var b strings.Builder
	b.WriteString(`{"model":"m","max_tokens":10`)
	b.WriteString(pick(r, []string{"", `,"thinking":{"type":"enabled","budget_tokens":2048}`, `,"thinking":{"type":"adaptive"}`, `,"thinking":{"type":"disabled"}`}))
	b.WriteString(`,"messages":[`)
	for i := range r.IntN(7) {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(randomMessage(r))
	}
	b.WriteString("]}")
	return []byte(b.String())
}

func randomMessage(r *rand.Rand) string {
	role := pick(r, []string{`"user"`, `"assistant"`, `"user"`, `"assistant"`, `"user"`, `"assistant"`, `"system"`, `"us\u0065r"`, `1`})
	content := pick(r, []string{`"hi"`, `" "`, `"\u0020\n"`, `""`, `null`, `{}`, `[]`, "", "blocks", "blocks", "blocks", "blocks"})
	if content == "blocks" {
		var blocks []string
		for range 1 + r.IntN(4) {
			blocks = append(blocks, randomBlock(r))
		}
		content = "[" + strings.Join(blocks, ",") + "]"
	}
	head := pick(r, []string{`"role":`, `"role":`, `"role":`, `"Role":`, `"role":"user","role":`})
	if content == "" {
		return "{" + head + role + "}"
	}
	return "{" + head + role + `,"content":` + content + "}"
}

func randomBlock(r *rand.Rand) string {
	id := pick(r, []string{`"a"`, `"b"`, `"a"`, `"b"`, `"c"`, `""`, `"\u0061"`, `1`, `"é"`})
	return pick(r, []string{
		`{"type":"text","text":"x"}`, `{"type":"text","text":" "}`, `{"type":"text","text":"\t\u3000"}`, `{"type":"text"}`,
		`{"type":"text","text":null}`, `{"type":"text","text":"x","citations":[]}`, `{"type":"text","text":1}`,
		`{"type":"tool_use","id":` + id + `,"name":"t","input":{}}`, `{"type":"tool_use","id":` + id + `,"name":"t","input":{}}`,
		`{"type":"tool_use","name":"t","input":{}}`,
		`{"type":"tool_result","tool_use_id":` + id + `,"content":"ok"}`, `{"type":"tool_result","tool_use_id":` + id + `,"content":"ok"}`,
		`{"type":"tool_result","content":"ok"}`, `{"type":"tool_result","tool_use_id":` + id + `,"content":""}`,
		`{"type":"thinking","thinking":"t","signature":"s"}`, `{"type":"redacted_thinking","data":"d"}`,
		`{"type":"server_tool_use","id":"s1","name":"web_search","input":{}}`,
		`{"type":"web_search_tool_result","tool_use_id":"s1","content":[{"type":"web_search_result","encrypted_content":""}]}`,
		`{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AA=="}}`,
		`"str"`, `null`, `{}`, `{"Type":"text","text":"x"}`, `{"type":"tool_use","type":"text","id":"a"}`,
		`{"type":"t\u0065xt","text":" "}`, `{"type":1}`, `{"type":"tool_use","id":` + id + `,"ID":"z"}`,
	})
}

func TestTurnCheckNeverHidesARepair(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	clean := 0
	for range 40000 {
		clean += checkTurns(t, randomConversation(r))
	}
	if clean < 2000 {
		t.Fatalf("only %d conversations passed the check, too few to test it", clean)
	}
}

func FuzzTurnCheckNeverHidesARepair(f *testing.F) {
	r := rand.New(rand.NewPCG(3, 4))
	for range 50 {
		f.Add(randomConversation(r))
	}
	f.Fuzz(func(t *testing.T, body []byte) { checkTurns(t, body) })
}

func checkTurns(t *testing.T, body []byte) int {
	t.Helper()
	var m map[string]json.RawMessage
	if json.Unmarshal(body, &m) != nil {
		return 0
	}
	clean := 0
	for _, model := range checkModels {
		if !turnsNeedNoRepair(m["messages"], model) {
			continue
		}
		clean++
		out, losses, err := repairMessages(body, maps.Clone(m), model)
		if err != nil || len(losses) > 0 || !bytes.Equal(out, body) {
			t.Fatalf("%s on %s: the check found nothing to repair, but repairing gave %v %v\n%s", model, body, losses, err, out)
		}
	}
	return clean
}

func TestHistoryCheckNeverHidesAFit(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	clean := 0
	for range 40000 {
		clean += checkHistory(t, randomConversation(r))
	}
	if clean < 2000 {
		t.Fatalf("only %d conversations passed the check, too few to test it", clean)
	}
}

func FuzzHistoryCheckNeverHidesAFit(f *testing.F) {
	r := rand.New(rand.NewPCG(7, 8))
	for range 50 {
		f.Add(randomConversation(r))
	}
	f.Fuzz(func(t *testing.T, body []byte) { checkHistory(t, body) })
}

func checkHistory(t *testing.T, body []byte) int {
	t.Helper()
	var m map[string]json.RawMessage
	if json.Unmarshal(body, &m) != nil {
		return 0
	}
	clean := 0
	for _, model := range checkModels {
		rules, ok := rulesFor(model)
		if !ok {
			t.Fatalf("no thinking rules for %s", model)
		}
		f := &fitter{m: maps.Clone(m), r: rules}
		if _, typ := f.thinking(); !historyNeedsNoFit(f.m["messages"], model, typ, thinkingOn(f.m["thinking"])) {
			continue
		}
		clean++
		if err := f.fitHistory(model); err != nil || len(f.losses) > 0 || !bytes.Equal(f.m["messages"], m["messages"]) {
			t.Fatalf("%s on %s: the check found nothing to fit, but fitting gave %v %v", model, body, f.losses, err)
		}
	}
	return clean
}

func TestChecksPassAToolLoop(t *testing.T) {
	body := []byte(`{"model":"m","max_tokens":10,"thinking":{"type":"enabled","budget_tokens":2048},"messages":[` +
		`{"role":"user","content":[{"type":"text","text":"<system-reminder>x</system-reminder>"},{"type":"text","text":"Fix the test."}]},` +
		`{"role":"assistant","content":[{"type":"thinking","thinking":"t","signature":"s"},{"type":"text","text":"Reading."},{"type":"tool_use","id":"toolu_1","name":"Read","input":{}}]},` +
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":[{"type":"text","text":"code"}],"cache_control":{"type":"ephemeral"}}]}]}`)
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatal(err)
	}
	for _, model := range checkModels {
		if !turnsNeedNoRepair(m["messages"], model) {
			t.Errorf("%s: a well-formed tool loop failed the turn check", model)
		}
		if !historyNeedsNoFit(m["messages"], model, "enabled", true) {
			t.Errorf("%s: a well-formed tool loop failed the history check", model)
		}
	}
}
