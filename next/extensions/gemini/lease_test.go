package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/gemini/geminitest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func vertexLease(t *testing.T, srv *geminitest.Server) (stored, lease *protocol.Credential) {
	t.Helper()
	tokens = &tokenCache{entries: map[string]*tokenEntry{}}
	stored = &protocol.Credential{Kind: CredentialServiceAccount, Data: srv.ServiceAccount("proj-1", true)}
	lease, err := leaseOf(context.Background(), srv, stored)
	if err != nil {
		t.Fatal(err)
	}
	return stored, lease
}

func leaseOf(ctx context.Context, srv *geminitest.Server, stored *protocol.Credential) (*protocol.Credential, error) {
	return lease(ctx, sdk.LeaseCall{Account: protocol.Account{ID: "v", Settings: settingsFor(srv, kindVertexSA), Credential: stored}})
}

func TestVertexLeaseHoldsTokenNotKey(t *testing.T) {
	srv := geminitest.New(t)
	stored, got := vertexLease(t, srv)
	if problem := protocol.LeaseProblem(stored, got); problem != "" {
		t.Fatalf("the lease %s", problem)
	}
	var key struct {
		PrivateKey string `json:"private_key"`
	}
	_ = json.Unmarshal(stored.Data, &key)
	raw, _ := json.Marshal(got)
	if key.PrivateKey == "" || strings.Contains(string(raw), "PRIVATE KEY") || strings.Contains(string(raw), "private_key") || strings.Contains(string(raw), "token_uri") {
		t.Errorf("the lease holds key material: %s", raw)
	}
	if got.Kind != CredentialServiceAccount || got.AccessToken == "" {
		t.Errorf("lease = %s", raw)
	}
	if left := time.Until(time.Unix(got.ExpiresAt, 0)); left < 30*time.Minute || left > 2*time.Hour {
		t.Errorf("the lease's token expires in %s", left)
	}
	var data leaseData
	_ = json.Unmarshal(got.Data, &data)
	if data.ProjectID != "proj-1" || data.ClientEmail == "" {
		t.Errorf("lease data = %s", got.Data)
	}
}

func TestVertexLeaseMakesEveryCallWithoutMinting(t *testing.T) {
	srv := geminitest.New(t)
	_, got := vertexLease(t, srv)
	grants := srv.Grants()
	srv.Generate = func(w http.ResponseWriter, r *http.Request, _ geminitest.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}
	account := protocol.Account{ID: "v", Settings: settingsFor(srv, kindVertexSA), Credential: got}
	for name, run := range map[string]func() error{
		"generate": func() error {
			return generate(context.Background(), sdk.Call{Account: account, Request: llm.Request{Model: "gemini-x",
				Native: &llm.Native{Format: llm.FormatGeminiGenerate, Body: []byte(`{"contents":[]}`)}}}, nil)
		},
		"count_tokens": func() error {
			return countTokens(context.Background(), sdk.Call{Account: account, Request: llm.Request{Model: "gemini-x",
				Native: &llm.Native{Format: llm.FormatGeminiGenerate, Body: []byte(`{"contents":[]}`)}}}, nil)
		},
	} {
		before := len(srv.Requests())
		_ = run()
		reqs := srv.Requests()
		if len(reqs) != before+1 {
			t.Fatalf("%s: the upstream saw %d requests, want %d", name, len(reqs), before+1)
		}
		if r := reqs[before]; r.Kind != "vertex" || r.Project != "conformance-project" || r.Header.Get("Authorization") != "Bearer "+got.AccessToken {
			t.Errorf("%s: request = %+v", name, r)
		}
	}
	if _, err := listModels(context.Background(), sdk.ModelsCall{Account: account}); err != nil {
		t.Fatal(err)
	}
	if srv.ModelRequests() == 0 {
		t.Error("models read nothing from the upstream")
	}
	if srv.Grants() != grants {
		t.Errorf("calls with a lease minted %d tokens", srv.Grants()-grants)
	}
}

func TestVertexLeaseTokenRefusedIsAuth(t *testing.T) {
	srv := geminitest.New(t)
	_, got := vertexLease(t, srv)
	srv.Revoke(got.AccessToken)
	call := sdk.Call{
		Account: protocol.Account{ID: "v", Settings: settingsFor(srv, kindVertexSA), Credential: got},
		Request: llm.Request{Model: "gemini-x", Native: &llm.Native{Format: llm.FormatGeminiGenerate, Body: []byte(`{"contents":[]}`)}},
	}
	var e *llm.Error
	if err := generate(context.Background(), call, nil); !errors.As(err, &e) || e.Code != llm.CodeAuth {
		t.Fatalf("a refused lease token: %v, want an auth error", err)
	}
}

func TestVertexLeaseWithoutProjectNeedsSetting(t *testing.T) {
	srv := geminitest.New(t)
	lease := &protocol.Credential{Kind: CredentialServiceAccount, AccessToken: "t"}
	s := settings{Vertex: &vertexSettings{}}
	_, err := s.Vertex.resolve(context.Background(), srv.URL, lease, "gemini-x", ":generateContent")
	var e *llm.Error
	if !errors.As(err, &e) || e.Code != llm.CodeInvalidRequest {
		t.Fatalf("err = %v, want invalid_request naming vertex.project", err)
	}
}

func TestVertexLeaseNamesItsProject(t *testing.T) {
	srv := geminitest.New(t)
	lease := &protocol.Credential{Kind: CredentialServiceAccount, AccessToken: "t", Data: json.RawMessage(`{"project_id":"proj-1"}`)}
	s := settings{Vertex: &vertexSettings{}}
	got, err := s.Vertex.resolve(context.Background(), srv.URL, lease, "gemini-x", ":generateContent")
	if err != nil || !strings.Contains(got.url, "/projects/proj-1/") || got.token != "t" || got.sa != nil {
		t.Errorf("target = %+v, %v", got, err)
	}
}

func TestVertexLeaseOfLease(t *testing.T) {
	srv := geminitest.New(t)
	_, first := vertexLease(t, srv)
	grants := srv.Grants()
	again, err := leaseOf(context.Background(), srv, first)
	if err != nil {
		t.Fatal(err)
	}
	if again.AccessToken != first.AccessToken || again.ExpiresAt != first.ExpiresAt || srv.Grants() != grants {
		t.Errorf("a lease of a lease = %+v, %d new grants", again, srv.Grants()-grants)
	}
}

func TestVertexLeasesShareTheCachedToken(t *testing.T) {
	srv := geminitest.New(t)
	stored, first := vertexLease(t, srv)
	grants := srv.Grants()
	again, err := leaseOf(context.Background(), srv, stored)
	if err != nil {
		t.Fatal(err)
	}
	if again.AccessToken != first.AccessToken || again.ExpiresAt != first.ExpiresAt || srv.Grants() != grants {
		t.Errorf("a second lease of the key = %+v, %d new grants; want the first lease's token and none", again, srv.Grants()-grants)
	}
}

func TestVertexLeaseMintsWhenCachedTokenNearExpiry(t *testing.T) {
	srv := geminitest.New(t)
	tokens = &tokenCache{entries: map[string]*tokenEntry{}}
	stored := &protocol.Credential{Kind: CredentialServiceAccount, Data: srv.ServiceAccount("proj-1", true)}
	sa, err := readServiceAccount(stored.Data)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	first, err := tokens.get(ctx, sa)
	if err != nil {
		t.Fatal(err)
	}
	if srv.Grants() != 1 {
		t.Fatalf("grants after initial fetch = %d, want 1", srv.Grants())
	}
	tokens.mu.Lock()
	tokens.entries[sa.cacheKey()].expires = time.Now().Add(10 * time.Minute)
	tokens.mu.Unlock()

	reused, err := tokens.get(ctx, sa)
	if err != nil {
		t.Fatal(err)
	}
	if reused != first || srv.Grants() != 1 {
		t.Fatalf("call with 10m left: token = %q (want %q), grants = %d (want 1)", reused, first, srv.Grants())
	}

	got, err := leaseOf(ctx, srv, stored)
	if err != nil {
		t.Fatal(err)
	}
	if srv.Grants() != 2 {
		t.Fatalf("grants after lease with 10m left = %d, want 2", srv.Grants())
	}
	if got.AccessToken == first || got.AccessToken == "" {
		t.Errorf("lease token = %q, want a newly minted token distinct from %q", got.AccessToken, first)
	}
	if left := time.Until(time.Unix(got.ExpiresAt, 0)); left <= 20*time.Minute {
		t.Errorf("lease expires in %s, want more than 20m", left)
	}

	cached, err := tokens.get(ctx, sa)
	if err != nil {
		t.Fatal(err)
	}
	if cached != got.AccessToken || srv.Grants() != 2 {
		t.Errorf("after lease minted, cache gave %q (want %q) with %d grants (want 2)", cached, got.AccessToken, srv.Grants())
	}
}

func TestVertexLeaseMintFailures(t *testing.T) {
	srv := geminitest.New(t)
	tokens = &tokenCache{entries: map[string]*tokenEntry{}}
	srv.TokenDown = true
	_, err := leaseOf(context.Background(), srv, &protocol.Credential{Kind: CredentialServiceAccount, Data: srv.ServiceAccount("proj-1", true)})
	var e *llm.Error
	if !errors.As(err, &e) || e.Code != llm.CodeUnavailable {
		t.Errorf("token endpoint down: %v, want unavailable", err)
	}
	srv.TokenDown = false
	_, err = leaseOf(context.Background(), srv, &protocol.Credential{Kind: CredentialServiceAccount, Data: srv.ServiceAccount("proj-1", false)})
	if !errors.As(err, &e) || e.Code != llm.CodeAuth {
		t.Errorf("key refused: %v, want auth", err)
	}
}

func TestLeaseOfAPIKeyAndNothing(t *testing.T) {
	srv := geminitest.New(t)
	got, err := leaseOf(context.Background(), srv, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "k"})
	if err != nil || got.APIKey != "k" || got.Kind != protocol.CredentialAPIKey {
		t.Errorf("api key lease = %+v, %v", got, err)
	}
	var e *llm.Error
	if _, err := leaseOf(context.Background(), srv, nil); !errors.As(err, &e) || e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential {
		t.Errorf("no credential: %v, want unsupported credential", err)
	}
}
