package sdk

import (
	"strings"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/internal/scrub"
)

// MaxLoginText is how many characters of provider text a login error keeps; longer text is cut
// there and ends in an ellipsis.
const MaxLoginText = 200

// LoginText returns provider text for a login error: one line without control characters, with
// secrets removed by the rules core applies to provider error text, cut after MaxLoginText
// characters with an ellipsis.
func LoginText(s string) string {
	return boundText(s, MaxLoginText, nil)
}

// MaxUpstreamText is how many characters of upstream error text an error message keeps; longer
// text is cut there and ends in an ellipsis.
const MaxUpstreamText = 1000

// UpstreamText returns an upstream's error text for an error message, whether the upstream sent
// it as text or as the message of a JSON error, cleaned as LoginText cleans it and cut after
// MaxUpstreamText characters. Those rules find secrets by their shape and their labels, so a
// caller passes the secrets it knows, AccountSecrets of the call's account and any it holds
// itself: every piece of one that the RemovePieces of the served Extension's Credential finds is
// removed first.
func UpstreamText(s string, secrets ...string) string {
	return boundText(s, MaxUpstreamText, secrets)
}

// LoginCode returns a provider's OAuth error code, kept only if it looks like one: at most 64
// letters, digits, and "_", "-", ".", ":".
func LoginCode(s string) string {
	if len(s) > 64 {
		return ""
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.' || r == ':') {
			return ""
		}
	}
	return s
}

func boundText(s string, max int, secrets []string) string {
	s = credentialShape.Load().RemovePieces(s, secrets...)
	s = scrub.Text(s)
	s = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > max {
		r := []rune(s)
		s = strings.TrimSpace(string(r[:max])) + "…"
	}
	return s
}
