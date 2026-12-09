package sdk

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestShutdownClosesEveryConnection(t *testing.T) {
	for _, tc := range []struct {
		name string
		open func(t *testing.T, socket string) net.Conn
	}{
		{"awaiting its first frame", func(t *testing.T, socket string) net.Conn {
			return dial(t, socket)
		}},
		{"call blocked writing to core", func(t *testing.T, socket string) net.Conn {
			conn := dial(t, socket)
			call := protocol.Call{Type: protocol.TypeCall, ID: "c-1", Op: protocol.OpGenerate, Request: &llm.Request{Model: "m"}}
			if err := protocol.WriteFrame(conn, call); err != nil {
				t.Fatal(err)
			}
			return conn
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wroteAll := make(chan struct{})
			ext := Extension{ID: "test/sdk", Version: "0.0.0", Generate: func(ctx context.Context, call Call, out *Stream) error {
				if err := out.Start(llm.ResponseInfo{ID: "r"}); err != nil {
					return err
				}
				i, err := out.StartItem(llm.ItemStart{Kind: llm.ItemMessage})
				if err != nil {
					return err
				}
				chunk := strings.Repeat("x", 64<<10)
				for n := 0; ; n++ {
					if n == 64 {
						close(wroteAll)
					}
					if err := out.Text(i, chunk); err != nil {
						return err
					}
				}
			}}
			socket, stdin, done := startServe(t, ext)
			conn := tc.open(t, socket)
			defer conn.Close()
			if tc.name == "call blocked writing to core" {
				select {
				case <-wroteAll:
					t.Fatal("the handler wrote 4 MiB to a reader that reads nothing")
				case <-time.After(500 * time.Millisecond):
				}
			} else {
				time.Sleep(100 * time.Millisecond)
			}
			stdin.Close()
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("Serve returned %v", err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("Serve had not returned 10s after stdin closed")
			}
		})
	}
}

func startServe(t *testing.T, ext Extension) (socket string, stdin io.WriteCloser, done <-chan error) {
	t.Helper()
	dir, err := os.MkdirTemp("", "pluxy-sdk-") // short: unix socket paths are limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket = filepath.Join(dir, "s")
	t.Setenv(protocol.EnvProtocolVersions, "0")
	t.Setenv(protocol.EnvSocket, socket)
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	errc := make(chan error, 1)
	go func() { errc <- serve(ext, inR, outW) }()
	line, err := bufio.NewReader(outR).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if _, _, addr, err := protocol.ParseHandshake(line); err != nil || addr != socket {
		t.Fatalf("handshake %q: %v", line, err)
	}
	t.Cleanup(func() { inW.Close() })
	return socket, inW, errc
}

func dial(t *testing.T, socket string) net.Conn {
	t.Helper()
	conn, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

type testSession struct {
	turn func(ctx context.Context, call Call, out *Stream) error
}

func (s testSession) Turn(ctx context.Context, call Call, out *Stream) error {
	return s.turn(ctx, call, out)
}
func (testSession) Interrupt(json.RawMessage) {}
func (testSession) Close()                    {}

func TestSessionTurns(t *testing.T) {
	n := 0
	ext := Extension{ID: "test/sdk", Version: "0.0.0",
		Generate: func(context.Context, Call, *Stream) error { return nil },
		Session: func(_ context.Context, call SessionCall) (Session, error) {
			return testSession{turn: func(_ context.Context, call Call, out *Stream) error {
				n++
				switch call.Request.Model {
				case "unfinished":
					return out.Start(llm.ResponseInfo{ID: "r"})
				case "panic":
					panic("boom")
				}
				if err := out.Start(llm.ResponseInfo{ID: fmt.Sprintf("turn-%d", n)}); err != nil {
					return err
				}
				return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
			}}, nil
		}}
	socket, _, _ := startServe(t, ext)

	conn := dial(t, socket)
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "d", Op: protocol.OpDescribe}); err != nil {
		t.Fatal(err)
	}
	var described protocol.Reply
	if err := protocol.ReadFrame(conn, &described); err != nil || described.Info == nil {
		t.Fatalf("describe: %+v, %v", described, err)
	}
	conn.Close()
	info := described.Info
	if info.ProtocolMinor < protocol.Minor || !slices.Contains(info.Operations, protocol.OpSession) {
		t.Fatalf("describe: minor %d, operations %v; want minor at least %d with session", info.ProtocolMinor, info.Operations, protocol.Minor)
	}

	conn = dial(t, socket)
	defer conn.Close()
	account := protocol.Account{ID: "a"}
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "s", Op: protocol.OpSession, Account: &account,
		Session: &protocol.SessionInfo{Format: protocol.SessionOpenAIResponses}}); err != nil {
		t.Fatal(err)
	}
	var ready protocol.Reply
	if err := protocol.ReadFrame(conn, &ready); err != nil || ready.Type != protocol.TypeSessionReady {
		t.Fatalf("session reply %+v, %v; want session.ready", ready, err)
	}
	for _, c := range []struct{ model, last string }{{"unfinished", llm.EventError}, {"panic", llm.EventError}, {"m", llm.EventFinish}} {
		if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeSessionTurn, Account: &account, Request: &llm.Request{Model: c.model}}); err != nil {
			t.Fatal(err)
		}
		for {
			var r protocol.Reply
			if err := protocol.ReadFrame(conn, &r); err != nil {
				t.Fatalf("turn %s: %v", c.model, err)
			}
			if r.Event.Terminal() {
				if r.Type != c.last {
					t.Errorf("turn %s ended with %+v, want %s", c.model, r.Event, c.last)
				}
				break
			}
		}
	}
}

type blockingSession struct {
	turnEnded chan struct{}
}

func (s blockingSession) Turn(ctx context.Context, _ Call, out *Stream) error {
	if err := out.Start(llm.ResponseInfo{ID: "r"}); err != nil {
		return err
	}
	<-ctx.Done()
	close(s.turnEnded)
	return ctx.Err()
}
func (blockingSession) Interrupt(json.RawMessage) { select {} }
func (blockingSession) Close()                    {}

func TestSessionNoticesCoreGoing(t *testing.T) {
	openEnded := make(chan struct{})
	turnEnded := make(chan struct{})
	ext := Extension{ID: "test/sdk", Version: "0.0.0",
		Generate: func(context.Context, Call, *Stream) error { return nil },
		Session: func(ctx context.Context, call SessionCall) (Session, error) {
			if call.Account.ID == "slow" {
				<-ctx.Done()
				close(openEnded)
				return nil, ctx.Err()
			}
			return blockingSession{turnEnded: turnEnded}, nil
		}}
	socket, _, _ := startServe(t, ext)
	open := func(account string) net.Conn {
		conn := dial(t, socket)
		a := protocol.Account{ID: account}
		if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "s", Op: protocol.OpSession, Account: &a,
			Session: &protocol.SessionInfo{Format: protocol.SessionOpenAIResponses}}); err != nil {
			t.Fatal(err)
		}
		return conn
	}
	wait := func(c chan struct{}, what string) {
		t.Helper()
		select {
		case <-c:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s did not end after core closed the connection", what)
		}
	}

	conn := open("slow")
	time.Sleep(100 * time.Millisecond)
	conn.Close()
	wait(openEnded, "the opening")

	conn = open("a")
	defer conn.Close()
	var r protocol.Reply
	if err := protocol.ReadFrame(conn, &r); err != nil || r.Type != protocol.TypeSessionReady {
		t.Fatalf("session reply %+v, %v", r, err)
	}
	a := protocol.Account{ID: "a"}
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeSessionTurn, Account: &a, Request: &llm.Request{Model: "m"}}); err != nil {
		t.Fatal(err)
	}
	if err := protocol.ReadFrame(conn, &r); err != nil || r.Type != llm.EventResponseStart {
		t.Fatalf("turn's first event %+v, %v", r, err)
	}
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeSessionInterrupt, Raw: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	conn.Close()
	wait(turnEnded, "the turn")
}

func TestCountTokens(t *testing.T) {
	count := func(_ context.Context, call Call, out *Stream) error {
		if err := out.Start(llm.ResponseInfo{Model: call.Request.Model, Format: llm.FormatAnthropicMessages}); err != nil {
			return err
		}
		return out.Finish(llm.Finish{Reason: llm.FinishStop}, &llm.Usage{InputTokens: llm.Int64(42), Raw: json.RawMessage(`{"input_tokens":42}`)})
	}
	generate := func(context.Context, Call, *Stream) error { return fmt.Errorf("generate called") }
	read := func(t *testing.T, conn net.Conn) []llm.Event {
		t.Helper()
		var evs []llm.Event
		for {
			var r protocol.Reply
			if err := protocol.ReadFrame(conn, &r); err != nil {
				t.Fatalf("after %v: %v", evs, err)
			}
			evs = append(evs, r.Event)
			if r.Event.Terminal() {
				return evs
			}
		}
	}
	for _, tc := range []struct {
		name  string
		count Handler
	}{{"counts", count}, {"cannot count", nil}} {
		t.Run(tc.name, func(t *testing.T) {
			socket, stdin, _ := startServe(t, Extension{ID: "test/sdk", Version: "0.0.0", Generate: generate, CountTokens: tc.count})
			defer stdin.Close()
			conn := dial(t, socket)
			_ = protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "c-1", Op: protocol.OpDescribe})
			var described protocol.Reply
			if err := protocol.ReadFrame(conn, &described); err != nil || described.Info == nil {
				t.Fatalf("describe: %+v, %v", described, err)
			}
			conn.Close()
			if listed := slices.Contains(described.Info.Operations, protocol.OpCountTokens); listed != (tc.count != nil) || described.Info.ProtocolMinor < 2 {
				t.Errorf("describe: minor %d, operations %v", described.Info.ProtocolMinor, described.Info.Operations)
			}
			conn = dial(t, socket)
			defer conn.Close()
			_ = protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "c-2", Op: protocol.OpCountTokens, Request: &llm.Request{Model: "m"}})
			evs := read(t, conn)
			last := evs[len(evs)-1]
			if tc.count == nil {
				if last.Type != llm.EventError || last.Error.Code != llm.CodeUnsupported {
					t.Errorf("events = %+v, want unsupported", evs)
				}
				return
			}
			if len(evs) != 2 || last.Type != llm.EventFinish || last.Usage == nil || *last.Usage.InputTokens != 42 {
				t.Errorf("events = %+v, want start and a finish with the count", evs)
			}
		})
	}
}

func TestEndpoint(t *testing.T) {
	serve := func(_ context.Context, call Call, out *Stream) error {
		if err := out.StartBody(call.Request.Native.Format, "application/json"); err != nil {
			return err
		}
		if err := out.Body(`{"a":`); err != nil {
			return err
		}
		if err := out.Body(`1}`); err != nil {
			return err
		}
		return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
	}
	generate := func(context.Context, Call, *Stream) error { return fmt.Errorf("generate called") }
	for _, tc := range []struct {
		name string
		h    Handler
	}{{"serves", serve}, {"serves none", nil}} {
		t.Run(tc.name, func(t *testing.T) {
			socket, stdin, _ := startServe(t, Extension{ID: "test/sdk", Version: "0.0.0", Generate: generate, Endpoint: tc.h})
			defer stdin.Close()
			conn := dial(t, socket)
			_ = protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "c-1", Op: protocol.OpDescribe})
			var described protocol.Reply
			if err := protocol.ReadFrame(conn, &described); err != nil || described.Info == nil {
				t.Fatalf("describe: %+v, %v", described, err)
			}
			conn.Close()
			if listed := slices.Contains(described.Info.Operations, protocol.OpEndpoint); listed != (tc.h != nil) || described.Info.ProtocolMinor < 7 {
				t.Errorf("describe: minor %d, operations %v", described.Info.ProtocolMinor, described.Info.Operations)
			}
			conn = dial(t, socket)
			defer conn.Close()
			_ = protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "c-2", Op: protocol.OpEndpoint,
				Request: &llm.Request{Model: "m", Native: &llm.Native{Format: llm.FormatOpenAIResponsesCompact, Body: json.RawMessage(`{}`)}}})
			var evs []llm.Event
			for {
				var r protocol.Reply
				if err := protocol.ReadFrame(conn, &r); err != nil {
					t.Fatalf("after %v: %v", evs, err)
				}
				evs = append(evs, r.Event)
				if r.Event.Terminal() {
					break
				}
			}
			last := evs[len(evs)-1]
			if tc.h == nil {
				if last.Type != llm.EventError || last.Error.Code != llm.CodeUnsupported {
					t.Errorf("events = %+v, want unsupported", evs)
				}
				return
			}
			if len(evs) != 4 || last.Type != llm.EventFinish || evs[0].Response == nil || evs[0].Response.Format != llm.FormatOpenAIResponsesCompact ||
				string(evs[0].Response.Raw) != `{"content_type":"application/json"}` || string(evs[1].Raw) != `"{\"a\":"` || evs[2].Type != llm.EventNative {
				t.Errorf("events = %+v", evs)
			}
		})
	}
}

func TestModels(t *testing.T) {
	ext := Extension{ID: "test/models", Version: "0.0.0", Generate: func(context.Context, Call, *Stream) error { return nil },
		Models: func(_ context.Context, call ModelsCall) (*protocol.ModelList, error) {
			switch call.Account.ID {
			case "none":
				return nil, nil
			case "panic":
				panic("boom")
			}
			return &protocol.ModelList{OwnedBy: "test", Models: []protocol.Model{{ID: call.Account.ID + "-model", ContextLength: 8}}}, nil
		}}
	socket, _, _ := startServe(t, ext)

	conn := dial(t, socket)
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "d", Op: protocol.OpDescribe}); err != nil {
		t.Fatal(err)
	}
	var described protocol.Reply
	if err := protocol.ReadFrame(conn, &described); err != nil || described.Info == nil {
		t.Fatalf("describe: %+v, %v", described, err)
	}
	conn.Close()
	if !slices.Contains(described.Info.Operations, protocol.OpModels) || described.Info.ProtocolMinor < 3 {
		t.Fatalf("describe: %+v; want models with minor 3 or more", described.Info)
	}

	call := func(id string) protocol.Reply {
		t.Helper()
		conn := dial(t, socket)
		defer conn.Close()
		if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "m", Op: protocol.OpModels, Account: &protocol.Account{ID: id}}); err != nil {
			t.Fatal(err)
		}
		var r protocol.Reply
		if err := protocol.ReadFrame(conn, &r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := call("a"); r.Type != protocol.TypeModelsResult || r.Models == nil || r.Models.OwnedBy != "test" ||
		len(r.Models.Models) != 1 || r.Models.Models[0].ID != "a-model" || r.Models.Models[0].ContextLength != 8 {
		t.Errorf("models of a: %+v %+v", r.Event, r.Models)
	}
	if r := call("none"); r.Type != protocol.TypeModelsResult || r.Models == nil || r.Models.Models == nil || len(r.Models.Models) != 0 {
		t.Errorf("models of none: %+v %+v; want an empty list", r.Event, r.Models)
	}
	if r := call("panic"); r.Type != llm.EventError || r.Error == nil || r.Error.Code != llm.CodeInternal {
		t.Errorf("models of panic: %+v; want an internal error", r.Event)
	}
}

func TestCheck(t *testing.T) {
	gen := func(context.Context, Call, *Stream) error { return nil }
	ext := Extension{ID: "test/check", Version: "0.0.0", Generate: gen,
		Check: func(_ context.Context, call CheckCall) (*protocol.CheckResult, error) {
			switch call.Account.ID {
			case "none":
				return nil, nil
			case "bad":
				return nil, &llm.Error{Code: llm.CodeAuth, Message: "key refused", Scope: llm.ScopeCredential}
			case "panic":
				panic("boom")
			}
			return &protocol.CheckResult{Detail: "checked " + call.Account.ID}, nil
		}}
	describe := func(socket string) *protocol.Info {
		t.Helper()
		conn := dial(t, socket)
		defer conn.Close()
		if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "d", Op: protocol.OpDescribe}); err != nil {
			t.Fatal(err)
		}
		var described protocol.Reply
		if err := protocol.ReadFrame(conn, &described); err != nil || described.Info == nil {
			t.Fatalf("describe: %+v, %v", described, err)
		}
		return described.Info
	}
	call := func(socket, id string) protocol.Reply {
		t.Helper()
		conn := dial(t, socket)
		defer conn.Close()
		if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "c", Op: protocol.OpCheck, Account: &protocol.Account{ID: id}}); err != nil {
			t.Fatal(err)
		}
		var r protocol.Reply
		if err := protocol.ReadFrame(conn, &r); err != nil {
			t.Fatal(err)
		}
		return r
	}

	socket, _, _ := startServe(t, ext)
	if info := describe(socket); !slices.Contains(info.Operations, protocol.OpCheck) || info.ProtocolMinor < 4 {
		t.Fatalf("describe: %+v; want check with minor 4 or more", info)
	}
	if r := call(socket, "a"); r.Type != protocol.TypeCheckResult || r.Check == nil || r.Check.Detail != "checked a" {
		t.Errorf("check of a: %+v %+v", r.Event, r.Check)
	}
	if r := call(socket, "none"); r.Type != protocol.TypeCheckResult || r.Check == nil {
		t.Errorf("check of none: %+v %+v; want an empty result", r.Event, r.Check)
	}
	if r := call(socket, "bad"); r.Type != llm.EventError || r.Error == nil || r.Error.Code != llm.CodeAuth || r.Error.Message != "key refused" {
		t.Errorf("check of bad: %+v; want the handler's auth error", r.Event)
	}
	if r := call(socket, "panic"); r.Type != llm.EventError || r.Error == nil || r.Error.Code != llm.CodeInternal {
		t.Errorf("check of panic: %+v; want an internal error", r.Event)
	}

	plain, _, _ := startServe(t, Extension{ID: "test/plain", Version: "0.0.0", Generate: gen})
	if info := describe(plain); slices.Contains(info.Operations, protocol.OpCheck) {
		t.Errorf("describe without a handler lists check: %v", info.Operations)
	}
	if r := call(plain, "a"); r.Type != llm.EventError || r.Error == nil || r.Error.Code != llm.CodeUnsupported {
		t.Errorf("check without a handler: %+v; want unsupported", r.Event)
	}
}

func TestLoginFile(t *testing.T) {
	gen := func(context.Context, Call, *Stream) error { return nil }
	var seen LoginFileCall
	ext := Extension{ID: "test/loginfile", Version: "0.0.0", Generate: gen,
		LoginFile: func(_ context.Context, call LoginFileCall) (*protocol.FileAccount, error) {
			seen = call
			switch call.Method {
			case "none":
				return nil, nil
			case "refused":
				return nil, &llm.Error{Code: llm.CodeInvalidRequest, Status: 409, ProviderCode: "conflict", Message: "exists", Scope: llm.ScopeRequest}
			case "panic":
				panic("boom")
			}
			return &protocol.FileAccount{ID: "acct-" + call.Input["file"], Label: "from file", Reply: map[string]string{"opt": call.Input["opt"]}, AuthCode: "bad_file"}, nil
		}}
	describe := func(socket string) *protocol.Info {
		t.Helper()
		conn := dial(t, socket)
		defer conn.Close()
		if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "d", Op: protocol.OpDescribe}); err != nil {
			t.Fatal(err)
		}
		var described protocol.Reply
		if err := protocol.ReadFrame(conn, &described); err != nil || described.Info == nil {
			t.Fatalf("describe: %+v, %v", described, err)
		}
		return described.Info
	}
	call := func(socket, method string, account *protocol.Account) protocol.Reply {
		t.Helper()
		conn := dial(t, socket)
		defer conn.Close()
		login := &protocol.Login{Method: method, Input: map[string]string{"file": "content", "opt": "us-east1"}}
		if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "lf-1", Op: protocol.OpLoginFile, Account: account, Login: login}); err != nil {
			t.Fatal(err)
		}
		var r protocol.Reply
		if err := protocol.ReadFrame(conn, &r); err != nil {
			t.Fatal(err)
		}
		return r
	}

	socket, _, _ := startServe(t, ext)
	if info := describe(socket); !slices.Contains(info.Operations, protocol.OpLoginFile) || info.ProtocolMinor < protocol.DeclaresMinor {
		t.Fatalf("describe: %+v; want login_file with minor %d or more", info, protocol.DeclaresMinor)
	}
	held := &protocol.Account{ID: "acct-content", Settings: json.RawMessage(`{"k":1}`), Credential: &protocol.Credential{Kind: "service_account"}}
	r := call(socket, "service_account", held)
	if r.Type != protocol.TypeLoginFileResult || r.File == nil || r.File.ID != "acct-content" || r.File.Label != "from file" ||
		r.File.Reply["opt"] != "us-east1" || r.File.AuthCode != "bad_file" {
		t.Errorf("login_file: %+v %+v", r.Event, r.File)
	}
	if seen.ID != "lf-1" || seen.Method != "service_account" || seen.Input["file"] != "content" || seen.Input["opt"] != "us-east1" ||
		seen.Account == nil || seen.Account.ID != "acct-content" || string(seen.Account.Settings) != `{"k":1}` || seen.Account.Credential == nil || seen.Account.Credential.Kind != "service_account" {
		t.Errorf("the handler saw %+v account %+v", seen, seen.Account)
	}
	call(socket, "service_account", nil)
	if seen.Account != nil {
		t.Errorf("a call without an account reached the handler with %+v", seen.Account)
	}
	if r := call(socket, "none", nil); r.Type != llm.EventError || r.Error == nil || r.Error.Code != llm.CodeInternal {
		t.Errorf("login_file of a nil result: %+v %+v; want an internal error", r.Event, r.File)
	}
	if r := call(socket, "refused", nil); r.Type != llm.EventError || r.Error == nil || r.Error.Code != llm.CodeInvalidRequest ||
		r.Error.Status != 409 || r.Error.ProviderCode != "conflict" || r.Error.Message != "exists" {
		t.Errorf("login_file of refused: %+v; want the handler's error", r.Event)
	}
	if r := call(socket, "panic", nil); r.Type != llm.EventError || r.Error == nil || r.Error.Code != llm.CodeInternal || !strings.Contains(r.Error.Message, "panicked") {
		t.Errorf("login_file of panic: %+v; want an internal error saying the extension panicked", r.Event)
	}

	plain, _, _ := startServe(t, Extension{ID: "test/plain", Version: "0.0.0", Generate: gen})
	if info := describe(plain); slices.Contains(info.Operations, protocol.OpLoginFile) {
		t.Errorf("describe without a handler lists login_file: %v", info.Operations)
	}
	if r := call(plain, "service_account", nil); r.Type != llm.EventError || r.Error == nil || r.Error.Code != llm.CodeUnsupported {
		t.Errorf("login_file without a handler: %+v; want unsupported", r.Event)
	}
}

func TestDescribeReportsDeclarations(t *testing.T) {
	ext := Extension{ID: "test/declares", Version: "0.0.0", Generate: func(context.Context, Call, *Stream) error { return nil },
		Catalogue:       &protocol.Catalogue{Providers: []string{"p"}},
		PayloadChannel:  "chan",
		ModelLists:      []string{"codex.models"},
		KeepsLiteOutput: true,
		Credential:      &protocol.CredentialShape{Public: []string{"base_url"}, KeyPrefixes: []string{"sk-x-"}},
		LoginMethods:    []protocol.LoginMethod{{Method: "m", Kind: "key", File: &protocol.LoginFile{Import: "i", Input: "f"}}}}
	socket, _, _ := startServe(t, ext)
	conn := dial(t, socket)
	defer conn.Close()
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "d", Op: protocol.OpDescribe}); err != nil {
		t.Fatal(err)
	}
	var r protocol.Reply
	if err := protocol.ReadFrame(conn, &r); err != nil || r.Info == nil {
		t.Fatalf("describe: %+v, %v", r, err)
	}
	info := r.Info
	if info.Catalogue == nil || !slices.Equal(info.Catalogue.Providers, []string{"p"}) || info.PayloadChannel != "chan" ||
		!slices.Equal(info.ModelLists, []string{"codex.models"}) || !info.KeepsLiteOutput ||
		len(info.LoginMethods) != 1 || info.LoginMethods[0].File == nil || info.LoginMethods[0].File.Import != "i" {
		t.Errorf("describe: %+v", info)
	}
	if info.ProtocolMinor < protocol.CredentialShapeMinor || info.Credential == nil ||
		!slices.Equal(info.Credential.Public, []string{"base_url"}) || !slices.Equal(info.Credential.KeyPrefixes, []string{"sk-x-"}) {
		t.Errorf("describe: minor %d, credential %+v", info.ProtocolMinor, info.Credential)
	}
}
