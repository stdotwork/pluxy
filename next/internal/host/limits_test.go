//go:build unix

package host

import (
	"bytes"
	"context"
	"fmt"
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

func controlHang() {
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
			os.Exit(0)
		}
		go func() {
			defer conn.Close()
			var call protocol.Call
			if protocol.ReadFrame(conn, &call) != nil {
				return
			}
			switch call.Op {
			case protocol.OpDescribe:
				_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: protocol.TypeDescribeResult},
					Info: &protocol.Info{ID: os.Getenv(protocol.EnvExtensionID), Version: "0.0.0", Protocol: protocol.Version, ProtocolMinor: protocol.Minor,
						Operations: []string{protocol.OpGenerate, protocol.OpLogin, protocol.OpRefresh, protocol.OpModels, protocol.OpCheck, protocol.OpQuota}}})
			default:
				name := call.Op + "-" + call.Account.ID
				switch call.Account.ID {
				case "leak":
					fmt.Fprintln(os.Stderr, "minted "+probeSecret)
				case "first":
					fmt.Fprintln(os.Stderr, "minted "+firstMinted)
				}
				fmt.Fprintf(os.Stderr, "%s started\n", name)
				_ = os.WriteFile(name+"-started", nil, 0o644)
				if call.Account.ID == "first" {
					for _, err := os.Stat(name + "-go"); err != nil; _, err = os.Stat(name + "-go") {
						time.Sleep(10 * time.Millisecond)
					}
					_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: protocol.TypeRefreshDone},
						Grant: &protocol.Grant{Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: firstMinted}}})
					return
				}
				var b [1]byte
				_, _ = conn.Read(b[:])
				_ = os.WriteFile(name+"-closed", nil, 0o644)
			}
		}()
	}
}

const (
	probeSecret = "sk-probe-secret-0123456789"
	firstMinted = "sk-first-minted-0123456789"
)

func startControlHang(t *testing.T, opts Options) (*Extension, string) {
	t.Helper()
	dir := fakePackage(t, "control-hang")
	ext, err := Start(filepath.Join(dir, ManifestFile), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	return ext, dir
}

func waitForFile(t *testing.T, path string, within time.Duration) {
	t.Helper()
	for deadline := time.Now().Add(within); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s did not appear within %s", filepath.Base(path), within)
		}
	}
}

func TestControlCallsEndAtTheirLimit(t *testing.T) {
	const limit = 200 * time.Millisecond
	log := &syncBuffer{}
	ext, dir := startControlHang(t, Options{Log: log, controlLimit: limit, loginLimit: limit})
	off := int64(0)
	account := protocol.Account{ID: "a", Timeouts: &protocol.Timeouts{HeaderMS: &off, IdleMS: &off, TotalMS: &off},
		Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, RefreshToken: "refresh-token-0123456789"}}
	ctx := context.Background()
	for _, tc := range []struct {
		op   string
		call func() *llm.Error
	}{
		{protocol.OpRefresh, func() *llm.Error { _, e := ext.Refresh(ctx, account, protocol.RefreshScheduled); return e }},
		{protocol.OpModels, func() *llm.Error { _, e := ext.Models(ctx, account); return e }},
		{protocol.OpCheck, func() *llm.Error { _, e := ext.Check(ctx, account); return e }},
		{protocol.OpQuota, func() *llm.Error { _, e := ext.Quota(ctx, account); return e }},
		{protocol.OpLogin, func() *llm.Error {
			l := ext.Login(ctx, account, protocol.Login{Method: protocol.LoginAPIKey})
			defer l.Close()
			return l.Next().Error
		}},
	} {
		t.Run(tc.op, func(t *testing.T) {
			done := make(chan *llm.Error, 1)
			go func() { done <- tc.call() }()
			select {
			case e := <-done:
				if e == nil || e.Code != llm.CodeExtensionTimeout {
					t.Fatalf("%s error = %+v, want code %s", tc.op, e, llm.CodeExtensionTimeout)
				}
				if want := fmt.Sprintf("extension hosttest/control-hang did not finish a %s call within %s", tc.op, limit); e.Message != want {
					t.Errorf("message = %q, want %q", e.Message, want)
				}
			case <-time.After(3 * time.Second):
				t.Fatalf("%s to an extension that never answers was still blocked after 3s, with a %s limit", tc.op, limit)
			}
			waitForFile(t, filepath.Join(dir, tc.op+"-a-closed"), 2*time.Second)
			log.waitFor(t, fmt.Sprintf("extension_timeout: the extension did not finish a %s call on account \"a\" within %s; the call is ended", tc.op, limit))
		})
	}
}

func waitHeld(t *testing.T, ext *Extension, text string) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		ext.out.mu.Lock()
		held := slices.ContainsFunc(ext.out.queue, func(l heldLine) bool { return l.text == text })
		ext.out.mu.Unlock()
		if held {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%q was not held within 2s", text)
		}
	}
}

func TestLogLineGetsThroughWhileARefreshHangs(t *testing.T) {
	log := &syncBuffer{}
	ext, dir := startControlHang(t, Options{Log: log})
	refresh := func(ctx context.Context, id string) chan *llm.Error {
		done := make(chan *llm.Error, 1)
		go func() {
			_, e := ext.Refresh(ctx, protocol.Account{ID: id, Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, RefreshToken: "refresh-token-0123456789"}}, protocol.RefreshScheduled)
			done <- e
		}()
		return done
	}
	first := refresh(context.Background(), "first")
	waitForFile(t, filepath.Join(dir, "refresh-first-started"), 2*time.Second)
	waitHeld(t, ext, "minted "+firstMinted)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hung := refresh(ctx, "hang")
	waitForFile(t, filepath.Join(dir, "refresh-hang-started"), 2*time.Second)
	if err := os.WriteFile(filepath.Join(dir, "refresh-first-go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if e := <-first; e != nil {
		t.Fatalf("first refresh: %+v", e)
	}
	log.waitFor(t, "[hosttest/control-hang] minted [redacted]\n")
	select {
	case e := <-hung:
		t.Fatalf("the hanging refresh returned %+v before it was ended", e)
	default:
	}
	cancel()
	if e := <-hung; e == nil || e.Code != llm.CodeCancelled {
		t.Fatalf("hanging refresh after cancel = %+v, want code %s", e, llm.CodeCancelled)
	}
}

func TestCredentialLoggedByACallThatTimesOutIsLeftOut(t *testing.T) {
	const limit = time.Second
	account := protocol.Account{ID: "leak", Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, RefreshToken: "refresh-token-0123456789"}}
	for _, tc := range []struct {
		op   string
		call func(ext *Extension) *llm.Error
	}{
		{protocol.OpRefresh, func(ext *Extension) *llm.Error {
			_, e := ext.Refresh(context.Background(), account, protocol.RefreshScheduled)
			return e
		}},
		{protocol.OpLogin, func(ext *Extension) *llm.Error {
			l := ext.Login(context.Background(), account, protocol.Login{Method: protocol.LoginAPIKey})
			defer l.Close()
			return l.Next().Error
		}},
	} {
		t.Run(tc.op, func(t *testing.T) {
			log := &syncBuffer{}
			ext, _ := startControlHang(t, Options{Log: log, controlLimit: limit, loginLimit: limit})
			if e := tc.call(ext); e == nil || e.Code != llm.CodeExtensionTimeout {
				t.Fatalf("%s error = %+v, want code %s", tc.op, e, llm.CodeExtensionTimeout)
			}
			out := log.String()
			if strings.Contains(out, probeSecret) {
				t.Fatalf("the credential the extension logged before the %s timed out is in the log:\n%s", tc.op, out)
			}
			if !strings.Contains(out, "[hosttest/control-hang] (2 lines of output left out)\n") {
				t.Fatalf("the log does not count the 2 lines left out:\n%s", out)
			}
		})
	}
}

func TestLoginEndsAtItsCallersDeadlineAsATimeout(t *testing.T) {
	const limit = 300 * time.Millisecond
	log := &syncBuffer{}
	ext, _ := startControlHang(t, Options{Log: log, loginLimit: limit})
	login := func(ctx context.Context, id string) *llm.Error {
		l := ext.Login(ctx, protocol.Account{ID: id}, protocol.Login{Method: protocol.LoginAPIKey})
		defer l.Close()
		return l.Next().Error
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	if e := login(ctx, "deadline"); e == nil || e.Code != llm.CodeExtensionTimeout {
		t.Fatalf("login past its caller's deadline = %+v, want code %s", e, llm.CodeExtensionTimeout)
	}
	log.waitFor(t, `extension_timeout: the extension did not finish a login call on account "deadline" within `)

	ctx, cancel = context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	if e := login(ctx, "cancel"); e == nil || e.Code != llm.CodeCancelled {
		t.Fatalf("cancelled login = %+v, want code %s", e, llm.CodeCancelled)
	}
	if out := log.String(); strings.Contains(out, `on account "cancel"`) {
		t.Errorf("a cancelled login logged a timeout:\n%s", out)
	}
}

func TestHeldLineWaitsOnlyForTheCallsRunningWhenItCame(t *testing.T) {
	var log bytes.Buffer
	h := &held{}
	o := &output{w: &log, held: h, prefix: "[x] "}
	first := o.hold()
	o.line("[x] ", "during first sk-first-1234")
	second := o.hold()
	o.line("[x] ", "during both sk-second-1234")
	h.add("a", apiKey("sk-first-1234"))
	first(true)
	if got, want := log.String(), "[x] during first [redacted]\n"; got != want {
		t.Fatalf("after the first call ends, log = %q, want %q", got, want)
	}
	third := o.hold()
	h.add("b", apiKey("sk-second-1234"))
	second(true)
	o.line("[x] ", "during third")
	if got, want := log.String(), "[x] during first [redacted]\n[x] during both [redacted]\n"; got != want {
		t.Fatalf("after the second call ends, log = %q, want %q", got, want)
	}
	third(true)
	if got, want := log.String(), "[x] during first [redacted]\n[x] during both [redacted]\n[x] during third\n"; got != want {
		t.Fatalf("after every call ends, log = %q, want %q", got, want)
	}
}

func TestLinesHeldForACallThatEndsWithoutACredentialAreLeftOut(t *testing.T) {
	const note = "[x] (a refresh or login ended without a credential; the output held while it ran is left out)\n"
	for _, tc := range []struct {
		name string
		run  func(o *output)
		want string
	}{
		{"the failed call started first", func(o *output) {
			failed := o.hold()
			o.line("[x] ", "minted sk-failed-1234")
			other := o.hold()
			o.line("[x] ", "both sk-failed-1234")
			failed(false)
			other(true)
		}, note + "[x] (2 lines of output left out)\n"},
		{"the failed call started second", func(o *output) {
			other := o.hold()
			o.line("[x] ", "other only")
			failed := o.hold()
			o.line("[x] ", "both sk-failed-1234")
			failed(false)
			other(true)
		}, note + "[x] other only\n[x] (1 lines of output left out)\n"},
		{"the other call ends first", func(o *output) {
			failed := o.hold()
			o.line("[x] ", "minted sk-failed-1234")
			other := o.hold()
			o.line("[x] ", "both sk-failed-1234")
			other(true)
			o.line("[x] ", "after other sk-failed-1234")
			failed(false)
			o.line("[x] ", "after both")
		}, note + "[x] (3 lines of output left out)\n[x] after both\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var log bytes.Buffer
			o := &output{w: &log, held: &held{}, prefix: "[x] "}
			tc.run(o)
			if got := log.String(); got != tc.want {
				t.Errorf("log = %q, want %q", got, tc.want)
			}
		})
	}
}
