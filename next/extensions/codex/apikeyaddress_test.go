package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/codex/codextest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func TestAPIKeyLoginBindsGatewayAddress(t *testing.T) {
	ts, _ := fakeUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, goodList)
	})
	g, err := loginTo(map[string]string{"api_key": "sk-gw", "base_url": ts.URL + "/v1/"})
	if err != nil {
		t.Fatal(err)
	}
	if bound, ok := sdk.KeyAddress(g.Credential); !ok || bound != ts.URL+"/v1" {
		t.Errorf("input base_url: KeyAddress = (%q, %v), want (%q, true)", bound, ok, ts.URL+"/v1")
	}

	ts404, _ := fakeUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	g, err = loginTo(map[string]string{"api_key": "sk-gw-404", "base_url": ts404.URL + "/v1"})
	if err != nil {
		t.Fatal(err)
	}
	if bound, ok := sdk.KeyAddress(g.Credential); !ok || bound != ts404.URL+"/v1" {
		t.Errorf("404 fallback base_url: KeyAddress = (%q, %v), want (%q, true)", bound, ok, ts404.URL+"/v1")
	}

	srv := codextest.New(t)
	g, err = apiKeyLoginCall(srv, srv.IssueToken("text"))
	if err != nil {
		t.Fatal(err)
	}
	if bound, ok := sdk.KeyAddress(g.Credential); !ok || bound != srv.URL+"/backend-api/codex" {
		t.Errorf("account settings base_url: KeyAddress = (%q, %v), want (%q, true)", bound, ok, srv.URL+"/backend-api/codex")
	}

	old := loginClient.Transport
	t.Cleanup(func() { loginClient.Transport = old })
	loginClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "https://api.openai.com/v1/models" {
			t.Errorf("default login checked %s", r.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(goodList)), Request: r}, nil
	})
	g, err = loginTo(map[string]string{"api_key": "sk-openai"})
	if err != nil {
		t.Fatal(err)
	}
	if g.Credential.Data != nil {
		t.Errorf("default login credential data = %s, want nil", g.Credential.Data)
	}
	if bound, ok := sdk.KeyAddress(g.Credential); !ok || bound != "" {
		t.Errorf("default login KeyAddress = (%q, %v), want (\"\", true)", bound, ok)
	}
}

func TestBoundAPIKeyGoesOnlyToItsAddress(t *testing.T) {
	const key = "sk-gateway-only-secret"
	var mu sync.Mutex
	var gatewayPaths []string
	gateway, _ := fakeUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mu.Lock()
		gatewayPaths = append(gatewayPaths, r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/v1/models":
			_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"gpt-gateway-only"}]}`)
		case "/v1/responses":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"reached gateway","type":"invalid_request_error"}}`)
		default:
			http.NotFound(w, r)
		}
	})
	other, otherCount := fakeUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	g, err := loginTo(map[string]string{"api_key": key, "base_url": gateway.URL + "/v1"})
	if err != nil {
		t.Fatal(err)
	}

	var leaked []string
	old := client.Transport
	t.Cleanup(func() { client.Transport = old })
	client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != strings.TrimPrefix(gateway.URL, "http://") && r.URL.Host != strings.TrimPrefix(other.URL, "http://") {
			mu.Lock()
			leaked = append(leaked, r.URL.String())
			mu.Unlock()
			return nil, errors.New("unexpected upstream host: " + r.URL.Host)
		}
		return old.RoundTrip(r)
	})

	for name, rawSettings := range map[string]json.RawMessage{
		"base_url null": json.RawMessage(`{"base_url":null}`),
		"no settings":   nil,
	} {
		t.Run(name, func(t *testing.T) {
			acct := protocol.Account{ID: "gw", Settings: rawSettings, Credential: g.Credential}
			req := responsesReq("gpt-gateway-only", `{"model":"gpt-gateway-only","input":"hi"}`, nil)
			err := generate(context.Background(), sdk.Call{Account: acct, Request: req}, nil)
			e := asLLMError(t, err)
			if e.Code != llm.CodeInvalidRequest || e.Message != "reached gateway" {
				t.Errorf("generate error = %+v, want request to reach gateway", e)
			}

			list, err := listModels(context.Background(), sdk.ModelsCall{Account: acct})
			if err != nil {
				t.Fatal(err)
			}
			if list.From != protocol.ModelListFromAccount || len(list.Models) == 0 || list.Models[0].ID != "gpt-gateway-only" {
				t.Errorf("listModels = from %q models %+v, want gateway's gpt-gateway-only", list.From, list.Models)
			}
		})
	}

	t.Run("other base_url refused", func(t *testing.T) {
		otherSettings, _ := json.Marshal(map[string]string{"base_url": other.URL + "/v1"})
		acct := protocol.Account{ID: "gw", Settings: otherSettings, Credential: g.Credential}
		req := responsesReq("gpt-gateway-only", `{"model":"gpt-gateway-only","input":"hi"}`, nil)
		err := generate(context.Background(), sdk.Call{Account: acct, Request: req}, nil)
		e := asLLMError(t, err)
		if e.Code != llm.CodeAuth || e.Scope != llm.ScopeCredential {
			t.Errorf("generate error = %+v, want CodeAuth on credential", e)
		}
		if strings.Contains(e.Message, gateway.URL) || strings.Contains(e.Message, key) {
			t.Errorf("error message leaked bound address or key: %q", e.Message)
		}

		list, err := listModels(context.Background(), sdk.ModelsCall{Account: acct})
		if err != nil {
			t.Fatal(err)
		}
		if list.From != protocol.ModelListFromExtension {
			t.Errorf("listModels from = %q, want built-in fallback without hitting other server", list.From)
		}
		if otherCount() != 0 {
			t.Errorf("other server saw %d requests, want 0", otherCount())
		}
	})

	t.Run("unreadable credential data refused", func(t *testing.T) {
		bad := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key, Data: json.RawMessage(`{"base_url":`)}
		acct := protocol.Account{ID: "gw", Credential: bad}
		req := responsesReq("gpt-gateway-only", `{"model":"gpt-gateway-only","input":"hi"}`, nil)
		err := generate(context.Background(), sdk.Call{Account: acct, Request: req}, nil)
		e := asLLMError(t, err)
		if e.Code != llm.CodeAuth || e.Scope != llm.ScopeCredential {
			t.Errorf("unreadable data error = %+v, want CodeAuth on credential", e)
		}
	})

	mu.Lock()
	defer mu.Unlock()
	if len(leaked) != 0 {
		t.Errorf("requests leaked to unexpected hosts: %v", leaked)
	}
	if len(gatewayPaths) != 5 {
		t.Errorf("gateway paths = %v, want 1 login + 2 generates + 2 model lists", gatewayPaths)
	}
}

func TestABoundKeyFollowsNoRedirectOutOfItsPath(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	gateway, _ := fakeUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.Path+" "+r.Header.Get("Authorization"))
		mu.Unlock()
		http.Redirect(w, r, "/tenant-b/v1/responses", http.StatusTemporaryRedirect)
	})
	cred := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-tenant-a"}
	sdk.BindKeyAddress(cred, gateway.URL+"/tenant-a/v1")
	acct := protocol.Account{ID: "gw", Credential: cred}
	_ = generate(context.Background(), sdk.Call{Account: acct, Request: responsesReq("gpt-test", `{"model":"gpt-test","input":"hi"}`, nil)}, nil)
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 || !strings.HasPrefix(seen[0], "/tenant-a/v1/responses ") {
		t.Errorf("the gateway saw %q, want only /tenant-a/v1/responses", seen)
	}
}
