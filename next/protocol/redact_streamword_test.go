package protocol

import (
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
)

func TestBodyRedactorKeepsShortSecretInsideWords(t *testing.T) {
	t.Parallel()
	r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: "k"})
	whole := `{"object":"list","model":"fake-gpt","note":"The request broke: key k is wrong","usage":{"prompt_tokens":1,"total_tokens":1}}`
	want := `{"object":"list","model":"fake-gpt","note":"The request broke: key [redacted] is wrong","usage":{"prompt_tokens":1,"total_tokens":1}}`
	if got := r.String(whole); got != want {
		t.Fatalf("String = %q, want %q", got, want)
	}
	for i := 0; i <= len(whole); i++ {
		for j := i; j <= len(whole); j++ {
			if got := redactPieces(t, r, []string{whole[:i], whole[i:j], whole[j:]}); got != want {
				t.Fatalf("cut at %d and %d: got %q, want %q", i, j, got, want)
			}
		}
	}
}

func TestBodyRedactorShortSecretNearNumbersEscapesAndQuotesShowsNoMoreThanString(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ key, body string }{
		{"-e", `{"a":"[-ee"}`},
		{"1e", `{"a":"e,1ee"}`},
		{"k", `{"a":"\u00256Bxxxk yy"}`},
		{"k", `{"a":"\u005Cu005Cu006Bxxxk yy"}`},
		{`k"`, `"k"  k"bk"`},
		{"ab", `{"a":"n1," abtaéab\u00ab k"}`},
	} {
		r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: c.key})
		str := r.String(c.body)
		for i := 0; i <= len(c.body); i++ {
			for j := i; j <= len(c.body); j++ {
				if got := redactPieces(t, r, []string{c.body[:i], c.body[i:j], c.body[j:]}); showsMoreInALayer(r, got, str) != "" {
					t.Fatalf("key %q, %q cut at %d and %d: got %q, String %q", c.key, c.body, i, j, got, str)
				}
			}
		}
	}
}

func TestBodyRedactorSendsAnEventWithAShortSecretWhole(t *testing.T) {
	t.Parallel()
	r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: "k"}, &Credential{Kind: CredentialAPIKey, APIKey: strings.Repeat("Ab3dEf6hIj9kLm2n", 10)})
	event := "data: {\"delta\":\"ok\"}\n\n"
	if got := r.Body().Write(event); got != event {
		t.Errorf("Write = %q, want the whole event %q", got, event)
	}
}

func TestBodyRedactorBesideALongSecretRemovesShortSecretsEverywhere(t *testing.T) {
	t.Parallel()
	r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: "k"}, &Credential{Kind: CredentialAPIKey, APIKey: strings.Repeat("Ab3dEf6hIj9kLm2n", 13)})
	if got, want := redactPieces(t, r, []string{"the request broke"}), "the request bro[redacted]e"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestBodyRedactorRemovesShortSecretNearAnEscape(t *testing.T) {
	t.Parallel()
	r := NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: "k"})
	for _, c := range []struct{ body, want string }{
		{"line%0Abroke", "line%0Abro[redacted]e"},
		{`{"m":"a\nbroke"}`, `{"m":"a\nbro[redacted]e"}`},
		{"broke bro\\ke", "broke bro\\[redacted]e"},
	} {
		if got := redactPieces(t, r, []string{c.body}); got != c.want {
			t.Errorf("%q: got %q, want %q", c.body, got, c.want)
		}
	}
}

func TestBodyRedactorShortSecretsInWordsNeverShowMoreThanString(t *testing.T) {
	t.Parallel()
	keys := []string{"k", "e", "kk", "Ab3", "test", "hunter2", "abc def", "7", "31415926,xyzw", "abcd1234efgh",
		"ok", "a-b", "x y", "5,k", "kit", "tok", "-e", "1e", `k"`, "sk-proj-Ab3dEf6hIj9kLm2nOp5qRs8tUv"}
	toks := []string{"k", "a", "e", "x", "E", "Ab3", "test", "1", "-", ":", ",", "[", "]", "{", "}", `"`, " ", "\n",
		`\n`, `\t`, `\\`, `%6B`, `%6b`, `%0A`, `%20`, `K`, `e`, "é", "_", "data: ", "broke", "token", "it",
		"ok", "fake", "gpt", "%", `\`, `\"`, "%25", `\`, "abc", "def", "1e5", "zz", "kit", "o"}
	rng := rand.New(rand.NewPCG(5, 17))
	for range 3000 {
		var ks []*Credential
		for range 1 + rng.IntN(3) {
			ks = append(ks, &Credential{Kind: CredentialAPIKey, APIKey: keys[rng.IntN(len(keys))]})
		}
		r := NewRedactor(ks...)
		var b strings.Builder
		for range 1 + rng.IntN(20) {
			if rng.IntN(4) == 0 {
				b.WriteString(ks[rng.IntN(len(ks))].APIKey)
			} else {
				b.WriteString(toks[rng.IntN(len(toks))])
			}
		}
		whole := b.String()
		if rng.IntN(3) == 0 {
			whole = `{"a":` + strconv.Quote(whole) + `,"b":[1,2]}`
		}
		if _, over := r.decodings(whole, false, func(string, []span) bool { return false }); over {
			continue
		}
		str := r.String(whole)
		for i := 0; i <= len(whole); i++ {
			j := i + rng.IntN(len(whole)-i+1)
			got := redactPieces(t, r, []string{whole[:i], whole[i:j], whole[j:]})
			if f := showsMoreInALayer(r, got, str); f != "" {
				t.Fatalf("%q cut at %d and %d shows %q more often than String: %q, String %q", whole, i, j, f, got, str)
			}
		}
	}
}

func showsMoreInALayer(r *Redactor, body, str string) string {
	b, s := mostForms(r, body), mostForms(r, str)
	for f, n := range b {
		if n > s[f] {
			return f
		}
	}
	return ""
}

func mostForms(r *Redactor, s string) map[string]int {
	s = strings.ReplaceAll(s, Redacted, "\x00")
	n := map[string]int{}
	layers := []string{s}
	for _, kind := range []int{allEscapes, jsonEscapes, percentEscapes} {
		if d, _, changed := unescapeLayer(s, nil, false, kind); changed {
			layers = append(layers, d)
		}
	}
	for _, d := range layers {
		for _, f := range r.forms {
			n[f] = max(n[f], strings.Count(d, f))
		}
	}
	return n
}

func BenchmarkBodyRedactorShortKey(b *testing.B) {
	long := &Credential{Kind: CredentialAPIKey, APIKey: strings.Repeat("Ab3dEf6hIj9kLm2n", 10)}
	body := string(largeBody(`{"object":"embedding","model":"fake-gpt","note":"the request broke, key k is wrong\n","tokens":12345}`))
	for _, c := range []struct {
		name string
		r    *Redactor
		n    int
	}{
		{"256", NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: "k"}), 256},
		{"4096", NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: "k"}), 4096},
		{"with_long_key/4096", NewRedactor(&Credential{Kind: CredentialAPIKey, APIKey: "k"}, long), 4096},
	} {
		r, n := c.r, c.n
		b.Run(c.name, func(b *testing.B) {
			b.SetBytes(int64(len(body)))
			b.ReportAllocs()
			for range b.N {
				br := r.Body()
				for i := 0; i < len(body); i += n {
					_ = br.Write(body[i:min(i+n, len(body))])
				}
				_ = br.Flush()
			}
		})
	}
}
