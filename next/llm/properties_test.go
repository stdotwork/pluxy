package llm

import (
	"encoding/base64"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

func randomText(r *rand.Rand, maxRunes int) string {
	alphabet := []rune{'a', 'Z', '0', ' ', '(', ')', 'é', 'ü', '€', '漢', '😀', '́', '\n'}
	var b strings.Builder
	for range r.IntN(maxRunes + 1) {
		b.WriteRune(alphabet[r.IntN(len(alphabet))])
	}
	return b.String()
}

func TestByteAndRuneOffsetsAreInverseOnEveryBoundary(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for range 3000 {
		s := randomText(r, 24)
		if !utf8.ValidString(s) {
			t.Fatalf("generator made invalid UTF-8 %q", s)
		}
		runes := utf8.RuneCountInString(s)
		boundary := map[int]int{}
		off := 0
		for n, c := range []rune(s) {
			boundary[off] = n
			off += utf8.RuneLen(c)
		}
		boundary[len(s)] = runes
		for byteOff := -1; byteOff <= len(s)+1; byteOff++ {
			runeOff, ok := UTF8ByteToRuneOffset(s, byteOff)
			want, onBoundary := boundary[byteOff]
			if ok != onBoundary || ok && runeOff != want {
				t.Fatalf("UTF8ByteToRuneOffset(%q, %d) = %d, %v; want %d, %v", s, byteOff, runeOff, ok, want, onBoundary)
			}
			if ok {
				if back, ok := RuneToUTF8ByteOffset(s, runeOff); !ok || back != byteOff {
					t.Fatalf("RuneToUTF8ByteOffset(%q, %d) = %d, %v; want back %d", s, runeOff, back, ok, byteOff)
				}
			}
		}
		for runeOff := -1; runeOff <= runes+1; runeOff++ {
			byteOff, ok := RuneToUTF8ByteOffset(s, runeOff)
			if want := runeOff >= 0 && runeOff <= runes; ok != want {
				t.Fatalf("RuneToUTF8ByteOffset(%q, %d) ok = %v, want %v", s, runeOff, ok, want)
			}
			if ok && byteOff != len(string([]rune(s)[:runeOff])) {
				t.Fatalf("RuneToUTF8ByteOffset(%q, %d) = %d, want the byte length of the first %d runes", s, runeOff, byteOff, runeOff)
			}
		}
	}
}

func TestSplitThinkingSuffixTakesBackOnlyWhatItTook(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	suffixes := append([]string{"none", "auto", "-1", "0", "512", "007", "99999999", " High ", "XHIGH", "", "foo", "-2", "1.5", "high)", "(low"},
		ThinkingLevels...)
	models := []string{"gpt-5", "a(b)", "claude 4", "m", "(", ")", "é", ""}
	for range 4000 {
		model := models[r.IntN(len(models))] + randomText(r, 4)
		suffix := suffixes[r.IntN(len(suffixes))]
		name := model + "(" + suffix + ")"
		gotModel, gotSuffix := SplitThinkingSuffix(name)
		if gotSuffix == "" {
			if gotModel != name {
				t.Fatalf("SplitThinkingSuffix(%q) = %q with no suffix, want the name back whole", name, gotModel)
			}
			continue
		}
		if gotModel == "" || !strings.HasPrefix(name, gotModel+"(") || !strings.HasSuffix(name, ")") {
			t.Fatalf("SplitThinkingSuffix(%q) = %q, %q: the model is not what stands before the suffix", name, gotModel, gotSuffix)
		}
		if n, err := strconv.Atoi(gotSuffix); err == nil {
			if n < 0 || strconv.Itoa(n) != gotSuffix {
				t.Fatalf("SplitThinkingSuffix(%q) suffix %q is not a plain whole number of 0 or more", name, gotSuffix)
			}
		} else if gotSuffix != "none" && gotSuffix != "auto" && !slices.Contains(ThinkingLevels, gotSuffix) {
			t.Fatalf("SplitThinkingSuffix(%q) suffix %q is neither a level, none, auto nor a budget", name, gotSuffix)
		}
		if again, suffix2 := SplitThinkingSuffix(gotModel + "(" + gotSuffix + ")"); again != gotModel || suffix2 != gotSuffix {
			t.Fatalf("SplitThinkingSuffix of the rebuilt %q = %q, %q; want %q, %q", gotModel+"("+gotSuffix+")", again, suffix2, gotModel, gotSuffix)
		}
	}
}

func TestThinkingEffortNeverFallsAsTheBudgetGrows(t *testing.T) {
	rank := map[string]int{"none": 0}
	for i, l := range ThinkingLevels {
		rank[l] = i + 1
	}
	r := rand.New(rand.NewPCG(7, 8))
	budgets := []int{0, 1, 511, 512, 513, 1023, 1024, 1025, 8191, 8192, 8193, 24575, 24576, 24577, 1 << 30}
	for range 2000 {
		budgets = append(budgets, r.IntN(40000))
	}
	slices.Sort(budgets)
	prev := 0
	for _, n := range budgets {
		effort := ThinkingEffort(strconv.Itoa(n))
		got, ok := rank[effort]
		if !ok {
			t.Fatalf("ThinkingEffort(%d) = %q, which is no level", n, effort)
		}
		if got < prev {
			t.Fatalf("ThinkingEffort(%d) = %q ranks below the effort of a smaller budget", n, effort)
		}
		prev = got
		if again := ThinkingEffort(effort); again != effort {
			t.Fatalf("ThinkingEffort(%q) = %q, want the level back unchanged", effort, again)
		}
	}
	if got := ThinkingEffort("auto"); got != "auto" {
		t.Fatalf("ThinkingEffort(auto) = %q", got)
	}
}

func TestBase64ValidAgreesWithTheStandardDecoder(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 10))
	decodes := func(s string) bool {
		s = strings.NewReplacer("\r", "", "\n", "").Replace(s)
		if s == "" {
			return false
		}
		_, padded := base64.StdEncoding.DecodeString(s)
		_, raw := base64.RawStdEncoding.DecodeString(s)
		return padded == nil || raw == nil
	}
	alphabet := "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	check := func(s string) {
		t.Helper()
		if got, want := Base64Valid(s), decodes(s); got != want {
			t.Fatalf("Base64Valid(%q) = %v, the standard decoder says %v", s, got, want)
		}
	}
	for range 4000 {
		raw := make([]byte, r.IntN(12))
		for i := range raw {
			raw[i] = byte(r.IntN(256))
		}
		for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding} {
			s := enc.EncodeToString(raw)
			check(s)
			check(s + "\r\n")
			if len(s) > 2 {
				check(s[:2] + "\r\n" + s[2:])
				check(s + "=")
				check(s[:len(s)-1])
				check(s[:1] + "-" + s[2:])
				check(s[:1] + "=" + s[2:])
			}
		}
		var b strings.Builder
		for range r.IntN(9) {
			switch r.IntN(12) {
			case 0:
				b.WriteByte('=')
			case 1:
				b.WriteByte('\n')
			case 2:
				b.WriteByte("-_ \t*"[r.IntN(5)])
			default:
				b.WriteByte(alphabet[r.IntN(len(alphabet))])
			}
		}
		check(b.String())
	}
	for _, s := range []string{"", "=", "==", "====", "\r\n", "A", "AA", "AAA", "AAAA", "AA==", "AAA=", "A===", "AA=A"} {
		check(s)
	}
}
