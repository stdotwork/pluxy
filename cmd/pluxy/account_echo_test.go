package main

import (
	"errors"
	"io"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

type terminalStdin struct {
	io.Reader
	term *os.File
}

func (s terminalStdin) Terminal() *os.File { return s.term }

type countingReader struct {
	r io.Reader
	n atomic.Int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n.Add(int64(n))
	return n, err
}

func (f *fakeAccountCore) runOnTerminal(t *testing.T, stdin io.Reader, args ...string) (string, string, int) {
	t.Helper()
	term, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { term.Close() })
	var out, errOut strings.Builder
	env := func(k string) string {
		return map[string]string{"PLUXY_URL": f.srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
	}
	code := runCLIWithInput(args, terminalStdin{Reader: stdin, term: term}, &out, &errOut, env, true)
	return out.String(), errOut.String(), code
}

func fakeNoEcho(t *testing.T, hide func(*os.File) (func() error, error)) {
	t.Helper()
	saved := setNoEcho
	t.Cleanup(func() { setNoEcho = saved })
	setNoEcho = hide
}

func TestCLIAccountAddRefusesASecretItCannotHide(t *testing.T) {
	const key = "fake-key-echo-1"
	for _, method := range []string{"api_key", "secret_prompt"} {
		t.Run(method, func(t *testing.T) {
			f := newFakeAccountCore(t)
			var asked atomic.Int32
			fakeNoEcho(t, func(*os.File) (func() error, error) { asked.Add(1); return nil, errors.New("not a terminal") })
			in := &countingReader{r: strings.NewReader(key + "\n")}
			out, errOut, code := f.runOnTerminal(t, in, "account", "add", "test/ext", "--method", method, "--id", "echo-1")
			if code != 2 {
				t.Fatalf("exit %d, want 2: out=%q err=%q", code, out, errOut)
			}
			for _, want := range []string{"could not hide what you type", "will not read API key from the terminal", "standard input"} {
				if !strings.Contains(errOut, want) {
					t.Errorf("stderr %q does not say %q", errOut, want)
				}
			}
			if asked.Load() == 0 {
				t.Errorf("echo was never asked to turn off")
			}
			if n := in.n.Load(); n != 0 {
				t.Errorf("%d bytes were read from standard input after echo could not be hidden", n)
			}
			if strings.Contains(out+errOut, key) {
				t.Errorf("the key reached the output: %q %q", out, errOut)
			}
			if sent := f.sent(); len(sent) != 0 {
				t.Errorf("core was sent %v", sent)
			}
			if method == "secret_prompt" {
				if _, cancelled := f.start(); len(cancelled) != 1 {
					t.Errorf("cancelled sign-ins = %v, want the one that started", cancelled)
				}
			} else if starts, _ := f.start(); len(starts) != 0 {
				t.Errorf("a sign-in was started: %v", starts)
			}
		})
	}
}

func TestCLIAccountAddReadsAPlainFieldWhenEchoCannotBeHidden(t *testing.T) {
	shortLoginWait(t)
	f := newFakeAccountCore(t)
	var asked atomic.Int32
	fakeNoEcho(t, func(*os.File) (func() error, error) { asked.Add(1); return nil, errors.New("not a terminal") })
	out, errOut, code := f.runOnTerminal(t, strings.NewReader("123456\n"), "account", "add", "test/ext", "--method", "input", "--id", "echo-2")
	if code != 0 || !strings.Contains(out, "account echo-2 added") {
		t.Fatalf("exit %d: out=%q err=%q", code, out, errOut)
	}
	if asked.Load() != 0 {
		t.Errorf("echo was turned off for a plain field %d times", asked.Load())
	}
	if sent := f.sent(); len(sent) != 1 || sent[0]["code"] != "123456" {
		t.Errorf("core was sent %v, want the code", sent)
	}
}

func TestCLIAccountAddSaysWhenEchoWasNotRestored(t *testing.T) {
	const key = "fake-key-echo-3"
	f := newFakeAccountCore(t)
	fakeNoEcho(t, func(*os.File) (func() error, error) {
		return func() error { return errors.New("the terminal went away") }, nil
	})
	out, errOut, code := f.runOnTerminal(t, strings.NewReader(key+"\n"), "account", "add", "test/ext", "--method", "api_key", "--id", "echo-3")
	if code != 0 || !strings.Contains(out, "account echo-3 added") {
		t.Fatalf("exit %d: out=%q err=%q", code, out, errOut)
	}
	if n := strings.Count(errOut, "echo may still be off"); n != 1 {
		t.Errorf("stderr %q says echo may still be off %d times, want once", errOut, n)
	}
	howBack := "stty echo"
	if runtime.GOOS == "windows" {
		howBack = "close this console window"
	}
	if !strings.Contains(errOut, howBack) {
		t.Errorf("stderr %q does not say how to get echo back (%s)", errOut, howBack)
	}
}
