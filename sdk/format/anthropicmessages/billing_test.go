package anthropicmessages

import (
	"reflect"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestWithoutBillingLine(t *testing.T) {
	const line = "x-anthropic-billing-header: cc_version=2.1.354.0; cc_entrypoint=cli;"
	message := func(role string, texts ...string) llm.Item {
		it := llm.Item{Type: llm.ItemTypeMessage, Role: role}
		for _, text := range texts {
			it.Content = append(it.Content, llm.Part{Type: llm.PartText, Text: text})
		}
		return it
	}
	user := message(llm.RoleUser, line)
	cases := []struct {
		name        string
		items, want []llm.Item
	}{
		{"first block", []llm.Item{message(llm.RoleSystem, line, "keep"), user}, []llm.Item{message(llm.RoleSystem, "keep"), user}},
		{"leading space", []llm.Item{message(llm.RoleSystem, "\n "+line, "keep"), user}, []llm.Item{message(llm.RoleSystem, "keep"), user}},
		{"only block", []llm.Item{message(llm.RoleSystem, line), user}, []llm.Item{user}},
		{"one text", []llm.Item{message(llm.RoleSystem, line+"\r\n\nkeep\n more"), user}, []llm.Item{message(llm.RoleSystem, "keep\n more"), user}},
		{"blank rest", []llm.Item{message(llm.RoleSystem, line+"\n \n"), user}, []llm.Item{user}},
		{"named mid-text", []llm.Item{message(llm.RoleSystem, "about "+line), user}, []llm.Item{message(llm.RoleSystem, "about "+line), user}},
		{"no system", []llm.Item{user, message(llm.RoleAssistant, line)}, []llm.Item{user, message(llm.RoleAssistant, line)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			first := append([]llm.Part(nil), c.items[0].Content...)
			if got := WithoutBillingLine(c.items); !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
			if !reflect.DeepEqual(c.items[0].Content, first) {
				t.Errorf("the caller's items changed: %+v", c.items[0].Content)
			}
		})
	}
}
