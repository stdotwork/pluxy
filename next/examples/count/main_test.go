package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/sdk"
)

type syncBuffer struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	line chan struct{}
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n, err := b.buf.Write(p)
	if b.line != nil {
		select {
		case b.line <- struct{}{}:
		default:
		}
	}
	return n, err
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func run(t *testing.T, c counter, tty bool, args ...string) (out, errs string, code int) {
	t.Helper()
	var stdout, stderr syncBuffer
	err := c.count(context.Background(), &sdk.Command{Name: name, Args: args, TTY: tty, Stdout: &stdout, Stderr: &stderr})
	var exit *sdk.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit):
		code = exit.Code
	default:
		t.Fatalf("the command failed with %v", err)
	}
	return stdout.String(), stderr.String(), code
}

func quick() counter { return counter{pause: time.Millisecond, log: &syncBuffer{}} }

func TestCountsToFiveByDefault(t *testing.T) {
	out, errs, code := run(t, quick(), false)
	if out != "1\n2\n3\n4\n5\n" || errs != "" || code != 0 {
		t.Errorf("out %q, err %q, exit %d", out, errs, code)
	}
}

func TestCountsToTheNumberGiven(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"3"}, "1\n2\n3\n"},
		{[]string{"0"}, ""},
		{[]string{"--slow", "2"}, "1\n2\n"},
	} {
		out, _, code := run(t, quick(), false, tc.args...)
		if out != tc.want || code != 0 {
			t.Errorf("%v: out %q, exit %d, want %q", tc.args, out, code, tc.want)
		}
	}
}

func TestJSONPrintsOneObjectALine(t *testing.T) {
	out, _, code := run(t, quick(), false, "--json", "3")
	if out != "{\"count\":1}\n{\"count\":2}\n{\"count\":3}\n" || code != 0 {
		t.Errorf("out %q, exit %d", out, code)
	}
}

func TestHeaderOnlyOnATerminal(t *testing.T) {
	if out, _, _ := run(t, quick(), true, "2"); out != "Counting to 2\n1\n2\n" {
		t.Errorf("on a terminal: %q", out)
	}
	if out, _, _ := run(t, quick(), false, "2"); strings.Contains(out, "Counting") {
		t.Errorf("not on a terminal: %q", out)
	}
	if out, _, _ := run(t, quick(), true, "--json", "1"); out != "{\"count\":1}\n" {
		t.Errorf("with --json: %q, want no header in front of the JSON", out)
	}
}

func TestHelpPrintsUsageToStderrAndExitsTwo(t *testing.T) {
	for _, flagName := range []string{"-h", "--help"} {
		out, errs, code := run(t, quick(), false, flagName)
		if out != "" || code != 2 || !strings.Contains(errs, "Usage: example-count [--slow] [--json] [n]") || !strings.Contains(errs, "-slow") || !strings.Contains(errs, "-json") {
			t.Errorf("%s: out %q, err %q, exit %d", flagName, out, errs, code)
		}
	}
}

func TestBadArgumentsExitTwoWithAMessage(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"x"}, `n must be a whole number from 0 to 1000000, not "x"`},
		{[]string{"--", "-1"}, "n must be a whole number"},
		{[]string{"2", "--json"}, "it takes at most one number"},
		{[]string{"1000001"}, "n must be a whole number"},
		{[]string{"1", "2"}, "it takes at most one number"},
		{[]string{"--nope"}, "flag provided but not defined"},
	} {
		out, errs, code := run(t, quick(), false, tc.args...)
		if out != "" || code != 2 || !strings.Contains(errs, tc.want) {
			t.Errorf("%v: out %q, err %q, exit %d, want %q", tc.args, out, errs, code, tc.want)
		}
	}
}

func TestCancellingSaysHowFarItGot(t *testing.T) {
	log := &syncBuffer{}
	stdout := &syncBuffer{line: make(chan struct{}, 8)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- counter{pause: time.Hour, log: log}.count(ctx, &sdk.Command{Name: name, Args: []string{"--slow", "7"}, Stdout: stdout, Stderr: &syncBuffer{}})
	}()
	<-stdout.line
	cancel()
	select {
	case err := <-done:
		var exit *sdk.ExitError
		if !errors.As(err, &exit) || exit.Code != 130 {
			t.Errorf("the command ended with %v, want exit 130", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the command did not stop when cancelled")
	}
	if got := log.String(); got != "example-count: cancelled after 1 of 7\n" {
		t.Errorf("the program's log is %q", got)
	}
	if out := stdout.String(); out != "1\n" {
		t.Errorf("stdout %q, want only the first line", out)
	}
}
