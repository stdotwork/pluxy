package service

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/private"
)

const fakeCoreEnv = "SERVICE_TEST_FAKE_CORE"

func TestMain(m *testing.M) {
	if dir := os.Getenv(fakeCoreEnv); dir != "" {
		os.Exit(fakeCore(dir))
	}
	os.Exit(m.Run())
}

func fakeCore(dir string) int {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	starts := filepath.Join(dir, "starts")
	b, _ := os.ReadFile(starts)
	n, _ := strconv.Atoi(string(b))
	n++
	_ = os.WriteFile(starts, []byte(strconv.Itoa(n)), 0o600)
	fmt.Printf("fake core start %d, %s\n", n, strings.Join(os.Args[1:], " "))
	ready := waitForCoreState(LogsDir(os.Args[len(os.Args)-1]))
	fmt.Printf("fake core start %d, run state names its parent: %v\n", n, ready)
	if n == 1 {
		fmt.Fprint(os.Stderr, "fake core fails without a newline")
		return 1
	}
	<-stop
	fmt.Println("fake core shutting down")
	return 0
}

func waitForCoreState(dir string) bool {
	parent, core := os.Getppid(), os.Getpid()
	deadline := time.Now().Add(2 * time.Second)
	for {
		st, running, err := ReadRunState(dir)
		if err == nil && running && st.PID == parent && st.CorePID == core && !st.Waiting {
			return true
		}
		if time.Now().After(deadline) {
			fmt.Printf("fake core %d timed out waiting for parent %d, last state %+v, running %v, error %v\n", core, parent, st, running, err)
			return false
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestSupervisorRestartsCoreAndStopsIt(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(fakeCoreEnv, dir)
	config := filepath.Join(dir, "config.json")
	if err := os.MkdirAll(LogsDir(config), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(LogsDir(config), RunStateFile), []byte(`{"pid":1,"core_pid":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	sup := Supervisor{Program: os.Args[0], Config: config, RestartWait: 50 * time.Millisecond, StopWait: 10 * time.Second}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- sup.Run(ctx) }()

	var st RunState
	waitFor(t, "core started a second time", func() bool {
		s, running, err := ReadRunState(LogsDir(config))
		st = s
		return err == nil && running && s.Restarts == 1 && s.CorePID != 0 && !s.Waiting
	})
	if st.PID != os.Getpid() || st.Since.IsZero() {
		t.Errorf("run state %+v", st)
	}
	if err := (&Supervisor{Program: os.Args[0], Config: config}).Run(context.Background()); err != ErrAlreadyRunning {
		t.Errorf("a second supervisor of the same config: %v", err)
	}

	waitFor(t, "the second core's parent check", func() bool {
		b, _ := os.ReadFile(filepath.Join(LogsDir(config), OutputFile))
		return strings.Contains(string(b), "fake core start 2, run state names its parent: ")
	})
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the supervisor did not stop")
	}
	if _, running, err := ReadRunState(LogsDir(config)); err != nil || running {
		t.Errorf("after stopping: running %v, %v", running, err)
	}
	out, err := os.ReadFile(filepath.Join(LogsDir(config), OutputFile))
	if err != nil {
		t.Fatal(err)
	}
	log := string(out)
	for _, want := range []string{
		"fake core start 1, serve -config " + config + "\n",
		"fake core start 1, run state names its parent: true\n",
		"fake core fails without a newline\n",
		"pluxy service: core stopped (exit status 1); starting it again in 50ms\n",
		"fake core start 2, serve -config " + config + "\n",
		"fake core start 2, run state names its parent: true\n",
		stoppedLine(),
	} {
		if !strings.Contains(log, want) {
			t.Errorf("service.log lacks %q:\n%s", want, log)
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(log), "\n") {
		if _, err := time.Parse("2006-01-02 15:04:05", line[:min(len(line), 19)]); err != nil {
			t.Errorf("line without a time: %q", line)
		}
	}
}

func TestReadRunStateWithoutASupervisor(t *testing.T) {
	dir := t.TempDir()
	if _, running, err := ReadRunState(dir); err != nil || running {
		t.Errorf("no state file: running %v, %v", running, err)
	}
	if err := os.WriteFile(filepath.Join(dir, RunStateFile), []byte(`{"pid":1,"core_pid":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, running, err := ReadRunState(dir); err != nil || running {
		t.Errorf("a state file nobody holds: running %v, %v", running, err)
	}
}

func TestOutputLogStampsWholeLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), OutputFile)
	at := time.Date(2026, 12, 8, 9, 30, 0, 0, time.Local)
	o := &outputLog{path: path, now: func() time.Time { return at }}
	_, _ = o.Write([]byte("first li"))
	_, _ = o.Write([]byte("ne\nsecond line\nthi"))
	o.note("core stopped")
	_, _ = o.Write([]byte("rd\n"))
	o.flush()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "2026-12-08 09:30:00 first line\n" +
		"2026-12-08 09:30:00 second line\n" +
		"2026-12-08 09:30:00 pluxy service: core stopped\n" +
		"2026-12-08 09:30:00 third\n"
	if string(got) != want {
		t.Errorf("service.log:\n%s\nwant:\n%s", got, want)
	}
}

func TestLastLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.log")
	if err := os.WriteFile(path, []byte("a\r\nb\r\nc\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := LastLines(path, 2); got != "b\nc" {
		t.Errorf("LastLines = %q", got)
	}
	if got := LastLines(filepath.Join(t.TempDir(), "none"), 2); got != "" {
		t.Errorf("a missing file: %q", got)
	}
}

func TestOutputLogKeepsItsTailWhenTooBig(t *testing.T) {
	path := filepath.Join(t.TempDir(), OutputFile)
	line := strings.Repeat("x", 99) + "\n"
	if err := os.WriteFile(path, []byte(strings.Repeat(line, maxOutput/100+1000)), 0o600); err != nil {
		t.Fatal(err)
	}
	o := &outputLog{path: path, now: func() time.Time { return time.Date(2026, 12, 8, 9, 30, 0, 0, time.Local) }}
	o.note("last")
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) > keptOutput+100 || !strings.HasPrefix(string(got), line) || !strings.HasSuffix(string(got), "2026-12-08 09:30:00 pluxy service: last\n") {
		t.Errorf("after the cap: %d bytes, starting %q, ending %q", len(got), got[:20], got[len(got)-40:])
	}
}

func TestProcessOutputKeepsItsTailWhenTooBigAndGoesOn(t *testing.T) {
	line := strings.Repeat("x", 99) + "\n"
	for name, flags := range map[string]int{"opened to append, as setup does": os.O_APPEND, "a shell's >": 0} {
		t.Run(name, func(t *testing.T) {
			config := filepath.Join(t.TempDir(), "config.json")
			path := filepath.Join(LogsDir(config), ProcessFile)
			if err := os.MkdirAll(LogsDir(config), 0o700); err != nil {
				t.Fatal(err)
			}
			f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|flags, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if _, err := f.WriteString(strings.Repeat(line, maxOutput/100+1000)); err != nil {
				t.Fatal(err)
			}
			o := ProcessOutput(f, config)
			_, _ = o.Write([]byte("first after\n"))
			_, _ = f.WriteString("straight to the file\n")
			_, _ = o.Write([]byte("last\n"))
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) > keptOutput+100 || !strings.HasPrefix(string(got), line) || !strings.HasSuffix(string(got), line+"first after\nstraight to the file\nlast\n") {
				t.Errorf("after the cap: %d bytes, starting %q, ending %q", len(got), got[:20], got[len(got)-60:])
			}
		})
	}
}

func TestProcessOutputLeavesAnyOtherFileWhole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mine.txt")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Write(make([]byte, maxOutput+1)); err != nil {
		t.Fatal(err)
	}
	_, _ = ProcessOutput(f, filepath.Join(t.TempDir(), "config.json")).Write([]byte("last\n"))
	if st, err := f.Stat(); err != nil || st.Size() != maxOutput+6 {
		t.Errorf("a file that is not the background process's log: %v, %v, want %d bytes", st.Size(), err, maxOutput+6)
	}
}

func TestSupervisorWaitsOutAStatusReadHoldingTheLock(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(fakeCoreEnv, dir)
	config := filepath.Join(dir, "config.json")
	if err := os.MkdirAll(LogsDir(config), 0o700); err != nil {
		t.Fatal(err)
	}
	reader, err := os.OpenFile(filepath.Join(LogsDir(config), RunStateFile), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := private.TryLock(reader); err != nil || !ok {
		t.Fatalf("locking as a status read does: %v %v", ok, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- (&Supervisor{Program: os.Args[0], Config: config, RestartWait: 50 * time.Millisecond}).Run(ctx)
	}()
	time.Sleep(200 * time.Millisecond)
	reader.Close()
	waitFor(t, "the supervisor running", func() bool {
		select {
		case err := <-done:
			t.Fatalf("the supervisor gave up: %v", err)
		default:
		}
		_, running, err := ReadRunState(LogsDir(config))
		return err == nil && running
	})
	cancel()
	<-done
}
