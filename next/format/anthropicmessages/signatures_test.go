package anthropicmessages

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestDropForeignThinking(t *testing.T) {
	const in = `{"model":"m","messages":[{"role":"user","content":"a"},` +
		`{"role":"assistant","content":[{"type":"thinking","thinking":"x","signature":"gAAAAABpZ2V4"},{"type":"thinking","thinking":"g","signature":"grok#R3JvayBibG9i"}]},` +
		`{"role":"user","content":"b"},` +
		`{"role":"assistant","content":[{"type":"thinking","thinking":"y","signature":""},{"type":"redacted_thinking","data":"zz"},{"type":"thinking","thinking":"z","signature":"EqQBCkgIBxAB"},{"type":"text","text":"c"}]}]}`
	for _, c := range []struct {
		model, want string
		losses      []string
	}{
		{"claude-opus-4-6", `{"model":"m","messages":[{"role":"user","content":"a"},{"role":"user","content":"b"},` +
			`{"role":"assistant","content":[{"type":"redacted_thinking","data":"zz"},{"type":"thinking","thinking":"z","signature":"EqQBCkgIBxAB"},{"type":"text","text":"c"}]}]}`,
			[]string{"messages[1].content[0]", "messages[1].content[1]", "messages[3].content[0]"}},
		{"us.anthropic.claude-sonnet-4-5", "", []string{"messages[1].content[0]", "messages[1].content[1]", "messages[3].content[0]"}},
		{"glm-5", strings.Replace(in, `,{"type":"thinking","thinking":"g","signature":"grok#R3JvayBibG9i"}`, "", 1), []string{"messages[1].content[1]"}},
	} {
		out, losses, err := DropForeignThinking([]byte(in), c.model)
		if err != nil {
			t.Fatal(err)
		}
		if c.want != "" {
			var got, want any
			_ = json.Unmarshal(out, &got)
			_ = json.Unmarshal([]byte(c.want), &want)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s:\n got %s\nwant %s", c.model, out, c.want)
			}
		}
		var paths []string
		for _, l := range losses {
			if l.Kind != llm.LossDropped {
				t.Errorf("%s: loss %+v, want dropped", c.model, l)
			}
			paths = append(paths, l.Path)
		}
		if !reflect.DeepEqual(paths, c.losses) {
			t.Errorf("%s: losses %q, want %q", c.model, paths, c.losses)
		}
	}
}
