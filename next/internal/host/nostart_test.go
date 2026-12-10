//go:build unix

package host

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/nostart"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func hasProgram(g *Managed) bool { return g.Status().PID != 0 }

func startedAt(g *Managed) time.Time {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.startedAt
}

func generateIn(ctx context.Context, g *Managed) llm.Event {
	s := g.Generate(ctx, protocol.Account{ID: "a"}, llm.Request{Model: "m"})
	defer s.Close()
	return s.Next()
}

func TestManagedBackgroundCallsDoNotStartAStoppedProgram(t *testing.T) {
	g, _ := prepareFake(t, "serve", 20*time.Millisecond)
	waitState(t, g, StateIdle)
	before := startedAt(g)
	var wg sync.WaitGroup
	errs := make(chan string, 64)
	for range 16 {
		wg.Go(func() {
			for range 20 {
				if ev := generateIn(nostart.With(context.Background()), g); ev.Type != llm.EventError || !strings.Contains(ev.Error.Message, "not running") {
					errs <- "a background call to a stopped program answered " + ev.Type
					return
				}
				if _, release, ok := g.Hold(context.Background()); ok {
					release()
					errs <- "Hold succeeded on a stopped program"
					return
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
	if hasProgram(g) || g.State() != StateIdle || !startedAt(g).Equal(before) {
		t.Fatalf("after background calls the program is %s (pid %d), started at %v; want still idle since %v", g.State(), g.Status().PID, startedAt(g), before)
	}
	if ev := generateOnce(g); ev.Type == llm.EventError {
		t.Fatalf("a request after the background calls failed: %s", ev.Error.Message)
	}
	if !hasProgram(g) {
		t.Fatal("a request did not start the program")
	}
}

func TestManagedBackgroundWorkRacingAnIdleStopNeverRestartsTheProgram(t *testing.T) {
	g, _ := prepareFake(t, "serve", 2*time.Millisecond)
	for round := range 20 {
		if ev := generateOnce(g); ev.Type == llm.EventError {
			t.Fatalf("round %d: request failed: %s", round, ev.Error.Message)
		}
		started := startedAt(g)
		var wg sync.WaitGroup
		failed := make(chan string, 16)
		for range 8 {
			wg.Go(func() {
				for i := range 100 {
					if held, release, ok := g.Hold(context.Background()); ok {
						ev := generateIn(held, g)
						release()
						if ev.Type == llm.EventError {
							failed <- "a call while holding the program failed: " + ev.Error.Message
							return
						}
					}
					_ = generateIn(nostart.With(context.Background()), g)
					time.Sleep(time.Duration(i%3) * 100 * time.Microsecond)
				}
			})
		}
		wg.Wait()
		close(failed)
		for e := range failed {
			t.Errorf("round %d: %s", round, e)
		}
		waitState(t, g, StateIdle)
		if !startedAt(g).Equal(started) {
			t.Fatalf("round %d: background work started the program again", round)
		}
	}
}

func TestManagedBackgroundCallsDoNotPutOffTheIdleStop(t *testing.T) {
	const idle = 300 * time.Millisecond
	g, _ := prepareFake(t, "serve", idle)
	if ev := generateOnce(g); ev.Type == llm.EventError {
		t.Fatalf("request failed: %s", ev.Error.Message)
	}
	used := time.Now()
	for g.State() != StateIdle {
		if time.Since(used) > 10*idle {
			t.Fatalf("the program is still %s %s after its last request, with background calls every %s; want it stopped after %s", g.State(), time.Since(used).Round(time.Millisecond), idle/10, idle)
		}
		if held, release, ok := g.Hold(context.Background()); ok {
			_ = generateIn(held, g)
			release()
		}
		time.Sleep(idle / 10)
	}
}

func TestManagedLoweringTheIdleStopStopsAProgramIdleLongerAtOnce(t *testing.T) {
	g, _ := prepareFake(t, "serve", 10*time.Minute)
	if ev := generateOnce(g); ev.Type == llm.EventError {
		t.Fatalf("request failed: %s", ev.Error.Message)
	}
	time.Sleep(time.Second)
	p := DefaultPolicy()
	p.IdleStop = 900 * time.Millisecond
	lowered := time.Now()
	g.SetPolicy(p)
	for g.State() != StateIdle {
		if time.Since(lowered) > 400*time.Millisecond {
			t.Fatalf("the program is still %s %s after its idle stop was lowered to %s, a second after its last request; want it stopped at once", g.State(), time.Since(lowered).Round(time.Millisecond), p.IdleStop)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestManagedParkLeavesAHeldProgramRunning(t *testing.T) {
	g, _ := prepareFake(t, "serve", 10*time.Minute)
	if ev := generateOnce(g); ev.Type == llm.EventError {
		t.Fatalf("request failed: %s", ev.Error.Message)
	}
	_, release, ok := g.Hold(context.Background())
	if !ok {
		t.Fatal("Hold failed on a running program")
	}
	g.Park()
	if !hasProgram(g) || g.State() != StateActive {
		t.Fatalf("after Park with a hold taken the program is %s (pid %d); want it still running", g.State(), g.Status().PID)
	}
	release()
	g.Park()
	if hasProgram(g) || g.State() != StateIdle {
		t.Fatalf("after Park with the hold released the program is %s (pid %d); want it idle", g.State(), g.Status().PID)
	}
}
