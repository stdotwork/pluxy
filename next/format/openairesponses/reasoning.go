package openairesponses

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
)

const maxEncryptedReasoning = 32 << 20

func IsEncryptedReasoning(s string) bool {
	if len(s) > maxEncryptedReasoning || !strings.HasPrefix(s, "gAAAA") {
		return false
	}
	if head, tag, ok := strings.Cut(s, "."); ok {
		if !routerTag(tag) {
			return false
		}
		s = head
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
	if err != nil || len(b) < 1+8+16+16+32 || b[0] != 0x80 {
		return false
	}
	return (len(b)-1-8-16-32)%16 == 0
}

// TagReasoning marks blob as the encrypted reasoning of the provider named tag, for a client format
// whose signature field holds every provider's reasoning (a Messages thinking block's signature),
// so that only that provider is sent it back. It returns "" when tag is not 1 to 32 lower-case
// letters, digits or hyphens, or blob is not base64 text.
func TagReasoning(tag, blob string) string {
	if !reasoningTag(tag) || !taggableBlob(blob) {
		return ""
	}
	return tag + "#" + blob
}

// TaggedReasoning splits a signature made by TagReasoning into its tag and blob.
func TaggedReasoning(s string) (tag, blob string, ok bool) {
	tag, blob, ok = strings.Cut(s, "#")
	if !ok || !reasoningTag(tag) || !taggableBlob(blob) {
		return "", "", false
	}
	return tag, blob, true
}

// IsCarriedReasoning reports whether s is encrypted reasoning a client format may carry as a
// signature: OpenAI's (IsEncryptedReasoning) or one made by TagReasoning.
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

func reasoningTag(s string) bool {
	if s == "" || len(s) > 32 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

func taggableBlob(s string) bool {
	if s == "" || len(s) > maxEncryptedReasoning {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("+/-_=.", c) >= 0) {
			return false
		}
	}
	return true
}

func routerTag(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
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
