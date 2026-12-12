package host

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/configdoc"
	"github.com/stdotwork/pluxy/next/internal/testenv"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func prepareFake(t *testing.T, mode string, idle time.Duration) (*Managed, string) {
	t.Helper()
	dir := fakePackage(t, mode)
	p := DefaultPolicy()
	p.IdleStop = idle
	g, err := Prepare(filepath.Join(dir, ManifestFile), 1, p, Options{Log: io.Discard, SettingsSecrets: configdoc.SettingsSecrets})
	if err != nil {
		t.Fatal(err)
	}
	g.logf = t.Logf
	t.Cleanup(g.Stop)
	return g, dir
}

func waitState(t *testing.T, g *Managed, want string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for g.State() != want {
		if time.Now().After(deadline) {
			t.Fatalf("state %s, want %s", g.State(), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func generateOnce(g *Managed) llm.Event {
	s := g.Generate(context.Background(), protocol.Account{ID: "a"}, llm.Request{Model: "m"})
	defer s.Close()
	return s.Next()
}

func TestManagedRestartRunsOnlyItsOwnCode(t *testing.T) {
	g, dir := prepareFake(t, "serve", 20*time.Millisecond)
	waitState(t, g, StateIdle)
	path := filepath.Join(dir, ManifestFile)
	b, _ := os.ReadFile(path)
	if err := os.WriteFile(path, []byte(strings.Replace(string(b), `"0.0.0"`, `"0.0.1"`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if !g.Acquire() {
		t.Fatal("Acquire failed")
	}
	defer g.Release()
	if ev := generateOnce(g); ev.Type != llm.EventError || !strings.Contains(ev.Error.Message, "files changed") || !strings.Contains(ev.Error.Message, "install the package again") {
		t.Fatalf("first event after the package changed = %+v; want an error saying its files changed and to install the package again", ev)
	}
}

func TestManagedDrainTakesNoNewLeases(t *testing.T) {
	g, _ := prepareFake(t, "serve", 0)
	if !g.Acquire() {
		t.Fatal("Acquire failed")
	}
	g.Drain(func() {})
	if g.Acquire() {
		g.Release()
		t.Error("Acquire succeeded on a draining generation")
	}
	g.Release()
}

func TestManagedConcurrentLazyStarts(t *testing.T) {
	g, _ := prepareFake(t, "serve", 20*time.Millisecond)
	waitState(t, g, StateIdle)
	var wg sync.WaitGroup
	errs := make(chan string, 8)
	for range 8 {
		wg.Go(func() {
			if !g.Acquire() {
				errs <- "Acquire failed"
				return
			}
			defer g.Release()
			if ev := generateOnce(g); ev.Type == llm.EventError {
				errs <- ev.Error.Message
			}
		})
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Errorf("concurrent cold request failed: %s", e)
	}
}

func TestManagedResidentProgramIsNeverIdleStopped(t *testing.T) {
	const idle = 20 * time.Millisecond
	for _, tc := range []struct {
		kind     string
		wantIdle bool
	}{{KindProvider, true}, {KindListener, false}} {
		g, _ := prepareFake(t, "serve", idle)
		g.mu.Lock()
		g.resident = resident([]string{tc.kind})
		g.armIdle()
		g.mu.Unlock()
		if tc.wantIdle {
			waitState(t, g, StateIdle)
			continue
		}
		time.Sleep(10 * idle)
		if st := g.State(); st != StateActive {
			t.Errorf("a %s program is %s after ten idle periods, want it still active", tc.kind, st)
		}
	}
}

func TestManagedStateChangesCallBack(t *testing.T) {
	dir := fakePackage(t, "serve")
	p := DefaultPolicy()
	p.IdleStop = 20 * time.Millisecond
	changed := make(chan struct{}, 16)
	g, err := Prepare(filepath.Join(dir, ManifestFile), 1, p, Options{Log: io.Discard, SettingsSecrets: configdoc.SettingsSecrets,
		StateChanged: func() { changed <- struct{}{} }})
	if err != nil {
		t.Fatal(err)
	}
	g.logf = t.Logf
	t.Cleanup(g.Stop)
	waitState(t, g, StateIdle)
	if len(changed) == 0 {
		t.Fatal("no callback for the program starting or going idle")
	}
	for len(changed) > 0 {
		<-changed
	}
	g.Stop()
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatal("no callback when the program stopped")
	}
}

func TestManagedStopWaitsForIdleStop(t *testing.T) {
	g, _ := prepareFake(t, "slow-exit", 20*time.Millisecond)
	pid := g.Status().PID
	waitState(t, g, StateIdle)
	g.Stop()
	if testenv.ProcessExists(pid) {
		t.Errorf("process %d still exists after Stop returned", pid)
	}
}
