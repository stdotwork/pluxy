package e2e

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/testenv"
	mgmt "github.com/stdotwork/pluxy/next/management"
)

type eventLog struct {
	mu     sync.Mutex
	events []mgmt.Event
	ready  chan struct{}
	done   chan error
}

func followEvents(t *testing.T, base string, types ...string) *eventLog {
	t.Helper()
	l := &eventLog{ready: make(chan struct{}), done: make(chan error, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	c := &mgmt.Client{URL: base, Key: managementKey}
	go func() {
		l.done <- c.Events(ctx, types, func(ev mgmt.Event) error {
			if ev.Type == mgmt.EventReady {
				close(l.ready)
				return nil
			}
			l.mu.Lock()
			l.events = append(l.events, ev)
			l.mu.Unlock()
			return nil
		})
	}()
	select {
	case <-l.ready:
	case err := <-l.done:
		t.Fatalf("the event stream ended before it was ready: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("no ready frame from GET /events")
	}
	return l
}

func (l *eventLog) packageChanges(t *testing.T, want int) []mgmt.PackageChanged {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		l.mu.Lock()
		got := append([]mgmt.Event(nil), l.events...)
		l.mu.Unlock()
		if len(got) >= want || time.Now().After(deadline) {
			var out []mgmt.PackageChanged
			for _, ev := range got {
				if ev.Type != mgmt.EventPackageChanged {
					t.Errorf("event of type %q on a stream of package.changed", ev.Type)
					continue
				}
				var p mgmt.PackageChanged
				if err := json.Unmarshal(ev.Data, &p); err != nil {
					t.Fatalf("event data %s: %v", ev.Data, err)
				}
				out = append(out, p)
			}
			if len(out) != want {
				t.Fatalf("%d package.changed events, want %d: %+v", len(out), want, out)
			}
			return out
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (l *eventLog) await(t *testing.T, typ string) mgmt.Event {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		l.mu.Lock()
		for _, ev := range l.events {
			if ev.Type == typ {
				l.mu.Unlock()
				return ev
			}
		}
		l.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatalf("no %s event", typ)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func eventsConfig(t *testing.T) map[string]any {
	t.Helper()
	pkgDir := filepath.Join(t.TempDir(), "packages")
	return map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(filepath.Dir(pkgDir), "credentials"),
		"packages":        map[string]any{"dir": pkgDir},
	}
}

func TestEventsFollowAThemePackageInstalledDisabledAndRemoved(t *testing.T) {
	t.Parallel()
	base, _, _ := runCoreArgs(t, eventsConfig(t))
	env := []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}
	folder := filepath.Join(writeThemePackage(t), "acme-themes")

	stream := followEvents(t, base, mgmt.EventPackageChanged)

	cmd := exec.Command(filepath.Join(binDir, "pluxy"), "events", "--type", "package.changed")
	cmd.Env = append([]string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH")}, env...)
	cmd.Dir = t.TempDir()
	testenv.Interruptible(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	listening := make(chan struct{})
	var errOut bytes.Buffer
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			errOut.WriteString(sc.Text() + "\n")
			if strings.Contains(sc.Text(), "listening for events") {
				close(listening)
			}
		}
	}()
	lines := make(chan string, 16)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	select {
	case <-listening:
	case <-time.After(10 * time.Second):
		t.Fatal("pluxy events never said it was listening")
	}

	if r := runCLIAgreeing(t, env, "ext", "install", folder); r.code != 0 {
		t.Fatalf("ext install: %s", r)
	}
	if r := runCLI(t, env, "ext", "disable", "acme/themes"); r.code != 0 {
		t.Fatalf("ext disable: %s", r)
	}
	if r := runCLI(t, env, "ext", "remove", "acme/themes"); r.code != 0 {
		t.Fatalf("ext remove: %s", r)
	}

	want := []mgmt.PackageChanged{
		{ID: "acme/themes", Version: "1.0.0", OldState: mgmt.PackageNotInstalled, State: "active"},
		{ID: "acme/themes", Version: "1.0.0", OldState: "active", State: "disabled"},
		{ID: "acme/themes", Version: "1.0.0", OldState: "disabled", State: mgmt.PackageNotInstalled},
	}
	got := stream.packageChanges(t, len(want))
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("package.changed %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	for i, tail := range []string{"not_installed → active", "active → disabled", "disabled → not_installed"} {
		select {
		case line := <-lines:
			if !strings.Contains(line, "package.changed  acme/themes 1.0.0  "+tail) {
				t.Errorf("line %d = %q, want it to end with %q", i, line, tail)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("pluxy events printed no line %d (stderr: %s)", i, errOut.String())
		}
	}

	if err := testenv.Interrupt(cmd.Process); err != nil {
		t.Fatal(err)
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	select {
	case err := <-waited:
		if code := cmd.ProcessState.ExitCode(); code != 130 {
			t.Errorf("pluxy events after Ctrl-C: %v, want exit 130", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("pluxy events did not stop on Ctrl-C")
	}
}

func TestEventsAreOnlyThoseAskedFor(t *testing.T) {
	t.Parallel()
	base, _, _ := runCoreArgs(t, eventsConfig(t))
	env := []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}
	folder := filepath.Join(writeThemePackage(t), "acme-themes")

	none := followEvents(t, base, "no.such.event")
	all := followEvents(t, base)
	if r := runCLIAgreeing(t, env, "ext", "install", folder); r.code != 0 {
		t.Fatalf("ext install: %s", r)
	}
	if got := all.packageChanges(t, 1); got[0].State != "active" {
		t.Errorf("event = %+v", got[0])
	}
	none.mu.Lock()
	defer none.mu.Unlock()
	if len(none.events) != 0 {
		t.Errorf("a stream of another type got %+v", none.events)
	}
}

func TestEventsRefuseAWrongKey(t *testing.T) {
	t.Parallel()
	base, _, _ := runCoreArgs(t, eventsConfig(t))
	err := (&mgmt.Client{URL: base, Key: "wrong"}).Events(context.Background(), nil, func(mgmt.Event) error { return nil })
	var api *mgmt.APIError
	if !errors.As(err, &api) || api.Status != 401 {
		t.Fatalf("Events with a wrong key = %v, want a 401", err)
	}
}

func TestServeShutdownEndsAnOpenEventStream(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.json")
	writeConfig(t, path, eventsConfig(t))
	base, _, stop, err := startCoreEnv(t, nil, filepath.Join(binDir, "pluxy"), "-config", path)
	if err != nil {
		t.Fatal(err)
	}
	stream := followEvents(t, base)

	started := time.Now()
	stop()
	if took := time.Since(started); took > 5*time.Second {
		t.Errorf("core took %s to stop with an event stream open, want it to end the stream and stop at once", took)
	}
	select {
	case err := <-stream.done:
		if !errors.Is(err, mgmt.ErrEventsEnded) {
			t.Errorf("the stream ended with %v, want ErrEventsEnded", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the stream did not end when core stopped")
	}
}
