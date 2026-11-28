package tokenest

import (
	"math"
	"unicode"
)

const (
	wordChars     = 7.0
	nonLatinChars = 6.0
	charsPerCJK   = 1.5
	digitGroup    = 3.0
	punctChars    = 4.0
)

func Estimate(s string) int64 {
	var total float64
	rs := []rune(s)
	for i := 0; i < len(rs); {
		r := rs[i]
		switch {
		case isCJK(r):
			j := i
			for j < len(rs) && isCJK(rs[j]) {
				j++
			}
			total += math.Ceil(float64(j-i) / charsPerCJK)
			i = j
		case unicode.IsLetter(r):
			j := i
			for j < len(rs) && (unicode.IsLetter(rs[j]) || unicode.IsMark(rs[j])) && !isCJK(rs[j]) {
				j++
			}
			total += wordTokens(rs[i:j])
			i = j
			i += contraction(rs[i:])
		case unicode.IsDigit(r):
			j := i
			for j < len(rs) && unicode.IsDigit(rs[j]) {
				j++
			}
			total += math.Ceil(float64(j-i) / digitGroup)
			i = j
		case unicode.IsSpace(r):
			j := i
			lastBreak := -1
			for j < len(rs) && unicode.IsSpace(rs[j]) {
				if rs[j] == '\n' || rs[j] == '\r' {
					lastBreak = j
				}
				j++
			}
			spaces := j - i
			if lastBreak >= 0 {
				total++
				spaces = j - lastBreak - 1
			}
			if spaces > 1 {
				total++
			}
			if spaces >= 1 && (j == len(rs) || (rs[j-1] != ' ' && !unicode.IsLetter(rs[j]))) {
				total++
			}
			i = j
		default:
			j := i
			for j < len(rs) && !unicode.IsSpace(rs[j]) && !unicode.IsLetter(rs[j]) && !unicode.IsDigit(rs[j]) {
				j++
			}
			joined := j-i == 1 && j < len(rs) && unicode.IsLetter(rs[j]) && (i == 0 || !unicode.IsSpace(rs[i-1]))
			if !joined {
				total += math.Ceil(float64(j-i) / punctChars)
			}
			for j < len(rs) && (rs[j] == '\n' || rs[j] == '\r') {
				j++
			}
			i = j
		}
	}
	return int64(total)
}

func wordTokens(w []rune) float64 {
	var total float64
	start := 0
	for i := 1; i <= len(w); i++ {
		if i == len(w) || (unicode.IsLower(w[i-1]) && unicode.IsUpper(w[i])) {
			per := wordChars
			if !unicode.Is(unicode.Latin, w[start]) {
				per = nonLatinChars
			}
			total += math.Max(1, math.Ceil(float64(i-start)/per))
			start = i
		}
	}
	return total
}

func contraction(rs []rune) int {
	if len(rs) < 2 || rs[0] != '\'' {
		return 0
	}
	for _, c := range []string{"s", "t", "re", "ve", "m", "ll", "d"} {
		n := len(c)
		if len(rs) < 1+n {
			continue
		}
		if string(rs[1:1+n]) != c && string(rs[1:1+n]) != string(unicode.ToUpper([]rune(c)[0]))+c[1:] {
			continue
		}
		if len(rs) > 1+n && unicode.IsLetter(rs[1+n]) {
			continue
		}
		return 1 + n
	}
	return 0
}

func isCJK(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
}
