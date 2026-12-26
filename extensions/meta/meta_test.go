package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/extensions/meta/metatest"
	"github.com/stdotwork/pluxy/internal/polltest"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
	"github.com/stdotwork/pluxy/sdk/sdktest"
)

func TestRefreshMintsKey(t *testing.T) {
	srv := metatest.New(t)
	dca, key := srv.Grant()
	set := json.RawMessage(`{"auth_base_url":"` + srv.URL + `","mint_url":"` + srv.URL + `/muse-code/key"}`)
	c, err := refresh(context.Background(), sdk.RefreshCall{Account: protocol.Account{Settings: set,
		Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: key, RefreshToken: dca}}})
	if err != nil {
		t.Fatal(err)
	}
	var d credentialData
	_ = json.Unmarshal(c.Data, &d)
	if c.AccessToken == key || !strings.HasPrefix(c.AccessToken, "metatest-key-") || c.RefreshToken != dca || d.BaseURL != srv.URL+"/v1" {
		t.Errorf("renewed credential %+v (data %+v); want a new key, the device token kept and Meta's base URL", c, d)
	}
	s, _ := readSettings(set)
	_, base, err := target(s, c)
	if err != nil || base != srv.URL+"/v1" {
		t.Errorf("target base %q, err %v; want the minted base URL", base, err)
	}
}

func TestDeviceTokenIsNotAKey(t *testing.T) {
	for _, c := range []*protocol.Credential{
		{Kind: protocol.CredentialOAuth, AccessToken: "dca:abc", RefreshToken: "dca:abc"},
		{Kind: protocol.CredentialAPIKey, APIKey: "dca:abc"},
	} {
		_, _, err := target(settings{}, c)
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeAuth {
			t.Errorf("%s credential with a dca: token: err %v, want an auth error", c.Kind, err)
		}
	}
}

func TestUpstreamErrors(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	reset := now.Add(90 * time.Minute).Unix()
	for _, c := range []struct {
		name   string
		status int
		body   string
		code   string
		scope  string
		waitMS int64
	}{
		{"subscription quota", 429, `{"error":{"message":"Subscription quota exhausted","type":"rate_limit_error","code":"rate_limit_exceeded","resets_at":` + jsonInt(reset) + `}}`, llm.CodeQuota, llm.ScopeCredential, 90 * 60 * 1000},
		{"rate limit", 429, `{"error":{"message":"Slow down","type":"rate_limit_error"}}`, llm.CodeRateLimit, llm.ScopeModel, 0},
		{"string error", 429, `{"code":"Too many requests","error":"Rate limit reached for requests"}`, llm.CodeRateLimit, llm.ScopeModel, 0},
		{"model not found", 404, `{"error":{"message":"model muse-x not found","type":"not_found_error"}}`, llm.CodeNotFound, llm.ScopeModel, notFoundCooldownMS},
	} {
		e := replyError(c.status, []byte(c.body), http.Header{}, "muse-x", now)
		if e.Code != c.code || e.Scope != c.scope || e.RetryAfterMS != c.waitMS || e.Message == "" || strings.HasPrefix(e.Message, "upstream returned") {
			t.Errorf("%s: %s on %s after %dms (%q), want %s on %s after %dms with Meta's message", c.name, e.Code, e.Scope, e.RetryAfterMS, e.Message, c.code, c.scope, c.waitMS)
		}
	}
}

func jsonInt(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestMuseTools(t *testing.T) {
	native := func(body string) llm.Request {
		return llm.Request{Model: "muse-spark-1.3", Native: &llm.Native{Format: llm.FormatOpenAIResponses, Body: json.RawMessage(body)}}
	}
	out, _, err := buildBody(native(`{"input":"hi","tools":[{"type":"web_search","search_content_types":["text"]},{"type":"function","name":"f","parameters":{"type":"object"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	var b struct {
		Stream bool             `json:"stream"`
		Tools  []map[string]any `json:"tools"`
	}
	_ = json.Unmarshal(out, &b)
	if !b.Stream || len(b.Tools) != 3 || b.Tools[2]["name"] != "muse" || b.Tools[0]["search_content_types"] != nil {
		t.Errorf("body %s: want stream true, search_content_types removed and the muse namespace added last", out)
	}
	again, _, _ := buildBody(native(string(out)))
	if strings.Count(string(again), `"name":"muse"`) != 1 {
		t.Errorf("a request already carrying the namespace got another: %s", again)
	}
	plain, _, _ := buildBody(native(`{"input":"hi"}`))
	if strings.Contains(string(plain), `"name":"muse"`) {
		t.Errorf("a request without tools got the namespace: %s", plain)
	}
}

func TestStreamErrorEvent(t *testing.T) {
	body := "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"r\",\"output\":[]}}\n\n" +
		"event: error\ndata: {\"type\":\"error\",\"error\":{\"code\":429,\"message\":\"Subscription quota exhausted\"}}\n\n"
	err := relay(context.Background(), strings.NewReader(body), recorder(func(llm.Event) {}), "muse-spark-1.3")
	var e *llm.Error
	if !errors.As(err, &e) || e.Code != llm.CodeQuota || e.Status != 429 || e.Scope != llm.ScopeCredential {
		t.Fatalf("err = %+v, want a 429 quota error on the credential", err)
	}
}

type recorder func(llm.Event)

func (r recorder) Send(ev llm.Event) error { r(ev); return nil }

func TestStreamFailures(t *testing.T) {
	created := "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"r\",\"output\":[]}}\n\n"
	text := "event: response.output_item.added\ndata: {\"type\":\"response.output_item.added\",\"output_index\":0,\"item\":{\"type\":\"message\",\"id\":\"m\",\"role\":\"assistant\",\"content\":[]}}\n\n" +
		"event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"output_index\":0,\"content_index\":0,\"item_id\":\"m\",\"delta\":\"Hi\"}\n\n"
	for _, c := range []struct {
		name, body string
		code       string
		retryable  bool
	}{
		{"string status first", "event: error\ndata: {\"type\":\"error\",\"error\":{\"code\":\"401\",\"message\":\"Invalid API key\"}}\n\n", llm.CodeAuth, true},
		{"response.failed first", "event: response.failed\ndata: {\"type\":\"response.failed\",\"response\":{\"id\":\"r\",\"status\":\"failed\",\"error\":{\"code\":429,\"message\":\"Subscription quota exhausted\"}}}\n\n", llm.CodeQuota, true},
		{"response.failed after created, before content", created + "event: response.failed\ndata: {\"type\":\"response.failed\",\"response\":{\"id\":\"r\",\"status\":\"failed\",\"error\":{\"code\":429,\"message\":\"Subscription quota exhausted\"}}}\n\n", llm.CodeQuota, true},
		{"after output", created + text + "event: error\ndata: {\"type\":\"error\",\"error\":{\"code\":429,\"message\":\"Subscription quota exhausted\"}}\n\n", llm.CodeQuota, false},
	} {
		err := relay(context.Background(), strings.NewReader(c.body), recorder(func(llm.Event) {}), "muse-spark-1.3")
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != c.code || e.Retryable != c.retryable {
			t.Errorf("%s: err %+v, want code %s, retryable %v", c.name, err, c.code, c.retryable)
		}
	}
}

func TestLoginErrorsHideTokens(t *testing.T) {
	srv := metatest.New(t)
	set, _ := readSettings(srv.Settings())
	srv.Answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/muse-code/key" {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":{"type":"invalid_request","message":"cannot mint for `+strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")+`"}}`)
		return true
	}
	_, err := mint(context.Background(), set, "dca:secret-device-token")
	if err == nil || strings.Contains(err.Error(), "secret-device-token") {
		t.Errorf("mint error %v holds the device token", err)
	}
	srv2 := metatest.New(t)
	srv2.Answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/oidc/device/token/" {
			return false
		}
		_ = r.ParseForm()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":"server_error","error_description":"bad device code `+r.PostForm.Get("device_code")+`"}`)
		return true
	}
	set2, _ := readSettings(srv2.Settings())
	polltest.Run(t, &authClient, 1*time.Second, func(t *testing.T) {
		var code string
		_, err = deviceLogin(context.Background(), set2, promptFunc(func(p protocol.Prompt) { code = p.UserCode }))
		if err == nil || code == "" || strings.Contains(err.Error(), "metatest-device-") || !strings.Contains(err.Error(), "server_error") {
			t.Errorf("poll error %v: want server_error without the device code", err)
		}
	})
}

type promptFunc func(protocol.Prompt)

func (f promptFunc) Prompt(p protocol.Prompt) error { f(p); return nil }

func TestPollGoesOnAfterAServerFailure(t *testing.T) {
	old := waitPoll
	waitPoll = func(context.Context, time.Duration) bool { return true }
	defer func() { waitPoll = old }()
	for _, body := range []string{"upstream connect error\n", `{"error":"authorization_pending"}`} {
		srv := metatest.New(t)
		var polls atomic.Int32
		srv.Answer = func(w http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path != "/oidc/device/token/" || polls.Add(1) > 2 {
				return false
			}
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusServiceUnavailable)
			io.WriteString(w, body)
			return true
		}
		set, _ := readSettings(srv.Settings())
		g, err := deviceLogin(context.Background(), set, promptFunc(func(p protocol.Prompt) { srv.Approve(p.UserCode) }))
		if err != nil || g == nil || g.Credential.AccessToken == "" {
			t.Errorf("503 %q: grant %+v, err %v; want the sign-in to finish once Meta answers", body, g, err)
		}
		if polls.Load() < 3 {
			t.Errorf("503 %q: %d polls reached Meta, want a poll after each of the two 503s", body, polls.Load())
		}
	}
}

func TestPollWaitsForRetryAfterOnATooManyRequests(t *testing.T) {
	var waits []time.Duration
	old := waitPoll
	waitPoll = func(_ context.Context, d time.Duration) bool { waits = append(waits, d); return true }
	defer func() { waitPoll = old }()
	srv := metatest.New(t)
	var polls atomic.Int32
	srv.Answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/oidc/device/token/" || polls.Add(1) > 1 {
			return false
		}
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, `{"error":"rate_limited"}`)
		return true
	}
	set, _ := readSettings(srv.Settings())
	g, err := deviceLogin(context.Background(), set, promptFunc(func(p protocol.Prompt) { srv.Approve(p.UserCode) }))
	if err != nil || g == nil {
		t.Fatalf("grant %+v, err %v", g, err)
	}
	if len(waits) != 2 || waits[0] != time.Second || waits[1] != 7*time.Second {
		t.Errorf("waits = %v, want the interval, then Retry-After", waits)
	}
}

func TestPollEndsWhenTheCodeExpires(t *testing.T) {
	old := waitPoll
	waitPoll = func(ctx context.Context, d time.Duration) bool {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(20 * time.Millisecond):
			return true
		}
	}
	defer func() { waitPoll = old }()
	srv := metatest.New(t)
	srv.Answer = func(w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/oidc/device/authorization/":
			io.WriteString(w, `{"device_code":"dc","user_code":"UC","verification_uri":"https://example.invalid/verify","expires_in":1,"interval":1}`)
		case "/oidc/device/token/":
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":"authorization_pending"}`)
		default:
			return false
		}
		return true
	}
	set, _ := readSettings(srv.Settings())
	polltest.Run(t, &authClient, 1*time.Second, func(t *testing.T) {
		_, err := deviceLogin(context.Background(), set, promptFunc(func(protocol.Prompt) {}))
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeAuth || !strings.Contains(e.Message, "expired") {
			t.Fatalf("err = %v, want the code-expired refusal after the 1 second Meta gave", err)
		}
	})
}

func TestPollEndsOnAnUnknownAnswer(t *testing.T) {
	srv := metatest.New(t)
	var polls atomic.Int32
	srv.Answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/oidc/device/token/" {
			return false
		}
		polls.Add(1)
		http.Error(w, "not here", http.StatusNotFound)
		return true
	}
	set, _ := readSettings(srv.Settings())
	polltest.Run(t, &authClient, 1*time.Second, func(t *testing.T) {
		_, err := deviceLogin(context.Background(), set, promptFunc(func(p protocol.Prompt) { srv.Approve(p.UserCode) }))
		sdktest.WantError(t, err, llm.CodeUpstream, false)
		if polls.Load() != 1 {
			t.Errorf("%d polls reached Meta after a 404, want 1", polls.Load())
		}
	})
}

func TestRefreshKeepsBaseURL(t *testing.T) {
	srv := metatest.New(t)
	dca, key := srv.Grant()
	srv.Answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/muse-code/key" {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"api_key":"minted-without-url"}`)
		return true
	}
	set := json.RawMessage(`{"auth_base_url":"` + srv.URL + `","mint_url":"` + srv.URL + `/muse-code/key"}`)
	data, _ := json.Marshal(credentialData{BaseURL: "https://regional.example/v1"})
	c, err := refresh(context.Background(), sdk.RefreshCall{Account: protocol.Account{Settings: set,
		Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: key, RefreshToken: dca, Data: data}}})
	if err != nil {
		t.Fatal(err)
	}
	var got credentialData
	_ = json.Unmarshal(c.Data, &got)
	if got.BaseURL != "https://regional.example/v1" {
		t.Errorf("renewed base_url %q, want the one the credential held", got.BaseURL)
	}
}

func TestRenewalRetryAfter(t *testing.T) {
	srv := metatest.New(t)
	srv.Answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/muse-code/key" {
			return false
		}
		w.Header().Set("Retry-After", "900")
		http.Error(w, `{"error":{"type":"rate_limited","message":"slow down"}}`, http.StatusTooManyRequests)
		return true
	}
	set, _ := readSettings(srv.Settings())
	_, err := mint(context.Background(), set, "dca:x")
	var e *llm.Error
	if !errors.As(err, &e) || e.Code != llm.CodeRateLimit || e.RetryAfterMS != 900000 {
		t.Errorf("err %+v, want a rate limit with retry_after_ms 900000", err)
	}
}
