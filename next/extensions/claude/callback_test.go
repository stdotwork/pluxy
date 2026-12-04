package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/claude/claudetest"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	return port
}

func listeningSettings(t *testing.T, srv *claudetest.Server, port string) json.RawMessage {
	t.Helper()
	var s map[string]any
	if err := json.Unmarshal(srv.Settings(""), &s); err != nil {
		t.Fatal(err)
	}
	delete(s, "callback_listen")
	s["callback_port"] = port
	raw, _ := json.Marshal(s)
	return raw
}

func portFree(address string) bool {
	l, err := net.Listen("tcp", address)
	if err != nil {
		return false
	}
	l.Close()
	return true
}

func startSubscriptionLogin(t *testing.T, ext *host.Extension, settings json.RawMessage) (*host.LoginCall, protocol.Prompt) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	l := ext.Login(ctx, protocol.Account{ID: "claude", Settings: settings}, protocol.Login{Method: "subscription"})
	t.Cleanup(l.Close)
	return l, nextPrompt(t, l)
}

func nextPrompt(t *testing.T, l *host.LoginCall) protocol.Prompt {
	t.Helper()
	r := l.Next()
	if r.Type != protocol.TypeLoginPrompt {
		t.Fatalf("login sent %q (%+v), want a prompt", r.Type, r.Error)
	}
	return *r.Prompt
}

func wantSignedIn(t *testing.T, l *host.LoginCall) {
	t.Helper()
	r := l.Next()
	if r.Type != protocol.TypeLoginDone {
		t.Fatalf("login sent %q (%+v), want it done", r.Type, r.Error)
	}
	if c := r.Grant.Credential; c.Kind != protocol.CredentialOAuth || c.AccessToken == "" || c.RefreshToken == "" {
		t.Errorf("credential = %+v, want the subscription's tokens", c)
	}
	if r.Grant.Label != claudetest.Email || r.Grant.Identity["account_id"] != claudetest.AccountUUID {
		t.Errorf("grant names %q %v, want the account that signed in", r.Grant.Label, r.Grant.Identity)
	}
}

func browse(t *testing.T, port, redirect string, change func(*url.URL)) (int, string) {
	t.Helper()
	u, err := url.Parse(redirect)
	if err != nil || u.Host != "localhost:"+port || u.Path != "/callback" {
		t.Fatalf("redirect %q, want Claude's loopback redirect URI", redirect)
	}
	u.Host = "127.0.0.1:" + port
	if change != nil {
		change(u)
	}
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Get(u.String())
	if err != nil {
		t.Fatalf("the browser could not reach the callback: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading the callback page: %v", err)
	}
	return resp.StatusCode, string(body)
}

func TestSubscriptionLoginCatchesRedirect(t *testing.T) {
	port := freePort(t)
	loopbackCallback := "127.0.0.1:" + port
	srv := claudetest.New(t)
	l, prompt := startSubscriptionLogin(t, startExtension(t), listeningSettings(t, srv, port))
	if prompt.ExpiresIn != 900 || !strings.Contains(prompt.Message, "does not load") || len(prompt.Inputs) != 1 || prompt.Inputs[0].Name != "redirect_url" {
		t.Errorf("prompt = %+v, want one that waits 15 minutes and still takes a pasted address", prompt)
	}
	redirect := claudetest.SignIn(t, prompt.URL)

	status, page := browse(t, port, redirect, func(u *url.URL) {
		q := u.Query()
		q.Set("state", "of-another-sign-in")
		u.RawQuery = q.Encode()
	})
	if status != http.StatusBadRequest || !strings.Contains(page, "not for the login pluxy is waiting for") {
		t.Errorf("another sign-in's redirect got %d %q", status, page)
	}
	if status, _ := browse(t, port, redirect, func(u *url.URL) { u.Path = "/other" }); status != http.StatusNotFound {
		t.Errorf("another path got %d, want 404", status)
	}

	status, page = browse(t, port, redirect, nil)
	if status != http.StatusOK || page != "Signed in. You can close this window and go back to pluxy.\n" {
		t.Errorf("the redirect got %d %q", status, page)
	}
	wantSignedIn(t, l)
	if !portFree(loopbackCallback) {
		t.Error("the listener still holds the port after the login ended")
	}
}

func TestSubscriptionLoginRefusedAtCallback(t *testing.T) {
	port := freePort(t)
	loopbackCallback := "127.0.0.1:" + port
	srv := claudetest.New(t)
	srv.DenySignIn = true
	l, prompt := startSubscriptionLogin(t, startExtension(t), listeningSettings(t, srv, port))

	_, page := browse(t, port, claudetest.SignIn(t, prompt.URL), nil)
	if page != "Sign-in was refused. You can close this window and go back to pluxy.\n" {
		t.Errorf("page = %q", page)
	}
	r := l.Next()
	if r.Type != llm.EventError || r.Error.Code != llm.CodeAuth || !strings.Contains(r.Error.Message, "access_denied") {
		t.Fatalf("login sent %q (%+v), want the refusal", r.Type, r.Error)
	}
	if !portFree(loopbackCallback) {
		t.Error("the listener still holds the port after the refusal")
	}
}

func TestSubscriptionLoginTakesPasteWhileListening(t *testing.T) {
	port := freePort(t)
	loopbackCallback := "127.0.0.1:" + port
	srv := claudetest.New(t)
	l, prompt := startSubscriptionLogin(t, startExtension(t), listeningSettings(t, srv, port))
	if portFree(loopbackCallback) {
		t.Fatal("nothing listens for the redirect")
	}

	for _, wrong := range []string{"not-the-result", "code-without-state#of-another-sign-in"} {
		if err := l.Send(map[string]string{"redirect_url": wrong}); err != nil {
			t.Fatal(err)
		}
		again := nextPrompt(t, l)
		if again.URL != prompt.URL || !strings.Contains(again.Message, "not the result of this sign-in") || len(again.Inputs) != 1 {
			t.Errorf("after pasting %q, prompt = %+v, want it to ask again for the same sign-in", wrong, again)
		}
	}

	if err := l.Send(map[string]string{"redirect_url": claudetest.SignIn(t, prompt.URL)}); err != nil {
		t.Fatal(err)
	}
	wantSignedIn(t, l)
	if !portFree(loopbackCallback) {
		t.Error("the listener still holds the port after a pasted sign-in")
	}
}

func TestSubscriptionLoginWithCallbackPortInUse(t *testing.T) {
	port := freePort(t)
	loopbackCallback := "127.0.0.1:" + port
	other, err := net.Listen("tcp", loopbackCallback)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { other.Close() })
	srv := claudetest.New(t)
	l, prompt := startSubscriptionLogin(t, startExtension(t), listeningSettings(t, srv, port))
	if !strings.Contains(prompt.Message, "could not listen on "+loopbackCallback) || !strings.Contains(prompt.Message, "paste") {
		t.Errorf("message = %q, want it to say the port could not be used and to ask for a paste", prompt.Message)
	}

	redirect, err := url.Parse(claudetest.SignIn(t, prompt.URL))
	if err != nil {
		t.Fatal(err)
	}
	q := redirect.Query()
	if err := l.Send(map[string]string{"redirect_url": q.Get("code") + "#" + q.Get("state")}); err != nil {
		t.Fatal(err)
	}
	wantSignedIn(t, l)
}

func TestSubscriptionLoginListensUnlessTurnedOff(t *testing.T) {
	port := freePort(t)
	loopbackCallback := "127.0.0.1:" + port
	srv := claudetest.New(t)
	ext := startExtension(t)

	l, _ := startSubscriptionLogin(t, ext, listeningSettings(t, srv, port))
	if portFree(loopbackCallback) {
		t.Error("by default nothing listens for the redirect")
	}
	if runtime.GOOS == "linux" && !portFree("127.0.0.2:"+port) {
		t.Error("the listener takes more than 127.0.0.1")
	}
	l.Close()
	for deadline := time.Now().Add(5 * time.Second); !portFree(loopbackCallback); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the listener still holds the port after the login was cancelled")
		}
	}

	startSubscriptionLogin(t, ext, srv.Settings(""))
	if !portFree(loopbackCallback) {
		t.Error("callback_listen false still listens")
	}
}
