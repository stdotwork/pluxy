package breaker

import (
	"testing"
	"time"
)

func TestOnlyOneRequestRunsAsTheTrial(t *testing.T) {
	var b Breaker
	start := time.Unix(1_800_000_000, 0)
	for range Failures {
		b.Fail(start)
	}
	if _, open := b.Open(start.Add(time.Second)); !open {
		t.Fatal("not open a second after the fifth failure")
	}
	if _, open := b.Open(start.Add(29 * time.Second)); !open {
		t.Fatal("not open after 29 s")
	}
	later := start.Add(31 * time.Second)
	if _, open := b.Open(later); open {
		t.Fatal("the first request after 30 s found the breaker open, want it to run as the trial")
	}
	for i := range 3 {
		until, open := b.Open(later)
		if !open {
			t.Fatalf("request %d during the trial found the breaker closed", i+2)
		}
		if !until.After(later) {
			t.Fatalf("request %d during the trial is told to wait until %v", i+2, until)
		}
	}
	b.Succeed()
	if _, open := b.Open(later); open {
		t.Fatal("still open after the trial finished")
	}
	if b.IsOpen(later) {
		t.Fatal("isOpen after the trial finished")
	}
}

func TestATrialThatFailsReopensForThirtySecondsFromThen(t *testing.T) {
	var b Breaker
	start := time.Unix(1_800_000_000, 0)
	for range Failures {
		b.Fail(start)
	}
	later := start.Add(31 * time.Second)
	if _, open := b.Open(later); open {
		t.Fatal("no trial")
	}
	b.Fail(later)
	if b.Opened() != 2 {
		t.Fatalf("openings = %d, want 2", b.Opened())
	}
	if _, open := b.Open(later.Add(29 * time.Second)); !open {
		t.Fatal("closed 29 s after the failed trial")
	}
	if _, open := b.Open(later.Add(31 * time.Second)); open {
		t.Fatal("still open 31 s after the failed trial, want the next trial")
	}
}
