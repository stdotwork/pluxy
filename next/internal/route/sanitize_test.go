package route

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/secretshapes"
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
}

func TestSanitizeSummaryNeverLeaksASecretAtTheCut(t *testing.T) {
	secretshapes.NeverLeaks(t, secretshapes.Leaks{Seed: 12, Secrets: 2, Dress: secretshapes.Shaped, Piece: 4}, func(c secretshapes.LeakCase) []string {
		at := c.Spans[c.Rand.IntN(len(c.Spans))]
		head := []rune(c.Text[:at[0]])
		cut := max(0, len(head)-12+c.Rand.IntN(at[1]-at[0]+16))
		return []string{sanitizeSummary(strings.Repeat("a ", max(0, maxSummary-cut)/2) + c.Text)}
	})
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
