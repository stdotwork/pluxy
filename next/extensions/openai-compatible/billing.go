package main

import (
	"bytes"
	"encoding/json"
	"net/url"
	"strings"
	"unicode"

	"github.com/stdotwork/pluxy/next/llm"
)

const billingLinePrefix = "x-anthropic-billing-header:"

func isBillingLine(text string) bool {
	return strings.HasPrefix(strings.TrimLeftFunc(text, unicode.IsSpace), billingLinePrefix)
}

func keepsBillingLine(s settings) bool {
	u, err := url.Parse(s.BaseURL)
	return err == nil && strings.EqualFold(u.Hostname(), "api.anthropic.com")
}

func withoutBillingLine(items []llm.Item) []llm.Item {
	var out []llm.Item
	for i, it := range items {
		if it.Type != llm.ItemTypeMessage || it.Role != llm.RoleSystem {
			if out != nil {
				out = append(out, it)
			}
			continue
		}
		kept := make([]llm.Part, 0, len(it.Content))
		for _, p := range it.Content {
			if p.Type != llm.PartText || !isBillingLine(p.Text) {
				kept = append(kept, p)
			}
		}
		if len(kept) == len(it.Content) {
			if out != nil {
				out = append(out, it)
			}
			continue
		}
		if out == nil {
			out = append(make([]llm.Item, 0, len(items)), items[:i]...)
		}
		if len(kept) > 0 {
			it.Content = kept
			out = append(out, it)
		}
	}
	if out == nil {
		return items
	}
	return out
}

func withoutBillingBlock(body []byte) ([]byte, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		return nil, err
	}
	raw, ok := top["system"]
	if !ok {
		return body, nil
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		if !isBillingLine(text) {
			return body, nil
		}
		delete(top, "system")
		return marshalRaw(top)
	}
	var blocks []json.RawMessage
	if json.Unmarshal(raw, &blocks) != nil {
		return body, nil
	}
	kept := make([]json.RawMessage, 0, len(blocks))
	for _, b := range blocks {
		var block struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(b, &block) == nil && block.Type == "text" && isBillingLine(block.Text) {
			continue
		}
		kept = append(kept, b)
	}
	if len(kept) == len(blocks) {
		return body, nil
	}
	if len(kept) == 0 {
		delete(top, "system")
		return marshalRaw(top)
	}
	system, err := marshalRaw(kept)
	if err != nil {
		return nil, err
	}
	top["system"] = system
	return marshalRaw(top)
}

func marshalRaw(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}
