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

	"github.com/stdotwork/pluxy/next/extensions/codex/codextest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
	"github.com/stdotwork/pluxy/next/sdk/sdktest"
)

func withCallbackPorts(t *testing.T, first, second int) {
	t.Helper()
	old := callbackPorts
	callbackPorts = []string{strconv.Itoa(first), strconv.Itoa(second)}
	t.Cleanup(func() { callbackPorts = old })
}

func listeningAccount(srv *codextest.Server) settings {
	raw, _ := json.Marshal(map[string]any{"base_url": srv.URL + "/backend-api/codex", "auth_base_url": srv.URL})
	set, _ := readSettings(raw)
	return set
}

type loginResult struct {
	grant *protocol.Grant
	err   error
}

func startLogin(t *testing.T, run func(context.Context, *sdktest.LoginSession) (*protocol.Grant, error)) (*sdktest.LoginSession, <-chan loginResult, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	s := sdktest.NewLoginSession()
	done := make(chan loginResult, 1)
	go func() {
		g, err := run(ctx, s)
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

func redirectOf(t *testing.T, authURL string) *url.URL {
	t.Helper()
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	r, err := url.Parse(u.Query().Get("redirect_uri"))
	if err != nil {
		t.Fatal(err)
	}
	return r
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

func TestBrowserLoginFallsToTheSecondPort(t *testing.T) {
	srv := codextest.New(t)
	busy, free := sdktest.HoldPort(t), sdktest.FreePort(t)
	withCallbackPorts(t, busy, free)
	set := listeningAccount(srv)
	s, done, _ := startLogin(t, func(ctx context.Context, s *sdktest.LoginSession) (*protocol.Grant, error) {
		return browserLogin(ctx, set, s, nil)
	})
	p := s.NextPrompt(t)
	if want := "http://localhost:" + strconv.Itoa(free) + "/auth/callback"; redirectOf(t, p.URL).String() != want {
		t.Errorf("redirect_uri %s, want %s", redirectOf(t, p.URL), want)
	}
	if p.ExpiresIn != 900 || !p.Inputs[0].Optional || p.Message != "Open the link and sign in to ChatGPT. If the page you end on does not load, paste its address here." {
		t.Errorf("prompt %+v", p)
	}
	back := signInAt(t, p.URL)
	if status, page := browseBack(t, back); status != http.StatusOK || !strings.HasPrefix(page, "Signed in.") {
		t.Errorf("the callback answered %d %q", status, page)
	}
	if r := ended(t, done); r.err != nil || r.grant.Label != codextest.Email {
		t.Fatalf("grant %+v, err %v", r.grant, r.err)
	}
	if !sdktest.PortFree(free) {
		t.Error("the listener still holds the port after the login")
	}
}

func TestBrowserLoginRefusedAtCallback(t *testing.T) {
	srv := codextest.New(t)
	srv.DenyBrowser = true
	port := sdktest.FreePort(t)
	withCallbackPorts(t, port, sdktest.FreePort(t))
	set := listeningAccount(srv)
	s, done, _ := startLogin(t, func(ctx context.Context, s *sdktest.LoginSession) (*protocol.Grant, error) {
		return browserLogin(ctx, set, s, nil)
	})
	if _, page := browseBack(t, signInAt(t, s.NextPrompt(t).URL)); !strings.HasPrefix(page, "Sign-in was refused.") {
		t.Errorf("page %q", page)
	}
	r := ended(t, done)
	sdktest.WantError(t, r.err, llm.CodeAuth, false)
	if r.err != nil && !strings.Contains(r.err.Error(), "access_denied") {
		t.Errorf("err %v, want the provider's error", r.err)
	}
}

func TestSIWCLoginOnAChosenBusyPort(t *testing.T) {
	srv := codextest.New(t)
	busy := sdktest.HoldPort(t)
	withCallbackPorts(t, sdktest.FreePort(t), busy)
	set := listeningAccount(srv)
	s, done, _ := startLogin(t, func(ctx context.Context, s *sdktest.LoginSession) (*protocol.Grant, error) {
		return siwcLogin(ctx, set, s, map[string]string{"callback_port": strconv.Itoa(busy)})
	})
	p := s.NextPrompt(t)
	if want := "http://127.0.0.1:" + strconv.Itoa(busy) + "/auth/callback"; redirectOf(t, p.URL).String() != want {
		t.Errorf("redirect_uri %s, want %s", redirectOf(t, p.URL), want)
	}
	if !strings.Contains(p.Message, "could not use port "+strconv.Itoa(busy)) || p.Inputs[0].Optional {
		t.Errorf("prompt %+v, want the busy port named and the address required", p)
	}
	back := signInAt(t, p.URL)
	s.Send(t, map[string]string{"redirect_url": "http://127.0.0.1/auth/callback?state=another&code=x"})
	if again := s.NextPrompt(t); !strings.HasPrefix(again.Message, "That address is from another sign-in.") || again.ExpiresIn <= 0 {
		t.Errorf("after another sign-in's address: %+v", again)
	}
	s.Send(t, map[string]string{"redirect_url": back})
	if r := ended(t, done); r.err != nil || r.grant.Label != codextest.Email {
		t.Fatalf("grant %+v, err %v", r.grant, r.err)
	}
}

func TestBrowserLoginRefusesOtherCallbackPorts(t *testing.T) {
	for _, port := range []string{"8080", "0", "1456", "port"} {
		_, err := browserLogin(context.Background(), settings{}, sdktest.NewLoginSession(), map[string]string{"callback_port": port})
		sdktest.WantError(t, err, llm.CodeInvalidRequest, false)
		if err != nil && !strings.Contains(err.Error(), "only to port 1455 or 1457") {
			t.Errorf("%s: %v", port, err)
		}
	}
	for _, m := range loginMethods {
		if m.Kind == protocol.LoginBrowser && (len(m.Inputs) != 1 || m.Inputs[0].Name != sdk.CallbackPortInput || !m.Inputs[0].Optional) {
			t.Errorf("method %s declares %+v, want the optional callback_port", m.Method, m.Inputs)
		}
	}
}

func TestBrowserLoginReleasesThePortWhenCancelled(t *testing.T) {
	srv := codextest.New(t)
	port := sdktest.FreePort(t)
	withCallbackPorts(t, port, sdktest.FreePort(t))
	set := listeningAccount(srv)
	s, done, cancel := startLogin(t, func(ctx context.Context, s *sdktest.LoginSession) (*protocol.Grant, error) {
		return browserLogin(ctx, set, s, nil)
	})
	s.NextPrompt(t)
	if sdktest.PortFree(port) {
		t.Fatal("nothing listens for the redirect")
	}
	cancel()
	ended(t, done)
	sdktest.WaitPortFree(t, port, "after the login was cancelled")
}
