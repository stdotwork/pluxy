package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func crashyExtension(withChild bool) {
	if _, err := os.Stat("crash-on-start"); err == nil {
		syscall.Exit(1)
	}
	if withChild {
		self, _ := os.Executable()
		child := exec.Command(self)
		child.Env = []string{protocol.EnvExtensionID + "=hosttest/sleep-child"}
		if err := child.Start(); err != nil {
			syscall.Exit(1)
		}
		_ = os.WriteFile("child.pid", []byte(strconv.Itoa(child.Process.Pid)), 0o644)
	}
	err := sdk.Serve(sdk.Extension{ID: os.Getenv(protocol.EnvExtensionID), Version: "0.0.0",
		Generate: func(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
			if call.Request.Model == "crash" {
				syscall.Exit(3)
			}
			if err := out.Start(llm.ResponseInfo{ID: "r", Model: call.Request.Model}); err != nil {
				return err
			}
			for call.Request.Model == "hold" {
				if _, err := os.Stat("release"); err == nil {
					break
				}
				time.Sleep(time.Millisecond)
			}
			return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
		}})
	if err != nil {
		syscall.Exit(1)
	}
	syscall.Exit(0)
}

type lines struct {
	mu sync.Mutex
	l  []string
}

func (l *lines) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.l = append(l.l, fmt.Sprintf(format, args...))
}

func (l *lines) with(s string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, x := range l.l {
		if strings.Contains(x, s) {
			n++
		}
	}
	return n
}

func prepareCrashy(t *testing.T, p Policy) (*Managed, string, *lines) {
	t.Helper()
	dir := fakePackage(t, "crashy")
	g, err := Prepare(filepath.Join(dir, ManifestFile), 1, p, Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	log := &lines{}
	g.mu.Lock()
	g.logf = log.logf
	g.mu.Unlock()
	t.Cleanup(g.Stop)
	return g, dir, log
}

func ask(g *Managed, model string) llm.Event {
	s := g.Generate(context.Background(), protocol.Account{ID: "a"}, llm.Request{Model: model})
	defer s.Close()
	for {
		if ev := s.Next(); ev.Terminal() {
			return ev
		}
	}
}

func crashAndWait(t *testing.T, g *Managed, want string) {
	t.Helper()
	pid := g.Status().PID
	ask(g, "crash")
	deadline := time.Now().Add(10 * time.Second)
	for {
		s := g.Status()
		if s.PID != pid && s.State == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("after a crash the state is %s (pid %d), want %s", s.State, s.PID, want)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func retryAt(t *testing.T, g *Managed) (time.Time, bool) {
	t.Helper()
	b, err := json.Marshal(g.Status())
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	v, ok := m["retry_at"].(string)
	if !ok {
		return time.Time{}, false
	}
	at, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		t.Fatalf("retry_at %q: %v", v, err)
	}
	return at, true
}

func TestQuarantinedExtensionTriesOneStartAfterACooldown(t *testing.T) {
	p := DefaultPolicy()
	p.IdleStop, p.RestartBackoff, p.RestartBackoffMax, p.QuarantineAfter, p.StableAfter = 0, 5*time.Millisecond, 300*time.Millisecond, 2, time.Minute
	g, dir, log := prepareCrashy(t, p)

	crashAndWait(t, g, StateActive)
	if err := os.WriteFile(filepath.Join(dir, "crash-on-start"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	crashAndWait(t, g, StateQuarantined)
	at, ok := retryAt(t, g)
	if !ok || at.Before(before) || at.After(time.Now().Add(300*time.Millisecond)) {
		t.Fatalf("status of a quarantined extension: %+v; want retry_at within its 300ms cooldown", g.Status())
	}
	if ev := ask(g, "plain"); ev.Type != llm.EventError || !strings.Contains(ev.Error.Message, "quarantined") || ev.Error.RetryAfterMS <= 0 {
		t.Fatalf("request while quarantined: %+v; want a quarantine error that says when to retry", ev.Error)
	}

	waitLog(t, log, "trying one start in 600ms")
	if s := g.Status(); s.State != StateQuarantined || !strings.Contains(s.LastError, "exited before its handshake") {
		t.Fatalf("after the start after quarantine failed: %+v; want quarantined again with the failed start as last error", s)
	}
	if err := os.Remove(filepath.Join(dir, "crash-on-start")); err != nil {
		t.Fatal(err)
	}
	waitState(t, g, StateActive)
	if ev := ask(g, "plain"); ev.Type != llm.EventFinish {
		t.Fatalf("request after the extension started again by itself: %+v", ev.Error)
	}
	if _, ok := retryAt(t, g); ok {
		t.Errorf("status of a running extension: %+v; want no retry_at", g.Status())
	}

	crashAndWait(t, g, StateQuarantined)
	if log.with("trying one start in 1.2s") != 1 {
		t.Errorf("a crash soon after the start after quarantine: log %q; want quarantined again with the cooldown doubled to 1.2s", log.l)
	}
}

func TestCrashesOlderThanTheWindowDoNotQuarantine(t *testing.T) {
	p := DefaultPolicy()
	p.IdleStop, p.RestartBackoff, p.RestartBackoffMax, p.QuarantineAfter, p.StableAfter = 0, 400*time.Millisecond, 400*time.Millisecond, 2, 300*time.Millisecond
	g, _, log := prepareCrashy(t, p)
	crashAndWait(t, g, StateActive)
	crashAndWait(t, g, StateActive)
	if s := g.Status(); s.State != StateActive || s.Restarts != 2 || log.with("quarantined") != 0 {
		t.Errorf("after two crashes 400ms apart with a 300ms window: %+v, %d quarantine lines; want it restarted twice and running, never quarantined", s, log.with("quarantined"))
	}
}

func TestCrashCountForgetsCrashesOlderThanTheWindow(t *testing.T) {
	p := DefaultPolicy()
	p.IdleStop, p.RestartBackoff, p.RestartBackoffMax, p.QuarantineAfter, p.StableAfter = 0, 5*time.Millisecond, 5*time.Millisecond, 3, 300*time.Millisecond
	g, _, _ := prepareCrashy(t, p)
	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	g.mu.Lock()
	g.clock = func() time.Time { return time.Unix(0, clock.Load()) }
	g.mu.Unlock()
	crashAndWait(t, g, StateActive)
	if n := g.Status().Crashes; n != 1 {
		t.Fatalf("right after a crash: %d crashes counted, want 1", n)
	}
	clock.Add(int64(400 * time.Millisecond))
	if s := g.Status(); s.Crashes != 0 || s.State != StateActive {
		t.Errorf("a program that has run longer than its 300ms window since its crash: %+v; want 0 crashes counted", s)
	}
}

func TestStoppedQuarantineHasNoRetry(t *testing.T) {
	p := DefaultPolicy()
	p.IdleStop, p.RestartBackoff, p.RestartBackoffMax, p.QuarantineAfter, p.StableAfter = 0, 5*time.Millisecond, time.Minute, 2, time.Minute
	g, _, _ := prepareCrashy(t, p)
	crashAndWait(t, g, StateActive)
	crashAndWait(t, g, StateQuarantined)
	if _, ok := retryAt(t, g); !ok {
		t.Fatalf("status of a quarantined extension: %+v; want retry_at", g.Status())
	}
	g.Stop()
	if _, ok := retryAt(t, g); ok || g.State() != StateStopped {
		t.Errorf("a stopped quarantined generation: %+v; want stopped with no retry_at", g.Status())
	}
}

func waitLog(t *testing.T, l *lines, s string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for l.with(s) == 0 {
		if time.Now().After(deadline) {
			l.mu.Lock()
			defer l.mu.Unlock()
			t.Fatalf("log %q has no line with %q", l.l, s)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestEarlyFailedCallsEndTheirCount(t *testing.T) {
	g, _ := prepareFake(t, "serve", 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := g.Generate(ctx, protocol.Account{ID: "a"}, llm.Request{Model: "m"})
	if ev := s.Next(); ev.Type != llm.EventError {
		t.Fatalf("generate with a cancelled context: %+v; want an error", ev)
	}
	if n := g.Status().ActiveRequests; n != 0 {
		t.Errorf("after a generate that failed before it reached the extension: %d active requests, want 0", n)
	}
	g.Login(ctx, protocol.Account{ID: "a"}, protocol.Login{Method: "m"})
	if n := g.Status().ActiveRequests; n != 0 {
		t.Errorf("after a login that failed before it reached the extension: %d active requests, want 0", n)
	}
}

func TestStopEndsTheExtensionsChildren(t *testing.T) {
	for _, how := range []string{"stop", "crash"} {
		t.Run(how, func(t *testing.T) {
			dir := fakePackage(t, "crashy-with-child")
			t.Cleanup(func() { killFromFile(filepath.Join(dir, "child.pid")) })
			ext, err := Start(filepath.Join(dir, ManifestFile), Options{Log: io.Discard})
			if err != nil {
				t.Fatal(err)
			}
			child := readPID(t, filepath.Join(dir, "child.pid"))
			if how == "stop" {
				ext.Stop()
			} else {
				s := ext.Generate(context.Background(), protocol.Account{ID: "a"}, llm.Request{Model: "crash"})
				s.Next()
				s.Close()
				<-ext.Exited()
				ext.Stop()
			}
			waitGone(t, child)
			if _, err := os.Stat(ext.dir); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the extension's folder %s is still there after it stopped (stat: %v)", ext.dir, err)
			}
		})
	}
}

func waitGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if !testenv.ProcessExists(pid) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("child process %d of the extension still runs after the extension ended", pid)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func removeSocketFolder(t *testing.T, g *Managed, ran time.Duration) (pid int) {
	t.Helper()
	g.mu.Lock()
	defer g.mu.Unlock()
	g.startedAt = g.now().Add(-ran)
	if err := os.RemoveAll(g.ext.dir); err != nil {
		t.Fatal(err)
	}
	return g.ext.PID()
}

func TestAnExtensionWhoseSocketIsRemovedIsReplacedOnceItsRequestsEnd(t *testing.T) {
	g, dir, log := prepareCrashy(t, DefaultPolicy())
	running := g.Generate(context.Background(), protocol.Account{ID: "a"}, llm.Request{Model: "hold"})
	defer running.Close()
	if ev := running.Next(); ev.Type != llm.EventResponseStart {
		t.Fatalf("the running request began with %+v", ev)
	}
	old := removeSocketFolder(t, g, DefaultPolicy().StableAfter)

	if ev := ask(g, "m"); ev.Error == nil || ev.Error.Code != llm.CodeExtensionUnavailable {
		t.Fatalf("a request that finds the socket gone ended with %+v, want %s", ev, llm.CodeExtensionUnavailable)
	}
	waitState(t, g, StateIdle)
	if ev := ask(g, "m"); ev.Type != llm.EventFinish {
		t.Fatalf("the next request ended with %+v, want a new process to answer it", ev.Error)
	}
	if s := g.Status(); s.PID == old || s.State != StateActive || s.Crashes != 0 {
		t.Errorf("status after the replacement: %+v, want another process than %d, active, with no crash counted", s, old)
	}
	if log.with("its socket") != 1 {
		t.Error("the log does not say once that the socket was removed")
	}

	if err := os.WriteFile(filepath.Join(dir, "release"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if ev := running.Next(); ev.Type != llm.EventFinish {
		t.Errorf("the request running when the socket was removed ended with %+v, want it to finish", ev.Error)
	}
	running.Close()
	waitGone(t, old)
}

func TestAResidentExtensionWhoseSocketIsRemovedStartsAgainWithoutAnotherRequest(t *testing.T) {
	g, _, _ := prepareCrashy(t, DefaultPolicy())
	g.mu.Lock()
	g.resident = true
	g.mu.Unlock()
	old := removeSocketFolder(t, g, DefaultPolicy().StableAfter)
	ask(g, "m")
	poll(t, "a new process", func() bool { s := g.Status(); return s.State == StateActive && s.PID != old })
	waitGone(t, old)
}

func TestAnExtensionWhoseSocketIsRemovedSoonAfterEachStartIsHeldBackAsACrash(t *testing.T) {
	p := DefaultPolicy()
	p.RestartBackoff, p.RestartBackoffMax, p.QuarantineAfter = 5*time.Millisecond, time.Hour, 2
	g, dir, _ := prepareCrashy(t, p)
	g.mu.Lock()
	g.resident = true
	g.mu.Unlock()
	running := g.Generate(context.Background(), protocol.Account{ID: "a"}, llm.Request{Model: "hold"})
	defer running.Close()
	if ev := running.Next(); ev.Type != llm.EventResponseStart {
		t.Fatalf("the running request began with %+v", ev)
	}
	first := removeSocketFolder(t, g, 0)
	ask(g, "m")
	poll(t, "a new process", func() bool { s := g.Status(); return s.State == StateActive && s.PID != first })
	if s := g.Status(); s.Crashes != 1 || s.Restarts != 1 {
		t.Errorf("status after the first removal: %+v, want one crash and one restart", s)
	}
	second := removeSocketFolder(t, g, 0)
	ask(g, "m")
	waitState(t, g, StateQuarantined)
	waitGone(t, second)
	if ev := ask(g, "m"); ev.Error == nil || !strings.Contains(ev.Error.Message, "quarantined") || !strings.Contains(ev.Error.Message, "its socket") {
		t.Errorf("a request after the second removal ended with %+v, want the quarantine and its cause", ev.Error)
	}

	if err := os.WriteFile(filepath.Join(dir, "release"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if ev := running.Next(); ev.Type != llm.EventFinish {
		t.Errorf("the request running when the socket was removed ended with %+v, want it to finish", ev.Error)
	}
	running.Close()
	waitGone(t, first)
}

func TestACrashIsNotTakenForARemovedSocket(t *testing.T) {
	p := DefaultPolicy()
	p.RestartBackoff, p.RestartBackoffMax = time.Hour, time.Hour
	g, _, log := prepareCrashy(t, p)
	g.mu.Lock()
	ext := g.ext
	g.mu.Unlock()
	ext.Kill()
	<-ext.Exited()
	if _, err := ext.connect(context.Background()); err == nil {
		t.Fatal("a killed extension took a connection")
	}
	waitState(t, g, StateCrashed)
	if s := g.Status(); s.Crashes != 1 || log.with("its socket") != 0 {
		t.Errorf("status after a crash: %+v, want one crash and no word of a removed socket", s)
	}
}

func TestStartRemovesStaleExtensionFolders(t *testing.T) {
	tmp, err := os.MkdirTemp("", "sweep")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(tmp) })
	for _, v := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(v, tmp)
	}
	old := time.Now().Add(-2 * time.Hour)
	mk := func(name string) string {
		d := filepath.Join(tmp, name)
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
		return d
	}
	empty := mk("pluxy-ext-1111")
	dead := mk("pluxy-ext-2222")
	ln, err := net.Listen("unix", filepath.Join(dead, "ext.sock"))
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	ln.Close()
	live := mk("pluxy-ext-3333")
	ln, err = net.Listen("unix", filepath.Join(live, "ext.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	young := mk("pluxy-ext-4444")
	notes := mk("pluxy-ext-notes")
	other := mk("other-old")
	for _, d := range []string{empty, dead, live, other, notes} {
		if err := os.Chtimes(d, old, old); err != nil {
			t.Fatal(err)
		}
	}

	ext, err := Start(filepath.Join(fakePackage(t, "serve"), ManifestFile), Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	defer ext.Stop()
	for _, tc := range []struct {
		dir  string
		gone bool
	}{{empty, true}, {dead, true}, {live, false}, {young, false}, {other, false}, {notes, false}, {ext.dir, false}} {
		_, err := os.Stat(tc.dir)
		if gone := errors.Is(err, os.ErrNotExist); gone != tc.gone {
			t.Errorf("%s: removed %t, want %t", filepath.Base(tc.dir), gone, tc.gone)
		}
	}
}

func TestRemoveLeftoversTakesOnlyTheFoldersOfExtensionsThatNoLongerRun(t *testing.T) {
	tmp, err := os.MkdirTemp("", "leftovers")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(tmp) })
	for _, v := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(v, tmp)
	}
	minutesAgo := time.Now().Add(-2 * time.Minute)
	mk := func(name string) string {
		d := filepath.Join(tmp, name)
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
		return d
	}
	empty := mk("pluxy-ext-1111")
	dead := mk("pluxy-ext-2222")
	ln, err := net.Listen("unix", filepath.Join(dead, "ext.sock"))
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	ln.Close()
	live := mk("pluxy-ext-3333")
	ln, err = net.Listen("unix", filepath.Join(live, "ext.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	starting := mk("pluxy-ext-4444")
	other := mk("pluxy-ext-notes")
	for _, d := range []string{empty, dead, live, other} {
		if err := os.Chtimes(d, minutesAgo, minutesAgo); err != nil {
			t.Fatal(err)
		}
	}

	removed := RemoveLeftovers()
	slices.Sort(removed)
	if want := []string{empty, dead}; !slices.Equal(removed, want) {
		t.Errorf("RemoveLeftovers() = %q, want %q", removed, want)
	}
	for _, tc := range []struct {
		dir  string
		gone bool
	}{{empty, true}, {dead, true}, {live, false}, {starting, false}, {other, false}} {
		_, err := os.Stat(tc.dir)
		if gone := errors.Is(err, os.ErrNotExist); gone != tc.gone {
			t.Errorf("%s: removed %t, want %t", filepath.Base(tc.dir), gone, tc.gone)
		}
	}
}
