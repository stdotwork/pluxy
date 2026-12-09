package opaque

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestClaudeSignature(t *testing.T) {
	cValid := base64.StdEncoding.EncodeToString([]byte{0x08, 0x01, 0x12, 0x02, 'h', 'i'})
	cBadSecond := base64.StdEncoding.EncodeToString([]byte{0x08, 0x80, 0x12, 0x00})
	cGemini := base64.StdEncoding.EncodeToString([]byte{0x0a, 0x04, 't', 'e', 's', 't'})
	for _, c := range []struct {
		name string
		sig  string
		want bool
	}{
		{"empty", "", false},
		{"E prefix base64", base64.StdEncoding.EncodeToString([]byte{0x12, 0xaa, 0x01, 0x0a, 0x48, 0x08, 0x01, 0x10, 0x01, 0x18, 0x02, 0x22}), true},
		{"R prefix base64", base64.StdEncoding.EncodeToString([]byte("D_claude_sig")), true},
		{"C valid protobuf", cValid, true},
		{"C raw base64", strings.TrimRight(cValid, "="), true},
		{"C bad varint byte", cBadSecond, false},
		{"C gemini protobuf", cGemini, false},
		{"wrong prefix", "gAAAAABpZ3VhcmQ", false},
		{"invalid base64", "E!notbase64", false},
	} {
		if got := ClaudeSignature(c.sig); got != c.want {
			t.Errorf("%s: ClaudeSignature(%q) = %v, want %v", c.name, c.sig, got, c.want)
		}
	}
}

func TestGeminiThoughtSignature(t *testing.T) {
	geminiSig := base64.StdEncoding.EncodeToString([]byte{0x0a, 0x05, 'h', 'e', 'l', 'l', 'o'})
	for _, c := range []struct {
		name string
		sig  string
		want bool
	}{
		{"valid padded", geminiSig, true},
		{"valid raw", strings.TrimRight(geminiSig, "="), true},
		{"minimal valid", "Cg==", true},
		{"claude E", "EqQBCkgIARABGAIiQ", false},
		{"openai", "gAAAAABpZ3VhcmQ", false},
		{"empty", "", false},
		{"bad base64", "C!notbase64", false},
		{"too long", strings.Repeat("C", MaxGeminiSignature+1), false},
	} {
		if got := GeminiThoughtSignature(c.sig); got != c.want {
			t.Errorf("%s: GeminiThoughtSignature = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestOpenAIEncryptedReasoning(t *testing.T) {
	validBytes := append([]byte{0x80}, make([]byte, 8+16+16+32)...)
	valid := base64.URLEncoding.EncodeToString(validBytes)
	badBlock := base64.URLEncoding.EncodeToString(append([]byte{0x80}, make([]byte, 8+16+17+32)...))
	short := base64.URLEncoding.EncodeToString(append([]byte{0x80}, make([]byte, 8+16+32)...))
	for _, c := range []struct {
		name string
		sig  string
		want bool
	}{
		{"valid fernet", valid, true},
		{"valid with router tag", valid + ".tag123", true},
		{"empty router tag", valid + ".", false},
		{"bad router tag char", valid + ".bad-tag", false},
		{"long router tag", valid + "." + strings.Repeat("a", 65), false},
		{"unaligned ciphertext", badBlock, false},
		{"too short", short, false},
		{"wrong prefix", "EqQBCkgIARABGAIiQ", false},
		{"empty", "", false},
	} {
		if got := OpenAIEncryptedReasoning(c.sig); got != c.want {
			t.Errorf("%s: OpenAIEncryptedReasoning = %v, want %v", c.name, got, c.want)
		}
	}
}
