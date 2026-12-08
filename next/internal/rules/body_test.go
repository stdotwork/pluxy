package rules

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/contrib"
	"github.com/stdotwork/pluxy/next/llm"
)

const (
	testPackage = "acme/guard"
	testTitle   = "Acme guard"
)

func mustSet(t testing.TB, decls ...Decl) *Set {
	t.Helper()
	s, err := Compile(testPackage, testTitle, decls, intp(2000))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func applyBody(s *Set, body string) (string, *llm.Error) {
	b := &contrib.Body{Entry: contrib.EntryGenerate, Bytes: []byte(body)}
	e := s.Body(context.Background(), b)
	return string(b.Bytes), e
}

func mustApply(t testing.TB, s *Set, body string) string {
	t.Helper()
	got, e := applyBody(s, body)
	if e != nil {
		t.Fatalf("request refused: %+v", e)
	}
	return got
}

func dummyRules(n int) []Decl {
	var out []Decl
	for i := range n {
		out = append(out, request(fmt.Sprintf("dummy%d", i), fmt.Sprintf("zq%d-[0-9]{3}", i), "[dummy]"))
	}
	return out
}

func eachPath(t *testing.T, test func(t *testing.T, target []Decl, extra []Decl)) {
	t.Helper()
	t.Run("per-literal search", func(t *testing.T) { test(t, nil, nil) })
	t.Run("combined finder", func(t *testing.T) { test(t, nil, dummyRules(3)) })
}

func TestBodyMatchesOnlyInsideStringValues(t *testing.T) {
	for _, tc := range []struct{ name, match, body, want string }{
		{"a value", `\bsk-[a-z]{6}`, `{"a":"x sk-abcdef y"}`, `{"a":"x [R] y"}`},
		{"a value to its closing quote", `\bsk-[a-z]{6}`, `{"a":"sk-abcdef"}`, `{"a":"[R]"}`},
		{"a key", `\bsk-[a-z]{6}`, `{"sk-abcdef":"v"}`, `{"sk-abcdef":"v"}`},
		{"a key and a value", `\bsk-[a-z]{6}`, `{"sk-abcdef":"sk-ghijkl"}`, `{"sk-abcdef":"[R]"}`},
		{"a key with room before the colon", `\bsk-[a-z]{6}`, "{\"sk-abcdef\" \n\t: 1}", "{\"sk-abcdef\" \n\t: 1}"},
		{"a key after a value", `\bsk-[a-z]{6}`, `{"a":"x","sk-abcdef":"y"}`, `{"a":"x","sk-abcdef":"y"}`},
		{"a key inside a nested object", `\bsk-[a-z]{6}`, `{"a":[{"sk-abcdef":"sk-ghijkl"}]}`, `{"a":[{"sk-abcdef":"[R]"}]}`},
		{"array values", `\bsk-[a-z]{6}`, `{"a":["sk-abcdef","sk-ghijkl"]}`, `{"a":["[R]","[R]"]}`},
		{"a top-level array", `\bsk-[a-z]{6}`, `["sk-abcdef"]`, `["[R]"]`},
		{"a value holding a colon", `\bsk-[a-z]{6}`, `{"a":"x: sk-abcdef"}`, `{"a":"x: [R]"}`},
		{"two matches in one value", `\bsk-[a-z]{6}`, `{"a":"sk-abcdef sk-ghijkl"}`, `{"a":"[R] [R]"}`},
		{"outside any string, so the body is not JSON", `\bsk-[a-z]{6}`, `{"a":sk-abcdef}`, `{"a":[R]}`},
		{"across the closing quote", `sk-abcdef","b`, `{"a":"sk-abcdef","b":"c"}`, `{"a":"sk-abcdef","b":"c"}`},
		{"across a value and the next key", `sk-abcdef"\s{0,3},\s{0,3}"[a-z]{3}`, `{"a":"sk-abcdef","bcd":"c"}`, `{"a":"sk-abcdef","bcd":"c"}`},
		{"ending on the closing quote", `sk-abcdef"`, `{"a":"sk-abcdef"}`, `{"a":"sk-abcdef"}`},
		{"an escaped quote does not close the string", `\bsk-[a-z]{6}`, `{"a":"x\" sk-abcdef"}`, `{"a":"x\" [R]"}`},
		{"an escaped quote around the match", `\bsk-[a-z]{6}`, `{"a":"say \"sk-abcdef\" now"}`, `{"a":"say \"[R]\" now"}`},
		{"an escaped backslash then the closing quote", `\bsk-[a-z]{6}`, `{"a":"x\\","b":"sk-abcdef"}`, `{"a":"x\\","b":"[R]"}`},
		{"a key after an escaped backslash", `\bsk-[a-z]{6}`, `{"a":"x\\","sk-abcdef":1}`, `{"a":"x\\","sk-abcdef":1}`},
		{"a value ending in an escaped backslash", `\bsk-[a-z]{6}`, `{"a":"sk-abcdef\\"}`, `{"a":"[R]\\"}`},
		{"a match starting inside \\n", `nsk-abcdef`, `{"a":"x\nsk-abcdef"}`, `{"a":"x\nsk-abcdef"}`},
		{"a match starting inside \\uXXXX", `u0073k-abc`, `{"a":"sk-abcdef"}`, `{"a":"sk-abcdef"}`},
		{"a match starting inside \\uXXXX at its last digit", `3k-abcdef`, `{"a":"sk-abcdef"}`, `{"a":"sk-abcdef"}`},
		{"a match ending inside \\n", `sk-abcdef\\`, `{"a":"sk-abcdef\n"}`, `{"a":"sk-abcdef\n"}`},
		{"a match ending inside \\uXXXX", `sk-abcdef\\u00`, `{"a":"sk-abcdefA"}`, `{"a":"sk-abcdefA"}`},
		{"a match ending inside a \\\" escape", `sk-abcdef\\`, `{"a":"sk-abcdef\"x"}`, `{"a":"sk-abcdef\"x"}`},
		{"a match ending at an escape", `sk-abcdef`, `{"a":"sk-abcdef\nA"}`, `{"a":"[R]\nA"}`},
		{"a match starting right after an escape", `sk-abcdef`, `{"a":"\nAsk-abcdef"}`, `{"a":"\nA[R]"}`},
		{"a literal match across a \\u escape", `x\\u0041y`, `{"a":"xAy"}`, `{"a":"xAy"}`},
		{"empty body", `sk-abcdef`, ``, ``},
		{"spaces then an object", `\bsk-[a-z]{6}`, "  \r\n\t{\"sk-abcdef\":\"sk-ghijkl\"}", "  \r\n\t{\"sk-abcdef\":\"[R]\"}"},
		{"spaces then an array", `\bsk-[a-z]{6}`, " [\"sk-abcdef\"]", " [\"[R]\"]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eachPath(t, func(t *testing.T, _ []Decl, extra []Decl) {
				s := mustSet(t, append([]Decl{request("target", tc.match, "[R]")}, extra...)...)
				if got := mustApply(t, s, tc.body); got != tc.want {
					t.Fatalf("\nbody %s\ngot  %s\nwant %s", tc.body, got, tc.want)
				}
			})
		})
	}
}

func TestBodyThatIsNotJSONIsMatchedAsRawText(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"plain text", `plain sk-abcdef text`, `plain [R] text`},
		{"a quoted key shape", `"sk-abcdef": 1`, `"[R]": 1`},
		{"a line before json", `data: {"sk-abcdef":"sk-ghijkl"}`, `data: {"[R]":"[R]"}`},
		{"a form body", `a=1&token=sk-abcdef&b=2`, `a=1&token=[R]&b=2`},
		{"a backslash n before the match is a word character", `x\nsk-abcdef`, `x\nsk-abcdef`},
		{"a number first", `1 {"sk-abcdef":1}`, `1 {"[R]":1}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eachPath(t, func(t *testing.T, _ []Decl, extra []Decl) {
				s := mustSet(t, append([]Decl{request("target", `\bsk-[a-z]{6}`, "[R]")}, extra...)...)
				if got := mustApply(t, s, tc.body); got != tc.want {
					t.Fatalf("\nbody %s\ngot  %s\nwant %s", tc.body, got, tc.want)
				}
			})
		})
	}
}

func TestLeadingWordBoundaryIsEnforcedByCore(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"start of the body", `sk-abcdef`, `[R]`},
		{"after a space", `a sk-abcdef`, `a [R]`},
		{"after a dash", `a-sk-abcdef`, `a-[R]`},
		{"after a letter", `Ask-abcdef`, `Ask-abcdef`},
		{"after a digit", `9sk-abcdef`, `9sk-abcdef`},
		{"after an underscore", `_sk-abcdef`, `_sk-abcdef`},
		{"after a letter in json", `{"a":"Ask-abcdef"}`, `{"a":"Ask-abcdef"}`},
		{"after a newline escape in json", `{"a":"line\nsk-abcdef"}`, `{"a":"line\n[R]"}`},
		{"after a tab escape in json", `{"a":"line\tsk-abcdef"}`, `{"a":"line\t[R]"}`},
		{"after a quote escape in json", `{"a":"line\"sk-abcdef"}`, `{"a":"line\"[R]"}`},
		{"after a backslash escape in json", `{"a":"line\\sk-abcdef"}`, `{"a":"line\\[R]"}`},
		{"after an escaped backslash and n in json", `{"a":"line\\nsk-abcdef"}`, `{"a":"line\\nsk-abcdef"}`},
		{"after three backslashes and n in json", `{"a":"line\\\nsk-abcdef"}`, `{"a":"line\\\n[R]"}`},
		{"after an escaped capital A", `{"a":"Ask-abcdef"}`, `{"a":"Ask-abcdef"}`},
		{"after an escaped lower case a", `{"a":"ask-abcdef"}`, `{"a":"ask-abcdef"}`},
		{"after an escaped digit", `{"a":"5sk-abcdef"}`, `{"a":"5sk-abcdef"}`},
		{"after an escaped underscore", `{"a":"_sk-abcdef"}`, `{"a":"_sk-abcdef"}`},
		{"after an escaped dash", `{"a":"-sk-abcdef"}`, `{"a":"-[R]"}`},
		{"after an escaped space", `{"a":" sk-abcdef"}`, `{"a":" [R]"}`},
		{"after an escaped non-ASCII letter", `{"a":"ésk-abcdef"}`, `{"a":"é[R]"}`},
		{"after a raw non-ASCII letter", `{"a":"ésk-abcdef"}`, `{"a":"é[R]"}`},
		{"after an escape that only looks like \\u", `{"a":"\\u0041sk-abcdef"}`, `{"a":"\\u0041sk-abcdef"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eachPath(t, func(t *testing.T, _ []Decl, extra []Decl) {
				s := mustSet(t, append([]Decl{request("target", `\bsk-[a-z]{6}`, "[R]")}, extra...)...)
				if got := mustApply(t, s, tc.body); got != tc.want {
					t.Fatalf("\nbody %s\ngot  %s\nwant %s", tc.body, got, tc.want)
				}
			})
		})
	}
}

func TestReplacementIsEscapedForJSON(t *testing.T) {
	const replacement = "say \"hi\" \\ back\nline <b>&"
	s := mustSet(t, request("target", `\bsk-[a-z]{6}`, replacement))
	body := `{"a":"x sk-abcdef y","sk-abcdef":"z"}`
	got := mustApply(t, s, body)
	var decoded map[string]string
	if err := json.Unmarshal([]byte(got), &decoded); err != nil {
		t.Fatalf("the edited body is not JSON: %v\n%s", err, got)
	}
	if want := "x " + replacement + " y"; decoded["a"] != want {
		t.Fatalf("value = %q, want %q", decoded["a"], want)
	}
	if decoded["sk-abcdef"] != "z" {
		t.Fatalf("the key changed: %v", decoded)
	}
	if raw := mustApply(t, s, "token sk-abcdef end"); raw != "token "+replacement+" end" {
		t.Fatalf("raw text got %q, want the replacement written as it is", raw)
	}
}

func TestEmptyReplacementRemovesTheMatch(t *testing.T) {
	s := mustSet(t, request("target", `\bsk-[a-z]{6}`, ""))
	if got := mustApply(t, s, `{"a":"x sk-abcdef y"}`); got != `{"a":"x  y"}` {
		t.Fatalf("got %s", got)
	}
}

func TestRequestRulesRunInOrderEachOnThePreviousOutput(t *testing.T) {
	first := request("first", `foo-[0-9]{3}`, "bar-secret")
	second := request("second", `bar-secret`, "[done]")
	eachPath(t, func(t *testing.T, _ []Decl, extra []Decl) {
		forward := mustSet(t, append([]Decl{first, second}, extra...)...)
		if got := mustApply(t, forward, `{"a":"x foo-123 y bar-secret z"}`); got != `{"a":"x [done] y [done] z"}` {
			t.Fatalf("first then second: %s", got)
		}
		backward := mustSet(t, append([]Decl{second, first}, extra...)...)
		if got := mustApply(t, backward, `{"a":"x foo-123 y bar-secret z"}`); got != `{"a":"x bar-secret y [done] z"}` {
			t.Fatalf("second then first: %s", got)
		}
	})
}

func TestOneRulesMatchContainingAnotherRulesLiteral(t *testing.T) {
	outer := request("outer", `key-[a-z]{2}tok-[0-9]{2}`, "[A]")
	inner := request("inner", `tok-[0-9]{2}`, "[B]")
	body := `{"a":"x key-abtok-12 y tok-34 z key-cdtok-56"}`
	eachPath(t, func(t *testing.T, _ []Decl, extra []Decl) {
		if got, want := mustApply(t, mustSet(t, append([]Decl{outer, inner}, extra...)...), body), `{"a":"x [A] y [B] z [A]"}`; got != want {
			t.Fatalf("outer first: got %s want %s", got, want)
		}
		if got, want := mustApply(t, mustSet(t, append([]Decl{inner, outer}, extra...)...), body), `{"a":"x key-ab[B] y [B] z key-cd[B]"}`; got != want {
			t.Fatalf("inner first: got %s want %s", got, want)
		}
	})
}

func TestRulesWhoseLiteralsShareFirstBytes(t *testing.T) {
	decls := []Decl{
		request("live", `sk-live-[a-z]{4}`, "[live]"),
		request("test", `sk-test-[a-z]{4}`, "[test]"),
		request("proj", `sk-proj-[a-z]{4}`, "[proj]"),
		request("digits", `sk-[0-9]{6}`, "[digits]"),
		request("ska", `ska[a-z]{3}`, "[ska]"),
		request("sk-", `sk-[A-Z]{5}`, "[caps]"),
	}
	body := `{"a":"sk-live-abcd sk-test-efgh sk-proj-ijkl sk-123456 skaxyz sk-ABCDE","b":"sk-live-ABCD sk-9 sk-live-abc"}`
	want := `{"a":"[live] [test] [proj] [digits] [ska] [caps]","b":"sk-live-ABCD sk-9 sk-live-abc"}`
	for n := 1; n <= len(decls); n++ {
		t.Run(fmt.Sprintf("%d rules", n), func(t *testing.T) {
			ref := body
			for _, d := range decls[:n] {
				ref = regexp.MustCompile(d.Match).ReplaceAllLiteralString(ref, *d.Replace)
			}
			if n == len(decls) && ref != want {
				t.Fatalf("the reference disagrees with the hand-written expectation:\n%s\n%s", ref, want)
			}
			if got := mustApply(t, mustSet(t, decls[:n]...), body); got != ref {
				t.Fatalf("\ngot  %s\nwant %s", got, ref)
			}
		})
	}
}

func TestEachRuleFindsItsMatchAnywhereInTheBody(t *testing.T) {
	target := request("target", `\bsk-[a-z]{6}`, "[R]")
	pad := strings.Repeat("pad ", 1<<12)
	for name, tc := range map[string]struct{ body, want string }{
		"first bytes":        {"sk-abcdef" + pad, "[R]" + pad},
		"last bytes":         {pad + "sk-abcdef", pad + "[R]"},
		"middle":             {pad + "sk-abcdef" + pad, pad + "[R]" + pad},
		"only match is last": {pad + pad + pad + pad + " sk-abcdef", pad + pad + pad + pad + " [R]"},
		"decoys before":      {pad + "sk-ABCDEF sk-abc " + pad + "sk-abcdef", pad + "sk-ABCDEF sk-abc " + pad + "[R]"},
		"short body":         {"sk-abcdef", "[R]"},
		"literal at the end": {pad + "sk-", pad + "sk-"},
	} {
		t.Run(name, func(t *testing.T) {
			eachPath(t, func(t *testing.T, _ []Decl, extra []Decl) {
				for _, shape := range []func(string) string{func(s string) string { return s }, func(s string) string { return `{"a":"` + s + `"}` }} {
					got := mustApply(t, mustSet(t, append([]Decl{target}, extra...)...), shape(tc.body))
					if want := shape(tc.want); got != want {
						t.Fatalf("got %d bytes, want %d; the first difference is at %d", len(got), len(want), firstDifference(got, want))
					}
				}
			})
		})
	}
}

func TestEveryRuleOfALargeSetFindsItsMatch(t *testing.T) {
	var decls []Decl
	for i := range 12 {
		decls = append(decls, request(fmt.Sprintf("r%d", i), fmt.Sprintf(`tk%02d-[a-z]{4}`, i), fmt.Sprintf("[%d]", i)))
	}
	for i := range decls {
		body := `{"a":"` + strings.Repeat("filler ", 6000) + fmt.Sprintf("tk%02d-abcd", i) + ` end"}`
		want := strings.Replace(body, fmt.Sprintf("tk%02d-abcd", i), fmt.Sprintf("[%d]", i), 1)
		if got := mustApply(t, mustSet(t, decls...), body); got != want {
			t.Fatalf("rule %d: the match was not replaced", i)
		}
	}
}

func firstDifference(a, b string) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return i
		}
	}
	return min(len(a), len(b))
}

func TestMatchesAtEveryOffsetAroundPieceBoundaries(t *testing.T) {
	secret := "sk-abcdefghijklmnopqrstuvwxyz0123"
	for _, extra := range []int{0, 3} {
		t.Run(fmt.Sprintf("%d dummy rules", extra), func(t *testing.T) {
			s := mustSet(t, append([]Decl{request("target", `\bsk-[A-Za-z0-9]{20,40}`, "[R]")}, dummyRules(extra)...)...)
			for _, boundary := range []int{piece, 2 * piece, 5 * piece} {
				for start := boundary - len(secret) - 4; start <= boundary+4; start++ {
					for _, shape := range []string{"json value", "raw text", "json key"} {
						var prefix, suffix string
						switch shape {
						case "json value":
							prefix, suffix = `{"a":"`, `"}`
						case "raw text":
						case "json key":
							prefix, suffix = `{"a":1,"`, `":1}`
						}
						pad := start - len(prefix) - 1
						body := prefix + strings.Repeat("x", pad) + " " + secret + suffix
						if len(body) < start || body[start:start+3] != "sk-" {
							t.Fatalf("setup: the secret does not start at %d", start)
						}
						want := strings.Replace(body, secret, "[R]", 1)
						if shape == "json key" {
							want = body
						}
						if got := mustApply(t, s, body); got != want {
							t.Fatalf("%s, secret at %d (boundary %d): got %d bytes, want %d, first difference at %d", shape, start, boundary, len(got), len(want), firstDifference(got, want))
						}
					}
				}
			}
		})
	}
}

func TestAStringThatSpansManyPiecesIsOneValue(t *testing.T) {
	secret := "sk-abcdefghijklmnopqrstuvwxyz0123"
	var body, want strings.Builder
	body.WriteString(`{"big":"`)
	want.WriteString(`{"big":"`)
	for i := 0; i < 20; i++ {
		filler := strings.Repeat("a quiet sentence. ", 150+i*7)
		body.WriteString(filler + " " + secret + `\n`)
		want.WriteString(filler + " [R]" + `\n`)
	}
	body.WriteString(`","` + secret + strings.Repeat("k", 40000) + `":"v"}`)
	want.WriteString(`","` + secret + strings.Repeat("k", 40000) + `":"v"}`)
	eachPath(t, func(t *testing.T, _ []Decl, extra []Decl) {
		s := mustSet(t, append([]Decl{request("target", `\bsk-[A-Za-z0-9]{20,40}`, "[R]")}, extra...)...)
		got := mustApply(t, s, body.String())
		if got != want.String() {
			t.Fatalf("got %d bytes, want %d, first difference at %d", len(got), want.Len(), firstDifference(got, want.String()))
		}
	})
}

type bigRule struct {
	id, match, replace string
	secret             func(r *rand.Rand) string
}

func alnum(r *rand.Rand, chars string, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = chars[r.Intn(len(chars))]
	}
	return string(b)
}

const (
	lower = "abcdefghijklmnopqrstuvwxyz"
	upper = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	digit = "0123456789"
)

var bigRules = []bigRule{
	{"sk", `\bsk-[A-Za-z0-9]{20,40}`, "[sk]", func(r *rand.Rand) string { return "sk-" + alnum(r, lower+upper+digit, 20+r.Intn(21)) }},
	{"ghp", `\bghp_[A-Za-z0-9]{36}`, "[ghp]", func(r *rand.Rand) string { return "ghp_" + alnum(r, lower+upper+digit, 36) }},
	{"ant", `\bsk-ant-[a-z0-9]{10,20}`, "[ant]", func(r *rand.Rand) string { return "sk-ant-" + alnum(r, lower+digit, 10+r.Intn(11)) }},
	{"aws", `\bAKIA[A-Z0-9]{16}`, "[aws]", func(r *rand.Rand) string { return "AKIA" + alnum(r, upper+digit, 16) }},
	{"slack", `\bxoxb-[0-9]{10,12}-[a-z]{8}`, "[slack]", func(r *rand.Rand) string { return "xoxb-" + alnum(r, digit, 10+r.Intn(3)) + "-" + alnum(r, lower, 8) }},
}

func bigDecls() []Decl {
	var decls []Decl
	for _, br := range bigRules {
		decls = append(decls, request(br.id, br.match, br.replace))
	}
	return decls
}

func words(r *rand.Rand, max int) string {
	var b strings.Builder
	for n := r.Intn(max + 1); b.Len() < n; {
		b.WriteString(alnum(r, lower, 1+r.Intn(9)))
		b.WriteByte(" .,-"[r.Intn(4)])
	}
	return b.String()
}

type bigBody struct {
	body, want string
	replaced   map[string]int
}

func walkReplace(v any, f func(string) string) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, e := range x {
			out[k] = walkReplace(e, f)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = walkReplace(e, f)
		}
		return out
	case string:
		return f(x)
	}
	return v
}

func TestLargeBodyMatchesAnIndependentDecodeWalkReplace(t *testing.T) {
	for seed := int64(1); seed <= 3; seed++ {
		body := makeBigBody(seed, 700<<10)
		var parsed any
		if err := json.Unmarshal([]byte(body.body), &parsed); err != nil {
			t.Fatalf("seed %d: the generated body is not JSON: %v", seed, err)
		}
		var res []*regexp.Regexp
		for _, br := range bigRules {
			res = append(res, regexp.MustCompile(br.match))
		}
		want := walkReplace(parsed, func(s string) string {
			for i, re := range res {
				s = re.ReplaceAllLiteralString(s, bigRules[i].replace)
			}
			return s
		})
		for _, extra := range []int{0, 3} {
			s := mustSet(t, append(bigDecls(), dummyRules(extra)...)...)
			got := mustApply(t, s, body.body)
			if got != body.want {
				t.Fatalf("seed %d, %d dummy rules: got %d bytes, want %d, first difference at %d", seed, extra, len(got), len(body.want), firstDifference(got, body.want))
			}
			var decoded any
			if err := json.Unmarshal([]byte(got), &decoded); err != nil {
				t.Fatalf("seed %d: the edited body is not JSON: %v", seed, err)
			}
			if !reflect.DeepEqual(decoded, want) {
				t.Fatalf("seed %d, %d dummy rules: the edited body differs from decoding, replacing in string values and encoding again", seed, extra)
			}
			for _, rs := range s.Status().Rules {
				if rs.Matches != int64(body.replaced[rs.Rule]) {
					t.Errorf("seed %d, rule %s: matches %d, want %d", seed, rs.Rule, rs.Matches, body.replaced[rs.Rule])
				}
			}
		}
	}
}

func makeBigBody(seed int64, size int) bigBody {
	r := rand.New(rand.NewSource(seed))
	var body, want strings.Builder
	replaced := map[string]int{}
	both := func(s string) { body.WriteString(s); want.WriteString(s) }
	both(`{"model":"m","messages":[`)
	for i := 0; body.Len() < size; i++ {
		if i > 0 {
			both(",\n")
		}
		both(`{"role":"user"`)
		if r.Intn(4) == 0 {
			both(`,"` + bigRules[r.Intn(len(bigRules))].secret(r) + `":"kept"`)
		}
		both(`,"content":"`)
		for part := 1 + r.Intn(4); part > 0; part-- {
			both(words(r, 200) + " ")
			br := bigRules[r.Intn(len(bigRules))]
			secret := br.secret(r)
			switch r.Intn(5) {
			case 0:
				body.WriteString(secret)
				want.WriteString(br.replace)
				replaced[br.id]++
			case 1:
				body.WriteString(`\n` + secret)
				want.WriteString(`\n` + br.replace)
				replaced[br.id]++
			case 2:
				both("A" + secret)
			case 3:
				both(`\u0041` + secret)
			default:
				both("plain text")
			}
			both(" ")
		}
		both(`"}`)
	}
	both(`]}`)
	return bigBody{body.String(), want.String(), replaced}
}

func TestRefuseRuleRefusesARequestWithAMatch(t *testing.T) {
	s := mustSet(t, refusing("no-keys", `\bsk-[a-z]{6}`, "keys stay on this computer"))
	got, e := applyBody(s, `{"a":"x sk-abcdef"}`)
	if e == nil {
		t.Fatalf("not refused, body %s", got)
	}
	if e.Status != 400 || e.Code != llm.CodeInvalidRequest || e.RefusedBy != testPackage {
		t.Fatalf("error = %+v, want status 400, code invalid_request, refused by %s", e, testPackage)
	}
	if !strings.Contains(e.Message, testTitle) || !strings.Contains(e.Message, "keys stay on this computer") {
		t.Fatalf("message %q names neither the package title nor the rule's message", e.Message)
	}
	st := s.Status().Rules[0]
	if st.Refused != 1 || st.Runs != 1 || st.Matches != 1 {
		t.Fatalf("status = %+v", st)
	}

	if body, e := applyBody(s, `{"sk-abcdef":"x"}`); e != nil || body != `{"sk-abcdef":"x"}` {
		t.Fatalf("a key match refused or changed the body: %v %s", e, body)
	}
	if st := s.Status().Rules[0]; st.Refused != 1 || st.Runs != 2 {
		t.Fatalf("status after a clean request = %+v", st)
	}
	if _, e := applyBody(s, "raw sk-abcdef"); e == nil || e.RefusedBy != testPackage {
		t.Fatalf("raw text with a match: %+v", e)
	}
	if st := s.Status().Rules[0]; st.Refused != 2 {
		t.Fatalf("refused = %d, want 2", st.Refused)
	}
}

func TestRefuseRuleSeesTheOutputOfEarlierRules(t *testing.T) {
	body := `{"a":"x sk-abcdef"}`
	removeFirst := mustSet(t, request("remove", `\bsk-[a-z]{6}`, "[R]"), refusing("refuse", `\bsk-[a-z]{6}`, "no"))
	if got, e := applyBody(removeFirst, body); e != nil || got != `{"a":"x [R]"}` {
		t.Fatalf("remove then refuse: %v %s", e, got)
	}
	refuseFirst := mustSet(t, refusing("refuse", `\bsk-[a-z]{6}`, "no"), request("remove", `\bsk-[a-z]{6}`, "[R]"))
	if _, e := applyBody(refuseFirst, body); e == nil {
		t.Fatal("refuse then remove: not refused")
	}
}

func TestStatusListsEachRuleWithItsCounters(t *testing.T) {
	s := mustSet(t, request("keys", `\bsk-[a-z]{6}`, "[R]"), request("other", `\bzz-[a-z]{6}`, "[Z]"), reply("reply", `\bsk-[a-z]{6}`, "[R]"))
	mustApply(t, s, `{"a":"sk-abcdef sk-ghijkl"}`)
	mustApply(t, s, `{"a":"nothing"}`)
	mustApply(t, s, `{"a":"zz-abcdef"}`)
	st := s.Status()
	if st.Package != testPackage || st.Breaker != BreakerClosed || st.BreakerOpen != 0 || st.BudgetMS != 2000 {
		t.Fatalf("status = %+v", st)
	}
	if len(st.Rules) != 3 {
		t.Fatalf("rules = %+v", st.Rules)
	}
	keys, other := st.Rules[0], st.Rules[1]
	if keys.Rule != "keys" || keys.Phase != PhaseRequest || keys.Package != testPackage || keys.OnError != OnErrorPass || keys.Runs != 3 || keys.Matches != 2 || keys.Refused != 0 || keys.Overruns != 0 {
		t.Fatalf("keys = %+v", keys)
	}
	if other.Rule != "other" || other.Runs != 3 || other.Matches != 1 {
		t.Fatalf("other = %+v", other)
	}
	if st.Rules[2].Rule != "reply" || st.Rules[2].Phase != PhaseReply {
		t.Fatalf("reply rule = %+v", st.Rules[2])
	}
	for until := time.Now().Add(time.Second); s.Status().Rules[0].TimeMS <= 0 && time.Now().Before(until); {
		mustApply(t, s, `{"a":"sk-abcdef sk-ghijkl"}`)
	}
	if ms := s.Status().Rules[0].TimeMS; ms <= 0 {
		t.Errorf("keys time = %v ms after a second of its work, want some", ms)
	}
}

func TestAKeyOutsideTheStringsOfABrokenJSONBodyIsStillReplaced(t *testing.T) {
	eachPath(t, func(t *testing.T, _ []Decl, extra []Decl) {
		s := mustSet(t, append([]Decl{request("key", `\bsk-[a-z]{8}`, "[x]")}, extra...)...)
		for body, want := range map[string]string{
			`{"a":"x"} sk-abcdefgh`:    `{"a":"x"} [x]`,
			`{"a":"x sk-abcdefgh`:      `{"a":"x [x]`,
			`[1, sk-abcdefgh]`:         `[1, [x]]`,
			`{"a":"\tsk-abcdefgh"}`:    `{"a":"\t[x]"}`,
			`{"sk-abcdefgh":"a name"}`: `{"sk-abcdefgh":"a name"}`,
		} {
			if got := mustApply(t, s, body); got != want {
				t.Errorf("%s became %s, want %s", body, got, want)
			}
		}
	})
}

func TestADigitRuleNeverEditsJSONOutsideItsStrings(t *testing.T) {
	s := mustSet(t, request("num", `123[0-9]{3}`, "0"))
	body := `{"n":123456,"s":"123456"}`
	if got, want := mustApply(t, s, body), `{"n":123456,"s":"0"}`; got != want {
		t.Errorf("%s became %s, want %s", body, got, want)
	}
}

func TestConcurrentRequestsEachFindTheirOwnKeys(t *testing.T) {
	for _, extra := range [][]Decl{nil, dummyRules(3)} {
		s := mustSet(t, append([]Decl{request("key", `sk-[a-z]{8}`, "[x]")}, extra...)...)
		var wg sync.WaitGroup
		failed := atomic.Int32{}
		for i := range 64 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				body := fmt.Sprintf(`{"messages":[{"content":"%s sk-abcdefgh"}]}`, strings.Repeat("x", i*37))
				if got := mustApply(t, s, body); strings.Contains(got, "sk-abcdefgh") {
					failed.Add(1)
				}
			}()
		}
		wg.Wait()
		if n := failed.Load(); n > 0 {
			t.Errorf("with %d other rules, %d of 64 concurrent requests kept their key", len(extra), n)
		}
	}
}
