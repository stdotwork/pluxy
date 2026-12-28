package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
)

type commandCore struct {
	srv      *httptest.Server
	mu       sync.Mutex
	runs     []management.CommandRunRequest
	auths    []string
	commands []management.Command
	run      func(w http.ResponseWriter, r *http.Request, req management.CommandRunRequest)
}

func newCommandCore(t *testing.T) *commandCore {
	t.Helper()
	c := &commandCore{}
	c.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + strings.TrimPrefix(r.URL.Path, management.Prefix) {
		case "GET /extensions/commands":
			c.mu.Lock()
			c.auths = append(c.auths, r.Header.Get("Authorization"))
			c.mu.Unlock()
			json.NewEncoder(w).Encode(management.CommandsReply{Commands: c.commands})
		case "GET /status":
			io.WriteString(w, `{"version":"x","active":{"revision":1},"desired":{"revision":1}}`)
		case "POST /extensions/commands/run":
			var req management.CommandRunRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("run request: %v", err)
			}
			c.mu.Lock()
			c.runs = append(c.runs, req)
			c.auths = append(c.auths, r.Header.Get("Authorization"))
			c.mu.Unlock()
			w.Header().Set("Content-Type", "application/x-ndjson")
			c.run(w, r, req)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(c.srv.Close)
	return c
}

func (c *commandCore) requests() []management.CommandRunRequest {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.runs)
}

func emit(w http.ResponseWriter, lines ...management.CommandOutput) {
	for _, l := range lines {
		json.NewEncoder(w).Encode(l)
		w.(http.Flusher).Flush()
	}
}

func outLine(text string) management.CommandOutput {
	return management.CommandOutput{Type: management.CommandOut, Text: text}
}

func errLine(text string) management.CommandOutput {
	return management.CommandOutput{Type: management.CommandErr, Text: text}
}

func exitLine(code int) management.CommandOutput {
	return management.CommandOutput{Type: management.CommandExit, Code: code}
}

func failLine(code, message string) management.CommandOutput {
	return management.CommandOutput{Type: management.CommandError, Error: &management.ErrorDetail{Code: code, Message: message}}
}

func startLine(pkg, name string) management.CommandOutput {
	return management.CommandOutput{Type: management.CommandStart, Package: pkg, Command: name}
}

func replyWith(lines ...management.CommandOutput) func(http.ResponseWriter, *http.Request, management.CommandRunRequest) {
	return func(w http.ResponseWriter, _ *http.Request, _ management.CommandRunRequest) { emit(w, lines...) }
}

func refuseWith(status int, code, message string) func(http.ResponseWriter, *http.Request, management.CommandRunRequest) {
	return func(w http.ResponseWriter, _ *http.Request, _ management.CommandRunRequest) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": message}})
	}
}

type lockedBuffer struct {
	mu     sync.Mutex
	b      bytes.Buffer
	onData func(string)
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	l.b.Write(p)
	s := l.b.String()
	l.mu.Unlock()
	if l.onData != nil {
		l.onData(s)
	}
	return len(p), nil
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func runCoreAt(rawURL string, stdout, stderr io.Writer, terminal bool, args ...string) int {
	oldOut, oldErr := stdoutIsTerminal, stderrIsTerminal
	stdoutIsTerminal = func(io.Writer) bool { return terminal }
	stderrIsTerminal = func(io.Writer) bool { return terminal }
	defer func() { stdoutIsTerminal, stderrIsTerminal = oldOut, oldErr }()
	env := func(k string) string { return map[string]string{"PLUXY_URL": rawURL, "PLUXY_MANAGEMENT_KEY": "k"}[k] }
	return runCLIWithInput(args, strings.NewReader(""), stdout, stderr, env, false)
}

func runExt(c *commandCore, terminal bool, args ...string) (string, string, int) {
	var out, errOut bytes.Buffer
	code := runCoreAt(c.srv.URL, &out, &errOut, terminal, args...)
	return out.String(), errOut.String(), code
}

func TestABuiltInCommandIsNeverRunAsAnExtensionCommand(t *testing.T) {
	c := newCommandCore(t)
	c.run = replyWith(exitLine(0))
	out, errOut, code := runExt(c, false, "status")
	if code != exitOK || !strings.Contains(out, "config revision 1 active") || errOut != "" {
		t.Errorf("status: %d %q %q", code, out, errOut)
	}
	if runs := c.requests(); len(runs) != 0 {
		t.Errorf("a built-in command asked core to run %v", runs)
	}
}

func TestAnExtensionCommandGetsEveryWordAfterItsNameUnchanged(t *testing.T) {
	for _, tc := range []struct {
		name     string
		args     []string
		terminal bool
		tty      bool
	}{
		{"nothing", nil, false, false},
		{"pluxy's own flags", []string{"--url", "http://x", "--key", "k2", "--config", "f", "--verbose", "-h", "--help", "-json=false"}, false, false},
		{"json", []string{"--json", "3"}, true, false},
		{"after a double dash", []string{"--", "--json", "x"}, true, true},
		{"a terminal", []string{"--slow", "3"}, true, true},
		{"a pipe", []string{"--slow", "3"}, false, false},
		{"empty words", []string{"", " ", "--"}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newCommandCore(t)
			c.run = replyWith(startLine("acme/count", "count"), exitLine(0))
			_, errOut, code := runExt(c, tc.terminal, append([]string{"count"}, tc.args...)...)
			if code != exitOK || errOut != "" {
				t.Fatalf("exit %d, stderr %q", code, errOut)
			}
			runs := c.requests()
			if len(runs) != 1 {
				t.Fatalf("%d run requests, want 1", len(runs))
			}
			want := management.CommandRunRequest{Command: "count", Args: tc.args, TTY: tc.tty, Stream: true}
			if want.Args == nil {
				want.Args = []string{}
			}
			if runs[0].Package != "" || runs[0].Command != want.Command || !slices.Equal(runs[0].Args, want.Args) || runs[0].TTY != want.TTY || !runs[0].Stream {
				t.Errorf("request %+v, want %+v", runs[0], want)
			}
		})
	}
}

func TestExtRunTakesItsOwnFlagsOnlyBeforeThePackage(t *testing.T) {
	c := newCommandCore(t)
	c.run = replyWith(exitLine(0))
	_, errOut, code := runExt(c, false, "ext", "run", "--key", "flag-key", "--verbose", "--config", "nosuch.json", "acme/count", "count", "--key", "inner", "--json", "--", "-h", "--url", "x")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	runs := c.requests()
	if len(runs) != 1 {
		t.Fatalf("%d run requests, want 1", len(runs))
	}
	if r := runs[0]; r.Package != "acme/count" || r.Command != "count" || !slices.Equal(r.Args, []string{"--key", "inner", "--json", "--", "-h", "--url", "x"}) || r.TTY {
		t.Errorf("request %+v", r)
	}
	if c.auths[0] != "Bearer flag-key" {
		t.Errorf("the key sent was %q, want the one before the package", c.auths[0])
	}
	var verbose struct {
		Core struct {
			URL     string `json:"url"`
			KeyFrom string `json:"key_from"`
		} `json:"core"`
	}
	if err := json.Unmarshal([]byte(errOut), &verbose); err != nil || verbose.Core.URL != c.srv.URL || verbose.Core.KeyFrom != "--key" {
		t.Errorf("--verbose before the package did not say which core: %q", errOut)
	}
}

func TestExtRunNeedsAPackageAndACommand(t *testing.T) {
	c := newCommandCore(t)
	c.run = replyWith(exitLine(0))
	for _, args := range [][]string{{"ext", "run"}, {"ext", "run", "acme/count"}} {
		out, errOut, code := runExt(c, false, args...)
		if code != exitUsage || out != "" || !strings.Contains(errOut, "usage: pluxy ext run <package> <command>") {
			t.Errorf("%v: %d %q %q", args, code, out, errOut)
		}
	}
	if len(c.requests()) != 0 {
		t.Error("a run was asked for with no command")
	}
}

func TestExtRunUsageErrorWithJSONIsAnErrorObject(t *testing.T) {
	c := newCommandCore(t)
	_, errOut, code := runExt(c, false, "ext", "run", "--json", "acme/count")
	var body struct {
		Error struct{ Code, Message string }
	}
	if err := json.Unmarshal([]byte(errOut), &body); err != nil || code != exitUsage || body.Error.Code != "invalid_request" {
		t.Errorf("exit %d, stderr %q", code, errOut)
	}
}

func TestExtRunTakesFlagsBeforeThePackageAfterADoubleDash(t *testing.T) {
	c := newCommandCore(t)
	c.run = replyWith(exitLine(0))
	_, errOut, code := runExt(c, false, "ext", "run", "--", "acme/count", "count", "--json")
	runs := c.requests()
	if code != exitOK || len(runs) != 1 || runs[0].Package != "acme/count" || !slices.Equal(runs[0].Args, []string{"--json"}) {
		t.Errorf("%d %q %+v", code, errOut, runs)
	}
}

func TestOutputReachesEachStreamAsItArrivesAndInOrder(t *testing.T) {
	c := newCommandCore(t)
	seen := make(chan struct{})
	var once sync.Once
	c.run = func(w http.ResponseWriter, _ *http.Request, _ management.CommandRunRequest) {
		emit(w, startLine("acme/count", "count"), outLine("1\n"))
		select {
		case <-seen:
		case <-time.After(5 * time.Second):
			emit(w, failLine("test", "the first line was held back"))
			return
		}
		emit(w, errLine("2\n"), outLine("3\n"), errLine("4"), exitLine(0))
	}
	both := &lockedBuffer{onData: func(s string) {
		if strings.Contains(s, "1\n") {
			once.Do(func() { close(seen) })
		}
	}}
	code := runCoreAt(c.srv.URL, both, both, false, "count")
	if code != exitOK || both.String() != "1\n2\n3\n4" {
		t.Errorf("exit %d, output %q", code, both.String())
	}
}

func TestEachStreamKeepsItsOwnTextAndTheExitCodeIsPassedOn(t *testing.T) {
	c := newCommandCore(t)
	c.run = replyWith(startLine("acme/count", "count"), outLine("a\n"), errLine("warning\n"), outLine("b"), exitLine(7))
	out, errOut, code := runExt(c, false, "count")
	if code != 7 || out != "a\nb" || errOut != "warning\n" {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	c.run = replyWith(exitLine(255))
	if _, _, code := runExt(c, false, "ext", "run", "acme/count", "count"); code != 255 {
		t.Errorf("ext run exit %d, want 255", code)
	}
}

func TestOutputWithoutATerminalIsTheBytesAsSent(t *testing.T) {
	sample := "x\x1b]0;title\x07\x1b[31mred\x1b[0m\x1b[2K\r\x00\x7f\u009by\u202e\n\t"
	c := newCommandCore(t)
	c.run = replyWith(outLine(sample), errLine(sample), exitLine(0))
	out, errOut, code := runExt(c, false, "count")
	if code != exitOK || out != sample || errOut != sample {
		t.Errorf("exit %d, stdout %q, stderr %q, want the sample twice", code, out, errOut)
	}
}

func TestOutputOnATerminalKeepsColourAndEraseLineAndEscapesTheRest(t *testing.T) {
	c := newCommandCore(t)
	c.run = replyWith(
		outLine("\x1b[1;31mred\x1b[0m \x1b[K\x1b[2Kline\r\ttab\n"),
		outLine("\x1b]0;title\x07\x1b[2J\x1b[1;2K\x1b[?25l\x00\x7f\u009bx\n"),
		errLine("\x1b[32mgreen\x1b[m \x1b]8;;http://x\x07\n"),
		exitLine(0),
	)
	out, errOut, code := runExt(c, true, "count")
	wantOut := "\x1b[1;31mred\x1b[0m \x1b[K\x1b[2Kline\r\ttab\n" +
		`\x1b]0;title\x07\x1b[2J\x1b[1;2K\x1b[?25l\x00\x7f\u009bx` + "\n"
	wantErr := "\x1b[32mgreen\x1b[m " + `\x1b]8;;http://x\x07` + "\n"
	if code != exitOK || out != wantOut || errOut != wantErr {
		t.Errorf("exit %d\nstdout %q\nwant   %q\nstderr %q\nwant   %q", code, out, wantOut, errOut, wantErr)
	}
}

func TestASequenceSplitAcrossLinesIsHandledAsOne(t *testing.T) {
	c := newCommandCore(t)
	c.run = replyWith(
		outLine("a\x1b"), outLine("[3"), outLine("1"), outLine("mb\x1b"), outLine("[2"), outLine("Kc\x1b"), outLine("]0;t\x07d\x1b"), outLine("[2"), outLine("J"),
		exitLine(0),
	)
	out, _, code := runExt(c, true, "count")
	want := "a\x1b[31mb\x1b[2Kc" + `\x1b]0;t\x07d\x1b[2J`
	if code != exitOK || out != want {
		t.Errorf("exit %d, stdout %q, want %q", code, out, want)
	}
}

func TestASequenceLeftOpenAtTheEndIsEscaped(t *testing.T) {
	c := newCommandCore(t)
	c.run = replyWith(outLine("a\x1b[3"), exitLine(0))
	out, _, code := runExt(c, true, "count")
	if code != exitOK || out != `a\x1b[3` {
		t.Errorf("exit %d, stdout %q", code, out)
	}
}

type rejectEscape struct{ b bytes.Buffer }

func (w *rejectEscape) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("\\x1b")) {
		return 0, io.ErrClosedPipe
	}
	return w.b.Write(p)
}

func TestACommandFailsIfWritingTheFinalEscapeFails(t *testing.T) {
	c := newCommandCore(t)
	c.run = replyWith(outLine("a\x1b[3"), errLine("b\x1b[4"), exitLine(0))
	var badOut, badErr rejectEscape
	var out, errOut bytes.Buffer
	code := runCoreAt(c.srv.URL, &badOut, &errOut, true, "count")
	if code != exitFailed || badOut.b.String() != "a" || !strings.HasPrefix(errOut.String(), "b\\x1b[4") || !strings.Contains(errOut.String(), io.ErrClosedPipe.Error()) {
		t.Errorf("stdout failure: exit %d, stdout %q, stderr %q", code, badOut.b.String(), errOut.String())
	}
	code = runCoreAt(c.srv.URL, &out, &badErr, true, "count")
	if code != exitFailed || out.String() != "a\\x1b[3" || !strings.Contains(badErr.b.String(), io.ErrClosedPipe.Error()) {
		t.Errorf("stderr failure: exit %d, stdout %q, stderr %q", code, out.String(), badErr.b.String())
	}
}

func TestEscapeWriterLiveModeAcrossEveryChunking(t *testing.T) {
	in := "p\x1b[0mq\x1b[1;32mr\x1b[Ks\x1b[2Kt\ru\x1b[2Jv\x1b]0;x\x07w\x1b\x1b[1mz\u009b\xe2\x80\xae"
	want := "p\x1b[0mq\x1b[1;32mr\x1b[Ks\x1b[2Kt\ru" + `\x1b[2Jv\x1b]0;x\x07w\x1b` + "\x1b[1mz" + `\u009b\u202e`
	for size := 1; size <= len(in); size++ {
		var b bytes.Buffer
		w := &escapeWriter{w: &b, live: true}
		for i := 0; i < len(in); i += size {
			if _, err := io.WriteString(w, in[i:min(i+size, len(in))]); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.flush(); err != nil {
			t.Fatal(err)
		}
		if b.String() != want {
			t.Errorf("chunks of %d: %q, want %q", size, b.String(), want)
		}
	}
}

func TestEscapeWriterLiveModeRefusesWhatIsNotColourOrEraseLine(t *testing.T) {
	for in, want := range map[string]string{
		"\x1b[31;m":                             "\x1b[31;m",
		"\x1b[;m":                               "\x1b[;m",
		"\x1b[1;K":                              `\x1b[1;K`,
		"\x1b[?25h":                             `\x1b[?25h`,
		"\x1b[31":                               `\x1b[31`,
		"\x1b":                                  `\x1b`,
		"\x1b[" + strings.Repeat("1", 33) + "m": `\x1b[` + strings.Repeat("1", 33) + "m",
		"\x1b[" + strings.Repeat("1", 32) + "m": "\x1b[" + strings.Repeat("1", 32) + "m",
		"\x1bc":                                 `\x1bc`,
		"\x07\x08\x0b\x0c":                      `\x07\x08\x0b\x0c`,
	} {
		var b bytes.Buffer
		w := &escapeWriter{w: &b, live: true}
		io.WriteString(w, in)
		w.flush()
		if b.String() != want {
			t.Errorf("%q: got %q, want %q", in, b.String(), want)
		}
	}
}

func TestEscapeWriterWithoutLiveModeStillEscapesCarriageReturnAndColour(t *testing.T) {
	var b bytes.Buffer
	w := &escapeWriter{w: &b}
	io.WriteString(w, "a\r\x1b[31m")
	w.flush()
	if want := `a\x0d\x1b[31m`; b.String() != want {
		t.Errorf("got %q, want %q", b.String(), want)
	}
}

func TestEachFailureHasItsMessageAndExitCode(t *testing.T) {
	for _, tc := range []struct {
		name    string
		args    []string
		run     func(http.ResponseWriter, *http.Request, management.CommandRunRequest)
		want    int
		wantErr []string
		wantOut string
	}{
		{"unknown name", []string{"nosuch", "--x"}, refuseWith(404, "not_found", "no extension command nosuch"), exitUsage,
			[]string{`pluxy: unknown command "nosuch"; pluxy help lists the commands`}, ""},
		{"unknown name with ext run", []string{"ext", "run", "acme/a", "nosuch"}, refuseWith(404, "not_found", "acme/a has no command nosuch"), exitNotFound,
			[]string{"pluxy: acme/a has no command nosuch"}, ""},
		{"ambiguous", []string{"count"}, refuseWith(409, "conflict", "count is in acme/a and acme/b: name one, as pluxy ext run <package> count"), exitUsage,
			[]string{"pluxy: count is in acme/a and acme/b: name one, as pluxy ext run <package> count"}, ""},
		{"wrong key", []string{"count"}, refuseWith(401, "unauthorized", "invalid management key"), exitRefused,
			[]string{"pluxy: wrong management key for http://"}, ""},
		{"bad request", []string{"count"}, refuseWith(400, "invalid_request", "too many arguments"), exitUsage,
			[]string{"pluxy: too many arguments"}, ""},
		{"too many runs", []string{"count"}, refuseWith(429, "rate_limit", "8 runs of acme/a are going"), exitFailed,
			[]string{"pluxy: 8 runs of acme/a are going"}, ""},
		{"cannot start", []string{"count"}, refuseWith(503, "unavailable", "acme/a is quarantined"), exitFailed,
			[]string{"pluxy: acme/a is quarantined"}, ""},
		{"timeout", []string{"count"}, replyWith(startLine("acme/a", "count"), outLine("1\n"), failLine("extension_timeout", "ran past its 600 seconds")), exitFailed,
			[]string{"pluxy: count: ran past its 600 seconds"}, "1\n"},
		{"crash", []string{"ext", "run", "acme/a", "count"}, replyWith(failLine("extension_crashed", "the program ended")), exitFailed,
			[]string{"pluxy: count: the program ended"}, ""},
		{"ended with no exit", []string{"count"}, replyWith(startLine("acme/a", "count"), outLine("1\n")), exitUnreachable,
			[]string{"pluxy: the connection to core at http://", "ended before count finished"}, "1\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newCommandCore(t)
			c.run = tc.run
			out, errOut, code := runExt(c, false, tc.args...)
			if code != tc.want || out != tc.wantOut {
				t.Errorf("exit %d (want %d), stdout %q (want %q), stderr %q", code, tc.want, out, tc.wantOut, errOut)
			}
			for _, want := range tc.wantErr {
				if !strings.Contains(errOut, want) {
					t.Errorf("stderr lacks %q:\n%s", want, errOut)
				}
			}
			if tc.name == "unknown name" && strings.Count(errOut, "\n") != 1 {
				t.Errorf("an unknown command prints one line, got:\n%s", errOut)
			}
		})
	}
}

func TestAnUnknownNameAsksForNoHelpListOfExtensionsAndExits2OnlyOnA404(t *testing.T) {
	c := newCommandCore(t)
	c.run = refuseWith(404, "not_found", "no extension command nosuch")
	_, errOut, _ := runExt(c, false, "nosuch")
	if strings.Contains(errOut, "From extensions") {
		t.Errorf("the help after an unknown command lists extension commands:\n%s", errOut)
	}
}

func TestWithJSONPluxysOwnErrorsAreJSONOnStandardError(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		run  func(http.ResponseWriter, *http.Request, management.CommandRunRequest)
		want int
		code string
	}{
		{"unknown", []string{"nosuch", "--json"}, refuseWith(404, "not_found", "no extension command nosuch"), exitUsage, "invalid_request"},
		{"ambiguous", []string{"count", "--json"}, refuseWith(409, "conflict", "two packages"), exitUsage, "conflict"},
		{"wrong key", []string{"count", "--json"}, refuseWith(401, "unauthorized", "invalid management key"), exitRefused, "unauthorized"},
		{"failed", []string{"count", "--json", "x"}, replyWith(failLine("extension_timeout", "too slow")), exitFailed, "extension_timeout"},
		{"ext run, json after the command", []string{"ext", "run", "acme/a", "count", "--json"}, replyWith(failLine("extension_crashed", "gone")), exitFailed, "extension_crashed"},
		{"ext run, json before the package", []string{"ext", "run", "--json", "acme/a", "count"}, replyWith(failLine("extension_crashed", "gone")), exitFailed, "extension_crashed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newCommandCore(t)
			c.run = tc.run
			out, errOut, code := runExt(c, false, tc.args...)
			var body struct {
				Error struct{ Code, Message string }
			}
			if err := json.Unmarshal([]byte(errOut), &body); err != nil || body.Error.Code != tc.code || body.Error.Message == "" {
				t.Errorf("stderr %q: %v, want an error object with code %s", errOut, err, tc.code)
			}
			if code != tc.want || out != "" {
				t.Errorf("exit %d (want %d), stdout %q", code, tc.want, out)
			}
		})
	}
}

func TestNoCoreListeningSaysItCouldNotLookForTheCommand(t *testing.T) {
	c := newCommandCore(t)
	c.srv.Close()
	var out, errOut bytes.Buffer
	code := runCoreAt(c.srv.URL, &out, &errOut, false, "count", "--x")
	for _, want := range []string{`"count" is not a pluxy command`, "could not look for an extension command of that name", "no core is listening at " + c.srv.URL} {
		if !strings.Contains(errOut.String(), want) {
			t.Errorf("stderr lacks %q:\n%s", want, errOut.String())
		}
	}
	if code != exitUnreachable || out.Len() != 0 {
		t.Errorf("exit %d, stdout %q", code, out.String())
	}
	out.Reset()
	errOut.Reset()
	code = runCoreAt(c.srv.URL, &out, &errOut, false, "count", "--json")
	var body struct {
		Error struct{ Code, Message string }
	}
	if err := json.Unmarshal(errOut.Bytes(), &body); err != nil || code != exitUnreachable || body.Error.Code != "unreachable" {
		t.Errorf("--json: exit %d, stderr %q", code, errOut.String())
	}
	out.Reset()
	errOut.Reset()
	code = runCoreAt(c.srv.URL, &out, &errOut, false, "ext", "run", "acme/a", "count")
	if code != exitUnreachable || strings.Contains(errOut.String(), "could not look for") || !strings.Contains(errOut.String(), "no core is listening at") {
		t.Errorf("ext run: exit %d, stderr %q", code, errOut.String())
	}
}

func TestNoConfigSaysItCouldNotLookForTheCommand(t *testing.T) {
	var out, errOut bytes.Buffer
	t.Chdir(t.TempDir())
	code := runCLI([]string{"count"}, &out, &errOut, func(string) string { return "" })
	if code != exitUsage || out.Len() != 0 || !strings.Contains(errOut.String(), `"count" is not a pluxy command`) || !strings.Contains(errOut.String(), "no core to call") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
}

func TestAMalformedURLIsAUsageErrorForAnExtensionCommand(t *testing.T) {
	var out, errOut bytes.Buffer
	code := runCLI([]string{"count"}, &out, &errOut, func(k string) string { return map[string]string{"PLUXY_URL": "nope"}[k] })
	if code != exitUsage || !strings.Contains(errOut.String(), "must start with http://") {
		t.Errorf("exit %d, stderr %q", code, errOut.String())
	}
}

func TestExtCommandsPrintsATableOrTheReply(t *testing.T) {
	c := newCommandCore(t)
	c.commands = []management.Command{
		{Name: "count", Summary: "Counts.", Usage: "[--slow] [n]", Package: "acme/count", PackageTitle: "Counter"},
		{Name: "hello", Summary: "Greets.", Package: "acme/hello", PackageTitle: "Hello"},
	}
	out, errOut, code := runExt(c, false, "ext", "commands")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != exitOK || errOut != "" || len(lines) != 3 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	for i, want := range [][]string{{"NAME", "PACKAGE", "SUMMARY"}, {"count", "[--slow]", "[n]", "acme/count", "Counts."}, {"hello", "acme/hello", "Greets."}} {
		if got := strings.Fields(lines[i]); !slices.Equal(got, want) {
			t.Errorf("line %d: %v, want %v", i, got, want)
		}
	}
	out, _, code = runExt(c, false, "ext", "commands", "--json")
	var reply management.CommandsReply
	if err := json.Unmarshal([]byte(out), &reply); err != nil || code != exitOK || len(reply.Commands) != 2 || reply.Commands[0].PackageTitle != "Counter" {
		t.Errorf("--json: exit %d, %q, %v", code, out, err)
	}
	c.commands = nil
	if out, _, code = runExt(c, false, "ext", "commands"); code != exitOK || out != "No extension commands.\n" {
		t.Errorf("no commands: %d %q", code, out)
	}
}

func TestHelpListsExtensionCommandsAfterTheBuiltIns(t *testing.T) {
	c := newCommandCore(t)
	c.commands = []management.Command{
		{Name: "count", Summary: "Counts.", Usage: "[--slow] [n]", Package: "acme/count", PackageTitle: "Counter"},
		{Name: "status", Summary: "Other status.", Package: "acme/stat", PackageTitle: "Stat"},
		{Name: "mcp", Summary: "Other MCP.", Package: "acme/mcp", PackageTitle: "Tools"},
		{Name: "ext", Summary: "Other ext.", Package: "acme/x", PackageTitle: "X"},
	}
	out, errOut, code := runExt(c, false, "help")
	i, j := strings.Index(out, "usage: pluxy serve"), strings.Index(out, "\nFrom extensions:\n")
	if code != exitOK || errOut != "" || i < 0 || j < i {
		t.Fatalf("exit %d, stderr %q, stdout:\n%s", code, errOut, out)
	}
	block := out[j:]
	for _, want := range []string{
		"  count [--slow] [n]",
		"Counts. (Counter)\n",
		"Other status. (Stat) (hidden by pluxy's own; run: pluxy ext run acme/stat status)\n",
		"Other MCP. (Tools) (hidden by pluxy's own; run: pluxy ext run acme/mcp mcp)\n",
		"Other ext. (X) (hidden by pluxy's own; run: pluxy ext run acme/x ext)\n",
	} {
		if !strings.Contains(block, want) {
			t.Errorf("the block lacks %q:\n%s", want, block)
		}
	}
	if strings.Contains(block, "hidden") && strings.Contains(strings.Split(block, "Counts.")[1], "hidden by pluxy's own; run: pluxy ext run acme/count") {
		t.Error("count is not a built-in but is shown as hidden")
	}
	if strings.Contains(out[:j], "they run on the core") || strings.Contains(block, "they run on the core") {
		t.Errorf("a core on this computer is shown as remote:\n%s", block)
	}
}

func TestHelpWithNoExtensionCommandsAddsNothing(t *testing.T) {
	c := newCommandCore(t)
	out, errOut, code := runExt(c, false, "help")
	if code != exitOK || errOut != "" || strings.Contains(out, "From extensions") || strings.Contains(out, "could not be listed") {
		t.Errorf("exit %d, stderr %q, stdout:\n%s", code, errOut, out)
	}
}

func TestRemoteNote(t *testing.T) {
	for raw, want := range map[string]string{
		"http://127.0.0.1:8317":     "",
		"http://127.4.5.6:8317":     "",
		"http://localhost:8317":     "",
		"http://LOCALHOST:8317":     "",
		"http://[::1]:8317":         "",
		"https://localhost":         "",
		"http://192.168.1.20:8317":  "they run on the core at http://192.168.1.20:8317",
		"https://pluxy.example.com": "they run on the core at https://pluxy.example.com",
		"http://[2001:db8::1]:80":   "they run on the core at http://[2001:db8::1]:80",
		"http://0.0.0.0:8317":       "they run on the core at http://0.0.0.0:8317",
	} {
		if got := remoteNote(raw); got != want {
			t.Errorf("%s: %q, want %q", raw, got, want)
		}
	}
	if own := anAddressOfThisComputer(t); remoteNote("http://"+net.JoinHostPort(own, "8317")) != "" {
		t.Errorf("a core at %s, an address of this computer, is named as another computer's", own)
	}
}

func TestHelpNamesACoreThatIsNotOnThisComputer(t *testing.T) {
	c := newCommandCore(t)
	c.commands = []management.Command{{Name: "count", Summary: "Counts.", Package: "acme/count", PackageTitle: "Counter"}}
	u, _ := url.Parse(c.srv.URL)
	remote := "http://0.0.0.0:" + u.Port()
	if resp, err := http.Get(remote + management.Prefix + "/extensions/commands"); err != nil {
		t.Skipf("this computer does not reach itself at 0.0.0.0: %v", err)
	} else {
		resp.Body.Close()
	}
	var out, errOut bytes.Buffer
	if code := runCoreAt(remote, &out, &errOut, false, "help"); code != exitOK || errOut.Len() != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut.String())
	}
	if want := "\nFrom extensions (they run on the core at " + remote + "):\n"; !strings.Contains(out.String(), want) {
		t.Errorf("help lacks %q:\n%s", want, out.String())
	}
	out.Reset()
	if code := runCoreAt(remote, &out, &errOut, false, "help", "count"); code != exitOK || !strings.Contains(out.String(), "they run on the core at "+remote+"\n") {
		t.Errorf("help count: exit %d\n%s", code, out.String())
	}
}

func TestHelpOfAnExtensionCommand(t *testing.T) {
	c := newCommandCore(t)
	c.commands = []management.Command{
		{Name: "count", Summary: "Counts.", Usage: "[--slow] [n]", Package: "acme/count", PackageTitle: "Counter"},
		{Name: "count", Summary: "Counts too.", Package: "acme/other", PackageTitle: "Other"},
	}
	out, errOut, code := runExt(c, false, "help", "count")
	if code != exitOK || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	for _, want := range []string{"usage: pluxy count [--slow] [n]\n", "  Counts.\n", "  from the package Counter (acme/count)\n", "usage: pluxy count\n", "  from the package Other (acme/other)\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("help count lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "they run on the core") {
		t.Errorf("a core on this computer is shown as remote:\n%s", out)
	}
	out, errOut, code = runExt(c, false, "help", "nosuch")
	if code != exitUsage || out != "" || errOut != "pluxy: no command \"nosuch\". See pluxy help.\n" {
		t.Errorf("help nosuch: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	out, errOut, code = runExt(c, false, "help", "count", "more")
	if code != exitUsage || out != "" || errOut != "pluxy: no command \"count more\". See pluxy help.\n" {
		t.Errorf("help count more: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	out, errOut, code = runExt(c, false, "help", "status")
	if code != exitOK || errOut != "" || strings.Contains(out, "Counts") {
		t.Errorf("help status: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestHelpSaysWhyExtensionCommandsCouldNotBeListed(t *testing.T) {
	wrongKey := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"error":{"code":"unauthorized","message":"invalid management key"}}`)
	}))
	defer wrongKey.Close()
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer broken.Close()
	gone := newCommandCore(t)
	gone.srv.Close()
	for _, tc := range []struct{ name, url, want string }{
		{"nothing listening", gone.srv.URL, "Extension commands could not be listed: no core is listening at " + gone.srv.URL + ".\n"},
		{"wrong key", wrongKey.URL, "Extension commands could not be listed: core at " + wrongKey.URL + " refused the management key.\n"},
		{"a core without the route", broken.URL, "Extension commands could not be listed: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			start := time.Now()
			code := runCoreAt(tc.url, &out, &errOut, false, "help")
			if code != exitOK || errOut.Len() != 0 || !strings.Contains(out.String(), "usage: pluxy serve") || !strings.Contains(out.String(), tc.want) {
				t.Errorf("exit %d, stderr %q, stdout:\n%s", code, errOut.String(), out.String())
			}
			if strings.Count(out.String(), "could not be listed") != 1 {
				t.Errorf("want one line saying so:\n%s", out.String())
			}
			if time.Since(start) > time.Second {
				t.Errorf("took %v", time.Since(start))
			}
		})
	}
}

func TestHelpGivesUpOnACoreThatDoesNotAnswerAfterThreeSeconds(t *testing.T) {
	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer slow.Close()
	defer close(release)
	var out, errOut bytes.Buffer
	start := time.Now()
	code := runCoreAt(slow.URL, &out, &errOut, false, "help")
	took := time.Since(start)
	if code != exitOK || errOut.Len() != 0 || !strings.Contains(out.String(), "Extension commands could not be listed: core at "+slow.URL+" did not answer within 3 seconds.\n") {
		t.Errorf("exit %d, stderr %q, stdout:\n%s", code, errOut.String(), out.String())
	}
	if took < 2900*time.Millisecond || took > 4500*time.Millisecond {
		t.Errorf("help took %v, want about 3 seconds", took)
	}
	start = time.Now()
	out.Reset()
	if code := runCoreAt(slow.URL, &out, &errOut, false, "help", "nosuch"); code != exitUsage || !strings.Contains(errOut.String(), "did not answer within 3 seconds") || time.Since(start) > 4500*time.Millisecond {
		t.Errorf("help nosuch: exit %d, stderr %q, took %v", code, errOut.String(), time.Since(start))
	}
}

func TestHelpWithNoConfigStillExitsZero(t *testing.T) {
	t.Chdir(t.TempDir())
	var out, errOut bytes.Buffer
	if code := runCLI([]string{"help"}, &out, &errOut, func(string) string { return "" }); code != exitOK || errOut.Len() != 0 ||
		!strings.Contains(out.String(), "Extension commands could not be listed: no core to call") {
		t.Errorf("exit %d, stderr %q, stdout:\n%s", code, errOut.String(), out.String())
	}
}

func TestArgumentsThatAreNotUTF8AreRefusedBeforeCoreIsCalled(t *testing.T) {
	c := newCommandCore(t)
	_, errOut, code := runExt(c, false, "count", "ok", "\xff")
	c.mu.Lock()
	runs := len(c.runs)
	c.mu.Unlock()
	if code != exitUsage || runs != 0 || !strings.Contains(errOut, "argument 2 of count is not valid UTF-8") {
		t.Fatalf("exit %d, %d runs sent, stderr %q", code, runs, errOut)
	}
}

func anAddressOfThisComputer(t *testing.T) string {
	t.Helper()
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() {
			return n.IP.String()
		}
	}
	t.Skip("this computer has no address but loopback and link-local ones")
	return ""
}
