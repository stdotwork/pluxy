//go:build unix

package host

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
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

const commandSecret = "sk-command-secret-value-12345"

func commandsFake(mode string) {
	_ = os.WriteFile("pid", []byte(strconv.Itoa(os.Getpid())), 0o644)
	marker := func(name string) { _ = os.WriteFile(name, nil, 0o644) }
	switch mode {
	case "commands-sdk", "commands-missing-name":
		cmds := map[string]sdk.CommandHandler{
			"echo": func(_ context.Context, c *sdk.Command) error {
				_, _ = io.WriteString(c.Stdout, strings.Join(c.Args, " ")+"\n")
				_, _ = io.WriteString(c.Stderr, "to stderr\n")
				return nil
			},
			"exit": func(_ context.Context, c *sdk.Command) error {
				n, _ := strconv.Atoi(c.Args[0])
				return sdk.Exit(n)
			},
			"wait": func(ctx context.Context, c *sdk.Command) error {
				marker("started")
				<-ctx.Done()
				marker("cancelled")
				return ctx.Err()
			},
			"slow": func(ctx context.Context, c *sdk.Command) error {
				marker("slow-started")
				<-ctx.Done()
				marker("slow-cancelled")
				return ctx.Err()
			},
			"secret": func(_ context.Context, c *sdk.Command) error {
				_, _ = io.WriteString(c.Stdout, "key="+commandSecret[:12])
				time.Sleep(50 * time.Millisecond)
				_, _ = io.WriteString(c.Stdout, commandSecret[12:]+"\n")
				_, _ = io.WriteString(c.Stderr, "prefix "+commandSecret[:8])
				return nil
			},
			"fail": func(_ context.Context, c *sdk.Command) error { return fmt.Errorf("it broke with %s", commandSecret) },
			"late": func(ctx context.Context, c *sdk.Command) error {
				marker("late-started")
				for {
					if _, err := os.Stat("go"); err == nil {
						break
					}
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-time.After(10 * time.Millisecond):
					}
				}
				_, _ = io.WriteString(c.Stdout, "out "+commandSecret+"\n")
				_, _ = io.WriteString(c.Stderr, "err "+commandSecret+"\n")
				return fmt.Errorf("failed with %s", commandSecret)
			},
		}
		if mode == "commands-missing-name" {
			cmds = map[string]sdk.CommandHandler{"echo": cmds["echo"]}
		}
		if err := sdk.Serve(sdk.Extension{ID: os.Getenv(protocol.EnvExtensionID), Version: "0.0.0", Commands: cmds}); err != nil {
			os.Exit(1)
		}
		syscall.Exit(0)
	case "commands-no-op":
		if err := sdk.Serve(sdk.Extension{ID: os.Getenv(protocol.EnvExtensionID), Version: "0.0.0"}); err != nil {
			os.Exit(1)
		}
		syscall.Exit(0)
	}
	minor := protocol.CommandMinor
	if mode == "commands-describe-minor-below" {
		minor = protocol.CommandMinor - 1
	}
	socket := os.Getenv(protocol.EnvSocket)
	ln, err := net.Listen("unix", socket)
	if err != nil {
		os.Exit(1)
	}
	fmt.Print(protocol.HandshakeLine(protocol.Version, socket))
	exitWhenStdinCloses()
	for {
		conn, err := ln.Accept()
		if err != nil {
			syscall.Exit(0)
		}
		go func() {
			defer conn.Close()
			var call protocol.Call
			if protocol.ReadFrame(conn, &call) != nil {
				return
			}
			switch call.Op {
			case protocol.OpDescribe:
				_ = protocol.WriteFrame(conn, protocol.Reply{
					Event: llm.Event{Type: protocol.TypeDescribeResult},
					Info: &protocol.Info{ID: os.Getenv(protocol.EnvExtensionID), Version: "0.0.0", Protocol: protocol.Version, ProtocolMinor: minor,
						Operations: []string{protocol.OpGenerate, protocol.OpCommand}, Commands: []string{"echo"}},
				})
			case protocol.OpCommand:
				out := func(kind, text string) { _ = protocol.WriteFrame(conn, protocol.CommandFrame{Type: kind, Text: text}) }
				switch mode {
				case "commands-raw-exit-256":
					_ = protocol.WriteFrame(conn, protocol.CommandFrame{Type: protocol.TypeCommandExit, Code: 256})
				case "commands-raw-exit-negative":
					_ = protocol.WriteFrame(conn, protocol.CommandFrame{Type: protocol.TypeCommandExit, Code: -1})
				case "commands-raw-unknown-frame":
					out("command.nope", "x")
				case "commands-raw-big-text":
					out(protocol.TypeCommandOut, strings.Repeat("x", protocol.MaxCommandText+1))
				case "commands-raw-no-exit":
					out(protocol.TypeCommandOut, "partial\n")
				case "commands-raw-error":
					out(protocol.TypeCommandOut, "before ")
					_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUnsupported, Message: "no such command, " + commandSecret + ", key sk-proj-Ab3dEf6hIj9kLm2nOp5qRs8tUv1wXy4z"}}})
				case "commands-raw-error-long":
					_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: llm.EventError, Error: &llm.Error{Code: strings.Repeat("c", 300), Message: strings.Repeat("<", 300000)}}})
				case "commands-raw-error-nil":
					_ = protocol.WriteFrame(conn, protocol.CommandFrame{Type: llm.EventError})
				case "commands-raw-garbage":
					_, _ = conn.Write([]byte{0, 0, 0, 3, 'n', 'o', 't'})
				}
			}
		}()
	}
}

func commandsPackage(t *testing.T, mode string, decls ...map[string]any) string {
	t.Helper()
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(self, filepath.Join(dir, "ext")); err != nil {
		t.Fatal(err)
	}
	if len(decls) == 0 {
		decls = []map[string]any{
			{"name": "echo", "summary": "Echoes its arguments."},
			{"name": "exit", "summary": "Exits with a code."},
			{"name": "wait", "summary": "Waits to be cancelled."},
			{"name": "slow", "summary": "Waits past its limit.", "timeout_seconds": 1},
			{"name": "secret", "summary": "Prints a secret in two pieces."},
			{"name": "fail", "summary": "Fails with a message."},
			{"name": "late", "summary": "Prints a secret core hands over after the run started."},
		}
	}
	b, _ := json.Marshal(map[string]any{
		"manifest_version": 2,
		"id":               "hosttest/" + mode,
		"version":          "0.0.0",
		"title":            "Host test commands",
		"summary":          "A program the host tests start.",
		"protocol":         []int{protocol.Version},
		"programs":         map[string]string{runtime.GOOS + "/" + runtime.GOARCH: "ext"},
		"contributes":      map[string]any{"commands": decls},
	})
	if err := os.WriteFile(filepath.Join(dir, ManifestFile), b, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func startCommands(t *testing.T, mode string) (*Extension, string) {
	t.Helper()
	dir := commandsPackage(t, mode)
	ext, err := Start(filepath.Join(dir, ManifestFile), Options{Log: io.Discard})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(ext.Stop)
	return ext, dir
}

type commandRunResult struct {
	out, err string
	code     int
	exit     bool
	failure  *llm.Error
	events   []CommandEvent
}

func collect(t *testing.T, s *CommandStream) commandRunResult {
	t.Helper()
	var res commandRunResult
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			ev, ok := s.Next()
			if !ok {
				return
			}
			res.events = append(res.events, ev)
			switch ev.Type {
			case protocol.TypeCommandOut:
				res.out += ev.Text
			case protocol.TypeCommandErr:
				res.err += ev.Text
			case protocol.TypeCommandExit:
				res.exit, res.code = true, ev.Code
			case llm.EventError:
				res.failure = ev.Error
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("the run did not end; events so far %+v", res.events)
	}
	s.Close()
	return res
}

func runCommand(t *testing.T, ext *Extension, name string, args ...string) commandRunResult {
	t.Helper()
	s, lerr := ext.Command(context.Background(), protocol.CommandRun{Name: name, Args: args})
	if lerr != nil {
		t.Fatalf("Command %s: %v", name, lerr)
	}
	return collect(t, s)
}

func TestCommandRunsAndEndsWithItsExitCode(t *testing.T) {
	ext, _ := startCommands(t, "commands-sdk")
	res := runCommand(t, ext, "echo", "a", "b")
	if !res.exit || res.code != 0 || res.out != "a b\n" || res.err != "to stderr\n" || res.failure != nil {
		t.Errorf("result %+v", res)
	}
	if last := res.events[len(res.events)-1]; last.Type != protocol.TypeCommandExit {
		t.Errorf("the last event is %+v, want the exit", last)
	}
	res = runCommand(t, ext, "exit", "42")
	if !res.exit || res.code != 42 {
		t.Errorf("result %+v, want exit 42", res)
	}
}

func TestCommandNotDeclaredIsRefusedWithoutDialling(t *testing.T) {
	ext, _ := startCommands(t, "commands-sdk")
	if _, lerr := ext.Command(context.Background(), protocol.CommandRun{Name: "nope"}); lerr == nil || lerr.Code != llm.CodeUnsupported {
		t.Fatalf("Command = %v, want unsupported", lerr)
	}
}

func TestCommandOutputIsScrubbedOfHeldSecretsAcrossFrames(t *testing.T) {
	ext, _ := startCommands(t, "commands-sdk")
	ext.held.addSettings("a-1", secretsCredential([]string{commandSecret}))
	res := runCommand(t, ext, "secret")
	if strings.Contains(res.out, commandSecret) || strings.Contains(res.out, commandSecret[12:]) || !strings.HasPrefix(res.out, "key=") {
		t.Errorf("stdout %q holds the secret or lost its start", res.out)
	}
	if res.err != "prefix "+commandSecret[:8] {
		t.Errorf("stderr %q, want the held prefix of a secret flushed at the end", res.err)
	}
	if !res.exit || res.code != 0 {
		t.Errorf("result %+v", res)
	}
	res = runCommand(t, ext, "fail")
	if !res.exit || res.code != 1 || strings.Contains(res.err, commandSecret) || !strings.Contains(res.err, "fail: it broke with ") {
		t.Errorf("result %+v, want the secret removed from the message", res)
	}
}

func TestASecretHandedToTheProgramDuringARunIsScrubbedFromItsOutput(t *testing.T) {
	ext, dir := startCommands(t, "commands-sdk")
	s, lerr := ext.Command(context.Background(), protocol.CommandRun{Name: "late"})
	if lerr != nil {
		t.Fatal(lerr)
	}
	poll(t, "the command to start", func() bool { _, err := os.Stat(filepath.Join(dir, "late-started")); return err == nil })
	ext.held.add("acct-new", secretsCredential([]string{commandSecret}))
	if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	res := collect(t, s)
	if !res.exit || res.code != 1 {
		t.Fatalf("result %+v, want exit 1", res)
	}
	for _, got := range []string{res.out, res.err} {
		if strings.Contains(got, commandSecret) {
			t.Errorf("output %q holds the secret core handed over during the run", got)
		}
	}
	if !strings.HasPrefix(res.out, "out ") || !strings.Contains(res.err, "late: failed with ") {
		t.Errorf("stdout %q, stderr %q: want the text around the secret kept", res.out, res.err)
	}
}

func TestCommandOutputHoldsNothingBackWithoutSecrets(t *testing.T) {
	ext, _ := startCommands(t, "commands-sdk")
	res := runCommand(t, ext, "secret")
	if res.out != "key="+commandSecret+"\n" {
		t.Errorf("stdout %q, want the output as written when the program holds no secret", res.out)
	}
}

func TestClosingACommandCancelsItInTheProgram(t *testing.T) {
	ext, dir := startCommands(t, "commands-sdk")
	s, lerr := ext.Command(context.Background(), protocol.CommandRun{Name: "wait"})
	if lerr != nil {
		t.Fatal(lerr)
	}
	poll(t, "the command to start", func() bool { _, err := os.Stat(filepath.Join(dir, "started")); return err == nil })
	ended := make(chan struct{})
	go func() {
		for {
			if _, ok := s.Next(); !ok {
				close(ended)
				return
			}
		}
	}()
	s.Close()
	poll(t, "the program to see the cancel", func() bool { _, err := os.Stat(filepath.Join(dir, "cancelled")); return err == nil })
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("Next did not return after Close")
	}
	if _, ok := s.Next(); ok {
		t.Error("Next returned an event after the run was closed")
	}
	s.Close()
}

func TestCancellingTheContextEndsTheRunAsCancelled(t *testing.T) {
	ext, dir := startCommands(t, "commands-sdk")
	ctx, cancel := context.WithCancel(context.Background())
	s, lerr := ext.Command(ctx, protocol.CommandRun{Name: "wait"})
	if lerr != nil {
		t.Fatal(lerr)
	}
	poll(t, "the command to start", func() bool { _, err := os.Stat(filepath.Join(dir, "started")); return err == nil })
	cancel()
	res := collect(t, s)
	if res.failure == nil || res.failure.Code != llm.CodeCancelled || res.exit {
		t.Errorf("result %+v, want a cancelled run", res)
	}
	poll(t, "the program to see the cancel", func() bool { _, err := os.Stat(filepath.Join(dir, "cancelled")); return err == nil })
}

func TestACommandPastItsLimitIsEndedAsExtensionTimeout(t *testing.T) {
	var log strings.Builder
	dir := commandsPackage(t, "commands-sdk")
	ext, err := Start(filepath.Join(dir, ManifestFile), Options{Log: &log})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	began := time.Now()
	res := runCommand(t, ext, "slow")
	if res.failure == nil || res.failure.Code != llm.CodeExtensionTimeout || !strings.Contains(res.failure.Message, "1s") || !strings.Contains(res.failure.Message, "slow") || res.exit {
		t.Fatalf("result %+v, want extension_timeout naming the limit", res)
	}
	if took := time.Since(began); took < 900*time.Millisecond || took > 5*time.Second {
		t.Errorf("the run took %s, want about its limit of 1s", took)
	}
	poll(t, "the program to see the cancel", func() bool { _, err := os.Stat(filepath.Join(dir, "slow-cancelled")); return err == nil })
	poll(t, "the timeout in the program's log", func() bool { return strings.Contains(log.String(), "extension_timeout") })
}

func TestCommandProtocolFailures(t *testing.T) {
	for _, tc := range []struct {
		mode string
		code string
		out  string
		msg  string
	}{
		{"commands-raw-exit-256", llm.CodeExtensionProtocol, "", "exit code 256"},
		{"commands-raw-exit-negative", llm.CodeExtensionProtocol, "", "exit code -1"},
		{"commands-raw-unknown-frame", llm.CodeExtensionProtocol, "", "command.nope"},
		{"commands-raw-big-text", llm.CodeExtensionProtocol, "", "more than 65536"},
		{"commands-raw-no-exit", llm.CodeExtensionCrashed, "partial\n", "without an exit"},
		{"commands-raw-error-nil", llm.CodeExtensionProtocol, "", "without an error"},
		{"commands-raw-garbage", llm.CodeExtensionProtocol, "", "bad frame"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			dir := commandsPackage(t, tc.mode, map[string]any{"name": "echo", "summary": "Echoes."})
			ext, err := Start(filepath.Join(dir, ManifestFile), Options{Log: io.Discard})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(ext.Stop)
			res := runCommand(t, ext, "echo")
			if res.exit || res.failure == nil || res.failure.Code != tc.code || !strings.Contains(res.failure.Message, tc.msg) || res.out != tc.out {
				t.Errorf("result %+v, want %s mentioning %q after stdout %q", res, tc.code, tc.msg, tc.out)
			}
		})
	}
}

func TestACommandErrorFrameEndsTheRunAndIsScrubbed(t *testing.T) {
	dir := commandsPackage(t, "commands-raw-error", map[string]any{"name": "echo", "summary": "Echoes."})
	ext, err := Start(filepath.Join(dir, ManifestFile), Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	ext.held.addSettings("a-1", secretsCredential([]string{commandSecret}))
	res := runCommand(t, ext, "echo")
	if res.failure == nil || res.failure.Code != llm.CodeUnsupported || strings.Contains(res.failure.Message, commandSecret) || strings.Contains(res.failure.Message, "Ab3dEf6h") || !strings.Contains(res.failure.Message, "no such command") || res.out != "before " {
		t.Errorf("result %+v, want the program's error, scrubbed, after its output", res)
	}
}

func TestStartRefusesAProgramThatDeclaresCommandsButDoesNotRunThem(t *testing.T) {
	for _, tc := range []struct{ mode, want string }{
		{"commands-no-op", fmt.Sprintf(`does not run them: its describe must list "command" and report protocol_minor %d`, protocol.CommandMinor)},
		{"commands-describe-minor-below", fmt.Sprintf("protocol_minor %d", protocol.CommandMinor)},
		{"commands-missing-name", "declares the commands exit, wait, slow, secret, fail, late, but its program does not list them"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			dir := commandsPackage(t, tc.mode)
			ext, err := Start(filepath.Join(dir, ManifestFile), Options{Log: io.Discard})
			if err == nil {
				ext.Stop()
				t.Fatal("Start accepted a program that does not run the commands its manifest declares")
			}
			for _, want := range []string{"hosttest/" + tc.mode, "declares", tc.want} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the error %q lacks %q", err, want)
				}
			}
			b, rerr := os.ReadFile(filepath.Join(dir, "pid"))
			if rerr != nil {
				t.Fatalf("the program left no pid: %v", rerr)
			}
			pid, _ := strconv.Atoi(string(b))
			poll(t, "the refused program to be stopped", func() bool { return syscall.Kill(pid, 0) != nil })
		})
	}
}

func TestACheckKeptFromBeforeCannotSkipTheCommandRefusal(t *testing.T) {
	dir := commandsPackage(t, "commands-missing-name")
	path := filepath.Join(dir, ManifestFile)
	c, err := ReadContents(path)
	if err != nil {
		t.Fatal(err)
	}
	known := &Checked{Fingerprint: c.Fingerprint, Stamps: c.Stamps, Versions: offered(Options{}), Info: &protocol.Info{
		ID: c.Manifest.ID, Version: "0.0.0", Protocol: protocol.Version, ProtocolMinor: protocol.Minor,
		Operations: []string{protocol.OpGenerate, protocol.OpCommand}, Commands: slices.Clone(commandNames(c.Manifest)),
	}}
	g, ok := Ready(c, known, 1, DefaultPolicy(), Options{Log: io.Discard})
	if !ok {
		t.Fatal("Ready did not take the kept check")
	}
	t.Cleanup(g.Stop)
	if _, lerr := g.Command(context.Background(), protocol.CommandRun{Name: "echo"}); lerr == nil || lerr.Code != llm.CodeExtensionUnavailable || !strings.Contains(lerr.Message, "does not list them") {
		t.Fatalf("Command = %v, want extension_unavailable from the start's refusal", lerr)
	}
}

func commandNames(m *Manifest) []string {
	var names []string
	for _, d := range m.Contributions().Commands {
		names = append(names, d.Name)
	}
	return names
}

func TestManagedStartsTheProgramForARunAndKeepsItRunningUntilTheRunEnds(t *testing.T) {
	dir := commandsPackage(t, "commands-sdk")
	g, err := Prepare(filepath.Join(dir, ManifestFile), 1, Policy{IdleStop: 50 * time.Millisecond, DrainTimeout: time.Second, RestartBackoff: time.Second, RestartBackoffMax: time.Second, QuarantineAfter: 5, StableAfter: time.Minute}, Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(g.Stop)
	poll(t, "the idle program to stop", func() bool { return g.State() == StateIdle && !hasProgram(g) })

	s, lerr := g.Command(context.Background(), protocol.CommandRun{Name: "wait"})
	if lerr != nil {
		t.Fatalf("Command on an idle program: %v", lerr)
	}
	if !hasProgram(g) {
		t.Error("the program is not running for a run that started")
	}
	time.Sleep(400 * time.Millisecond)
	if !hasProgram(g) || g.State() == StateIdle {
		t.Fatalf("the program went idle during a run: running %v, state %s", hasProgram(g), g.State())
	}
	s.Close()
	poll(t, "the program to go idle after the run", func() bool { return g.State() == StateIdle && !hasProgram(g) })

	res := make(chan commandRunResult, 1)
	s, lerr = g.Command(context.Background(), protocol.CommandRun{Name: "echo", Args: []string{"again"}})
	if lerr != nil {
		t.Fatalf("Command on the program started again: %v", lerr)
	}
	go func() { res <- collect(t, s) }()
	if r := <-res; !r.exit || r.out != "again\n" {
		t.Errorf("result %+v", r)
	}
}

func TestManagedRefusesTooLongArgumentsBeforeStartingTheProgram(t *testing.T) {
	dir := commandsPackage(t, "commands-sdk")
	g, err := Prepare(filepath.Join(dir, ManifestFile), 1, DefaultPolicy(), Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(g.Stop)
	for name, args := range map[string][]string{
		"too many":        make([]string, protocol.MaxCommandArgs+1),
		"one too long":    {strings.Repeat("x", protocol.MaxCommandArg+1)},
		"too long summed": slices.Repeat([]string{strings.Repeat("x", protocol.MaxCommandArg)}, 5),
		"not UTF-8":       {"\xff"},
	} {
		if _, lerr := g.Command(context.Background(), protocol.CommandRun{Name: "echo", Args: args}); lerr == nil || lerr.Code != llm.CodeInvalidRequest {
			t.Errorf("%s: Command = %v, want invalid_request", name, lerr)
		}
	}
}

func TestSeveralRunsOfOneProgramGoOnAtOnce(t *testing.T) {
	ext, _ := startCommands(t, "commands-sdk")
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res := runCommand(t, ext, "echo", strconv.Itoa(i))
			if !res.exit || res.out != strconv.Itoa(i)+"\n" {
				t.Errorf("run %d: %+v", i, res)
			}
		}()
	}
	wg.Wait()
}

func TestACommandsErrorFrameIsClippedSoItsLineStaysSmall(t *testing.T) {
	dir := commandsPackage(t, "commands-raw-error-long", map[string]any{"name": "echo", "summary": "Echoes."})
	ext, err := Start(filepath.Join(dir, ManifestFile), Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	res := runCommand(t, ext, "echo")
	if res.failure == nil || len(res.failure.Code) > maxCommandErrorCode+len("…") || len(res.failure.Message) > maxCommandErrorMessage+len("…") ||
		!strings.HasPrefix(res.failure.Message, "<<<") || !strings.HasSuffix(res.failure.Message, "…") {
		t.Fatalf("failure code %d bytes, message %d bytes, want them clipped", len(res.failure.Code), len(res.failure.Message))
	}
}
