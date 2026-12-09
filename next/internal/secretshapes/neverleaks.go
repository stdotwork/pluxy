package secretshapes

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

type Leaks struct {
	Seed       uint64
	Rounds     int
	Secrets    int
	Secret     func(r *rand.Rand) string
	Dress      func(r *rand.Rand, secret string) string
	Piece      int
	Edges      bool
	Glued      bool
	WholeRunes bool
}

type LeakCase struct {
	Rand    *rand.Rand
	Secrets []string
	Text    string
	Spans   [][2]int
	Pieces  []string
}

const secretChars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

func RandomSecret(r *rand.Rand) string {
	return RandomRun(r, 12+r.IntN(29))
}

func RandomRun(r *rand.Rand, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = secretChars[r.IntN(len(secretChars))]
	}
	b[0] = secretChars[r.IntN(52)]
	b[n-1] = secretChars[52+r.IntN(10)]
	return string(b)
}

var fillerWords = []string{
	"the", "upstream", "said", "request", "failed", "with", "status", "401", "unauthorized",
	"invalid", "account", "for", "model", "gpt", "retry", "after", "seconds", "quota", "exceeded",
	"error:", "message", "{\"error\":", "\"type\":", "429,", "[", "]", "(", ")", "...", "—", "naïve",
	"данные", "ключ", "日本語", "OK.", "x", "a-b_c", "path/to/thing", "https://gw.example/v1", "line\n",
	"tab\t", "",
}

var gaps = []string{" ", " ", " ", "\n", ", ", ": ", "\"", "'", "(", "=", "/"}

var labelGaps = []string{" ", "\n", ", ", "(", "\t", "["}

var spaceGaps = []string{" ", "\n", ", ", "\t", ". "}

func NeverLeaks(t *testing.T, l Leaks, subject func(c LeakCase) []string) {
	t.Helper()
	rounds := l.Rounds
	if rounds == 0 {
		rounds = 200
	}
	gen := l.Secret
	if gen == nil {
		gen = RandomSecret
	}
	r := rand.New(rand.NewPCG(l.Seed, l.Seed^0x9e3779b97f4a7c15))
	for round := range rounds {
		n := 1
		if l.Secrets > 1 {
			n = 1 + r.IntN(l.Secrets)
		}
		secrets := make([]string, n)
		for i := range secrets {
			secrets[i] = gen(r)
		}
		text, rest, spans := leakText(r, secrets, l)
		c := LeakCase{Rand: r, Secrets: secrets, Text: text, Spans: spans, Pieces: cutPieces(r, text, spans, l.WholeRunes)}
		outs := subject(c)
		if len(outs) == 0 {
			t.Fatalf("seed %d round %d: the subject gave no output to check", l.Seed, round)
		}
		all := append(slices.Clip(outs), strings.Join(outs, ""))
		for _, s := range secrets {
			for _, o := range all {
				if frag, ok := leaked(o, s, rest, l.Piece); ok {
					t.Fatalf("seed %d round %d: %q of secret %q came through\ntext   %q\npieces %q\noutput %q",
						l.Seed, round, frag, s, clip(text), clipAll(c.Pieces), clip(o))
				}
			}
		}
	}
}

func leaked(out, secret, rest string, piece int) (string, bool) {
	if piece <= 0 || piece >= len(secret) {
		return secret, strings.Contains(out, secret)
	}
	for i := 0; i+piece <= len(secret); i++ {
		frag := secret[i : i+piece]
		if strings.Contains(out, frag) && !strings.Contains(rest, frag) {
			return frag, true
		}
	}
	return "", false
}

func leakText(r *rand.Rand, secrets []string, l Leaks) (text, rest string, spans [][2]int) {
	var b, others strings.Builder
	word := func() {
		w := fillerWords[r.IntN(len(fillerWords))]
		b.WriteString(w)
		others.WriteString(w)
		g := gaps[r.IntN(len(gaps))]
		b.WriteString(g)
		others.WriteString(g)
	}
	gap := func(dressed []string) {
		g := ""
		switch {
		case l.Dress != nil:
			g = dressed[r.IntN(len(dressed))]
		case !l.Glued || r.IntN(3) > 0:
			g = gaps[r.IntN(len(gaps))]
		}
		b.WriteString(g)
		others.WriteString(g)
	}
	put := func(s string) {
		gap(labelGaps)
		dressed := s
		if l.Dress != nil {
			dressed = l.Dress(r, s)
		}
		at := b.Len() + strings.Index(dressed, s)
		spans = append(spans, [2]int{at, at + len(s)})
		b.WriteString(dressed)
		others.WriteString(strings.Replace(dressed, s, "\x00", 1))
		gap(spaceGaps)
	}
	edge := l.Edges && l.Piece > 0
	if edge && r.IntN(4) == 0 {
		s := secrets[r.IntN(len(secrets))]
		if len(s) > l.Piece {
			from := 1 + r.IntN(len(s)-l.Piece)
			spans = append(spans, [2]int{0, len(s) - from})
			b.WriteString(s[from:])
			others.WriteByte(0)
			b.WriteString(" ")
			others.WriteString(" ")
		}
	}
	for _, s := range secrets {
		for range 1 + r.IntN(2) {
			for range r.IntN(8) {
				word()
			}
			put(s)
		}
	}
	for range r.IntN(8) {
		word()
	}
	if edge && r.IntN(4) == 0 {
		s := secrets[r.IntN(len(secrets))]
		if len(s) > l.Piece {
			to := l.Piece + r.IntN(len(s)-l.Piece)
			b.WriteString(" ")
			others.WriteString(" ")
			spans = append(spans, [2]int{b.Len(), b.Len() + to})
			b.WriteString(s[:to])
			others.WriteByte(0)
		}
	}
	return b.String(), others.String(), spans
}

func cutPieces(r *rand.Rand, text string, spans [][2]int, wholeRunes bool) []string {
	cuts := map[int]bool{}
	for _, sp := range spans {
		if sp[1]-sp[0] > 1 {
			cuts[sp[0]+1+r.IntN(sp[1]-sp[0]-1)] = true
		}
	}
	for range r.IntN(4) {
		at := r.IntN(len(text) + 1)
		for wholeRunes && at < len(text) && !utf8.RuneStart(text[at]) {
			at++
		}
		cuts[at] = true
	}
	var pieces []string
	last := 0
	for i := 0; i <= len(text); i++ {
		if cuts[i] {
			pieces = append(pieces, text[last:i])
			if r.IntN(8) == 0 {
				pieces = append(pieces, "")
			}
			last = i
		}
	}
	return append(pieces, text[last:])
}

func clip(s string) string {
	if len(s) > 400 {
		return s[:200] + fmt.Sprintf("…(%d bytes)…", len(s)-400) + s[len(s)-200:]
	}
	return s
}

func clipAll(ss []string) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = clip(s)
	}
	return out
}

func Shaped(r *rand.Rand, s string) string {
	shapes := []string{
		"sk-%s", "Bearer %s", "api_key=%s", "token: %s", `{"client_secret":"%s"}`, "ghp_%s", "AIza%s",
		"https://gw-user:%s@gw.example/v1", "https://gw.example/v1?key=%s&alt=sse", `password="%s"`,
	}
	if len(s) >= 32 {
		shapes = append(shapes, "%s")
	}
	return fmt.Sprintf(shapes[r.IntN(len(shapes))], s)
}
