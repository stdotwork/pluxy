package main

import (
	"bytes"
	"encoding/json"
	"errors"

	"github.com/stdotwork/pluxy/internal/jsonscan"
	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
)

func keepsBillingLine(s settings) bool {
	return s.profile().name() == "api.anthropic.com"
}

var errNotObject = errors.New("the request body is not a JSON object")

func withoutBillingBlock(body []byte) ([]byte, error) {
	members, ok := jsonscan.Object(body)
	if !ok {
		return nil, errNotObject
	}
	at := -1
	for i, m := range members {
		if isKey(m.Key, "system") {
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
		if isKey(m.Key, "system") {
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

func isKey(key []byte, name string) bool {
	if string(key) == `"`+name+`"` {
		return true
	}
	if bytes.IndexByte(key, '\\') < 0 {
		return false
	}
	unquoted, ok := jsonscan.Unquote(key)
	return ok && unquoted == name
}

func systemWithoutBilling(raw []byte) (system []byte, keep bool, err error) {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		rest, found := anthropicmessages.CutBillingLine(text)
		if !found {
			return raw, true, nil
		}
		if rest == "" {
			return nil, false, nil
		}
		system, err = marshalRaw(rest)
		return system, err == nil, err
	}
	var blocks []json.RawMessage
	if json.Unmarshal(raw, &blocks) != nil {
		return raw, true, nil
	}
	kept, cut := make([]json.RawMessage, 0, len(blocks)), false
	for _, b := range blocks {
		var block struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(b, &block) == nil && block.Type == "text" {
			if rest, found := anthropicmessages.CutBillingLine(block.Text); found {
				cut = true
				if rest == "" {
					continue
				}
				if b, err = withText(b, rest); err != nil {
					return nil, false, err
				}
			}
		}
		kept = append(kept, b)
	}
	if !cut {
		return raw, true, nil
	}
	if len(kept) == 0 {
		return nil, false, nil
	}
	system, err = marshalRaw(kept)
	return system, err == nil, err
}

func withText(block []byte, text string) ([]byte, error) {
	members, ok := jsonscan.Object(block)
	if !ok {
		return nil, errNotObject
	}
	value, err := marshalRaw(text)
	if err != nil {
		return nil, err
	}
	out := []byte{'{'}
	for i, m := range members {
		if i > 0 {
			out = append(out, ',')
		}
		out = append(append(out, m.Key...), ':')
		if isKey(m.Key, "text") {
			out = append(out, value...)
		} else {
			out = append(out, m.Value...)
		}
	}
	return append(out, '}'), nil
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
