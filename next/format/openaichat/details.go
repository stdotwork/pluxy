package openaichat

import (
	"encoding/base64"
	"encoding/json"
	"slices"

	"github.com/stdotwork/pluxy/next/format/internal/opaque"
	"github.com/stdotwork/pluxy/next/llm"
)

type DecodeOptions struct {
	ReasoningTag string
}

type reasoningDetail = map[string]json.RawMessage

type reasoningDetails struct {
	list   []reasoningDetail
	size   int
	tooBig bool
}

const (
	detailText        = "reasoning.text"
	detailSummary     = "reasoning.summary"
	maxCarriedDetails = opaque.MaxOpenAIEncryptedReasoning / 4 * 3
)

func (l *reasoningDetails) add(raw json.RawMessage) bool {
	if l.tooBig {
		return true
	}
	var entries []reasoningDetail
	if len(raw) == 0 || string(raw) == "null" || json.Unmarshal(raw, &entries) != nil {
		return true
	}
	l.size += len(raw)
	if l.size > maxCarriedDetails {
		l.list, l.tooBig = nil, true
		return false
	}
	for _, d := range entries {
		if d != nil {
			l.list = mergeDetail(l.list, d)
		}
	}
	return true
}

func (l *reasoningDetails) addWhole(raw json.RawMessage) bool {
	if len(raw) == 0 || string(raw) == "null" || json.Unmarshal(raw, &l.list) != nil {
		l.list = nil
		return true
	}
	if len(raw) > maxCarriedDetails {
		l.list = nil
		return false
	}
	l.list = slices.DeleteFunc(l.list, func(d reasoningDetail) bool { return d == nil })
	return true
}

func mergeDetail(list []reasoningDetail, d reasoningDetail) []reasoningDetail {
	if len(list) == 0 {
		return append(list, d)
	}
	last := list[len(list)-1]
	kind, lastKind := detailString(d, "type"), detailString(last, "type")
	switch {
	case kind == detailText && lastKind == detailText && detailString(last, "signature") == "":
		setDetailString(last, "text", detailString(last, "text")+detailString(d, "text"))
		for _, key := range []string{"signature", "format"} {
			if detailString(last, key) == "" && detailString(d, key) != "" {
				last[key] = d[key]
			}
		}
	case kind == detailSummary && lastKind == detailSummary:
		setDetailString(last, "summary", detailString(last, "summary")+detailString(d, "summary"))
		if detailString(last, "format") == "" && detailString(d, "format") != "" {
			last["format"] = d["format"]
		}
	default:
		return append(list, d)
	}
	return list
}

func detailString(d reasoningDetail, key string) string {
	var s string
	_ = json.Unmarshal(d[key], &s)
	return s
}

func setDetailString(d reasoningDetail, key, value string) {
	if value == "" {
		return
	}
	d[key], _ = json.Marshal(value)
}

func (l *reasoningDetails) take(tag string) *llm.Opaque {
	if len(l.list) == 0 {
		return nil
	}
	raw, err := json.Marshal(l.list)
	l.list = nil
	if err != nil {
		return nil
	}
	data := opaque.Tag(tag, base64.RawURLEncoding.EncodeToString(raw))
	if data == "" {
		return nil
	}
	return &llm.Opaque{Format: llm.FormatOpenAIChat, Data: data}
}

func carriedDetails(sig, tag string) []reasoningDetail {
	if tag == "" {
		return nil
	}
	got, blob, ok := opaque.Tagged(sig)
	if !ok || got != tag {
		return nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(blob)
	if err != nil {
		return nil
	}
	var list []reasoningDetail
	if json.Unmarshal(raw, &list) != nil {
		return nil
	}
	return list
}

func joinDetails(have, next []reasoningDetail) []reasoningDetail {
	if len(next) == 0 {
		return have
	}
	return append(mergeDetail(have, next[0]), next[1:]...)
}

func messagesSignature(o *llm.Origin) string {
	if o == nil || o.Format != llm.FormatAnthropicMessages {
		return ""
	}
	var block struct {
		Signature string `json:"signature"`
	}
	_ = json.Unmarshal(o.Raw, &block)
	return block.Signature
}
