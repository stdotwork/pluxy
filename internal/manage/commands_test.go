package manage

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type fakeRun struct {
	pkg    string
	events chan host.CommandEvent
	once   sync.Once
	closed chan struct{}
}

func newFakeRun() *fakeRun {
	return &fakeRun{pkg: "acme/tools", events: make(chan host.CommandEvent, 16), closed: make(chan struct{})}
}

func (r *fakeRun) Package() string { return r.pkg }

func (r *fakeRun) Next() (host.CommandEvent, bool) {
	select {
	case ev := <-r.events:
		return ev, true
	case <-r.closed:
		return host.CommandEvent{}, false
	}
}

func (r *fakeRun) Close() { r.once.Do(func() { close(r.closed) }) }

type fakeCore struct {
	Core
	run     *fakeRun
	refusal *CommandError
	got     management.CommandRunRequest
	ctx     context.Context
}

func (c *fakeCore) Commands() []management.Command {
	return []management.Command{{Name: "count", Summary: "Counts.", Package: "acme/tools", PackageTitle: "Acme tools", TimeoutSeconds: 600}}
}

func (c *fakeCore) RunCommand(ctx context.Context, req management.CommandRunRequest) (CommandRun, *CommandError) {
	c.got, c.ctx = req, ctx
	if c.refusal != nil {
		return nil, c.refusal
	}
	return c.run, nil
}

func commandServer(t *testing.T, c Core) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /extensions/commands", func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusOK, management.CommandsReply{Commands: c.Commands()})
	})
	mux.HandleFunc("POST /extensions/commands/run", func(w http.ResponseWriter, r *http.Request) { serveCommandRun(w, r, c) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func post(t *testing.T, ctx context.Context, srv *httptest.Server, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/extensions/commands/run", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func send(run *fakeRun, evs ...host.CommandEvent) {
	for _, ev := range evs {
		run.events <- ev
	}
}

func TestStreamedCommandRunIsNDJSONFlushedAsItComes(t *testing.T) {
	run := newFakeRun()
	srv := commandServer(t, &fakeCore{run: run})
	resp := post(t, context.Background(), srv, `{"command":"count","args":["--slow","3"],"stream":true}`)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/x-ndjson" {
		t.Fatalf("status %d, content type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	br := bufio.NewReader(resp.Body)
	next := func() management.CommandOutput {
		t.Helper()
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("reading a line: %v", err)
		}
		var o management.CommandOutput
		if err := json.Unmarshal([]byte(line), &o); err != nil {
			t.Fatalf("line %q: %v", line, err)
		}
		return o
	}
	if o := next(); o.Type != management.CommandStart || o.Package != "acme/tools" || o.Command != "count" {
		t.Fatalf("first line %+v", o)
	}
	send(run, host.CommandEvent{Type: protocol.TypeCommandOut, Text: "1\n"})
	if o := next(); o.Type != management.CommandOut || o.Text != "1\n" {
		t.Fatalf("line %+v, want the first output before the run ends", o)
	}
	send(run, host.CommandEvent{Type: protocol.TypeCommandErr, Text: "warn\n"}, host.CommandEvent{Type: protocol.TypeCommandExit, Code: 3})
	if o := next(); o.Type != management.CommandErr || o.Text != "warn\n" {
		t.Fatalf("line %+v", o)
	}
	if o := next(); o.Type != management.CommandExit || o.Code != 3 {
		t.Fatalf("line %+v", o)
	}
	if _, err := io.ReadAll(resp.Body); err != nil {
		t.Fatal(err)
	}
	select {
	case <-run.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the run was not closed when it ended")
	}
}

func TestStreamedCommandFailureIsAnErrorLine(t *testing.T) {
	run := newFakeRun()
	send(run, host.CommandEvent{Type: protocol.TypeCommandOut, Text: "x"}, host.CommandEvent{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeExtensionTimeout, Message: "past its limit of 1s"}})
	srv := commandServer(t, &fakeCore{run: run})
	resp := post(t, context.Background(), srv, `{"command":"count","stream":true}`)
	b, _ := io.ReadAll(resp.Body)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 3 || !strings.Contains(lines[2], `{"type":"error","error":{"code":"extension_timeout","message":"past its limit of 1s"}}`) {
		t.Errorf("lines %q", lines)
	}
}

func TestClosingTheRequestClosesTheRun(t *testing.T) {
	run := newFakeRun()
	core := &fakeCore{run: run}
	srv := commandServer(t, core)
	ctx, cancel := context.WithCancel(context.Background())
	resp := post(t, ctx, srv, `{"command":"count","stream":true}`)
	if _, err := bufio.NewReader(resp.Body).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case <-run.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the run was not closed when the request was")
	}
	select {
	case <-core.ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the context the run started with did not end when the request was closed")
	}
}

func TestBufferedCommandRun(t *testing.T) {
	run := newFakeRun()
	send(run, host.CommandEvent{Type: protocol.TypeCommandOut, Text: "a"}, host.CommandEvent{Type: protocol.TypeCommandErr, Text: "e"},
		host.CommandEvent{Type: protocol.TypeCommandOut, Text: "b"}, host.CommandEvent{Type: protocol.TypeCommandExit, Code: 2})
	srv := commandServer(t, &fakeCore{run: run})
	resp := post(t, context.Background(), srv, `{"package":"acme/tools","command":"count","args":["x"]}`)
	var res management.CommandResult
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || res.Package != "acme/tools" || res.Command != "count" || res.Out != "ab" || res.Err != "e" || res.ExitCode != 2 || res.Failed != nil || res.Truncated {
		t.Errorf("status %d, result %+v", resp.StatusCode, res)
	}
}

func TestBufferedCommandRunKeepsAMebibyteOfEachStream(t *testing.T) {
	run := newFakeRun()
	chunk := strings.Repeat("x", 64<<10)
	go func() {
		for range management.MaxCommandOutput/len(chunk) + 4 {
			run.events <- host.CommandEvent{Type: protocol.TypeCommandOut, Text: chunk}
		}
		run.events <- host.CommandEvent{Type: protocol.TypeCommandErr, Text: "short"}
		run.events <- host.CommandEvent{Type: protocol.TypeCommandExit}
	}()
	srv := commandServer(t, &fakeCore{run: run})
	resp := post(t, context.Background(), srv, `{"command":"count"}`)
	var res management.CommandResult
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		t.Fatal(err)
	}
	if len(res.Out) != management.MaxCommandOutput || !res.Truncated || res.Err != "short" {
		t.Errorf("out %d bytes, truncated %v, err %q", len(res.Out), res.Truncated, res.Err)
	}
}

func TestBufferedCommandRunKeepsOnlyWholeCharacters(t *testing.T) {
	run := newFakeRun()
	prefix := strings.Repeat("a", management.MaxCommandOutput-2)
	send(run,
		host.CommandEvent{Type: protocol.TypeCommandOut, Text: prefix},
		host.CommandEvent{Type: protocol.TypeCommandOut, Text: "€"},
		host.CommandEvent{Type: protocol.TypeCommandOut, Text: "x"},
		host.CommandEvent{Type: protocol.TypeCommandErr, Text: prefix + "🦊"},
		host.CommandEvent{Type: protocol.TypeCommandErr, Text: "y"},
		host.CommandEvent{Type: protocol.TypeCommandExit})
	srv := commandServer(t, &fakeCore{run: run})
	resp := post(t, t.Context(), srv, `{"command":"count"}`)
	var res management.CommandResult
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		t.Fatal(err)
	}
	if res.Out != prefix || res.Err != prefix || !res.Truncated {
		t.Errorf("out %d bytes, err %d bytes, want %d each, truncated %v", len(res.Out), len(res.Err), len(prefix), res.Truncated)
	}
}

func TestBufferedCommandRunThatFailsHasNoExitCode(t *testing.T) {
	run := newFakeRun()
	send(run, host.CommandEvent{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeExtensionCrashed, Message: "ended"}})
	srv := commandServer(t, &fakeCore{run: run})
	resp := post(t, context.Background(), srv, `{"command":"count"}`)
	var res management.CommandResult
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		t.Fatal(err)
	}
	if res.Failed == nil || res.Failed.Code != "extension_crashed" || res.Failed.Message != "ended" {
		t.Errorf("result %+v", res)
	}
}

func TestCommandRefusalsAreJSONErrorsBeforeAnyStream(t *testing.T) {
	for _, tc := range []struct {
		name    string
		body    string
		refusal *CommandError
		status  int
		code    string
		retry   string
	}{
		{"not found", `{"command":"x","stream":true}`, &CommandError{Status: 404, Code: "not_found", Message: "no command x"}, 404, "not_found", ""},
		{"ambiguous", `{"command":"x"}`, &CommandError{Status: 409, Code: "conflict", Message: "two"}, 409, "conflict", ""},
		{"busy", `{"command":"x"}`, &CommandError{Status: 429, Code: "rate_limit", Message: "busy"}, 429, "rate_limit", ""},
		{"unavailable", `{"command":"x","stream":true}`, &CommandError{Status: 503, Code: "unavailable", Message: "quarantined", RetryAfterMS: 1500}, 503, "unavailable", "2"},
		{"not JSON", `{"command":`, nil, 400, "invalid_request", ""},
		{"unknown field", `{"command":"x","argz":[]}`, nil, 400, "invalid_request", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := commandServer(t, &fakeCore{refusal: tc.refusal})
			resp := post(t, context.Background(), srv, tc.body)
			var body management.ErrorBody
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != tc.status || body.Error.Code != tc.code || resp.Header.Get("Retry-After") != tc.retry || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
				t.Errorf("status %d %+v, retry-after %q", resp.StatusCode, body, resp.Header.Get("Retry-After"))
			}
		})
	}
}

func TestCommandRunPassesTheRequestOn(t *testing.T) {
	run := newFakeRun()
	send(run, host.CommandEvent{Type: protocol.TypeCommandExit})
	core := &fakeCore{run: run}
	srv := commandServer(t, core)
	resp := post(t, context.Background(), srv, `{"package":"acme/tools","command":"count","args":["--json","5"],"tty":true}`)
	_, _ = io.Copy(io.Discard, resp.Body)
	want := management.CommandRunRequest{Package: "acme/tools", Command: "count", Args: []string{"--json", "5"}, TTY: true}
	if core.got.Package != want.Package || core.got.Command != want.Command || strings.Join(core.got.Args, " ") != "--json 5" || !core.got.TTY || core.got.Stream {
		t.Errorf("core got %+v, want %+v", core.got, want)
	}
}

func TestAClientThatStopsReadingDoesNotHoldTheRun(t *testing.T) {
	was := commandWriteWait
	commandWriteWait = 200 * time.Millisecond
	t.Cleanup(func() { commandWriteWait = was })
	run := newFakeRun()
	run.events = make(chan host.CommandEvent)
	srv := commandServer(t, &fakeCore{run: run})
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	body := `{"command":"count","stream":true}`
	if _, err := io.WriteString(conn, "POST /extensions/commands/run HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\nContent-Length: "+
		strconv.Itoa(len(body))+"\r\n\r\n"+body); err != nil {
		t.Fatal(err)
	}
	chunk := strings.Repeat("x", protocol.MaxCommandText)
	go func() {
		for {
			select {
			case run.events <- host.CommandEvent{Type: protocol.TypeCommandOut, Text: chunk}:
			case <-run.closed:
				return
			}
		}
	}()
	select {
	case <-run.closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the run is still open while its client has stopped reading")
	}
}

func TestACommandRunWithArgumentsThatAreNotUTF8IsRefused(t *testing.T) {
	c := &fakeCore{run: newFakeRun()}
	srv := commandServer(t, c)
	resp := post(t, context.Background(), srv, "{\"command\":\"count\",\"args\":[\"\xff\"]}")
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(b), "not valid UTF-8") || c.got.Command != "" {
		t.Fatalf("status %d, body %s, request passed on %+v: want 400 before the run", resp.StatusCode, b, c.got)
	}
}
