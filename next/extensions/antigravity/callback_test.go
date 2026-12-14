package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/antigravity/agtest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk/sdktest"
)

type loginResult struct {
	grant *protocol.Grant
	err   error
}

func startBrowserLogin(t *testing.T, srv *agtest.Server, input map[string]string) (*sdktest.LoginSession, <-chan loginResult, context.CancelFunc) {
	t.Helper()
	var raw map[string]any
	_ = json.Unmarshal(srv.Settings(), &raw)
	delete(raw, "callback_listen")
	b, _ := json.Marshal(raw)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	set, err := readSettings(b)
	if err != nil {
		t.Fatal(err)
	}
	s := sdktest.NewLoginSession()
	done := make(chan loginResult, 1)
	go func() {
		g, err := browserLogin(ctx, set, s, input)
		done <- loginResult{g, err}
	}()
	return s, done, cancel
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

func signInAt(t *testing.T, authURL string) string {
	t.Helper()
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Get(authURL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("the sign-in page answered %d", resp.StatusCode)
	}
	return resp.Header.Get("Location")
}

func redirectPort(t *testing.T, authURL string) int {
	t.Helper()
	u, _ := url.Parse(authURL)
	r, err := url.Parse(u.Query().Get("redirect_uri"))
	if err != nil || r.Hostname() != "localhost" || r.Path != "/oauth-callback" {
		t.Fatalf("redirect_uri %q, want Antigravity's loopback redirect", u.Query().Get("redirect_uri"))
	}
	p, _ := strconv.Atoi(r.Port())
	return p
}

func browseBack(t *testing.T, location string) (int, string) {
	t.Helper()
	u, err := url.Parse(location)
	if err != nil {
		t.Fatal(err)
	}
	u.Host = "127.0.0.1:" + u.Port()
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Get(u.String())
	if err != nil {
		t.Fatalf("the browser could not reach the callback: %v", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestBrowserLoginMovesOffABusyDefaultPort(t *testing.T) {
	srv := agtest.New(t)
	busy := sdktest.HoldPort(t)
	old := defaultCallbackPort
	defaultCallbackPort = busy
	t.Cleanup(func() { defaultCallbackPort = old })
	s, done, _ := startBrowserLogin(t, srv, nil)
	p := s.NextPrompt(t)
	port := redirectPort(t, p.URL)
	if port == busy || port == 0 || p.ExpiresIn != 900 || !p.Inputs[0].Optional ||
		p.Message != "Open the link and sign in with the Google account you use in Antigravity. If the page you end on does not load, paste its address here." {
		t.Fatalf("redirect port %d with %d busy, prompt %+v", port, busy, p)
	}
	if status, page := browseBack(t, signInAt(t, p.URL)); status != http.StatusOK || !strings.HasPrefix(page, "Sign-in received.") {
		t.Errorf("the callback answered %d %q", status, page)
	}
	if r := ended(t, done); r.err != nil || r.grant.Credential.AccessToken == "" {
		t.Fatalf("grant %+v, err %v", r.grant, r.err)
	}
	if !sdktest.PortFree(port) {
		t.Error("the listener still holds the port after the login")
	}
}

func TestBrowserLoginRefusedAtCallback(t *testing.T) {
	srv := agtest.New(t)
	srv.DenyBrowser = true
	s, done, _ := startBrowserLogin(t, srv, map[string]string{"callback_port": strconv.Itoa(sdktest.FreePort(t))})
	if _, page := browseBack(t, signInAt(t, s.NextPrompt(t).URL)); !strings.HasPrefix(page, "Sign-in was refused.") {
		t.Errorf("page %q", page)
	}
	r := ended(t, done)
	sdktest.WantError(t, r.err, llm.CodeAuth, false)
	if r.err != nil && !strings.Contains(r.err.Error(), "access_denied") {
		t.Errorf("err %v, want the provider's error", r.err)
	}
}

func TestBrowserLoginOnAChosenBusyPort(t *testing.T) {
	srv := agtest.New(t)
	busy := sdktest.HoldPort(t)
	s, done, _ := startBrowserLogin(t, srv, map[string]string{"callback_port": strconv.Itoa(busy)})
	p := s.NextPrompt(t)
	if redirectPort(t, p.URL) != busy || !strings.Contains(p.Message, "could not use port "+strconv.Itoa(busy)) || p.Inputs[0].Optional {
		t.Errorf("prompt %+v, want the chosen port in the redirect, named in the message, and the address required", p)
	}
	back := signInAt(t, p.URL)
	s.Send(t, map[string]string{"redirect_url": strings.Split(back, "?")[0]})
	if again := s.NextPrompt(t); !strings.HasPrefix(again.Message, "That has no sign-in code") || again.ExpiresIn <= 0 {
		t.Errorf("after an address without a code: %+v", again)
	}
	s.Send(t, map[string]string{"redirect_url": back})
	if r := ended(t, done); r.err != nil || r.grant.Credential.AccessToken == "" {
		t.Fatalf("grant %+v, err %v", r.grant, r.err)
	}
}

func TestBrowserLoginRefusesBadCallbackPorts(t *testing.T) {
	for _, port := range []string{"0", "65536", "port"} {
		_, err := browserLogin(context.Background(), settings{}, sdktest.NewLoginSession(), map[string]string{"callback_port": port})
		sdktest.WantError(t, err, llm.CodeInvalidRequest, false)
	}
}

func TestBrowserLoginReleasesThePortWhenCancelled(t *testing.T) {
	srv := agtest.New(t)
	port := sdktest.FreePort(t)
	s, done, cancel := startBrowserLogin(t, srv, map[string]string{"callback_port": strconv.Itoa(port)})
	s.NextPrompt(t)
	if sdktest.PortFree(port) {
		t.Fatal("nothing listens for the redirect")
	}
	cancel()
	ended(t, done)
	sdktest.WaitPortFree(t, port, "after the login was cancelled")
}
