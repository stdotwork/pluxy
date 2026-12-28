package main

import (
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func replayedReasoning(field string) string {
	return `{"model":"m","messages":[
		{"role":"user","content":"q1"},
		{"role":"assistant","content":"a1","` + field + `":"think"},
		{"role":"user","content":"q2"}]}`
}

func TestReasoningFieldOnPassback(t *testing.T) {
	for _, c := range []struct {
		name, settings, sent, wantField string
	}{
		{"groq takes reasoning", `{"base_url":"https://api.groq.com/openai/v1"}`, "reasoning", "reasoning"},
		{"groq is not sent reasoning_content", `{"base_url":"https://api.groq.com/openai/v1"}`, "reasoning_content", "reasoning"},
		{"a self-hosted vLLM keeps reasoning", `{"base_url":"http://10.0.0.5:8000/v1"}`, "reasoning", "reasoning"},
		{"a host keeps reasoning_content", `{"base_url":"https://api.together.xyz/v1"}`, "reasoning_content", "reasoning_content"},
		{"together keeps reasoning", `{"base_url":"https://api.together.xyz/v1"}`, "reasoning", "reasoning"},
		{"deepseek takes reasoning_content", `{"base_url":"https://api.deepseek.com"}`, "reasoning", "reasoning_content"},
		{"moonshot takes reasoning_content", `{"base_url":"https://api.moonshot.ai/v1"}`, "reasoning", "reasoning_content"},
	} {
		t.Run(c.name, func(t *testing.T) {
			msgs, _, _ := shaped(t, c.settings, replayedReasoning(c.sent))
			got := msgs[1]
			if got[c.wantField] != "think" {
				t.Errorf("assistant message = %v, want %s: think", got, c.wantField)
			}
			for _, other := range []string{"reasoning", "reasoning_content"} {
				if _, ok := got[other]; ok && other != c.wantField {
					t.Errorf("assistant message = %v, want no %s", got, other)
				}
			}
		})
	}
}

func TestReasoningFieldOnPassbackOff(t *testing.T) {
	for _, field := range []string{"reasoning", "reasoning_content"} {
		for _, settings := range []string{
			`{"base_url":"https://api.mistral.ai/v1"}`,
			`{"base_url":"https://example.test/v1","reasoning_passback":false}`,
		} {
			msgs, _, _ := shaped(t, settings, replayedReasoning(field))
			if _, ok := msgs[1][field]; ok {
				t.Errorf("%s with %s: assistant message = %v, want no reasoning", settings, field, msgs[1])
			}
		}
	}
}

func TestReasoningFieldOnOpenRouter(t *testing.T) {
	settings := `{"base_url":"https://openrouter.ai/api/v1"}`
	deepseek := `{"model":"deepseek/deepseek-v3.2",` + replayedReasoning("reasoning")[len(`{"model":"m",`):]
	msgs, _, _ := shaped(t, settings, deepseek)
	if msgs[1]["reasoning_content"] != "think" || msgs[1]["reasoning"] != nil {
		t.Errorf("DeepSeek model: assistant message = %v, want reasoning_content: think", msgs[1])
	}
	withDetails := strings.Replace(replayedReasoning("reasoning"), `"reasoning":"think"`, `"reasoning":"think","reasoning_details":[{"type":"reasoning.text","text":"think","signature":"sig"}]`, 1)
	msgs, _, _ = shaped(t, settings, withDetails)
	if msgs[1]["reasoning"] != "think" || msgs[1]["reasoning_content"] != nil {
		t.Errorf("another model: assistant message = %v, want reasoning: think as sent", msgs[1])
	}
}

func TestOpenRouterReplaysReasoningOnlyWithItsDetails(t *testing.T) {
	openRouter := `{"base_url":"https://openrouter.ai/api/v1"}`
	details := `[{"type":"reasoning.text","text":"think","signature":"sig","format":"anthropic-claude-v1","index":0}]`
	for _, c := range []struct {
		name, settings, model, sent string
		kept                        bool
	}{
		{"no details", openRouter, "anthropic/claude-sonnet-4.5", `"reasoning_content":"think"`, false},
		{"no details, reasoning field", openRouter, "anthropic/claude-sonnet-4.5", `"reasoning":"think"`, false},
		{"escaped reasoning without details", openRouter, "anthropic/claude-sonnet-4.5", `"r\u0065asoning":"think"`, false},
		{"empty details", openRouter, "anthropic/claude-sonnet-4.5", `"reasoning":"think","reasoning_details":[]`, false},
		{"with details", openRouter, "anthropic/claude-sonnet-4.5", `"reasoning":"think","reasoning_details":` + details, true},
		{"deepseek model", openRouter, "deepseek/deepseek-v3.2", `"reasoning_content":"think"`, true},
		{"passback setting on", `{"base_url":"https://openrouter.ai/api/v1","reasoning_passback":true}`, "anthropic/claude-sonnet-4.5", `"reasoning_content":"think"`, true},
		{"another host", `{"base_url":"https://api.together.xyz/v1"}`, "anthropic/claude-sonnet-4.5", `"reasoning_content":"think"`, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			body := `{"model":"` + c.model + `","messages":[{"role":"user","content":"q1"},{"role":"assistant","content":"a1",` + c.sent + `},{"role":"user","content":"q2"}]}`
			msgs, _, tr := shaped(t, c.settings, body)
			kept := msgs[1]["reasoning"] == "think" || msgs[1]["reasoning_content"] == "think"
			if kept != c.kept {
				t.Errorf("assistant message = %v, reasoning kept %v, want %v", msgs[1], kept, c.kept)
			}
			dropped := false
			for _, l := range tr.Losses {
				if l.Kind == llm.LossDropped && strings.HasPrefix(l.Path, "messages[1].reasoning") {
					dropped = true
				}
			}
			if dropped == c.kept {
				t.Errorf("losses = %+v, want a dropped loss only when the reasoning is left out", tr.Losses)
			}
			if c.kept && strings.Contains(c.sent, "reasoning_details") && msgs[1]["reasoning_details"] == nil {
				t.Errorf("assistant message = %v, want its reasoning_details kept", msgs[1])
			}
		})
	}
}

func TestBlankReasoningIsSentUnderTheHostsField(t *testing.T) {
	msgs, _, _ := shaped(t, `{"base_url":"https://api.groq.com/openai/v1","reasoning_passback":true}`, toolTurnRequest)
	for i, m := range msgs {
		if _, ok := m["reasoning_content"]; ok {
			t.Errorf("message %d = %v, want no reasoning_content for Groq", i, m)
		}
	}
	if msgs[3]["reasoning"] != " " {
		t.Errorf("answer turn = %v, want a blank reasoning", msgs[3])
	}
}

func TestPassbackOnTakesReasoningAsReasoningContent(t *testing.T) {
	msgs, _, _ := shaped(t, `{"base_url":"https://example.test/v1","reasoning_passback":true}`, replayedReasoning("reasoning"))
	if msgs[1]["reasoning_content"] != "think" || msgs[1]["reasoning"] != nil {
		t.Errorf("assistant message = %v, want reasoning_content: think", msgs[1])
	}
}

func TestRenameLeavesAReasoningThatIsNotText(t *testing.T) {
	body := `{"model":"m","messages":[{"role":"user","content":"q"},{"role":"assistant","content":"a","reasoning":{"x":1}},{"role":"user","content":"q2"}]}`
	msgs, _, _ := shaped(t, `{"base_url":"https://api.deepseek.com"}`, body)
	if msgs[1]["reasoning"] == nil {
		t.Errorf("assistant message = %v, want the object kept", msgs[1])
	}
}
