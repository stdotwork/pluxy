package tokenest

import (
	"math"
	"unicode"
	"unicode/utf8"
)

const (
	wordChars     = 7.0
	nonLatinChars = 6.0
	charsPerCJK   = 1.5
	digitGroup    = 3.0
	punctChars    = 4.0
)

var contractionSuffixes = [...]string{"s", "t", "re", "ve", "m", "ll", "d"}

func Estimate(s string) int64 {
	var total float64
	for i := 0; i < len(s); {
		r, _ := utf8.DecodeRuneInString(s[i:])
		switch {
		case isCJK(r):
			j, runes := scan(s, i, isCJK)
			total += math.Ceil(float64(runes) / charsPerCJK)
			i = j
		case unicode.IsLetter(r):
			j, _ := scan(s, i, isWordRune)
			total += wordTokens(s[i:j])
			i = j
			i += contraction(s[i:])
		case unicode.IsDigit(r):
			j, runes := scan(s, i, unicode.IsDigit)
			total += math.Ceil(float64(runes) / digitGroup)
			i = j
		case unicode.IsSpace(r):
			j := i
			spaces := 0
			sawBreak := false
			var last rune
			for j < len(s) {
				c, size := utf8.DecodeRuneInString(s[j:])
				if !unicode.IsSpace(c) {
					break
				}
				if c == '\n' || c == '\r' {
					sawBreak = true
					spaces = 0
				} else {
					spaces++
				}
				last = c
				j += size
			}
			if sawBreak {
				total++
			}
			if spaces > 1 {
				total++
			}
			if spaces >= 1 && (j == len(s) || (last != ' ' && !letterAt(s[j:]))) {
				total++
			}
			i = j
		default:
			j, runes := scan(s, i, isPunct)
			joined := runes == 1 && letterAt(s[j:]) && (i == 0 || !spaceBefore(s, i))
			if !joined {
				total += math.Ceil(float64(runes) / punctChars)
			}
			for j < len(s) && (s[j] == '\n' || s[j] == '\r') {
				j++
			}
			i = j
		}
	}
	return int64(total)
}

func wordTokens(w string) float64 {
	var total float64
	var first, prev rune
	segmentRunes := 0
	for _, r := range w {
		if segmentRunes > 0 && unicode.IsLower(prev) && unicode.IsUpper(r) {
			total += segmentTokens(first, segmentRunes)
			segmentRunes = 0
		}
		if segmentRunes == 0 {
			first = r
		}
		segmentRunes++
		prev = r
	}
	if segmentRunes > 0 {
		total += segmentTokens(first, segmentRunes)
	}
	return total
}

func segmentTokens(first rune, runes int) float64 {
	per := wordChars
	if !unicode.Is(unicode.Latin, first) {
		per = nonLatinChars
	}
	return math.Max(1, math.Ceil(float64(runes)/per))
}

func contraction(s string) int {
	if len(s) < 2 || s[0] != '\'' {
		return 0
	}
	tail := s[1:]
	for _, c := range contractionSuffixes {
		n := len(c)
		if len(tail) < n {
			continue
		}
		head := tail[:n]
		if head != c && !(head[0] == c[0]-'a'+'A' && head[1:] == c[1:]) {
			continue
		}
		if letterAt(tail[n:]) {
			continue
		}
		return 1 + n
	}
	return 0
}

func scan(s string, from int, in func(rune) bool) (end, runes int) {
	end = from
	for end < len(s) {
		r, size := utf8.DecodeRuneInString(s[end:])
		if !in(r) {
			break
		}
		end += size
		runes++
	}
	return end, runes
}

func letterAt(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsLetter(r)
}

func spaceBefore(s string, i int) bool {
	r, _ := utf8.DecodeLastRuneInString(s[:i])
	return unicode.IsSpace(r)
}

func isWordRune(r rune) bool {
	return (unicode.IsLetter(r) || unicode.IsMark(r)) && !isCJK(r)
}

func isPunct(r rune) bool {
	return !unicode.IsSpace(r) && !unicode.IsLetter(r) && !unicode.IsDigit(r)
}

func isCJK(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
}
