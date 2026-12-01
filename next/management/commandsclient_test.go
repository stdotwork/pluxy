package management

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCommandsListsWhatCoreReports(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != Prefix+"/extensions/commands" {
			t.Errorf("request %s %s", r.Method, r.URL.Path)
		}
		w.Write([]byte(`{"commands":[{"name":"count","summary":"Counts.","usage":"[n]","package":"acme/tools","package_title":"Acme tools","timeout_seconds":600}]}`))
	}))
	defer srv.Close()
	got, err := (&Client{URL: srv.URL}).Commands(context.Background())
	want := Command{Name: "count", Summary: "Counts.", Usage: "[n]", Package: "acme/tools", PackageTitle: "Acme tools", TimeoutSeconds: 600}
	if err != nil || len(got) != 1 || got[0] != want {
		t.Errorf("Commands = %+v, %v; want %+v", got, err, want)
	}
}

func runServer(t *testing.T, h func(w http.ResponseWriter, req CommandRunRequest)) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != Prefix+"/extensions/commands/run" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("request %s %s (%s)", r.Method, r.URL.Path, r.Header.Get("Content-Type"))
		}
		var req CommandRunRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("body: %v", err)
		}
		h(w, req)
	}))
	t.Cleanup(srv.Close)
	return &Client{URL: srv.URL, Key: "k"}
}

func TestRunCommandHandsOverEachLineUntilTheExit(t *testing.T) {
	var sent CommandRunRequest
	c := runServer(t, func(w http.ResponseWriter, req CommandRunRequest) {
		sent = req
		io.WriteString(w, `{"type":"start","package":"acme/tools","command":"count"}`+"\n"+`{"type":"out","text":"1\n"}`+"\n"+`{"type":"err","text":"w"}`+"\n"+`{"type":"exit","code":3}`+"\n"+`{"type":"out","text":"after the exit"}`+"\n")
	})
	var got []CommandOutput
	err := c.RunCommand(context.Background(), CommandRunRequest{Package: "acme/tools", Command: "count", Args: []string{"--json"}, TTY: true}, func(l CommandOutput) error {
		got = append(got, l)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !sent.Stream || sent.Command != "count" || sent.Package != "acme/tools" || len(sent.Args) != 1 || !sent.TTY {
		t.Errorf("core was sent %+v, want the request with stream set", sent)
	}
	if len(got) != 4 || got[0].Type != CommandStart || got[1].Text != "1\n" || got[2].Type != CommandErr || got[3].Type != CommandExit || got[3].Code != 3 {
		t.Errorf("lines %+v, want start, out, err and the exit, and nothing after it", got)
	}
}

func TestRunCommandStopsAtAnErrorLine(t *testing.T) {
	c := runServer(t, func(w http.ResponseWriter, _ CommandRunRequest) {
		io.WriteString(w, `{"type":"error","error":{"code":"extension_timeout","message":"over 1s"}}`+"\n")
	})
	var got []CommandOutput
	if err := c.RunCommand(context.Background(), CommandRunRequest{Command: "x"}, func(l CommandOutput) error { got = append(got, l); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Error == nil || got[0].Error.Code != "extension_timeout" {
		t.Errorf("lines %+v", got)
	}
}

func TestRunCommandRefusalIsAnAPIError(t *testing.T) {
	c := runServer(t, func(w http.ResponseWriter, _ CommandRunRequest) {
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, `{"error":{"code":"not_found","message":"no command x"}}`)
	})
	called := false
	err := c.RunCommand(context.Background(), CommandRunRequest{Command: "x"}, func(CommandOutput) error { called = true; return nil })
	var api *APIError
	if !errors.As(err, &api) || api.Status != 404 || api.Code != "not_found" || api.Message != "no command x" || called {
		t.Errorf("RunCommand = %v (called %v), want a 404 not_found APIError", err, called)
	}
}

func TestRunCommandThatEndsWithoutAnExitIsAnError(t *testing.T) {
	c := runServer(t, func(w http.ResponseWriter, _ CommandRunRequest) {
		io.WriteString(w, `{"type":"out","text":"x"}`+"\n")
	})
	err := c.RunCommand(context.Background(), CommandRunRequest{Command: "x"}, func(CommandOutput) error { return nil })
	var unreachable *UnreachableError
	if !errors.As(err, &unreachable) {
		t.Errorf("RunCommand = %v, want an UnreachableError for a reply with no exit", err)
	}
}

func TestRunCommandCallbackErrorEndsTheRun(t *testing.T) {
	closed := make(chan struct{})
	c := runServer(t, func(w http.ResponseWriter, _ CommandRunRequest) {
		io.WriteString(w, `{"type":"out","text":"x"}`+"\n")
		w.(http.Flusher).Flush()
		<-closed
	})
	t.Cleanup(func() { close(closed) })
	stop := errors.New("stop")
	if err := c.RunCommand(context.Background(), CommandRunRequest{Command: "x"}, func(CommandOutput) error { return stop }); !errors.Is(err, stop) {
		t.Errorf("RunCommand = %v, want the callback's error", err)
	}
}

func TestCancellingRunCommandClosesTheRequest(t *testing.T) {
	gone := make(chan struct{})
	c := runServer(t, func(w http.ResponseWriter, _ CommandRunRequest) {
		io.WriteString(w, `{"type":"start","package":"p","command":"x"}`+"\n")
		w.(http.Flusher).Flush()
		<-gone
	})
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	started := make(chan struct{})
	go func() {
		errc <- c.RunCommand(ctx, CommandRunRequest{Command: "x"}, func(l CommandOutput) error {
			if l.Type == CommandStart {
				close(started)
			}
			return nil
		})
	}()
	<-started
	cancel()
	select {
	case err := <-errc:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("RunCommand = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RunCommand did not return after its context was cancelled")
	}
	close(gone)
}

func TestRunCommandRefusesArgumentsThatAreNotUTF8BeforeSending(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer srv.Close()
	c := &Client{URL: srv.URL}
	err := c.RunCommand(context.Background(), CommandRunRequest{Command: "count", Args: []string{"ok", "\xff"}}, func(CommandOutput) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "argument 2 is not valid UTF-8") || called {
		t.Fatalf("RunCommand = %v, core called %v: want a refusal before sending", err, called)
	}
}
