package rules

import (
	"context"
	"fmt"
	"math/rand"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/internal/contrib"
	"github.com/stdotwork/pluxy/next/llm"
)

const keyPattern = `sk-[A-Za-z0-9]{8,16}`

var keyRegexp = regexp.MustCompile(keyPattern)

func textDelta(index int, d string) llm.Event {
	return llm.Event{Type: llm.EventTextDelta, Index: index, Delta: d}
}

func reasoningDelta(index int, d string) llm.Event {
	return llm.Event{Type: llm.EventReasoningDelta, Index: index, Delta: d}
}

func itemEnd(index int) llm.Event { return llm.Event{Type: llm.EventItemEnd, Index: index} }

func finish() llm.Event {
	return llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}}
}

func replyEdit(t testing.TB, s *Set) contrib.Edit {
	t.Helper()
	e := s.ReplyEdit(context.Background(), &contrib.Reply{Entry: contrib.EntryGenerate})
	if e == nil {
		t.Fatal("no reply edit")
	}
	return e
}

type collector struct {
	edit   contrib.Edit
	events []llm.Event
}

func newCollector(t testing.TB, s *Set) *collector { return &collector{edit: replyEdit(t, s)} }

func (c *collector) push(evs ...llm.Event) {
	for _, ev := range evs {
		c.edit(ev, func(out llm.Event) { c.events = append(c.events, out) })
	}
}

func (c *collector) text(typ string, index int) string {
	var b strings.Builder
	for _, ev := range c.events {
		if ev.Type == typ && ev.Index == index {
			b.WriteString(ev.Delta)
		}
	}
	return b.String()
}

func (c *collector) emittedText() string { return c.text(llm.EventTextDelta, 0) }

func (c *collector) types() []string {
	var out []string
	for _, ev := range c.events {
		out = append(out, ev.Type)
	}
	return out
}

func replySet(t testing.TB, decls ...Decl) *Set {
	t.Helper()
	return mustSet(t, decls...)
}

func keySet(t testing.TB) *Set { return replySet(t, reply("keys", keyPattern, "[x]")) }

func streamText(t testing.TB, s *Set, deltas ...string) *collector {
	t.Helper()
	c := newCollector(t, s)
	for _, d := range deltas {
		c.push(textDelta(0, d))
	}
	c.push(itemEnd(0), finish())
	return c
}

func TestASecretSplitAcrossTwoDeltasIsReplacedAtEverySplitPoint(t *testing.T) {
	s := keySet(t)
	for _, whole := range []string{
		"my key is sk-abcdefgh1234 and that is all",
		"sk-abcdefgh1234 at the start",
		"at the end sk-abcdefgh1234",
		"sk-abcdefgh1234",
		"two sk-abcdefgh sk-ABCDEFGH12345678xyz done",
		"decoy sk-abc and sk- and sk-abcdefg then sk-abcdefgh",
		"a maximal key sk-abcdefghijklmnop and more keys sk-abcdefghijklmnopqrstuvwxyz",
	} {
		want := keyRegexp.ReplaceAllLiteralString(whole, "[x]")
		for i := 0; i <= len(whole); i++ {
			c := streamText(t, s, whole[:i], whole[i:])
			if got := c.emittedText(); got != want {
				t.Fatalf("%q split at %d (%q | %q): got %q, want %q", whole, i, whole[:i], whole[i:], got, want)
			}
		}
	}
}

func TestASecretSplitAcrossThreeDeltasIsReplacedAtEverySplitPoint(t *testing.T) {
	s := keySet(t)
	whole := "ab sk-abcdefgh12 cd sk-XYZ12345 e"
	want := keyRegexp.ReplaceAllLiteralString(whole, "[x]")
	for i := 0; i <= len(whole); i++ {
		for j := i; j <= len(whole); j++ {
			if got := streamText(t, s, whole[:i], whole[i:j], whole[j:]).emittedText(); got != want {
				t.Fatalf("split at %d and %d: got %q, want %q", i, j, got, want)
			}
		}
	}
}

func TestASecretSentOneByteAtATimeIsReplaced(t *testing.T) {
	s := keySet(t)
	whole := "before sk-abcdefghijklmnop after sk-0123456789 end."
	var deltas []string
	for _, b := range []byte(whole) {
		deltas = append(deltas, string([]byte{b}))
	}
	if got, want := streamText(t, s, deltas...).emittedText(), keyRegexp.ReplaceAllLiteralString(whole, "[x]"); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestTheClientNeverSeesAPartOfASecretWhileItIsHeld(t *testing.T) {
	s := keySet(t)
	c := newCollector(t, s)
	for _, d := range []string{"key sk-", "abcd", "efgh", "ijkl", " done"} {
		c.push(textDelta(0, d))
		if strings.Contains(c.emittedText(), "sk-") || strings.Contains(c.emittedText(), "abcd") {
			t.Fatalf("after %q the client has %q", d, c.emittedText())
		}
	}
	c.push(itemEnd(0), finish())
	if got := c.emittedText(); got != "key [x] done" {
		t.Fatalf("got %q", got)
	}
}

func TestLeadingWordBoundaryOfAReplyRuleHoldsAcrossDeltas(t *testing.T) {
	s := replySet(t, reply("keys", `\b`+keyPattern, "[x]"))
	for _, tc := range []struct{ whole, want string }{
		{"x sk-abcdefgh!", "x [x]!"},
		{"xsk-abcdefgh!", "xsk-abcdefgh!"},
		{"a-sk-abcdefgh!", "a-[x]!"},
		{"a_sk-abcdefgh!", "a_sk-abcdefgh!"},
		{"sk-abcdefgh!", "[x]!"},
		{"9sk-abcdefgh!", "9sk-abcdefgh!"},
	} {
		for i := 0; i <= len(tc.whole); i++ {
			if got := streamText(t, s, tc.whole[:i], tc.whole[i:]).emittedText(); got != tc.want {
				t.Fatalf("%q split at %d: got %q, want %q", tc.whole, i, got, tc.want)
			}
		}
	}
	if got := streamText(t, s, "word", "sk-abcdefgh!").emittedText(); got != "wordsk-abcdefgh!" {
		t.Fatalf("a word character at the end of the earlier delta: %q", got)
	}
	if got := streamText(t, s, "word ", "sk-abcdefgh!").emittedText(); got != "word [x]!" {
		t.Fatalf("a space at the end of the earlier delta: %q", got)
	}
}

func TestEveryRandomSplitGivesTheWholeTextReplacement(t *testing.T) {
	s := keySet(t)
	r := rand.New(rand.NewSource(7))
	fragments := []string{"sk-", "sk", "-", "s", "k-a", "abcdefgh", "12345678", " ", ".", "ab", "XYZ", "sk-sk-", "é", "日本", "\n"}
	for range 3000 {
		var whole strings.Builder
		for range 1 + r.Intn(25) {
			whole.WriteString(fragments[r.Intn(len(fragments))])
		}
		text := whole.String()
		var deltas []string
		for rest := text; rest != ""; {
			n := 1 + r.Intn(9)
			for n < len(rest) && !utf8.RuneStart(rest[n]) {
				n++
			}
			n = min(n, len(rest))
			deltas = append(deltas, rest[:n])
			rest = rest[n:]
		}
		c := streamText(t, s, deltas...)
		if got, want := c.emittedText(), keyRegexp.ReplaceAllLiteralString(text, "[x]"); got != want {
			t.Fatalf("deltas %q: got %q, want %q", deltas, got, want)
		}
		for _, ev := range c.events {
			if !utf8.ValidString(ev.Delta) {
				t.Fatalf("deltas %q: the event %+v is not valid UTF-8", deltas, ev)
			}
		}
	}
}

func TestTextWithNoLiteralStartIsHeldBackByAtMostTheLiteralLengthMinusOne(t *testing.T) {
	s := keySet(t)
	c := newCollector(t, s)
	input := ""
	for _, d := range []string{"h", "e", "llo", " wor", "ld, this is a longer delta with no key in it at all", "x", "yz"} {
		input += d
		c.push(textDelta(0, d))
		got := c.emittedText()
		if !strings.HasPrefix(input, got) {
			t.Fatalf("after %q the output %q is not a prefix of the input", input, got)
		}
		if withheld := len(input) - len(got); withheld > len("sk-")-1 {
			t.Fatalf("after %q %d bytes are held back (%q), want at most 2", input, withheld, input[len(got):])
		}
	}
	c.push(finish())
	if got := c.emittedText(); got != input {
		t.Fatalf("at the end the client has %q, want %q", got, input)
	}
}

func TestTextAfterALiteralStartIsHeldAtMostTheLongestMatchLength(t *testing.T) {
	s := keySet(t)
	const longest = len("sk-") + 16
	c := newCollector(t, s)
	c.push(textDelta(0, "hello sk-ab"))
	if got := c.emittedText(); got != "hello " {
		t.Fatalf("a possible key started: emitted %q, want %q", got, "hello ")
	}
	c.push(textDelta(0, "!!"))
	if got := c.emittedText(); got != "hello " {
		t.Fatalf("emitted %q", got)
	}

	c = newCollector(t, s)
	input := ""
	r := rand.New(rand.NewSource(3))
	fragments := []string{"sk-", "sk", "-", " ", "!", "s", "k-", ".", "-sk-"}
	for range 400 {
		d := fragments[r.Intn(len(fragments))]
		input += d
		c.push(textDelta(0, d))
		got := c.emittedText()
		if !strings.HasPrefix(input, got) {
			t.Fatalf("after %q the output %q is not a prefix of the input", input, got)
		}
		withheld := len(input) - len(got)
		tail := input[max(0, len(input)-longest):]
		if withheld > longest || (!strings.Contains(tail, "sk-") && withheld > len("sk-")-1) {
			t.Fatalf("after ...%q %d bytes are held back, want at most %d (or 2 with no literal start in the last %d bytes)", tail, withheld, longest, longest)
		}
	}
}

func TestAMultiByteCharacterIsNeverSplit(t *testing.T) {
	s := keySet(t)
	texts := []string{
		"héllo wörld 日本語 🙂 ok",
		"日本語日本語日本語",
		"🙂",
		"日 sk-abcdefgh 語 🙂🙂",
		"sk-abcdefgh日本",
		"é",
		"sk-日本語",
	}
	check := func(t *testing.T, c *collector, want string) {
		t.Helper()
		for _, ev := range c.events {
			if !utf8.ValidString(ev.Delta) {
				t.Fatalf("the event %q is not valid UTF-8", ev.Delta)
			}
		}
		if got := c.emittedText(); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	for _, text := range texts {
		want := keyRegexp.ReplaceAllLiteralString(text, "[x]")
		t.Run(text, func(t *testing.T) {
			check(t, streamText(t, s, text), want)
			var runes []string
			for _, r := range text {
				runes = append(runes, string(r))
			}
			check(t, streamText(t, s, runes...), want)
			for i := range text {
				if utf8.RuneStart(text[i]) {
					check(t, streamText(t, s, text[:i], text[i:]), want)
				}
			}
		})
	}
}

func TestHeldTextIsEmittedBeforeAnyOtherEvent(t *testing.T) {
	for _, other := range []llm.Event{
		itemEnd(0),
		finish(),
		{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUpstream, Message: "boom"}},
		{Type: llm.EventToolInputDelta, Index: 3, Delta: `{"a"`},
	} {
		t.Run(other.Type, func(t *testing.T) {
			c := newCollector(t, keySet(t))
			c.push(textDelta(0, "hello sk-abc"))
			if got := c.emittedText(); got != "hello " {
				t.Fatalf("before the event %q is out, want %q", got, "hello ")
			}
			c.push(other)
			if len(c.events) != 3 {
				t.Fatalf("events = %+v", c.events)
			}
			if c.events[1].Type != llm.EventTextDelta || c.events[1].Delta != "sk-abc" || c.events[1].Index != 0 {
				t.Fatalf("the held text did not come out first: %+v", c.events)
			}
			if c.events[2].Type != other.Type || c.events[2].Index != other.Index || c.events[2].Delta != other.Delta || c.events[2].Error != other.Error {
				t.Fatalf("the event itself changed: %+v", c.events[2])
			}
		})
	}
}

func TestEventsOtherThanDeltasPassUnchangedAndInOrder(t *testing.T) {
	c := newCollector(t, keySet(t))
	start := llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r1"}}
	fin := finish()
	fin.Usage = &llm.Usage{}
	c.push(start, textDelta(0, "a sk-abcdefgh b"), itemEnd(0), fin)
	if want := []string{llm.EventResponseStart, llm.EventTextDelta, llm.EventTextDelta, llm.EventItemEnd, llm.EventFinish}; fmt.Sprint(c.types()) != fmt.Sprint(want) {
		t.Fatalf("types = %v, want %v", c.types(), want)
	}
	if c.events[0].Response != start.Response || c.events[4].Finish != fin.Finish || c.events[4].Usage != fin.Usage {
		t.Fatalf("an event's contents changed: %+v", c.events)
	}
	if c.emittedText() != "a [x] b" {
		t.Fatalf("text = %q", c.emittedText())
	}
}

func TestEditedDeltasKeepTheirIndexAndType(t *testing.T) {
	c := newCollector(t, keySet(t))
	c.push(textDelta(2, "x sk-abcdefgh y"), reasoningDelta(5, "z sk-abcdefgh w"), itemEnd(2))
	if got := c.text(llm.EventTextDelta, 2); got != "x [x] y" {
		t.Fatalf("text 2 = %q", got)
	}
	if got := c.text(llm.EventReasoningDelta, 5); got != "z [x] w" {
		t.Fatalf("reasoning 5 = %q", got)
	}
}

func TestTextAndReasoningAreEditedPerTypeAndIndex(t *testing.T) {
	c := newCollector(t, keySet(t))
	c.push(
		textDelta(0, "key sk-abc"),
		reasoningDelta(0, "think sk-ab"),
		textDelta(1, "plain sk"),
		textDelta(0, "defghij done"),
		reasoningDelta(0, "cdefgh!"),
		textDelta(1, "-abcdefgh2 end"),
		reasoningDelta(1, "other"),
		itemEnd(0), finish(),
	)
	for _, tc := range []struct {
		typ   string
		index int
		want  string
	}{
		{llm.EventTextDelta, 0, "key [x] done"},
		{llm.EventReasoningDelta, 0, "think [x]!"},
		{llm.EventTextDelta, 1, "plain [x] end"},
		{llm.EventReasoningDelta, 1, "other"},
	} {
		if got := c.text(tc.typ, tc.index); got != tc.want {
			t.Errorf("%s %d: got %q, want %q", tc.typ, tc.index, got, tc.want)
		}
	}
	if last := c.events[len(c.events)-1]; last.Type != llm.EventFinish {
		t.Fatalf("last event = %+v", last)
	}
}

func TestToolInputIsNotEdited(t *testing.T) {
	c := newCollector(t, keySet(t))
	ev := llm.Event{Type: llm.EventToolInputDelta, Index: 0, Delta: `{"key":"sk-abcdefgh"}`}
	c.push(ev, finish())
	if len(c.events) != 2 || c.events[0].Type != ev.Type || c.events[0].Delta != ev.Delta || c.events[0].Index != ev.Index {
		t.Fatalf("events = %+v", c.events)
	}
}

func TestSeveralReplyRulesChain(t *testing.T) {
	first := reply("first", `abc-[0-9]{3}`, "sk-ABCDEFGH")
	second := reply("second", keyPattern, "[x]")
	whole := "a abc-123 b sk-abcdefgh c abc-9 d"
	for _, tc := range []struct {
		name  string
		decls []Decl
		want  string
	}{
		{"second sees the first's output", []Decl{first, second}, "a [x] b [x] c abc-9 d"},
		{"the first does not see the second's", []Decl{second, first}, "a sk-ABCDEFGH b [x] c abc-9 d"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := replySet(t, tc.decls...)
			for i := 0; i <= len(whole); i++ {
				if got := streamText(t, s, whole[:i], whole[i:]).emittedText(); got != tc.want {
					t.Fatalf("split at %d: got %q, want %q", i, got, tc.want)
				}
			}
			var bytes []string
			for _, b := range []byte(whole) {
				bytes = append(bytes, string([]byte{b}))
			}
			if got := streamText(t, s, bytes...).emittedText(); got != tc.want {
				t.Fatalf("one byte at a time: got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestReplyRuleCountersAndTime(t *testing.T) {
	s := replySet(t, reply("keys", keyPattern, "[x]"), reply("other", `zz-[a-z]{4}`, "[z]"))
	streamText(t, s, "a sk-abcdefgh b zz-abcd c")
	streamText(t, s, "nothing")
	st := s.Status().Rules
	if st[0].Rule != "keys" || st[0].Runs != 2 || st[0].Matches != 1 || st[1].Matches != 1 || st[1].Runs != 2 {
		t.Fatalf("status = %+v", st)
	}
}

func slowReplySet(t testing.TB, onError string) *Set {
	d := reply("slow", slowMatch, "[slow]")
	d.OnError = onError
	s, err := Compile(testPackage, testTitle, []Decl{d}, intp(5))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAReplyOverItsBudgetWithPassPassesTheRestUnedited(t *testing.T) {
	s := slowReplySet(t, OnErrorPass)
	heavy := slowBody(1)[:64<<10]
	c := newCollector(t, s)
	c.push(textDelta(0, "hello sk-ab"), textDelta(0, heavy), textDelta(0, " more sk-abcdefghij text"), textDelta(0, " sk-ab"), itemEnd(0), finish())
	want := "hello sk-ab" + heavy + " more sk-abcdefghij text" + " sk-ab"
	if got := c.emittedText(); got != want {
		t.Fatalf("the client has %d bytes, want %d, the unedited reply (first difference at %d)", len(got), len(want), firstDifference(got, want))
	}
	types := c.types()
	if n := len(types); n < 3 || types[n-2] != llm.EventItemEnd || types[n-1] != llm.EventFinish || strings.Count(strings.Join(types, " "), llm.EventTextDelta) != n-2 {
		t.Fatalf("event types = %v, want text deltas, then item.end, then finish", types)
	}
	if st := s.Status().Rules[0]; st.Overruns != 1 || st.Refused != 0 {
		t.Fatalf("status = %+v", st)
	}
}

func TestAReplyOverItsBudgetWithRefuseEndsWithAnErrorAndNothingAfter(t *testing.T) {
	s := slowReplySet(t, OnErrorRefuse)
	heavy := slowBody(1)[:64<<10]
	c := newCollector(t, s)
	c.push(textDelta(0, "hello "), textDelta(0, heavy))
	if len(c.events) == 0 || c.events[len(c.events)-1].Type != llm.EventError {
		t.Fatalf("events after the slow delta: %v", c.types())
	}
	ended := len(c.events)
	e := c.events[ended-1].Error
	if e == nil || e.Code != llm.CodeUnavailable || e.RefusedBy != testPackage || !strings.Contains(e.Message, testTitle) {
		t.Fatalf("error = %+v", e)
	}
	c.push(textDelta(0, " sk-abcdefgh later"), itemEnd(0), textDelta(0, "more"), finish())
	if len(c.events) != ended {
		t.Fatalf("events after the error: %+v", c.events[ended:])
	}
	if st := s.Status().Rules[0]; st.Overruns != 1 || st.Refused != 1 {
		t.Fatalf("status = %+v", st)
	}
}

func TestBudgetOfAReplyIsTheTimeInRulesAcrossTheWholeReply(t *testing.T) {
	delta := slowBody(1)[:2<<10]
	clock := &stepClock{at: time.Unix(0, 0), step: time.Millisecond}
	probe := slowReplySet(t, OnErrorRefuse)
	probe.budget = time.Hour
	probe.now = clock.now
	start := clock.at
	newCollector(t, probe).push(textDelta(0, delta))
	one := clock.at.Sub(start)
	s := slowReplySet(t, OnErrorRefuse)
	s.budget = 6 * one
	s.now = clock.now
	c := newCollector(t, s)
	pushed := 0
	for ; pushed < 200 && (len(c.events) == 0 || c.events[len(c.events)-1].Type != llm.EventError); pushed++ {
		c.push(textDelta(0, delta))
	}
	if last := c.events[len(c.events)-1]; last.Type != llm.EventError {
		t.Fatalf("%d deltas of rule work (%v each) did not exhaust a budget of %v", pushed, one, s.budget)
	}
	if pushed < 2 {
		t.Fatalf("the budget of the whole reply (%v) ran out in the first delta (%v)", s.budget, one)
	}
}

type stepClock struct {
	at    time.Time
	step  time.Duration
	reads int
}

func (c *stepClock) now() time.Time {
	c.reads++
	c.at = c.at.Add(c.step)
	return c.at
}

func spent(s *Set) { s.budget = -time.Nanosecond }

func TestAFlushOverBudgetWithPassStillDeliversTheHeldTextAndTheEvent(t *testing.T) {
	s := replySet(t, reply("keys", keyPattern, "[x]"))
	c := newCollector(t, s)
	c.push(textDelta(0, "hello sk-ab"))
	spent(s)
	c.push(itemEnd(0), textDelta(0, " sk-abcdefgh"), finish())
	if got, want := c.emittedText(), "hello sk-ab sk-abcdefgh"; got != want {
		t.Errorf("the client has %q, want the unedited %q", got, want)
	}
	want := []string{llm.EventTextDelta, llm.EventTextDelta, llm.EventItemEnd, llm.EventTextDelta, llm.EventFinish}
	if types := c.types(); !slices.Equal(types, want) {
		t.Fatalf("event types = %v, want %v: the held text before the item.end, then the rest in order", types, want)
	}
}

func TestADeltaOverBudgetWithPassStillDeliversItsText(t *testing.T) {
	s := replySet(t, reply("keys", keyPattern, "[x]"))
	c := newCollector(t, s)
	spent(s)
	c.push(textDelta(0, "a long delta with no key in it at all, so most of it is not held"), itemEnd(0), finish())
	if got, want := c.emittedText(), "a long delta with no key in it at all, so most of it is not held"; got != want {
		t.Fatalf("the client has %q, want %q", got, want)
	}
}

func TestAFlushOverBudgetWithRefuseEndsTheReplyWithAnError(t *testing.T) {
	d := reply("keys", keyPattern, "[x]")
	d.OnError = OnErrorRefuse
	s := replySet(t, d)
	c := newCollector(t, s)
	c.push(textDelta(0, "hello sk-ab"))
	spent(s)
	c.push(itemEnd(0))
	last := c.events[len(c.events)-1]
	if last.Type != llm.EventError || last.Error == nil || last.Error.Code != llm.CodeUnavailable || last.Error.RefusedBy != testPackage {
		t.Fatalf("events = %v, want the reply to end with an unavailable error", c.types())
	}
	n := len(c.events)
	c.push(textDelta(0, "x"), finish())
	if len(c.events) != n {
		t.Fatalf("events after the error: %+v", c.events[n:])
	}
}

func TestAReplyWithinItsBudgetIsEditedToTheEnd(t *testing.T) {
	s := keySet(t)
	c := newCollector(t, s)
	for i := range 200 {
		c.push(textDelta(0, fmt.Sprintf("chunk %d sk-abcdefgh%02d.", i, i%100)))
	}
	c.push(itemEnd(0), finish())
	if strings.Contains(c.emittedText(), "sk-") {
		t.Fatal("a key reached the client")
	}
	if last := c.events[len(c.events)-1]; last.Type != llm.EventFinish {
		t.Fatalf("last event = %+v", last)
	}
}

func TestEachReplyGetsItsOwnEditor(t *testing.T) {
	s := keySet(t)
	a, b := newCollector(t, s), newCollector(t, s)
	a.push(textDelta(0, "x sk-abc"))
	b.push(textDelta(0, "defghijk y"), itemEnd(0))
	if got := b.emittedText(); got != "defghijk y" {
		t.Fatalf("one reply's held text leaked into another: %q", got)
	}
	a.push(textDelta(0, "defghij z"), itemEnd(0))
	if got := a.emittedText(); got != "x [x] z" {
		t.Fatalf("got %q", got)
	}
}

func TestOneLargeDeltaStopsAtTheBudgetInsideTheDelta(t *testing.T) {
	s := replySet(t, reply("slow", `sk-[0-9]{0,120}[0-9]{0,120}x`, "[x]"))
	s.budget = 20 * time.Millisecond
	c := newCollector(t, s)
	delta := strings.Repeat("sk-"+strings.Repeat("1", 236)+" ", 8<<20/240)
	start := time.Now()
	c.push(textDelta(0, delta), finish())
	if took := time.Since(start); took > time.Second {
		t.Fatalf("one %d-byte delta took %v under a %v budget", len(delta), took, s.budget)
	}
	if got := c.emittedText(); got != delta {
		t.Fatalf("the client got %d bytes, want the %d-byte delta unedited", len(got), len(delta))
	}
	if st := s.Status().Rules[0]; st.Overruns != 1 {
		t.Errorf("status %+v, want one overrun", st)
	}
}
