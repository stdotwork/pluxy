package sdk

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk/sdktest"
)

const awkwardKey = "sk-live+AbC/123=_zyx0987654321"

func trustingClient(p sdktest.RedirectProbe) *http.Client {
	return NewClient(NoRedirects(), TuneTransport(func(t *http.Transport) { t.TLSClientConfig = &tls.Config{RootCAs: p.RootCAs} }))
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func keyCall(key string) LoginCall {
	return LoginCall{Method: "api_key", Input: map[string]string{"api_key": key}}
}

func modelsProbe(base string) KeyProbe {
	return func(ctx context.Context, key string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("X-Api-Key", key)
		return req, nil
	}
}

type keyServer struct {
	URL      string
	requests atomic.Int32
	lastAuth atomic.Value
}

func newKeyServer(t *testing.T, answer func(w http.ResponseWriter, r *http.Request)) *keyServer {
	t.Helper()
	s := &keyServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.requests.Add(1)
		s.lastAuth.Store(r.Header.Get("Authorization"))
		answer(w, r)
	}))
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	return s
}

func answerStatus(status int, body string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}
}

func TestAPIKeyLoginAcceptsTheKey(t *testing.T) {
	srv := newKeyServer(t, answerStatus(200, `{"data":[]}`))
	g, err := APIKeyLogin(context.Background(), keyCall("  sk-abc\n"), modelsProbe(srv.URL), nil)
	if err != nil {
		t.Fatal(err)
	}
	c := g.Credential
	if c.Kind != protocol.CredentialAPIKey || c.APIKey != "sk-abc" {
		t.Errorf("credential %+v, want the trimmed key as an API key", c)
	}
	if got := srv.lastAuth.Load(); got != "Bearer sk-abc" {
		t.Errorf("the probe carried %q, want the trimmed key", got)
	}
}

func TestAPIKeyLoginAcceptsAny2xx(t *testing.T) {
	for _, status := range []int{200, 201, 204, 299} {
		srv := newKeyServer(t, answerStatus(status, ``))
		if _, err := APIKeyLogin(context.Background(), keyCall("sk-abc"), modelsProbe(srv.URL), nil); err != nil {
			t.Errorf("status %d: %v", status, err)
		}
	}
}

func TestAPIKeyLoginRefusesBeforeProbing(t *testing.T) {
	for _, c := range []struct {
		name, key string
	}{
		{"empty", ""},
		{"blank", " \t\n"},
		{"line break inside", "sk-abc\nsk-def"},
		{"control character", "sk-abc\x01def"},
		{"delete character", "sk-abc\x7fdef"},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := newKeyServer(t, answerStatus(200, `{}`))
			_, err := APIKeyLogin(context.Background(), keyCall(c.key), modelsProbe(srv.URL), nil)
			sdktest.WantError(t, err, llm.CodeInvalidRequest, false)
			if n := srv.requests.Load(); n != 0 {
				t.Errorf("%d requests reached the provider, want none", n)
			}
			var e *llm.Error
			if errors.As(err, &e) && e.Scope != llm.ScopeRequest {
				t.Errorf("scope %s, want request", e.Scope)
			}
		})
	}
}

func TestAPIKeyLoginKeyInput(t *testing.T) {
	srv := newKeyServer(t, answerStatus(200, `{}`))
	call := LoginCall{Input: map[string]string{"api_key": "wrong", "token": "right"}}
	if _, err := APIKeyLogin(context.Background(), call, modelsProbe(srv.URL), nil, KeyInput("token")); err != nil {
		t.Fatal(err)
	}
	if got := srv.lastAuth.Load(); got != "Bearer right" {
		t.Errorf("the probe carried %q, want the key of the named input", got)
	}
}

func TestAPIKeyLoginReplies(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int
		body   string
		code   string
	}{
		{"unauthorized", 401, `{"error":{"message":"Invalid API key"}}`, llm.CodeAuth},
		{"forbidden", 403, `{"error":{"message":"no access"}}`, llm.CodePermission},
		{"account closed", 400, `{"error":{"message":"This organization has been disabled."}}`, llm.CodeAccountClosed},
		{"rate limited", 429, `{"error":{"message":"slow down"}}`, llm.CodeRateLimit},
		{"overloaded", 503, `upstream connect error`, llm.CodeUnavailable},
		{"server error", 500, `{"error":"boom"}`, llm.CodeUpstream},
		{"bad request", 400, `{"error":{"message":"bad"}}`, llm.CodeInvalidRequest},
		{"redirect", 302, ``, llm.CodeUpstream},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := newKeyServer(t, answerStatus(c.status, c.body))
			_, err := APIKeyLogin(context.Background(), keyCall("sk-abc"), modelsProbe(srv.URL), nil)
			sdktest.WantError(t, err, c.code, false)
		})
	}
}

func TestAPIKeyLoginRetryOnlyWhenNotSent(t *testing.T) {
	t.Run("connection refused", func(t *testing.T) {
		_, err := APIKeyLogin(context.Background(), keyCall("sk-abc"), modelsProbe(sdktest.ClosedURL(t)), nil)
		sdktest.WantError(t, err, llm.CodeUnavailable, true)
	})
	t.Run("hung up after the request", func(t *testing.T) {
		url := sdktest.LoginServer(t, sdktest.HangUp)
		_, err := APIKeyLogin(context.Background(), keyCall("sk-abc"), modelsProbe(url), nil)
		sdktest.WantError(t, err, llm.CodeUnavailable, false)
	})
}

func TestAPIKeyLoginCleansErrors(t *testing.T) {
	escaped := url.QueryEscape(awkwardKey)
	body := `{"error":{"type":"` + strings.Repeat("x", 70) + `","message":"rejected ` + awkwardKey + ` or ` + escaped + ` ` + sdktest.HostileJWT + ` ` + strings.Repeat("filler ", 100) + `"}}`
	srv := newKeyServer(t, answerStatus(400, body))
	_, err := APIKeyLogin(context.Background(), keyCall(awkwardKey), modelsProbe(srv.URL), nil)
	var e *llm.Error
	if !errors.As(err, &e) {
		t.Fatalf("err = %v, want an *llm.Error", err)
	}
	for _, leak := range []string{awkwardKey, "AbC", "zyx0987654321", escaped, "AbC%2F", sdktest.HostileJWT} {
		if strings.Contains(e.Message, leak) {
			t.Errorf("the message holds %q: %.200s", leak, e.Message)
		}
	}
	if n := len([]rune(e.Message)); n > MaxLoginText+1 {
		t.Errorf("the message is %d characters, want at most %d", n, MaxLoginText+1)
	}
	if e.ProviderCode != "" || e.Raw != nil {
		t.Errorf("provider code %q and raw %s, want the unbounded code and the raw body dropped", e.ProviderCode, e.Raw)
	}
	url := sdktest.LoginServer(t, sdktest.HangUp)
	probe := func(ctx context.Context, key string) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, http.MethodGet, url+"/models?key="+key, nil)
	}
	_, err = APIKeyLogin(context.Background(), keyCall(awkwardKey), probe, nil)
	if !errors.As(err, &e) || strings.Contains(e.Message, "zyx0987654321") {
		t.Errorf("an error naming the request URL holds the key: %v", err)
	}
}

func TestAPIKeyLoginRemovesEveryFormOfTheKey(t *testing.T) {
	for _, c := range []struct {
		name, key, text string
		gone            []string
	}{
		{"a short key as base64", "abcdWXYZ12", "rejected YWJjZFdYWVoxMg== for good", []string{"YWJjZFdYWVoxMg"}},
		{"a short key as URL-safe base64", "ab?>cd~~12", "rejected YWI_PmNkfn4xMg for good", []string{"YWI_PmNkfn4xMg"}},
		{"a piece of the key", awkwardKey, "Incorrect API key provided: AbC/123=_zyx", []string{"AbC/123"}},
		{"the key with JSON escapes", "key\"with\\quote", `rejected key\"with\\quote`, []string{"with\\\\quote", "with\\quote"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			body, _ := json.Marshal(map[string]any{"error": map[string]string{"message": c.text}})
			srv := newKeyServer(t, answerStatus(400, string(body)))
			_, err := APIKeyLogin(context.Background(), keyCall(c.key), modelsProbe(srv.URL), nil)
			var e *llm.Error
			if !errors.As(err, &e) {
				t.Fatalf("err = %v, want an *llm.Error", err)
			}
			for _, leak := range c.gone {
				if strings.Contains(e.Message, leak) {
					t.Errorf("the message holds %q: %s", leak, e.Message)
				}
			}
		})
	}
}

func TestAPIKeyLoginRegistersTheKeyWithRedact(t *testing.T) {
	ctx := withRedaction(context.Background(), newRedaction(nil))
	srv := newKeyServer(t, answerStatus(200, `{}`))
	if _, err := APIKeyLogin(ctx, keyCall(awkwardKey), modelsProbe(srv.URL), nil); err != nil {
		t.Fatal(err)
	}
	ev := errorEvent(ctx, errors.New("later failure with "+awkwardKey))
	if strings.Contains(ev.Error.Message, "zyx0987654321") {
		t.Errorf("a later error of the call holds the key: %q", ev.Error.Message)
	}
}

func TestAPIKeyLoginTimeAndCancellation(t *testing.T) {
	t.Run("a probe that never answers", func(t *testing.T) {
		srv := newKeyServer(t, func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(10 * time.Second):
			}
		})
		start := time.Now()
		_, err := APIKeyLogin(context.Background(), keyCall("sk-abc"), modelsProbe(srv.URL), nil, KeyTimeout(100*time.Millisecond))
		sdktest.WantError(t, err, llm.CodeUnavailable, false)
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("the login took %s, want it cut at the timeout", d)
		}
	})
	t.Run("the call is cancelled", func(t *testing.T) {
		srv := newKeyServer(t, func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		_, err := APIKeyLogin(ctx, keyCall("sk-abc"), modelsProbe(srv.URL), nil)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v, want the call's own context error", err)
		}
	})
	t.Run("the default limit is 30 seconds", func(t *testing.T) {
		if KeyTimeoutDefault != 30*time.Second {
			t.Errorf("KeyTimeoutDefault = %s", KeyTimeoutDefault)
		}
	})
}

func TestAPIKeyLoginDoesNotFollowRedirects(t *testing.T) {
	sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
		_, err := APIKeyLogin(ctx, keyCall(p.Secret), modelsProbe(p.URL), nil, KeyClient(trustingClient(p)))
		return err
	})
}

func TestAPIKeyLoginDoesNotFollowSameOriginRedirects(t *testing.T) {
	srv := newKeyServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved" {
			w.WriteHeader(http.StatusOK)
			return
		}
		http.Redirect(w, r, "/moved", http.StatusTemporaryRedirect)
	})
	_, err := APIKeyLogin(context.Background(), keyCall("sk-abc"), modelsProbe(srv.URL), nil)
	sdktest.WantError(t, err, llm.CodeUpstream, false)
	if n := srv.requests.Load(); n != 1 {
		t.Errorf("%d requests reached the provider, want the redirect left alone", n)
	}
}

func TestAPIKeyLoginOptions(t *testing.T) {
	t.Run("a classifier decides", func(t *testing.T) {
		srv := newKeyServer(t, answerStatus(404, `{}`))
		accept404 := func(r KeyReply) error {
			if r.Status == 404 {
				return nil
			}
			return KeyAccepted(r)
		}
		if _, err := APIKeyLogin(context.Background(), keyCall("sk-abc"), modelsProbe(srv.URL), accept404); err != nil {
			t.Errorf("a 404 the classifier accepts refused the key: %v", err)
		}
		reply := make(chan KeyReply, 1)
		_, _ = APIKeyLogin(context.Background(), keyCall("sk-abc"), modelsProbe(srv.URL), func(r KeyReply) error { reply <- r; return nil })
		if r := <-reply; r.Status != 404 || string(r.Body) != `{}` || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("the classifier saw %+v", r)
		}
	})
	t.Run("the refusal message replaces the provider's words", func(t *testing.T) {
		srv := newKeyServer(t, answerStatus(401, `{"error":{"message":"your key sk-abc was revoked on Tuesday"}}`))
		_, err := APIKeyLogin(context.Background(), keyCall("sk-abc"), modelsProbe(srv.URL), nil, RefusalMessage("Acme refused the key"))
		var e *llm.Error
		if !errors.As(err, &e) || e.Message != "Acme refused the key" || e.Code != llm.CodeAuth || e.Scope != llm.ScopeCredential {
			t.Errorf("err = %+v", err)
		}
		srv500 := newKeyServer(t, answerStatus(500, `{"error":{"message":"boom"}}`))
		_, err = APIKeyLogin(context.Background(), keyCall("sk-abc"), modelsProbe(srv500.URL), nil, RefusalMessage("Acme refused the key"))
		if !errors.As(err, &e) || e.Message != "boom" {
			t.Errorf("a server error got %+v, want the provider's message kept", err)
		}
	})
	t.Run("the service is named", func(t *testing.T) {
		_, err := APIKeyLogin(context.Background(), keyCall("sk-abc"), modelsProbe(sdktest.ClosedURL(t)), nil, KeyService("the Acme API"))
		var e *llm.Error
		if !errors.As(err, &e) || !strings.HasPrefix(e.Message, "could not reach the Acme API: ") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("the grant is changed after the key is accepted", func(t *testing.T) {
		srv := newKeyServer(t, answerStatus(200, `{}`))
		g, err := APIKeyLogin(context.Background(), keyCall("sk-abc"), modelsProbe(srv.URL), nil, KeyGrant(func(g *protocol.Grant) { g.Label = "acme" }))
		if err != nil || g.Label != "acme" {
			t.Errorf("grant %+v, err %v", g, err)
		}
		bad := newKeyServer(t, answerStatus(401, `{}`))
		called := false
		_, err = APIKeyLogin(context.Background(), keyCall("sk-abc"), modelsProbe(bad.URL), nil, KeyGrant(func(*protocol.Grant) { called = true }))
		if err == nil || called {
			t.Errorf("a refused key reached KeyGrant (err %v)", err)
		}
	})
	t.Run("a screen can refuse or accept without a probe", func(t *testing.T) {
		srv := newKeyServer(t, answerStatus(200, `{}`))
		refuse := KeyScreen(func(key string) (*protocol.Grant, error) {
			return nil, &llm.Error{Code: llm.CodeAuth, Message: "this is a token, not a key: " + key, Scope: llm.ScopeCredential}
		})
		_, err := APIKeyLogin(context.Background(), keyCall("sk-abc"), modelsProbe(srv.URL), nil, refuse)
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeAuth || strings.Contains(e.Message, "sk-abc") {
			t.Errorf("err = %+v, want the screen's refusal without the key", err)
		}
		take := KeyScreen(func(key string) (*protocol.Grant, error) {
			return &protocol.Grant{Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key}, Label: "screened"}, nil
		})
		g, err := APIKeyLogin(context.Background(), keyCall("sk-abc"), modelsProbe(srv.URL), nil, take)
		if err != nil || g.Label != "screened" {
			t.Errorf("grant %+v, err %v", g, err)
		}
		pass := KeyScreen(func(string) (*protocol.Grant, error) { return nil, nil })
		if _, err := APIKeyLogin(context.Background(), keyCall("sk-abc"), modelsProbe(srv.URL), nil, pass); err != nil {
			t.Fatal(err)
		}
		if n := srv.requests.Load(); n != 1 {
			t.Errorf("%d probes, want 1 (the screen that took the key sent none)", n)
		}
	})
	t.Run("no probe accepts the key", func(t *testing.T) {
		g, err := APIKeyLogin(context.Background(), keyCall(" sk-abc "), nil, nil, KeyGrant(func(g *protocol.Grant) { g.Label = "x" }))
		if err != nil || g.Credential.APIKey != "sk-abc" || g.Label != "x" {
			t.Errorf("grant %+v, err %v", g, err)
		}
	})
	t.Run("a probe that cannot be built", func(t *testing.T) {
		bad := func(context.Context, string) (*http.Request, error) { return nil, errors.New("bad base_url: parse") }
		_, err := APIKeyLogin(context.Background(), keyCall("sk-abc"), bad, nil)
		sdktest.WantError(t, err, llm.CodeInvalidRequest, false)
	})
	t.Run("a client of the caller", func(t *testing.T) {
		srv := newKeyServer(t, answerStatus(200, `{}`))
		var used atomic.Int32
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			used.Add(1)
			return http.DefaultTransport.RoundTrip(r)
		})}
		if _, err := APIKeyLogin(context.Background(), keyCall("sk-abc"), modelsProbe(srv.URL), nil, KeyClient(client)); err != nil || used.Load() != 1 {
			t.Errorf("err %v, the caller's client sent %d requests, want 1", err, used.Load())
		}
	})
}

func TestAPIKeyLoginCleansPlainCallbackErrors(t *testing.T) {
	srv := newKeyServer(t, answerStatus(200, `{}`))
	leaky := func(key string) error { return errors.New("rejected " + key + " and " + url.QueryEscape(key)) }
	t.Run("a screen", func(t *testing.T) {
		screen := KeyScreen(func(key string) (*protocol.Grant, error) { return nil, leaky(key) })
		_, err := APIKeyLogin(context.Background(), keyCall(awkwardKey), modelsProbe(srv.URL), nil, screen)
		wantNoKey(t, err)
	})
	t.Run("a classifier", func(t *testing.T) {
		classify := func(KeyReply) error { return leaky(awkwardKey) }
		_, err := APIKeyLogin(context.Background(), keyCall(awkwardKey), modelsProbe(srv.URL), classify)
		wantNoKey(t, err)
	})
	t.Run("a wrapped error keeps its identity when it holds no secret", func(t *testing.T) {
		classify := func(KeyReply) error { return fmt.Errorf("stopped: %w", context.Canceled) }
		_, err := APIKeyLogin(context.Background(), keyCall(awkwardKey), modelsProbe(srv.URL), classify)
		if !errors.Is(err, context.Canceled) || err.Error() != "stopped: context canceled" {
			t.Errorf("err = %v, want the same error", err)
		}
	})
	t.Run("an error that wraps one holding the key does not hand it on", func(t *testing.T) {
		classify := func(KeyReply) error {
			return fmt.Errorf("the provider refused the key: %w", errors.Join(context.Canceled, errors.New("rejected "+awkwardKey)))
		}
		_, err := APIKeyLogin(context.Background(), keyCall(awkwardKey), modelsProbe(srv.URL), classify)
		wantNoKey(t, err)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want errors.Is to find the cause", err)
		}
	})
	t.Run("a wrapped error that holds the key still matches errors.Is", func(t *testing.T) {
		classify := func(KeyReply) error { return fmt.Errorf("%s: %w", awkwardKey, context.Canceled) }
		_, err := APIKeyLogin(context.Background(), keyCall(awkwardKey), modelsProbe(srv.URL), classify)
		wantNoKey(t, err)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want errors.Is to find the cause", err)
		}
	})
}

func wantNoKey(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("no error")
	}
	for _, text := range chainTexts(err) {
		for _, leak := range []string{awkwardKey, "AbC", "zyx0987654321", url.QueryEscape(awkwardKey)} {
			if strings.Contains(text, leak) {
				t.Errorf("the error or one it wraps holds %q: %s", leak, text)
			}
		}
	}
}

func chainTexts(err error) []string {
	if err == nil {
		return nil
	}
	out := []string{err.Error()}
	switch u := err.(type) {
	case interface{ Unwrap() error }:
		out = append(out, chainTexts(u.Unwrap())...)
	case interface{ Unwrap() []error }:
		for _, inner := range u.Unwrap() {
			out = append(out, chainTexts(inner)...)
		}
	}
	return out
}

func hangingServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
		case <-time.After(4 * time.Second):
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestAPIKeyLoginSendsTheProbeWithTheCallsContext(t *testing.T) {
	srv := hangingServer(t)
	noContext := func(_ context.Context, key string) (*http.Request, error) {
		req, err := http.NewRequest(http.MethodGet, srv.URL+"/models", nil)
		if err == nil {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		return req, err
	}
	t.Run("the time limit", func(t *testing.T) {
		start := time.Now()
		_, err := APIKeyLogin(context.Background(), keyCall("sk-abc"), noContext, nil, KeyTimeout(100*time.Millisecond))
		sdktest.WantError(t, err, llm.CodeUnavailable, false)
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("the login took %s, want it cut at the time limit", d)
		}
	})
	t.Run("the call is cancelled", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := APIKeyLogin(ctx, keyCall("sk-abc"), noContext, nil)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v, want the call's own context error", err)
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("the login took %s, want it cut when the call ended", d)
		}
	})
}

func TestAPIKeyLoginRefusesAnOversizeReply(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("m", maxKeyReply+1)))
	}))
	t.Cleanup(srv.Close)
	classified := false
	classify := func(KeyReply) error { classified = true; return nil }
	g, err := APIKeyLogin(context.Background(), keyCall("sk-test-oversize-0123456789"), modelsProbe(srv.URL), classify)
	var e *llm.Error
	if g != nil || classified || !errors.As(err, &e) || !strings.Contains(e.Message, "larger than 1048576 bytes") || e.Retryable {
		t.Errorf("grant %v, err %v, classified %v; want an error naming the size limit before the reply is classified", g, err, classified)
	}
}
