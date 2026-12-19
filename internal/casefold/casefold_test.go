package casefold

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

func referenceFold(c rune) rune {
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

func TestFoldMatchesSimpleFoldAndNeverLosesASCII(t *testing.T) {
	if got := Rune(-1); got != -1 {
		t.Errorf("Rune(-1) = %d, want -1", got)
	}
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if r >= 0xD800 && r <= 0xDFFF {
			continue
		}
		want := referenceFold(r)
		if got := Rune(r); got != want {
			t.Fatalf("Rune(U+%04X) = U+%04X, want U+%04X", r, got, want)
		}
		low := strings.ToLower(string(r))
		if len(low) == 1 && low[0] < utf8.RuneSelf {
			if got := String(string(r)); got != low {
				t.Fatalf("String(U+%04X) = %q, lost ASCII %q", r, got, low)
			}
		}
	}
	for _, tc := range []struct{ in, want string }{
		{"", ""},
		{"abc", "abc"},
		{"ABC", "abc"},
		{"pa\u017f\u017fword", "password"},
		{"\u212aey", "key"},
		{"\u0130d", "id"},
		{"a\xffb", "a\ufffdb"},
	} {
		if got := String(tc.in); got != tc.want {
			t.Errorf("String(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if got := Runes([]rune(tc.in)); got != tc.want {
			t.Errorf("Runes(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
