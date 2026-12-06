package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"unicode"

	"github.com/stdotwork/pluxy/next/internal/jsonscan"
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

var errNotObject = errors.New("the request body is not a JSON object")

func withoutBillingBlock(body []byte) ([]byte, error) {
	members, ok := jsonscan.Object(body)
	if !ok {
		return nil, errNotObject
	}
	at := -1
	for i, m := range members {
		if isSystemKey(m.Key) {
			at = i
		}
	}
	if at < 0 {
		return body, nil
	}
	system, keep, err := systemWithoutBilling(members[at].Value)
	if err != nil {
		return nil, err
	}
	if keep && bytes.Equal(system, members[at].Value) {
		return body, nil
	}
	out := make([]byte, 0, len(body))
	out = append(out, '{')
	for i, m := range members {
		value := m.Value
		if isSystemKey(m.Key) {
			if i != at || !keep {
				continue
			}
			value = system
		}
		if len(out) > 1 {
			out = append(out, ',')
		}
		out = append(out, m.Key...)
		out = append(out, ':')
		out = append(out, value...)
	}
	return append(out, '}'), nil
}

func isSystemKey(key []byte) bool {
	if string(key) == `"system"` {
		return true
	}
	if bytes.IndexByte(key, '\\') < 0 {
		return false
	}
	name, ok := jsonscan.Unquote(key)
	return ok && name == "system"
}

func systemWithoutBilling(raw []byte) (system []byte, keep bool, err error) {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return raw, !isBillingLine(text), nil
	}
	var blocks []json.RawMessage
	if json.Unmarshal(raw, &blocks) != nil {
		return raw, true, nil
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
		return raw, true, nil
	}
	if len(kept) == 0 {
		return nil, false, nil
	}
	system, err = marshalRaw(kept)
	return system, err == nil, err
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
