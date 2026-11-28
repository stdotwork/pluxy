package casefold

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Rune folds as encoding/json does when it matches a key to a field: to the smallest letter it is
// a case of (unicode.SimpleFold), so ſ (U+017F) is s and the Kelvin sign is k.
func Rune(c rune) rune {
	if c >= 0 && c < utf8.RuneSelf {
		if 'A' <= c && c <= 'Z' {
			return c + ('a' - 'A')
		}
		return c
	}
	for {
		f := unicode.SimpleFold(c)
		if f <= c {
			c = f
			break
		}
		c = f
	}
	return unicode.ToLower(c)
}

func String(s string) string {
	return strings.Map(Rune, s)
}

func Runes(r []rune) string {
	out := make([]rune, len(r))
	for i, c := range r {
		out[i] = Rune(c)
	}
	return string(out)
}
