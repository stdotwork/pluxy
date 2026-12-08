//go:build unix

package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const attachSecret = "sk-attach-secret-4321"

func attachFake(mode string) {
	if behaviour, ok := strings.CutPrefix(mode, "attach-raw-"); ok {
		rawAttach(behaviour)
		return
	}
	_ = os.WriteFile("pid", []byte(strconv.Itoa(os.Getpid())), 0o644)
	var seenMu sync.Mutex
	var seen []string
	err := sdk.Serve(sdk.Extension{ID: os.Getenv(protocol.EnvExtensionID), Version: "0.0.0",
		Generate: func(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
			if call.Request.Model == "echo-settings" {
				seenMu.Lock()
				defer seenMu.Unlock()
				return errors.New("settings seen: " + strings.Join(seen, " "))
			}
			if secret, ok := strings.CutPrefix(call.Request.Model, "late:"); ok {
				if err := waitSeen(ctx, &seenMu, &seen, secret); err != nil {
					return err
				}
				if err := out.Start(llm.ResponseInfo{ID: "id-" + secret, Model: "m"}); err != nil {
					return err
				}
				return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
			}
			if secret, ok := strings.CutPrefix(call.Request.Model, "late-error:"); ok {
				if err := out.Start(llm.ResponseInfo{ID: "r", Model: "m"}); err != nil {
					return err
				}
				if err := waitSeen(ctx, &seenMu, &seen, secret); err != nil {
					return err
				}
				return errors.New("failed holding " + secret)
			}
			if err := out.Start(llm.ResponseInfo{ID: "r", Model: call.Request.Model}); err != nil {
				return err
			}
			return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
		},
		Endpoint: func(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
			secret := strings.TrimPrefix(call.Request.Model, "late:")
			if err := waitSeen(ctx, &seenMu, &seen, secret); err != nil {
				return err
			}
			if err := out.StartBody(call.Request.Native.Format, "text/event-stream"); err != nil {
				return err
			}
			for _, p := range []string{"token " + secret[:7], secret[7:] + " end"} {
				if err := out.Body(p); err != nil {
					return err
				}
			}
			return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
		},
		Configure: func(ctx context.Context, settings json.RawMessage) error {
			if string(settings) == `{"block":true}` {
				<-ctx.Done()
				return os.WriteFile("unblocked", nil, 0o644)
			}
			seenMu.Lock()
			seen = append(seen, string(settings))
			seenMu.Unlock()
			f, err := os.OpenFile("settings.log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
			if err != nil {
				return err
			}
			fmt.Fprintf(f, "%d %s\n", os.Getpid(), settings)
			f.Close()
			fmt.Fprintf(os.Stderr, "configured %s\n", settings)
			var s struct {
				Refuse bool   `json:"refuse"`
				Close  string `json:"close"`
			}
			_ = json.Unmarshal(settings, &s)
			if s.Refuse {
				return errors.New("refused settings holding " + attachSecret)
			}
			if _, err := os.Stat("closed"); err == nil {
				if _, err := os.Stat("hold"); err == nil {
					_ = os.WriteFile("holding", nil, 0o644)
					for {
						if _, err := os.Stat("go"); err == nil {
							break
						}
						time.Sleep(5 * time.Millisecond)
					}
				}
			}
			if s.Close != "" {
				if done, _ := os.ReadFile("closed"); string(done) != s.Close {
					_ = os.WriteFile("closed", []byte(s.Close), 0o644)
					return errors.New("closing on request")
				}
			}
			return nil
		},
	})
	if err != nil {
		os.Exit(1)
	}
	syscall.Exit(0)
}

func waitSeen(ctx context.Context, mu *sync.Mutex, seen *[]string, secret string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for {
		mu.Lock()
		found := slices.ContainsFunc(*seen, func(s string) bool { return strings.Contains(s, secret) })
		mu.Unlock()
		if found {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func rawAttach(behaviour string) {
	minor := AttachMinor
	if behaviour == "old" {
		minor--
	}
	exitWhenStdinCloses()
	socket := os.Getenv(protocol.EnvSocket)
	ln, err := net.Listen("unix", socket)
	if err != nil {
		os.Exit(1)
	}
	fmt.Print(protocol.HandshakeLine(protocol.Version, socket))
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			var call protocol.Call
			if protocol.ReadFrame(conn, &call) != nil {
				return
			}
			switch call.Op {
			case protocol.OpDescribe:
				_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: protocol.TypeDescribeResult}, Info: &protocol.Info{
					ID: os.Getenv(protocol.EnvExtensionID), Version: "0.0.0", Protocol: protocol.Version, ProtocolMinor: minor,
					Operations: []string{protocol.OpGenerate, protocol.OpAttach}}})
				conn.Close()
			case protocol.OpAttach:
				_ = os.WriteFile("attached", nil, 0o644)
				rawAttachConn(behaviour, conn)
			}
		}()
	}
}

var deafConns sync.Map

func rawAttachConn(behaviour string, conn net.Conn) {
	switch behaviour {
	case "silent":
		return
	case "wrong-reply":
		_ = protocol.WriteFrame(conn, protocol.AttachFrame{Type: "session.ready"})
		return
	}
	_ = protocol.WriteFrame(conn, protocol.AttachFrame{Type: protocol.TypeAttachReady})
	switch behaviour {
	case "deaf":
		deafConns.Store(conn, true)
	case "bad-frame":
		_, _ = conn.Write([]byte{0, 0, 0, 3, '{', 'x', '}'})
	case "unknown":
		_ = protocol.WriteFrame(conn, protocol.AttachFrame{Type: "host", ID: "x-1"})
		_ = protocol.WriteFrame(conn, protocol.AttachFrame{Type: "host", ID: "x-2"})
		for {
			var f protocol.AttachFrame
			line := "closed"
			if protocol.ReadFrame(conn, &f) == nil {
				b, _ := json.Marshal(f)
				line = string(b)
			}
			lf, _ := os.OpenFile("frames.log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
			fmt.Fprintf(lf, "%s\n", line)
			lf.Close()
			if line == "closed" {
				return
			}
		}
	}
}

type attachOpts struct {
	log          io.Writer
	settings     string
	secrets      []string
	policy       *Policy
	controlLimit time.Duration
}

func prepareAttach(t *testing.T, mode string, o attachOpts) (*Managed, string) {
	t.Helper()
	dir := fakePackage(t, mode)
	if o.log == nil {
		o.log = io.Discard
	}
	if o.settings == "" {
		o.settings = `{"n":0}`
	}
	p := DefaultPolicy()
	p.RestartBackoff, p.RestartBackoffMax = 10*time.Millisecond, 20*time.Millisecond
	if o.policy != nil {
		p = *o.policy
	}
	loads := 0
	g, err := Prepare(filepath.Join(dir, ManifestFile), 7, p, Options{Log: o.log, controlLimit: o.controlLimit, Settings: func(m *Manifest) (Settings, error) {
		loads++
		if m.ID != "hosttest/"+mode {
			t.Errorf("settings asked for %s", m.ID)
		}
		return Settings{Values: json.RawMessage(o.settings), Secrets: o.secrets}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	g.logf = t.Logf
	t.Cleanup(g.Stop)
	t.Cleanup(func() {
		if loads != 1 {
			t.Errorf("settings were read %d times; want once, at the first start", loads)
		}
	})
	return g, dir
}

func waitLines(t *testing.T, path string, n int) []string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		b, _ := os.ReadFile(path)
		whole := wholeLines(b)
		lines := strings.Split(whole, "\n")
		if whole != "" && len(lines) >= n {
			return lines
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s holds %q; want %d lines", path, b, n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func wholeLines(b []byte) string {
	return strings.TrimRight(string(b[:bytes.LastIndexByte(b, '\n')+1]), "\n")
}

func settingsOf(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		_, out[i], _ = strings.Cut(l, " ")
	}
	return out
}

func TestAttachSendsSettingsAtStartAndOnEveryChange(t *testing.T) {
	g, dir := prepareAttach(t, "attach", attachOpts{})
	if !Attaches(g.Info()) {
		t.Fatalf("operations %v: the fake does not attach", g.Info().Operations)
	}
	for i := 1; i <= 3; i++ {
		g.Configure(Settings{Values: json.RawMessage(`{"n":` + strconv.Itoa(i) + `}`)})
	}
	var got []string
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		got = settingsOf(waitLines(t, filepath.Join(dir, "settings.log"), 1))
		if got[len(got)-1] == `{"n":3}` || time.Now().After(deadline) {
			break
		}
	}
	if got[0] != `{"n":0}` || got[len(got)-1] != `{"n":3}` || !slices.IsSorted(got) || len(slices.Compact(slices.Clone(got))) != len(got) {
		t.Fatalf("the program got %q; want the start's settings, then the changes in order, ending with the last", got)
	}
}

func TestIdleStopEndsTheAttachAndTheNextCallGetsTheCurrentSettings(t *testing.T) {
	p := DefaultPolicy()
	p.IdleStop = 20 * time.Millisecond
	g, dir := prepareAttach(t, "attach", attachOpts{policy: &p})
	first := readPID(t, filepath.Join(dir, "pid"))
	waitState(t, g, StateIdle)
	if st := g.Status(); st.Restarts != 0 || st.Crashes != 0 || st.LastError != "" {
		t.Errorf("after an idle stop: %+v; want no crash", st)
	}
	g.Configure(Settings{Values: json.RawMessage(`{"n":4}`)})
	time.Sleep(100 * time.Millisecond)
	if s := g.State(); s != StateIdle {
		t.Errorf("state %s after the settings of a stopped program changed; want it stopped until a call needs it", s)
	}
	if ev := generateOnce(g); ev.Type == llm.EventError {
		t.Fatalf("the call after the idle stop failed: %+v", ev)
	}
	second := readPID(t, filepath.Join(dir, "pid"))
	want := []string{strconv.Itoa(first) + ` {"n":0}`, strconv.Itoa(second) + ` {"n":4}`}
	if lines := waitLines(t, filepath.Join(dir, "settings.log"), 2); second == first || !slices.Equal(lines, want) {
		t.Errorf("the program got %q; want %q: the settings at the first start, then the changed ones at the start the call made", lines, want)
	}
}

func TestAttachConnectionClosedByTheExtensionIsACrash(t *testing.T) {
	g, dir := prepareAttach(t, "attach", attachOpts{})
	first := readPID(t, filepath.Join(dir, "pid"))
	g.Configure(Settings{Values: json.RawMessage(`{"close":"once"}`)})
	deadline := time.Now().Add(10 * time.Second)
	for {
		st := g.Status()
		if st.State == StateActive && st.PID != 0 && st.PID != first {
			if st.Restarts != 1 || !strings.Contains(st.LastError, "closed its attach connection") {
				t.Errorf("after the attach connection closed: %+v; want one restart naming it", st)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no restart after the attach connection closed: %+v", st)
		}
		time.Sleep(5 * time.Millisecond)
	}
	lines := waitLines(t, filepath.Join(dir, "settings.log"), 3)
	if last := lines[len(lines)-1]; last != strconv.Itoa(g.Status().PID)+` {"close":"once"}` {
		t.Errorf("the restarted program got %q; want the latest settings", lines)
	}
}

func TestSettingsChangedDuringARestartReachTheNewProgram(t *testing.T) {
	g, dir := prepareAttach(t, "attach", attachOpts{})
	if err := os.WriteFile(filepath.Join(dir, "hold"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	g.Configure(Settings{Values: json.RawMessage(`{"close":"once"}`)})
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(dir, "holding")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the restarted program never took its attach settings")
		}
	}
	g.Configure(Settings{Values: json.RawMessage(`{"n":5}`)})
	if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		lines := waitLines(t, filepath.Join(dir, "settings.log"), 1)
		if last := lines[len(lines)-1]; strings.HasSuffix(last, ` {"n":5}`) {
			if st := g.Status(); !strings.HasPrefix(last, strconv.Itoa(st.PID)+" ") || st.Restarts != 1 {
				t.Errorf("settings %q reached another program than the restarted one: %+v", lines, st)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the program got %q; the settings changed during its restart never reached it", lines)
		}
	}
}

func TestBrokenAttachFrameIsACrash(t *testing.T) {
	p := DefaultPolicy()
	p.QuarantineAfter = 1
	g, _ := prepareAttach(t, "attach-raw-bad-frame", attachOpts{policy: &p})
	waitState(t, g, StateQuarantined)
	if st := g.Status(); !strings.Contains(st.LastError, "sent a bad frame on its attach connection") {
		t.Errorf("status %+v; want the bad frame as the error", st)
	}
}

func TestAttachSkipsFramesItDoesNotTake(t *testing.T) {
	log := &syncBuffer{}
	g, dir := prepareAttach(t, "attach-raw-unknown", attachOpts{log: log})
	g.Configure(Settings{Values: json.RawMessage(`{"n":1}`)})
	lines := waitLines(t, filepath.Join(dir, "frames.log"), 1)
	var f protocol.AttachFrame
	if err := json.Unmarshal([]byte(lines[0]), &f); err != nil || f.Type != protocol.TypeConfigure || string(f.Settings) != `{"n":1}` || !strings.HasPrefix(f.ID, "c-") {
		t.Errorf("configure frame %s (%v)", lines[0], err)
	}
	log.waitFor(t, `"host" frame`)
	if st := g.State(); st != StateActive {
		t.Errorf("state %s after frames core does not take; want active", st)
	}
	if n := strings.Count(log.String(), "frame on its attach connection"); n != 1 {
		t.Errorf("logged %d times, want once:\n%s", n, log.String())
	}
}

func TestFailedAttachRefusesTheGeneration(t *testing.T) {
	for _, tc := range []struct {
		mode, settings, want string
	}{
		{"attach", `{"refuse":true}`, "refused attach: refused settings holding " + protocol.Redacted},
		{"attach-raw-wrong-reply", "", `attach returned "session.ready"`},
		{"attach-raw-silent", "", "did not answer attach within"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			dir := fakePackage(t, tc.mode)
			settings := func(*Manifest) (Settings, error) {
				return Settings{Values: json.RawMessage(tc.settings), Secrets: []string{attachSecret}}, nil
			}
			_, err := Prepare(filepath.Join(dir, ManifestFile), 1, DefaultPolicy(), Options{Log: io.Discard, StartTimeout: time.Second, Settings: settings})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Prepare error %v; want %q", err, tc.want)
			}
		})
	}
	dir := fakePackage(t, "attach")
	_, err := Prepare(filepath.Join(dir, ManifestFile), 1, DefaultPolicy(), Options{Log: io.Discard, Settings: func(*Manifest) (Settings, error) {
		return Settings{}, errors.New("disk gone")
	}})
	if err == nil || !strings.Contains(err.Error(), "reading its settings: disk gone") {
		t.Fatalf("Prepare error %v; want the settings error", err)
	}
}

func TestAttachProgramThatStopsReadingIsACrash(t *testing.T) {
	g, _ := prepareAttach(t, "attach-raw-deaf", attachOpts{controlLimit: 200 * time.Millisecond})
	g.Configure(Settings{Values: json.RawMessage(`{"pad":"` + strings.Repeat("x", 4<<20) + `"}`)})
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		st := g.Status()
		if st.Restarts >= 1 && st.State == StateActive {
			if !strings.Contains(st.LastError, "did not take a configure frame on its attach connection within 200ms") {
				t.Errorf("after the program stopped reading its attach connection: %+v; want a restart naming it", st)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no restart 10s after a program stopped reading its attach connection: %+v", st)
		}
	}
}

func TestAttachSettingsSecretsAreRedactedFromCallReplies(t *testing.T) {
	const later = "sk-attach-later-8765"
	g, dir := prepareAttach(t, "attach", attachOpts{settings: `{"token":"` + attachSecret + `"}`, secrets: []string{attachSecret}})
	echo := func() llm.Event {
		s := g.Generate(context.Background(), protocol.Account{ID: "a"}, llm.Request{Model: "echo-settings"})
		defer s.Close()
		return s.Next()
	}
	if ev := echo(); ev.Type != llm.EventError || strings.Contains(ev.Error.Message, attachSecret) {
		t.Fatalf("event %+v before the change; want the fake's error with the secret redacted", ev)
	}
	g.Configure(Settings{Values: json.RawMessage(`{"token":"` + later + `"}`), Secrets: []string{later}})
	waitLines(t, filepath.Join(dir, "settings.log"), 2)
	ev := echo()
	if ev.Type != llm.EventError || !strings.Contains(ev.Error.Message, "settings seen: ") {
		t.Fatalf("event %+v; want the fake's error echoing its settings", ev)
	}
	for _, secret := range []string{attachSecret, later} {
		if strings.Contains(ev.Error.Message, secret) {
			t.Errorf("the call's error holds the package setting %q: %s", secret, ev.Error.Message)
		}
	}
	if strings.Count(ev.Error.Message, protocol.Redacted) != 2 {
		t.Errorf("error %q; want both settings' secrets redacted", ev.Error.Message)
	}
}

func TestAttachSettingsSecretsAreRedactedFromTheLog(t *testing.T) {
	log := &syncBuffer{}
	const later = "sk-attach-later-8765"
	g, _ := prepareAttach(t, "attach", attachOpts{log: log, settings: `{"token":"` + attachSecret + `"}`, secrets: []string{attachSecret}})
	g.Configure(Settings{Values: json.RawMessage(`{"token":"` + later + `"}`), Secrets: []string{later}})
	log.waitFor(t, `configured {"token":"`+protocol.Redacted+`"}`)
	deadline := time.Now().Add(10 * time.Second)
	for strings.Count(log.String(), "configured") < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	out := log.String()
	if strings.Count(out, `configured {"token":"`+protocol.Redacted+`"}`) != 2 {
		t.Errorf("want both settings lines redacted:\n%s", out)
	}
	for _, s := range []string{attachSecret, later} {
		if strings.Contains(out, s) {
			t.Errorf("the log holds %q:\n%s", s, out)
		}
	}
}

func TestStopAndDrainCloseTheAttachConnectionWithoutACrash(t *testing.T) {
	g, dir := prepareAttach(t, "attach", attachOpts{})
	done := make(chan struct{})
	g.Drain(func() { close(done) })
	<-done
	if st := g.Status(); st.State != StateStopped || st.LastError != "" {
		t.Errorf("after drain: %+v; want stopped with no error", st)
	}
	if lines := waitLines(t, filepath.Join(dir, "settings.log"), 1); len(lines) != 1 {
		t.Errorf("settings.log %q", lines)
	}
}

func TestDrainingGenerationGetsNoSettings(t *testing.T) {
	g, dir := prepareAttach(t, "attach", attachOpts{})
	if !g.Acquire() {
		t.Fatal("no lease")
	}
	g.Drain(func() {})
	g.Configure(Settings{Values: json.RawMessage(`{"n":9}`)})
	if ev := generateOnce(g); ev.Type == llm.EventError {
		t.Errorf("a draining generation's model call: %+v", ev)
	}
	time.Sleep(50 * time.Millisecond)
	if lines := waitLines(t, filepath.Join(dir, "settings.log"), 1); len(lines) != 1 {
		t.Errorf("a draining generation was sent settings: %q", lines)
	}
	if st := g.Status(); st.State != StateDraining || st.LastError != "" {
		t.Errorf("a draining generation whose attach core closed: %+v", st)
	}
	g.Release()
}

func TestDrainClosesTheAttachConnection(t *testing.T) {
	g, dir := prepareAttach(t, "attach-raw-unknown", attachOpts{})
	if !g.Acquire() {
		t.Fatal("no lease")
	}
	defer g.Release()
	g.Drain(func() {})
	if lines := waitLines(t, filepath.Join(dir, "frames.log"), 1); lines[0] != "closed" {
		t.Errorf("the extension read %q; want its attach connection closed", lines)
	}
	if st := g.Status(); st.State != StateDraining || st.LastError != "" {
		t.Errorf("after core closed the attach connection of a draining generation: %+v", st)
	}
}

func TestDrainEndsABlockedConfigure(t *testing.T) {
	g, dir := prepareAttach(t, "attach", attachOpts{})
	if !g.Acquire() {
		t.Fatal("no lease")
	}
	defer g.Release()
	g.Configure(Settings{Values: json.RawMessage(`{"block":true}`)})
	time.Sleep(100 * time.Millisecond)
	g.Drain(func() {})
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(dir, "unblocked")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a Configure blocked on its context still ran 5s after the drain closed the attach connection")
		}
	}
	if ev := generateOnce(g); ev.Type == llm.EventError {
		t.Errorf("the draining program stopped serving: %+v", ev)
	}
}

func TestAttachNeedsItsMinorVersion(t *testing.T) {
	dir := fakePackage(t, "attach-raw-old")
	p := DefaultPolicy()
	p.IdleStop = 20 * time.Millisecond
	read := false
	g, err := Prepare(filepath.Join(dir, ManifestFile), 1, p, Options{Log: io.Discard, Settings: func(*Manifest) (Settings, error) {
		read = true
		return Settings{}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	g.logf = t.Logf
	t.Cleanup(g.Stop)
	if Attaches(g.Info()) {
		t.Fatalf("describe %+v reports minor %d and lists attach; Attaches says yes", g.Info(), AttachMinor-1)
	}
	waitState(t, g, StateIdle)
	if _, err := os.Stat(filepath.Join(dir, "attached")); err == nil || read {
		t.Errorf("an extension below protocol 0.%d was sent an attach call (settings read: %v)", AttachMinor, read)
	}
}
