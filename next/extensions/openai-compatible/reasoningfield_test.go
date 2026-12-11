package main

import "testing"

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
	msgs, _, _ = shaped(t, settings, replayedReasoning("reasoning"))
	if msgs[1]["reasoning"] != "think" || msgs[1]["reasoning_content"] != nil {
		t.Errorf("another model: assistant message = %v, want reasoning: think as sent", msgs[1])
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
