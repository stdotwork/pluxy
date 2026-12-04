package anthropicmessages

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
)

// DropForeignThinking removes, from a Messages body bound for a Claude model, each thinking block
// whose signature Anthropic did not make, such as Gemini, Codex or Devin reasoning that pluxy
// handed to a Claude-format client, and each message left with no content. Anthropic refuses a
// thinking block with a signature it did not make.
func DropForeignThinking(body []byte, model string) ([]byte, []llm.Loss, error) {
	if !strings.HasPrefix(claudeName(model), "claude-") {
		return body, nil, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, nil, err
	}
	var msgs []map[string]json.RawMessage
	if json.Unmarshal(m["messages"], &msgs) != nil {
		return body, nil, nil
	}
	var losses []llm.Loss
	kept := make([]map[string]json.RawMessage, 0, len(msgs))
	for i, msg := range msgs {
		var blocks []json.RawMessage
		if json.Unmarshal(msg["content"], &blocks) != nil {
			kept = append(kept, msg)
			continue
		}
		signed := make([]json.RawMessage, 0, len(blocks))
		for j, b := range blocks {
			var t struct {
				Type      string `json:"type"`
				Signature string `json:"signature"`
			}
			if json.Unmarshal(b, &t) == nil && t.Type == "thinking" && !claudeSignature(t.Signature) {
				losses = append(losses, llm.Loss{Kind: llm.LossDropped, Path: fmt.Sprintf("messages[%d].content[%d]", i, j),
					Detail: "thinking without a signature Anthropic made, such as reasoning from another provider, which Anthropic refuses"})
				continue
			}
			signed = append(signed, b)
		}
		switch {
		case len(signed) == len(blocks):
			kept = append(kept, msg)
		case len(signed) > 0:
			msg["content"], _ = json.Marshal(signed)
			kept = append(kept, msg)
		}
	}
	if len(losses) == 0 {
		return body, nil, nil
	}
	var err error
	if m["messages"], err = json.Marshal(kept); err != nil {
		return nil, nil, err
	}
	out, err := json.Marshal(m)
	return out, losses, err
}
