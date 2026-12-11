package anthropicmessages

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
)

const foreignSearchDetail = "web search content Anthropic encrypted for another account, which Anthropic refuses"

// DropForeignSearch removes, from a Messages body, each web_search_tool_result holding an
// encrypted_content that owned reports false for, the server_tool_use that asked for it, each
// citation whose encrypted_index owned reports false for, and each message left with no content.
// Anthropic refuses encrypted search content from another account, so it takes none of these
// back. A nil owned leaves the body as it is.
func DropForeignSearch(body []byte, owned func(string) bool) ([]byte, []llm.Loss, error) {
	if owned == nil || !bytes.Contains(body, []byte("encrypted_")) {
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
	blocks := make([][]json.RawMessage, len(msgs))
	foreignCalls := map[string]bool{}
	for i, msg := range msgs {
		if json.Unmarshal(msg["content"], &blocks[i]) != nil {
			blocks[i] = nil
			continue
		}
		for _, b := range blocks[i] {
			if f := readBlock(b); f.Type == "web_search_tool_result" && foreignResult(f.Content, owned) {
				foreignCalls[f.ToolUseID] = true
			}
		}
	}
	var losses []llm.Loss
	kept := make([]map[string]json.RawMessage, 0, len(msgs))
	for i, msg := range msgs {
		if blocks[i] == nil {
			kept = append(kept, msg)
			continue
		}
		out := make([]json.RawMessage, 0, len(blocks[i]))
		changed := false
		for j, b := range blocks[i] {
			path := fmt.Sprintf("messages[%d].content[%d]", i, j)
			f := readBlock(b)
			switch {
			case f.Type == "web_search_tool_result" && foreignCalls[f.ToolUseID],
				f.Type == "server_tool_use" && foreignCalls[f.ID]:
				losses = append(losses, llm.Loss{Kind: llm.LossDropped, Path: path, Detail: foreignSearchDetail})
				changed = true
				continue
			case f.Type == "text":
				if cleaned, ok := withoutCitations(b, func(c json.RawMessage) bool { return foreignCitation(c, owned) }); ok {
					losses = append(losses, llm.Loss{Kind: llm.LossDropped, Path: path + ".citations", Detail: foreignSearchDetail})
					b, changed = cleaned, true
				}
			}
			out = append(out, b)
		}
		switch {
		case !changed:
			kept = append(kept, msg)
		case len(out) > 0:
			msg["content"], _ = json.Marshal(out)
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

func foreignResult(content json.RawMessage, owned func(string) bool) bool {
	var entries []struct {
		EncryptedContent string `json:"encrypted_content"`
	}
	if json.Unmarshal(content, &entries) != nil {
		return false
	}
	for _, e := range entries {
		if enc := strings.TrimSpace(e.EncryptedContent); enc != "" && !owned(e.EncryptedContent) {
			return true
		}
	}
	return false
}

func foreignCitation(raw json.RawMessage, owned func(string) bool) bool {
	var c struct {
		Type           string `json:"type"`
		EncryptedIndex string `json:"encrypted_index"`
	}
	return json.Unmarshal(raw, &c) == nil && c.Type == "web_search_result_location" &&
		strings.TrimSpace(c.EncryptedIndex) != "" && !owned(c.EncryptedIndex)
}
