package rules

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
)

const slowMatch = `sk-[0-9]{0,120}[0-9]{0,120}x`

func slowBody(mib int) string {
	unit := "sk-" + strings.Repeat("7", 200) + " "
	return strings.Repeat(unit, mib<<20/len(unit))
}

func budgetSet(t *testing.T, ms int, decls ...Decl) *Set {
	t.Helper()
	s, err := Compile(testPackage, testTitle, decls, intp(ms))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func slow(id, onError string) Decl {
	d := request(id, slowMatch, "[slow]")
	d.OnError = onError
	return d
}

const (
	readsAtStart      = 1
	readsToDeadline   = 2
	readsAfterOverrun = 1
)

func clockToDeadline(s *Set) *stepClock {
	c := &stepClock{at: time.Unix(0, 0), step: s.budget / readsToDeadline}
	s.now = c.now
	return c
}

func stoppedAtTheDeadline(t *testing.T, c *stepClock) {
	t.Helper()
	if want := readsAtStart + readsToDeadline + readsAfterOverrun; c.reads != want {
		t.Fatalf("the clock was read %d times, want %d: %d to start and reach the deadline, then %d for the breaker", c.reads, want, readsAtStart+readsToDeadline, readsAfterOverrun)
	}
}

func timed(s *Set, body string) (string, *llm.Error, time.Duration) {
	start := time.Now()
	got, e := applyBody(s, body)
	return got, e, time.Since(start)
}

func TestASlowRuleThatPassesLetsTheRequestGoOnUnchanged(t *testing.T) {
	body := slowBody(4)
	for _, ms := range []int{1, 5, 20} {
		t.Run(fmt.Sprintf("%d ms", ms), func(t *testing.T) {
			s := budgetSet(t, ms, slow("slow", OnErrorPass))
			c := clockToDeadline(s)
			got, e := applyBody(s, body)
			if e != nil {
				t.Fatalf("refused: %+v", e)
			}
			if got != body {
				t.Fatal("the body changed")
			}
			stoppedAtTheDeadline(t, c)
			if st := s.Status().Rules[0]; st.Overruns != 1 || st.Refused != 0 {
				t.Fatalf("status = %+v", st)
			}
		})
	}
}

func TestASlowRuleThatRefusesRefusesTheRequest(t *testing.T) {
	body := slowBody(4)
	for _, ms := range []int{1, 5, 20} {
		t.Run(fmt.Sprintf("%d ms", ms), func(t *testing.T) {
			s := budgetSet(t, ms, slow("slow", OnErrorRefuse))
			c := clockToDeadline(s)
			_, e := applyBody(s, body)
			if e == nil {
				t.Fatal("not refused")
			}
			if e.Status != 400 || e.Code != llm.CodeInvalidRequest || e.RefusedBy != testPackage || !strings.Contains(e.Message, testTitle) {
				t.Fatalf("error = %+v", e)
			}
			stoppedAtTheDeadline(t, c)
			if st := s.Status().Rules[0]; st.Overruns != 1 || st.Refused != 1 {
				t.Fatalf("status = %+v", st)
			}
		})
	}
}

func TestAnyUnfinishedRuleThatRefusesRefusesTheRequest(t *testing.T) {
	body := slowBody(4)
	t.Run("a refusing rule after the slow one", func(t *testing.T) {
		s := budgetSet(t, 5, slow("slow", OnErrorPass), func() Decl { d := request("after", `ghp_[a-z]{4}`, "[x]"); d.OnError = OnErrorRefuse; return d }())
		if _, e, _ := timed(s, body); e == nil || e.RefusedBy != testPackage {
			t.Fatalf("error = %+v, want a refusal", e)
		}
	})
	t.Run("only passing rules unfinished", func(t *testing.T) {
		s := budgetSet(t, 5, slow("slow", OnErrorPass), request("after", `ghp_[a-z]{4}`, "[x]"))
		got, e, _ := timed(s, body)
		if e != nil || got != body {
			t.Fatalf("error %+v, body changed %v", e, got != body)
		}
	})
}

func TestARequestThatRunsOutOfBudgetKeepsTheEditsMadeSoFar(t *testing.T) {
	body := "key-1234 " + slowBody(4)
	fast := request("fast", `key-[0-9]{4}`, "[K]")
	probe := budgetSet(t, 1000, fast)
	probeClock := &stepClock{at: time.Unix(0, 0), step: time.Millisecond}
	probe.now = probeClock.now
	probe.budget = time.Hour
	mustApply(t, probe, body)
	s := budgetSet(t, 1000, fast, slow("slow", OnErrorPass))
	s.now = (&stepClock{at: time.Unix(0, 0), step: time.Millisecond}).now
	s.budget = time.Duration(probeClock.reads)*time.Millisecond - time.Millisecond/2
	got, e := applyBody(s, body)
	if e != nil {
		t.Fatalf("refused: %+v", e)
	}
	if !strings.HasPrefix(got, "[K] sk-") || len(got) != len(body)-len("key-1234")+len("[K]") {
		t.Fatalf("got %d bytes starting %q, want the fast rule's edit and the rest unchanged", len(got), got[:20])
	}
	st := s.Status().Rules
	if st[0].Matches != 1 || st[1].Overruns != 1 {
		t.Fatalf("status = %+v", st)
	}
}

func TestSeveralSlowRulesStopAtOneBudget(t *testing.T) {
	body := slowBody(4)
	s := budgetSet(t, 10, slow("one", OnErrorPass), slow("two", OnErrorPass), slow("three", OnErrorPass))
	c := clockToDeadline(s)
	if _, e := applyBody(s, body); e != nil {
		t.Fatal(e)
	}
	stoppedAtTheDeadline(t, c)
}

type clock struct {
	stepClock
	set *Set
}

func (c *clock) advance(d time.Duration) { c.at = c.at.Add(d) }

func (c *clock) overrun() { c.set.budget = time.Nanosecond }

func (c *clock) fine() { c.set.budget = time.Second }

func breakerSet(t *testing.T, onError string) (*Set, *clock) {
	t.Helper()
	d := request("keys", `\bsk-[a-z]{6}`, "[R]")
	d.OnError = onError
	s, err := Compile(testPackage, testTitle, []Decl{d}, intp(1000))
	if err != nil {
		t.Fatal(err)
	}
	c := &clock{stepClock: stepClock{at: time.Unix(0, 0), step: time.Millisecond}, set: s}
	s.now = c.now
	return s, c
}

const withKey = `{"a":"x sk-abcdef"}`

func TestFiveOverrunsInAMinuteOpenTheBreaker(t *testing.T) {
	s, c := breakerSet(t, OnErrorPass)
	c.overrun()
	for i := 1; i <= 4; i++ {
		if got, e := applyBody(s, withKey); e != nil || got != withKey {
			t.Fatalf("overrun %d: %v %s", i, e, got)
		}
		if st := s.Status(); st.Breaker != BreakerClosed || st.BreakerOpen != 0 {
			t.Fatalf("after %d overruns the status is %+v", i, st)
		}
	}
	applyBody(s, withKey)
	if st := s.Status(); st.Breaker != BreakerOpen || st.BreakerOpen != 1 {
		t.Fatalf("after 5 overruns the status is %+v", st)
	}
}

func TestOverrunsOlderThanAMinuteDoNotCount(t *testing.T) {
	s, c := breakerSet(t, OnErrorPass)
	c.overrun()
	for range 4 {
		applyBody(s, withKey)
	}
	c.advance(61 * time.Second)
	applyBody(s, withKey)
	if st := s.Status(); st.Breaker != BreakerClosed || st.BreakerOpen != 0 {
		t.Fatalf("status = %+v, want the breaker closed: only 1 overrun in the last minute", st)
	}
	for range 3 {
		applyBody(s, withKey)
	}
	if st := s.Status(); st.Breaker != BreakerClosed {
		t.Fatalf("after 4 recent overruns the status is %+v", st)
	}
	applyBody(s, withKey)
	if st := s.Status(); st.Breaker != BreakerOpen || st.BreakerOpen != 1 {
		t.Fatalf("after 5 recent overruns the status is %+v", st)
	}
}

func TestACompletedRequestDoesNotResetTheOverrunCount(t *testing.T) {
	s, c := breakerSet(t, OnErrorPass)
	c.overrun()
	for range 4 {
		applyBody(s, withKey)
	}
	c.fine()
	if got := mustApply(t, s, withKey); got != `{"a":"x [R]"}` {
		t.Fatalf("a request in between: %s", got)
	}
	c.overrun()
	applyBody(s, withKey)
	if st := s.Status(); st.Breaker != BreakerOpen {
		t.Fatalf("status = %+v, want open after the fifth overrun", st)
	}
}

func TestAnOpenBreakerRunsNoRule(t *testing.T) {
	s, c := breakerSet(t, OnErrorPass)
	c.overrun()
	for range 5 {
		applyBody(s, withKey)
	}
	before := s.Status().Rules[0]
	if got, e := applyBody(s, withKey); e != nil || got != withKey {
		t.Fatalf("with the breaker open: %v %s", e, got)
	}
	after := s.Status().Rules[0]
	if after.Runs != before.Runs || after.Matches != before.Matches {
		t.Fatalf("a rule ran while the breaker was open: before %+v after %+v", before, after)
	}
	if after.Overruns != before.Overruns+1 {
		t.Errorf("overruns %d, want %d", after.Overruns, before.Overruns+1)
	}
	if st := s.Status(); st.Breaker != BreakerOpen || st.BreakerOpen != 1 {
		t.Fatalf("status = %+v", st)
	}
}

func TestAnOpenBreakerRefusesWhenARuleRefusesWhatItCannotCheck(t *testing.T) {
	s, c := breakerSet(t, OnErrorRefuse)
	c.overrun()
	for range 5 {
		applyBody(s, withKey)
	}
	got, e := applyBody(s, "no key here")
	if e == nil {
		t.Fatalf("not refused, body %q", got)
	}
	if e.Status != 503 || e.Code != llm.CodeUnavailable || e.RefusedBy != testPackage || !strings.Contains(e.Message, testTitle) {
		t.Fatalf("error = %+v", e)
	}
	if e.RetryAfterMS <= 0 || e.RetryAfterMS > 30_000 {
		t.Fatalf("RetryAfterMS = %d, want within the 30 s the breaker stays open", e.RetryAfterMS)
	}
	if st := s.Status().Rules[0]; st.Refused < 1 {
		t.Fatalf("status = %+v", st)
	}
}

func TestTheBreakerStaysOpenForThirtySeconds(t *testing.T) {
	s, c := breakerSet(t, OnErrorRefuse)
	c.overrun()
	for range 5 {
		applyBody(s, withKey)
	}
	c.advance(29 * time.Second)
	if _, e := applyBody(s, withKey); e == nil || e.Status != 503 {
		t.Fatalf("after 29 s: %+v, want the open breaker's 503", e)
	}
	if st := s.Status(); st.Breaker != BreakerOpen {
		t.Fatalf("after 29 s the status is %+v", st)
	}
	c.advance(2 * time.Second)
	if st := s.Status(); st.Breaker != BreakerClosed {
		t.Fatalf("after 31 s the status is %+v, want closed (a trial may run)", st)
	}
}

func TestATrialThatFinishesClosesTheBreaker(t *testing.T) {
	s, c := breakerSet(t, OnErrorPass)
	c.overrun()
	for range 5 {
		applyBody(s, withKey)
	}
	c.advance(31 * time.Second)
	c.fine()
	if got := mustApply(t, s, withKey); got != `{"a":"x [R]"}` {
		t.Fatalf("the trial request: %s", got)
	}
	if st := s.Status(); st.Breaker != BreakerClosed || st.BreakerOpen != 1 {
		t.Fatalf("after the trial: %+v", st)
	}
	runs := s.Status().Rules[0].Runs
	if got := mustApply(t, s, withKey); got != `{"a":"x [R]"}` {
		t.Fatalf("after the breaker closed: %s", got)
	}
	if s.Status().Rules[0].Runs != runs+1 {
		t.Fatal("the rule did not run after the trial closed the breaker")
	}
}

func TestATrialThatOverrunsOpensTheBreakerAgain(t *testing.T) {
	s, c := breakerSet(t, OnErrorRefuse)
	c.overrun()
	for range 5 {
		applyBody(s, withKey)
	}
	c.advance(31 * time.Second)
	if _, e := applyBody(s, withKey); e == nil || e.Status != 400 {
		t.Fatalf("the trial that overran: %+v, want its own refusal (400)", e)
	}
	if st := s.Status(); st.Breaker != BreakerOpen || st.BreakerOpen != 2 {
		t.Fatalf("after the failed trial: %+v", st)
	}
	if _, e := applyBody(s, withKey); e == nil || e.Status != 503 || e.RetryAfterMS <= 0 {
		t.Fatalf("the request after a failed trial: %+v, want the open breaker's 503", e)
	}
	c.advance(31 * time.Second)
	if _, e := applyBody(s, withKey); e == nil || e.Status != 400 {
		t.Fatalf("a second trial: %+v", e)
	}
	if st := s.Status(); st.BreakerOpen != 3 {
		t.Fatalf("status = %+v, want 3 openings", st)
	}
}

func TestRequestsWithoutRulesToRunDoNotTouchTheBreaker(t *testing.T) {
	s, c := breakerSet(t, OnErrorPass)
	c.fine()
	for range 10 {
		if got := mustApply(t, s, "nothing to see"); got != "nothing to see" {
			t.Fatal(got)
		}
	}
	if st := s.Status(); st.Breaker != BreakerClosed || st.BreakerOpen != 0 {
		t.Fatalf("status = %+v", st)
	}
}

func TestEditsThatWouldGrowTheBodyPastTheLimitStopAsAtTheBudget(t *testing.T) {
	long := strings.Repeat("x", MaxReplace)
	for _, onError := range []string{OnErrorPass, OnErrorRefuse} {
		d := request("grow", `aaaaa`, long)
		d.OnError = onError
		s := mustSet(t, d)
		body := `{"t":"` + strings.Repeat("aaaaa ", MaxEditedBody/(6*20)) + `"}`
		got, e := applyBody(s, body)
		if len(got) > MaxEditedBody {
			t.Fatalf("on_error %s: the body grew to %d bytes, past %d", onError, len(got), MaxEditedBody)
		}
		if onError == OnErrorRefuse && e == nil {
			t.Errorf("on_error refuse: the request was not refused")
		}
		if onError == OnErrorPass && e != nil {
			t.Errorf("on_error pass: the request was refused: %+v", e)
		}
		if st := s.Status().Rules[0]; st.Overruns != 1 {
			t.Errorf("on_error %s: status %+v, want the stop counted as an overrun", onError, st)
		}
	}
}
