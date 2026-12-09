package opaque

import (
	"encoding/base64"
	"strings"
)

const (
	maxGeminiSignature          = 1 << 20
	MaxOpenAIEncryptedReasoning = 32 << 20
)

func ClaudeSignature(sig string) bool {
	if sig == "" || (sig[0] != 'E' && sig[0] != 'R' && sig[0] != 'C') {
		return false
	}
	b, err := base64.StdEncoding.DecodeString(sig)
	if err != nil {
		if b, err = base64.RawStdEncoding.DecodeString(sig); err != nil {
			return false
		}
	}
	return sig[0] != 'C' || (len(b) > 2 && b[0] == 0x08 && b[1] < 0x80 && b[2] == 0x12)
}

func GeminiThoughtSignature(s string) bool {
	if s == "" || len(s) > maxGeminiSignature || s[0] != 'C' {
		return false
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		b, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(s, "="))
	}
	return err == nil && len(b) > 0 && b[0] == 0x0a
}

func OpenAIEncryptedReasoning(s string) bool {
	if len(s) > MaxOpenAIEncryptedReasoning || !strings.HasPrefix(s, "gAAAA") {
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
