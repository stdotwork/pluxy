package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/claude/claudetest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk/sdktest"
)

type loginResult struct {
	grant *protocol.Grant
	err   error
}

func listeningSettings(t *testing.T, srv *claudetest.Server, listen bool) settings {
	t.Helper()
	var s map[string]any
	if err := json.Unmarshal(srv.Settings(""), &s); err != nil {
		t.Fatal(err)
	}
	if listen {
		delete(s, "callback_listen")
	}
	raw, _ := json.Marshal(s)
	set, err := readSettings(raw)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func portInput(port int) map[string]string {
	return map[string]string{"callback_port": strconv.Itoa(port)}
}

func startSubscriptionLogin(t *testing.T, set settings, input map[string]string) (*sdktest.LoginSession, protocol.Prompt, <-chan loginResult, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	s := sdktest.NewLoginSession()
	done := make(chan loginResult, 1)
	go func() {
		g, err := subscriptionLogin(ctx, set, s, input)
		done <- loginResult{g, err}
	}()
	return s, s.NextPrompt(t), done, cancel
}

func ended(t *testing.T, done <-chan loginResult) loginResult {
	t.Helper()
	select {
	case r := <-done:
		return r
	case <-time.After(15 * time.Second):
		t.Fatal("the login did not end")
		return loginResult{}
	}
}

func wantSignedIn(t *testing.T, done <-chan loginResult) {
	t.Helper()
	r := ended(t, done)
	if r.err != nil {
		t.Fatalf("the login failed: %v", r.err)
	}
	if c := r.grant.Credential; c.Kind != protocol.CredentialOAuth || c.AccessToken == "" || c.RefreshToken == "" {
		t.Errorf("credential = %+v, want the subscription's tokens", c)
	}
	if r.grant.Label != claudetest.Email || r.grant.Identity["account_id"] != claudetest.AccountUUID {
		t.Errorf("grant names %q %v, want the account that signed in", r.grant.Label, r.grant.Identity)
	}
}

func redirectURIOf(t *testing.T, authURL string) string {
	t.Helper()
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query().Get("redirect_uri")
}

func browse(t *testing.T, port int, redirect string, change func(*url.URL)) (int, string) {
	t.Helper()
	u, err := url.Parse(redirect)
	if err != nil || u.Host != "localhost:"+strconv.Itoa(port) || u.Path != "/callback" {
		t.Fatalf("redirect %q, want Claude's loopback redirect URI on port %d", redirect, port)
	}
	u.Host = "127.0.0.1:" + strconv.Itoa(port)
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

func portFreeOn(host string, port int) bool {
	l, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return false
	}
	l.Close()
	return true
}

func TestSubscriptionLoginCatchesRedirect(t *testing.T) {
	port := sdktest.FreePort(t)
	srv := claudetest.New(t)
	_, prompt, done, _ := startSubscriptionLogin(t, listeningSettings(t, srv, true), portInput(port))
	if prompt.ExpiresIn != 900 || prompt.Message != "Open the URL and sign in to Claude. If the page you end on does not load, paste its address here." ||
		len(prompt.Inputs) != 1 || prompt.Inputs[0].Name != "redirect_url" || !prompt.Inputs[0].Optional {
		t.Errorf("prompt = %+v, want one that waits 15 minutes and still takes a pasted address", prompt)
	}
	if got, want := redirectURIOf(t, prompt.URL), "http://localhost:"+strconv.Itoa(port)+"/callback"; got != want {
		t.Errorf("redirect_uri %q, want %q", got, want)
	}
	redirect := claudetest.SignIn(t, prompt.URL)

	status, page := browse(t, port, redirect, func(u *url.URL) {
		q := u.Query()
		q.Set("state", "of-another-sign-in")
		u.RawQuery = q.Encode()
	})
	if status != http.StatusBadRequest || page != "This sign-in result is not for the sign-in pluxy is waiting for.\n" {
		t.Errorf("another sign-in's redirect got %d %q", status, page)
	}
	if status, _ := browse(t, port, redirect, func(u *url.URL) { u.Path = "/other" }); status != http.StatusNotFound {
		t.Errorf("another path got %d, want 404", status)
	}

	status, page = browse(t, port, redirect, nil)
	if status != http.StatusOK || page != "Signed in. You can close this window and go back to pluxy.\n" {
		t.Errorf("the redirect got %d %q", status, page)
	}
	wantSignedIn(t, done)
	if !sdktest.PortFree(port) {
		t.Error("the listener still holds the port after the login ended")
	}
}

func TestSubscriptionLoginRefusedAtCallback(t *testing.T) {
	port := sdktest.FreePort(t)
	srv := claudetest.New(t)
	srv.DenySignIn = true
	_, prompt, done, _ := startSubscriptionLogin(t, listeningSettings(t, srv, true), portInput(port))

	_, page := browse(t, port, claudetest.SignIn(t, prompt.URL), nil)
	if page != "Sign-in was refused. You can close this window and go back to pluxy.\n" {
		t.Errorf("page = %q", page)
	}
	r := ended(t, done)
	sdktest.WantError(t, r.err, llm.CodeAuth, false)
	if r.err == nil || !strings.Contains(r.err.Error(), "access_denied") {
		t.Fatalf("err %v, want the refusal", r.err)
	}
	if !sdktest.PortFree(port) {
		t.Error("the listener still holds the port after the refusal")
	}
}

func TestSubscriptionLoginTakesPasteWhileListening(t *testing.T) {
	port := sdktest.FreePort(t)
	srv := claudetest.New(t)
	s, prompt, done, _ := startSubscriptionLogin(t, listeningSettings(t, srv, true), portInput(port))
	if sdktest.PortFree(port) {
		t.Fatal("nothing listens for the redirect")
	}

	for _, c := range []struct{ wrong, problem string }{
		{"not-the-result", "That has no sign-in code: paste the whole address from the address bar. "},
		{"code-without-state#of-another-sign-in", "That address is from another sign-in. "},
	} {
		s.Send(t, map[string]string{"redirect_url": c.wrong})
		again := s.NextPrompt(t)
		if again.URL != prompt.URL || again.Message != c.problem+prompt.Message || len(again.Inputs) != 1 || again.ExpiresIn <= 0 {
			t.Errorf("after pasting %q, prompt = %+v, want it to ask again for the same sign-in", c.wrong, again)
		}
	}

	s.Send(t, map[string]string{"redirect_url": claudetest.SignIn(t, prompt.URL)})
	wantSignedIn(t, done)
	if !sdktest.PortFree(port) {
		t.Error("the listener still holds the port after a pasted sign-in")
	}
}

func TestSubscriptionLoginWithChosenPortInUse(t *testing.T) {
	port := sdktest.HoldPort(t)
	srv := claudetest.New(t)
	s, prompt, done, _ := startSubscriptionLogin(t, listeningSettings(t, srv, true), portInput(port))
	if !strings.Contains(prompt.Message, "could not use port "+strconv.Itoa(port)+" on its computer") || prompt.Inputs[0].Optional {
		t.Errorf("prompt = %+v, want it to say the port could not be used and to require a paste", prompt)
	}
	if got, want := redirectURIOf(t, prompt.URL), "http://localhost:"+strconv.Itoa(port)+"/callback"; got != want {
		t.Errorf("redirect_uri %q, want the chosen port's %q", got, want)
	}

	redirect, err := url.Parse(claudetest.SignIn(t, prompt.URL))
	if err != nil {
		t.Fatal(err)
	}
	q := redirect.Query()
	s.Send(t, map[string]string{"redirect_url": q.Get("code") + "#" + q.Get("state")})
	wantSignedIn(t, done)
}

func TestSubscriptionLoginListensUnlessTurnedOff(t *testing.T) {
	port := sdktest.FreePort(t)
	srv := claudetest.New(t)

	_, _, done, cancel := startSubscriptionLogin(t, listeningSettings(t, srv, true), portInput(port))
	if sdktest.PortFree(port) {
		t.Error("by default nothing listens for the redirect")
	}
	if runtime.GOOS == "linux" && !portFreeOn("127.0.0.2", port) {
		t.Error("the listener takes more than 127.0.0.1")
	}
	cancel()
	ended(t, done)
	sdktest.WaitPortFree(t, port, "after the login was cancelled")

	_, prompt, _, _ := startSubscriptionLogin(t, listeningSettings(t, srv, false), portInput(port))
	if !sdktest.PortFree(port) || prompt.Inputs[0].Optional {
		t.Error("callback_listen false still listens, or does not require the address")
	}
}

func TestSubscriptionLoginRefusesBadCallbackPorts(t *testing.T) {
	for _, port := range []string{"0", "65536", "port"} {
		_, err := subscriptionLogin(context.Background(), settings{}, sdktest.NewLoginSession(), map[string]string{"callback_port": port})
		sdktest.WantError(t, err, llm.CodeInvalidRequest, false)
	}
	if m := loginMethods[0]; m.Method != "subscription" || len(m.Inputs) != 1 || m.Inputs[0].Name != "callback_port" || !m.Inputs[0].Optional {
		t.Errorf("the subscription method declares %+v, want the optional callback_port", m.Inputs)
	}
}

func TestSubscriptionLoginMovesOffABusyDefaultPort(t *testing.T) {
	srv := claudetest.New(t)
	busy := sdktest.HoldPort(t)
	old := defaultCallbackPort
	defaultCallbackPort = busy
	t.Cleanup(func() { defaultCallbackPort = old })
	_, prompt, done, _ := startSubscriptionLogin(t, listeningSettings(t, srv, true), nil)
	u, err := url.Parse(redirectURIOf(t, prompt.URL))
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(u.Port())
	if u.Hostname() != "localhost" || port == busy || port == 0 || !prompt.Inputs[0].Optional {
		t.Fatalf("redirect_uri %s with the default port %d busy, want another port that pluxy listens on", u, busy)
	}
	if status, _ := browse(t, port, claudetest.SignIn(t, prompt.URL), nil); status != http.StatusOK {
		t.Errorf("the callback answered %d", status)
	}
	wantSignedIn(t, done)
}
