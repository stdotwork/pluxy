package sdk

import (
	"encoding/json"
	"math"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
)

// DecodeSettings reads an account's settings JSON into into. Empty settings and null leave it
// unchanged; JSON that does not decode is an invalid_request error on the credential.
func DecodeSettings(raw json.RawMessage, into any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return &llm.Error{Code: llm.CodeInvalidRequest, Message: "account settings are not valid JSON", Scope: llm.ScopeCredential}
	}
	return nil
}

// BaseURL cleans an address typed or pasted into an account's base_url setting: it removes the
// space around it and the slashes at its end.
func BaseURL(raw string) string { return strings.TrimRight(strings.TrimSpace(raw), "/") }

func ClampPercent(v float64) float64 { return math.Min(100, math.Max(0, v)) }

func FirstNonBlank(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
