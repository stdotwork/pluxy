package protocol

import (
	"strings"
	"testing"
)

func TestValidResetRequestID(t *testing.T) {
	for id, want := range map[string]bool{
		"12345678":                             true,
		"3f6c1a9e-0b1c-4d3e-8f5a-0123456789ab": true,
		strings.Repeat("a", 64):                true,
		"1234567":                              false,
		strings.Repeat("a", 65):                false,
		"has space 1234":                       false,
		"under_score_1":                        false,
		"":                                     false,
	} {
		if got := ValidResetRequestID(id); got != want {
			t.Errorf("ValidResetRequestID(%q) = %v, want %v", id, got, want)
		}
	}
}

func TestValidResetOutcome(t *testing.T) {
	for _, o := range []string{ResetUsed, ResetAlreadyUsed, ResetNotNeeded, ResetUnavailable} {
		if !ValidResetOutcome(o) {
			t.Errorf("%q is not valid", o)
		}
	}
	for _, o := range []string{"", "reset", "spent", "USED"} {
		if ValidResetOutcome(o) {
			t.Errorf("%q is valid", o)
		}
	}
}
