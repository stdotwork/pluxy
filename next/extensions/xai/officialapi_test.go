package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/xai/xaitest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func withSettings(t *testing.T, srv *xaitest.Server, extra map[string]any) json.RawMessage {
	t.Helper()
	m := map[string]any{}
	_ = json.Unmarshal(srv.Settings(), &m)
	for k, v := range extra {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	return b
}

func signInAs(srv *xaitest.Server, sub string) *protocol.Credential {
	access, _ := srv.Grant()
	c := &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: access}
	if sub != "" {
		c.Data, _ = json.Marshal(credentialData{Subject: sub})
	}
	return c
}

func hello(settings json.RawMessage, c *protocol.Credential) sdk.Call {
	return sdk.Call{Account: protocol.Account{Settings: settings, Credential: c},
		Request: llm.Request{Model: "grok-4.7", Items: []llm.Item{{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "Hi"}}}}}}
}

func stopAtReply(srv *xaitest.Server) {
	srv.Generate = func(w http.ResponseWriter, r *http.Request, req xaitest.Request) {
		http.Error(w, `{"error":"stop here"}`, http.StatusBadRequest)
	}
}

func sendUntilReply(t *testing.T, call sdk.Call) error {
	t.Helper()
	err := generate(context.Background(), call, nil)
	if e, ok := err.(*llm.Error); ok && e.Status == http.StatusBadRequest && e.Message == "stop here" {
		return nil
	}
	return err
}

func TestOfficialAPITarget(t *testing.T) {
	login := &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "a"}
	for _, tc := range []struct {
		name, settings, base string
		cli                  bool
	}{
		{"default", `{}`, cliChatBaseURL, true},
		{"explicit official base", `{"base_url":"https://api.x.ai/v1"}`, cliChatBaseURL, true},
		{"official API", `{"official_api":true}`, defaultBaseURL, false},
		{"official API at another base", `{"official_api":true,"base_url":"http://127.0.0.1:9/v1"}`, "http://127.0.0.1:9/v1", false},
		{"another base", `{"base_url":"http://127.0.0.1:9/v1"}`, "http://127.0.0.1:9/v1", true},
	} {
		s, err := readSettings(json.RawMessage(tc.settings))
		if err != nil {
			t.Fatal(err)
		}
		tg, err := accountTarget(s, login)
		if err != nil || tg.base != tc.base || tg.cli != tc.cli || !tg.login {
			t.Errorf("%s: %+v %v, want base %q cli %v", tc.name, tg, err, tc.base, tc.cli)
		}
	}
	s, _ := readSettings(json.RawMessage(`{"official_api":true}`))
	if tg, _ := accountTarget(s, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "k"}); tg.base != defaultBaseURL || tg.cli || tg.login {
		t.Errorf("API key with official_api: %+v", tg)
	}
}

func TestOfficialAPIRequest(t *testing.T) {
	srv := xaitest.New(t)
	srv.MinClientVersion = "9.0.0"
	c := signInAs(srv, "user-1")
	stopAtReply(srv)
	if err := sendUntilReply(t, hello(withSettings(t, srv, map[string]any{"official_api": true}), c)); err != nil {
		t.Fatal(err)
	}
	reqs := srv.Requests()
	if len(reqs) != 1 || reqs[0].Path != "/v1/responses" {
		t.Fatalf("requests %v, want only the reply", paths(reqs))
	}
	h := reqs[0].Header
	if h.Get("Authorization") != "Bearer "+c.AccessToken || h.Get("User-Agent") != "pluxy-xai/"+version {
		t.Errorf("headers %v", h)
	}
	for _, name := range []string{"X-XAI-Token-Auth", "x-grok-client-version", "x-grok-client-identifier", "x-authenticateresponse", "x-userid"} {
		if v := h.Get(name); v != "" {
			t.Errorf("the official API was sent %s: %q", name, v)
		}
	}
}

func TestClientVersionFloor(t *testing.T) {
	srv := xaitest.New(t)
	srv.MinClientVersion = "1.0.99"
	stopAtReply(srv)
	if err := sendUntilReply(t, hello(srv.Settings(), signInAs(srv, ""))); err != nil {
		t.Fatal(err)
	}
	reqs := srv.Requests()
	if len(reqs) != 3 || reqs[0].Path != "/v1/responses" || reqs[1].Path != "/v1/settings" ||
		reqs[2].Header.Get("x-grok-client-version") != "1.0.99" || reqs[2].Header.Get("User-Agent") != "xai-grok-workspace/1.0.99" {
		t.Fatalf("requests %v; reply sent as %q", paths(reqs), reqs[len(reqs)-1].Header.Get("x-grok-client-version"))
	}

	if err := sendUntilReply(t, hello(srv.Settings(), signInAs(srv, ""))); err != nil {
		t.Fatal(err)
	}
	if reqs := srv.Requests(); len(reqs) != 4 || reqs[3].Header.Get("x-grok-client-version") != "1.0.99" {
		t.Errorf("requests %v after a second reply, want one request at the learned floor", paths(reqs))
	}

	newer := withSettings(t, srv, map[string]any{"client_version": "2.1.0"})
	if err := sendUntilReply(t, hello(newer, signInAs(srv, ""))); err != nil {
		t.Fatal(err)
	}
	if v := srv.Requests()[4].Header.Get("x-grok-client-version"); v != "2.1.0" {
		t.Errorf("an account set above the floor sent %q", v)
	}
}

func TestClientVersionFloorMoved(t *testing.T) {
	srv := xaitest.New(t)
	stopAtReply(srv)
	settings := srv.Settings()
	if err := sendUntilReply(t, hello(settings, signInAs(srv, ""))); err != nil {
		t.Fatal(err)
	}
	s, _ := readSettings(settings)
	r, _ := floors.known(proxyBase(s))
	r.read = r.read.Add(-2 * floorRecheckAfter)
	floors.store(proxyBase(s), r)

	srv.MinClientVersion = "3.0.0"
	before := len(srv.Requests())
	if err := sendUntilReply(t, hello(settings, signInAs(srv, ""))); err != nil {
		t.Fatal(err)
	}
	got := srv.Requests()[before:]
	if len(got) != 3 || got[0].Header.Get("x-grok-client-version") != cliVersion || got[1].Path != "/v1/settings" ||
		got[2].Path != "/v1/responses" || got[2].Header.Get("x-grok-client-version") != "3.0.0" {
		t.Errorf("requests %v, want the refused reply, the settings, and the reply again at the new floor", paths(got))
	}
}

func TestClientVersionRefused(t *testing.T) {
	srv := xaitest.New(t)
	srv.Generate = func(w http.ResponseWriter, r *http.Request, req xaitest.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUpgradeRequired)
		io.WriteString(w, `{"error":"Please update Grok."}`)
	}
	settings := withSettings(t, srv, map[string]any{"client_version": "1.0.50"})
	err := generate(context.Background(), hello(settings, signInAs(srv, "")), nil)
	e, ok := err.(*llm.Error)
	if !ok || e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential || !e.Retryable || e.Status != http.StatusBadGateway ||
		!strings.Contains(e.Message, "1.0.50") || !strings.Contains(e.Message, "client_version") {
		t.Fatalf("error %#v", err)
	}
	var replies int
	for _, r := range srv.Requests() {
		if r.Path == "/v1/responses" {
			replies++
		}
	}
	if replies != 1 {
		t.Errorf("%d replies asked, want 1 when the floor did not move", replies)
	}
}

func TestVersionCompare(t *testing.T) {
	for _, tc := range []struct {
		inUse, floor, want string
	}{
		{"1.0.46", "1.0.13", "1.0.46"},
		{"1.0.46", "1.0.100", "1.0.100"},
		{"1.0.46", "", "1.0.46"},
		{"1.0.46", "1.1", "1.1"},
		{"2.0.0-beta", "2.0.0", "2.0.0-beta"},
	} {
		if got := newerVersion(tc.inUse, tc.floor); got != tc.want {
			t.Errorf("newerVersion(%q, %q) = %q, want %q", tc.inUse, tc.floor, got, tc.want)
		}
	}
	for _, body := range []string{`{"min_client_version":"1.0\r\nX: y"}`, `{"min_client_version":5}`, `not json`} {
		if v := minClientVersion([]byte(body)); v != "" {
			t.Errorf("floor %q read from %s", v, body)
		}
	}
}

func TestQuotaSendsUserID(t *testing.T) {
	srv := xaitest.New(t)
	if _, err := quotaOf(t, srv, signInAs(srv, "user-1")); err != nil {
		t.Fatal(err)
	}
	for _, r := range srv.Requests() {
		if r.Header.Get("x-userid") != "user-1" {
			t.Errorf("%s sent x-userid %q", r.Path, r.Header.Get("x-userid"))
		}
	}
}

func TestQuotaOfficialAPI(t *testing.T) {
	for _, blocked := range []bool{false, true} {
		srv := xaitest.New(t)
		srv.TeamBlocked = blocked
		srv.Billing = func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/me" {
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(map[string]any{"user_id": "user-1", "team_blocked": blocked})
				return
			}
			http.Error(w, `{"error":"not here"}`, http.StatusNotFound)
		}
		c := signInAs(srv, "user-1")
		q, err := quota(context.Background(), sdk.QuotaCall{Account: protocol.Account{Settings: withSettings(t, srv, map[string]any{"official_api": true}), Credential: c}})
		if err != nil {
			t.Fatalf("blocked %v: %v", blocked, err)
		}
		if q.Plan != planOfficialAPI {
			t.Errorf("blocked %v: plan %q", blocked, q.Plan)
		}
		switch {
		case blocked && (len(q.Limits) != 1 || q.Limits[0].ID != limitAPICredits || !same(q.Limits[0].UsedPercent, f(100)) || q.Limits[0].ResetsAt != 0):
			t.Errorf("out of credits read as %+v", q.Limits)
		case !blocked && len(q.Limits) != 0:
			t.Errorf("a paid account read as %+v", q.Limits)
		}
		reqs := srv.Requests()
		last := reqs[len(reqs)-1]
		if last.Path != "/v1/me" || last.Header.Get("X-XAI-Token-Auth") != "" || last.Header.Get("User-Agent") != "pluxy-xai/"+version {
			t.Errorf("blocked %v: requests %v, last headers %v", blocked, paths(reqs), last.Header)
		}
	}

	spent := xaitest.New(t)
	spent.Billing = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, `{"code":"personal-team-blocked:spending-limit","error":"You have run out of credits or need a Grok subscription."}`)
	}
	q, err := quota(context.Background(), sdk.QuotaCall{Account: protocol.Account{Settings: withSettings(t, spent, map[string]any{"official_api": true}), Credential: signInAs(spent, "")}})
	if err != nil || len(q.Limits) != 1 || q.Limits[0].ID != limitAPICredits {
		t.Errorf("a sign-in whose every read says it is out of credits: %+v, %v", q, err)
	}

	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"billing refuses the token", `{"error":"bad token"}`, http.StatusUnauthorized},
		{"billing has no usage", `{}`, http.StatusOK},
	} {
		srv := xaitest.New(t)
		srv.Billing = func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/v1/me" {
				io.WriteString(w, `{"team_blocked":false}`)
				return
			}
			w.WriteHeader(tc.status)
			io.WriteString(w, tc.body)
		}
		q, err := quota(context.Background(), sdk.QuotaCall{Account: protocol.Account{Settings: withSettings(t, srv, map[string]any{"official_api": true}), Credential: signInAs(srv, "")}})
		if err != nil || q.Plan != planOfficialAPI {
			t.Errorf("%s: %+v, %v; requests %v", tc.name, q, err, paths(srv.Requests()))
		}
	}

	rejected := xaitest.New(t)
	rejected.Billing = func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"bad token"}`, http.StatusUnauthorized)
	}
	_, err = quota(context.Background(), sdk.QuotaCall{Account: protocol.Account{Settings: withSettings(t, rejected, map[string]any{"official_api": true}), Credential: signInAs(rejected, "")}})
	if e, ok := err.(*llm.Error); !ok || e.Code != llm.CodeAuth {
		t.Errorf("a sign-in that /v1/me also refuses: %v", err)
	}

	srv := xaitest.New(t)
	srv.Billing = func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"not here"}`, http.StatusNotFound)
	}
	_, err = quotaOf(t, srv, signInAs(srv, ""))
	if e, ok := err.(*llm.Error); !ok || e.Code != llm.CodeNotFound {
		t.Errorf("a proxy sign-in whose billing fails: %v", err)
	}
	for _, r := range srv.Requests() {
		if r.Path == "/v1/me" {
			t.Error("a proxy sign-in read /v1/me")
		}
	}
}

func TestQuotaLearnsFloor(t *testing.T) {
	srv := xaitest.New(t)
	srv.MinClientVersion = "1.0.99"
	q, err := quotaOf(t, srv, signInAs(srv, ""))
	if err != nil {
		t.Fatalf("quota below the floor: %v; requests %v", err, paths(srv.Requests()))
	}
	limitByID(t, q, limitWeekly)
	reqs := srv.Requests()
	var settingsAt int
	for i, r := range reqs {
		if r.Path == "/v1/settings" {
			settingsAt = i
			break
		}
	}
	if settingsAt == 0 || settingsAt+1 >= len(reqs) || reqs[settingsAt+1].Path != "/v1/billing" || reqs[settingsAt+1].Header.Get("x-grok-client-version") != "1.0.99" {
		t.Errorf("requests %v, want the refused billing, the settings, and billing again at the floor", paths(reqs))
	}
}

func TestFloorReadFailureIsRetriedLater(t *testing.T) {
	srv := xaitest.New(t)
	srv.MinClientVersion = "1.0.99"
	srv.Billing = func(w http.ResponseWriter, r *http.Request) { http.Error(w, "down", http.StatusServiceUnavailable) }
	settings := srv.Settings()
	for range 2 {
		if err := generate(context.Background(), hello(settings, signInAs(srv, "")), nil); err == nil {
			t.Fatal("a reply below the floor succeeded")
		}
	}
	if got := paths(srv.Requests()); len(got) != 3 || got[1] != "GET /v1/settings" {
		t.Errorf("requests %v, want one failed settings read for two refused replies", got)
	}
	s, _ := readSettings(settings)
	r, _ := floors.known(proxyBase(s))
	if !r.failed || time.Since(r.read) > time.Minute {
		t.Errorf("reading %+v", r)
	}
}
