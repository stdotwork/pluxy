//go:build unix

package host

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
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
			case protocol.OpGenerate:
				fmt.Fprintln(os.Stderr, "generate logged")
				_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r"}}})
				_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}}})
			default:
				fmt.Fprintf(os.Stderr, "%s started\n", call.Op)
				_ = os.WriteFile(call.Op+"-started", nil, 0o644)
				var b [1]byte
				_, _ = conn.Read(b[:])
				_ = os.WriteFile(call.Op+"-closed", nil, 0o644)
			}
		}()
	}
}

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
		{protocol.OpRefresh, func() *llm.Error { _, e := ext.Refresh(ctx, account); return e }},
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
			waitForFile(t, filepath.Join(dir, tc.op+"-closed"), 2*time.Second)
			log.waitFor(t, fmt.Sprintf("extension_timeout: the extension did not finish a %s call on account \"a\" within %s; the call is ended", tc.op, limit))
		})
	}
}

func TestLogLineGetsThroughWhileARefreshHangs(t *testing.T) {
	log := &syncBuffer{}
	ext, dir := startControlHang(t, Options{Log: log, controlLimit: 500 * time.Millisecond})
	account := protocol.Account{ID: "a", Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, RefreshToken: "refresh-token-0123456789"}}
	go func() { _, _ = ext.Refresh(context.Background(), account) }()
	waitForFile(t, filepath.Join(dir, "refresh-started"), 2*time.Second)
	s := ext.Generate(context.Background(), protocol.Account{ID: "b"}, llm.Request{Model: "m"})
	for !s.Next().Terminal() {
	}
	for deadline := time.Now().Add(3 * time.Second); !strings.Contains(log.String(), "[hosttest/control-hang] generate logged\n"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("another call's log line was still held 3s after it was written, while a refresh hangs; log:\n%s", log.String())
		}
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
	first()
	if got, want := log.String(), "[x] during first [redacted]\n"; got != want {
		t.Fatalf("after the first call ends, log = %q, want %q", got, want)
	}
	third := o.hold()
	h.add("b", apiKey("sk-second-1234"))
	second()
	o.line("[x] ", "during third")
	if got, want := log.String(), "[x] during first [redacted]\n[x] during both [redacted]\n"; got != want {
		t.Fatalf("after the second call ends, log = %q, want %q", got, want)
	}
	third()
	if got, want := log.String(), "[x] during first [redacted]\n[x] during both [redacted]\n[x] during third\n"; got != want {
		t.Fatalf("after every call ends, log = %q, want %q", got, want)
	}
}
