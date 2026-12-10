package geminigenerate

import (
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestMalformedKeepsNoCutCredential(t *testing.T) {
	const secret = "sk-malformed-cut-0123456789abcdef"
	r := protocol.NewRedactor(&protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: secret})
	cases := []struct {
		name string
		data []byte
	}{
		{"straddling", []byte(strings.Repeat("x", maxErrorRaw-10) + secret + strings.Repeat("y", 4096))},
		{"just_before", []byte(strings.Repeat("x", maxErrorRaw-len(secret)) + secret + strings.Repeat("y", 4096))},
		{"just_after", []byte(strings.Repeat("x", maxErrorRaw) + secret + strings.Repeat("y", 4096))},
		{"exact_limit_with_secret", []byte(strings.Repeat("x", maxErrorRaw-len(secret)) + secret)},
	}
	decoders := map[string]func([]byte) error{
		"stream":   func(b []byte) error { _, err := NewStreamDecoder().Decode(b); return err },
		"response": func(b []byte) error { _, err := DecodeResponse(b); return err },
	}
	for name, decode := range decoders {
		for _, tc := range cases {
			e, ok := decode(tc.data).(*llm.Error)
			if !ok {
				t.Fatalf("%s/%s: no *llm.Error for data that is not JSON", name, tc.name)
			}
			raw := string(r.Event(llm.Event{Type: llm.EventError, Error: e}).Error.Raw)
			if i := strings.Index(raw, secret[:4]); i >= 0 {
				t.Errorf("%s/%s: the error's Raw keeps the start of the credential, redacted: %q", name, tc.name, raw[max(0, i-20):min(len(raw), i+40)])
			}
		}
		e, ok := decode([]byte("{nope")).(*llm.Error)
		if !ok || string(e.Raw) != `"{nope"` {
			t.Errorf("%s: short data not kept whole in Raw: %v", name, e)
		}
	}
}
