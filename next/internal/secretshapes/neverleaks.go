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
	Excuse     func(text string, at [2]int) bool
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
	Dressed [][2]int
	Pieces  []string
}

const (
	redactedMark = "[redacted]"
	secretChars  = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	innerChars   = secretChars + "-_"
)

func RandomSecret(r *rand.Rand) string {
	return RandomRun(r, 12+r.IntN(29))
}

func RandomRun(r *rand.Rand, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = innerChars[r.IntN(len(innerChars))]
	}
	b[0] = secretChars[r.IntN(52)]
	b[n-1] = secretChars[52+r.IntN(10)]
	return string(b)
}

var fillerWords = []string{
	"the", "upstream", "said", "request", "failed", "with", "status", "401", "unauthorized",
	"invalid", "credential", "for", "model", "gpt", "retry", "after", "seconds", "quota", "exceeded",
	"error:", "message", "{\"error\":", "\"code\":", "429,", "[", "]", "(", ")", "...", "—", "naïve",
	"данные", "ключ", "日本語", "OK.", "x", "a-b_c", "path/to/thing", "https://gw.example/v1", "line\n",
	"tab\t", "",
}

var gaps = []string{" ", " ", " ", "\n", ", ", ": ", "\"", "'", "(", "=", "/"}

var punctuation = []string{
	" ", " ", "\n", "\t", ", ", ". ", ": ", ":", "=", "\"", "'", "(", ")", "[", "]", "{", "}", "<p>", "</p>",
	">", "<", ";", "&", "?", "#", "|", "/", "!", "*", "%", "@", "\\", "`", "~", "^", "+", "$",
}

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
		text, rest, spans, dressed, owners := leakText(r, secrets, l)
		excused := func(i int) bool {
			for k, at := range spans {
				if owners[k] == i && l.Excuse != nil && l.Excuse(text, at) {
					return true
				}
			}
			return false
		}
		c := LeakCase{Rand: r, Secrets: secrets, Text: text, Spans: spans, Dressed: dressed, Pieces: cutPieces(r, text, spans, l.WholeRunes)}
		outs := subject(c)
		if len(outs) == 0 {
			t.Fatalf("seed %d round %d: the subject gave no output to check", l.Seed, round)
		}
		all := append(slices.Clip(outs), strings.Join(outs, ""))
		shown := rest
		for i, s := range secrets {
			if slices.ContainsFunc(all, func(o string) bool { _, ok := leaked(o, s, rest, l.Piece); return ok }) && excused(i) {
				shown += "\x00" + s
			}
		}
		for i, s := range secrets {
			for _, o := range all {
				if frag, ok := leaked(o, s, shown, l.Piece); ok && !excused(i) {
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
		if strings.Contains(out, frag) && !strings.Contains(rest, frag) && !strings.Contains(redactedMark, frag) {
			return frag, true
		}
	}
	return "", false
}

func leakText(r *rand.Rand, secrets []string, l Leaks) (text, rest string, spans, dressed [][2]int, owners []int) {
	var b, others strings.Builder
	write := func(s string) {
		b.WriteString(s)
		others.WriteString(s)
	}
	word := func() {
		write(fillerWords[r.IntN(len(fillerWords))])
		write(gaps[r.IntN(len(gaps))])
	}
	gap := func() {
		switch {
		case l.Dress != nil:
			write(punctuation[r.IntN(len(punctuation))])
		case !l.Glued || r.IntN(3) > 0:
			write(gaps[r.IntN(len(gaps))])
		}
	}
	put := func(i int, s string) {
		gap()
		d := s
		if l.Dress != nil {
			d = l.Dress(r, s)
		}
		at := b.Len() + strings.Index(d, s)
		spans = append(spans, [2]int{at, at + len(s)})
		dressed = append(dressed, [2]int{b.Len(), b.Len() + len(d)})
		owners = append(owners, i)
		b.WriteString(d)
		others.WriteString(strings.Replace(d, s, "\x00", 1))
		gap()
	}
	edge := l.Edges && l.Piece > 0
	if edge && r.IntN(4) == 0 {
		i := r.IntN(len(secrets))
		if s := secrets[i]; len(s) > l.Piece {
			from := 1 + r.IntN(len(s)-l.Piece)
			spans = append(spans, [2]int{0, len(s) - from})
			dressed = append(dressed, [2]int{0, len(s) - from})
			owners = append(owners, i)
			b.WriteString(s[from:])
			others.WriteByte(0)
			write(" ")
		}
	}
	for i, s := range secrets {
		times := 1 + r.IntN(2)
		if l.Excuse != nil {
			times = 1
		}
		for range times {
			for range r.IntN(8) {
				word()
			}
			put(i, s)
		}
	}
	for range r.IntN(8) {
		word()
	}
	if edge && r.IntN(4) == 0 {
		i := r.IntN(len(secrets))
		if s := secrets[i]; len(s) > l.Piece {
			to := l.Piece + r.IntN(len(s)-l.Piece)
			write(" ")
			spans = append(spans, [2]int{b.Len(), b.Len() + to})
			dressed = append(dressed, [2]int{b.Len(), b.Len() + to})
			owners = append(owners, i)
			b.WriteString(s[:to])
			others.WriteByte(0)
		}
	}
	return b.String(), others.String(), spans, dressed, owners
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

var shapes = []string{
	"sk-%s", "Bearer %s", "api_key=%s", "token: %s", "password=%s", "pwd: %s", "AIza%s", "ghp_%s",
	`{"client_secret":"%s"}`, `"access_token":"%s"`, `'token': '%s'`,
	"https://gw-user:%s@gw.example/v1", "https://gw.example/v1?key=%s&alt=sse",
}

var contexts = []string{
	"%s", "%s", "%s", `{"error":"%s"}`, `{"detail":"%s is invalid"}`, "<p>%s</p>", "level=error msg=%s",
	"(%s)", "'%s'",
}

func Shaped(r *rand.Rand, s string) string {
	choices := shapes
	dashed := strings.Contains(s, "-")
	if dashed {
		choices = slices.DeleteFunc(slices.Clone(shapes), func(f string) bool { return f == "ghp_%s" })
	}
	if len(s) >= 32 && !strings.ContainsAny(s, "-_") {
		choices = append(slices.Clip(choices), "%s")
	}
	shape := fmt.Sprintf(choices[r.IntN(len(choices))], s)
	return fmt.Sprintf(contexts[r.IntN(len(contexts))], shape)
}
