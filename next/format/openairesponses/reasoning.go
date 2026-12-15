package openairesponses

import (
	"encoding/json"
	"fmt"

	opaquereasoning "github.com/stdotwork/pluxy/next/format/internal/opaque"
)

func IsEncryptedReasoning(s string) bool { return opaquereasoning.OpenAIEncryptedReasoning(s) }

func TagReasoning(tag, blob string) string { return opaquereasoning.Tag(tag, blob) }

func TaggedReasoning(s string) (tag, blob string, ok bool) { return opaquereasoning.Tagged(s) }

func IsCarriedReasoning(s string) bool {
	if IsEncryptedReasoning(s) {
		return true
	}
	_, _, ok := TaggedReasoning(s)
	return ok
}

func untagged(s string) string {
	if _, blob, ok := TaggedReasoning(s); ok {
		return blob
	}
	return s
}

func reasoningSignature(item json.RawMessage) string {
	var it struct {
		Type             string `json:"type"`
		EncryptedContent string `json:"encrypted_content"`
	}
	if json.Unmarshal(item, &it) != nil || it.Type != "reasoning" {
		return ""
	}
	return it.EncryptedContent
}

func ReasoningSignatures(raw json.RawMessage) map[string]string {
	out := map[string]string{}
	outputItems(raw, func(i int, item json.RawMessage) {
		if s := reasoningSignature(item); s != "" {
			out[fmt.Sprintf("output[%d].encrypted_content", i)] = s
		}
	})
	return out
}
