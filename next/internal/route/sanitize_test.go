package route

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestSanitizeSummaryKeepsTheWordsAndDropsTheKey(t *testing.T) {
	const key = "sk-proj-Ab3dEf6hIj9kLm2nOp5qRs8tUv1wXy4z"
	for _, tc := range []struct{ in, want string }{
		{"OAuth token has expired. Please sign in again.", "OAuth token has expired. Please sign in again."},
		{"Incorrect API key provided: " + key + ".", "Incorrect API key provided: [redacted]."},
		{"  Authentication failed for this key \n", "Authentication failed for this key"},
		{"open /home/alice/.config/pluxy/auth.json: permission denied", "open /home/alice/.config/pluxy/auth.json: permission denied"},
	} {
		if got := sanitizeSummary(tc.in); got != tc.want {
			t.Errorf("sanitizeSummary(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSanitizeSummaryCutsAfterScrubbing(t *testing.T) {
	long := strings.Repeat("你好世界🌟", 80)
	got := sanitizeSummary(long)
	if n := len([]rune(got)); n != maxSummary || !strings.HasSuffix(got, "...") {
		t.Fatalf("sanitizeSummary of %d runes = %d runes %q, want %d ending in ...", len([]rune(long)), n, got, maxSummary)
	}
	key := "Bearer Zz9Yy8Xx7Ww6Vv5Uu4Tt3Ss2Rr1Qq0Pp9Oo8"
	got = sanitizeSummary(strings.Repeat("a ", 120) + key)
	if strings.Contains(got, "Zz9Yy8") {
		t.Fatalf("sanitizeSummary cut before scrubbing: %q", got)
	}
}

func TestErrorSummarySanitizes(t *testing.T) {
	for _, tc := range []struct {
		name string
		e    llm.Error
		want string
	}{
		{"secret in the body's message",
			llm.Error{Raw: json.RawMessage(`{"error":{"type":"usage_limit_reached","message":"token=sk-test-000000 rejected"}}`)},
			"usage_limit_reached: token=[redacted] rejected"},
		{"secret after a code",
			llm.Error{Raw: json.RawMessage(`{"error":{"code":"oops","message":"invalid token 9f8e7d6c5b4a3f2e1d0c"}}`)},
			"oops: invalid token [redacted]"},
		{"expired token, said in words",
			llm.Error{ProviderCode: "token_expired", Message: "OAuth token has expired"},
			"token_expired: OAuth token has expired"},
		{"nothing to remove",
			llm.Error{Raw: json.RawMessage(`{"error":{"type":"usage_limit_reached","message":"The usage limit has been reached"}}`)},
			"usage_limit_reached: The usage limit has been reached"},
		{"long text is cut once, after sanitizing",
			llm.Error{Message: strings.Repeat("a", 300) + " to /tmp/x: denied"},
			strings.Repeat("a", 253) + "..."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := errorSummary(&tc.e)
			if got != tc.want {
				t.Errorf("errorSummary = %q, want %q", got, tc.want)
			}
			if strings.Contains(got, "sk-test-000000") || strings.Contains(got, "9f8e7d6c") {
				t.Errorf("errorSummary = %q, leaked a secret", got)
			}
		})
	}
}
