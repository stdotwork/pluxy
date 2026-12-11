package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk/sdktest"
)

func TestSetAuthSendsAGatewayKeyInBothHeaders(t *testing.T) {
	const key = "gw-key-0001"
	h := http.Header{}
	if err := setAuth(h, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key}, true); err != nil {
		t.Fatal(err)
	}
	if h.Get("X-Api-Key") != key || h.Get("Authorization") != "Bearer "+key {
		t.Errorf("headers = %v, want the key in X-Api-Key and as a bearer", h)
	}
	if got := h.Get("Anthropic-Beta"); got != "" {
		t.Errorf("Anthropic-Beta = %q, want none: a gateway key is not a login", got)
	}
	for _, c := range []*protocol.Credential{
		{Kind: protocol.CredentialOAuth, AccessToken: "access"},
		{Kind: protocol.CredentialAPIKey, APIKey: "sk-ant-oat01-setup"},
	} {
		h := http.Header{}
		if err := setAuth(h, c, true); err != nil || h.Get("X-Api-Key") != "" || h.Get("Anthropic-Beta") != oauthBeta {
			t.Errorf("a login at a gateway: headers %v, %v; want a bearer with the oauth beta only", h, err)
		}
	}
}

func TestAuthorizeSendsAKeyInBothHeadersOnlyOffAnthropic(t *testing.T) {
	cred := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "key-0001"}
	for _, c := range []struct {
		url    string
		bearer bool
	}{
		{"https://api.anthropic.com/v1/messages", false},
		{"https://gateway.example/v1/messages", true},
		{"http://127.0.0.1:9/v1/messages", true},
		{"https://user:pass@api.anthropic.com/v1/messages", true},
	} {
		req, _ := http.NewRequest(http.MethodPost, c.url, nil)
		req, err := authorize(req, cred)
		if err != nil {
			t.Fatalf("%s: %v", c.url, err)
		}
		if req.Header.Get("X-Api-Key") != cred.APIKey || (req.Header.Get("Authorization") != "") != c.bearer {
			t.Errorf("%s: headers %v, want X-Api-Key and a bearer only when %v", c.url, req.Header, c.bearer)
		}
	}
}

func bearerOnlyGateway(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer gw-key-0001" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"authentication_error","message":"missing bearer token"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"type":"model","id":"gw-model"}],"has_more":false}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestAKeyForABearerOnlyGatewayIsAcceptedWhenAdded(t *testing.T) {
	t.Setenv(protocol.EnvTestLoginHosts, "1")
	srv := bearerOnlyGateway(t)
	g, err := addKey(nil, "gw-key-0001", srv.URL)
	if err != nil || g == nil || g.Credential.APIKey != "gw-key-0001" {
		t.Fatalf("adding the key = %+v, %v; want it accepted", g, err)
	}
	_, err = addKey(nil, "gw-key-wrong", srv.URL)
	sdktest.WantError(t, err, llm.CodeAuth, false)
	if err != nil && !strings.Contains(err.Error(), "refused") {
		t.Errorf("a wrong key: %v, want it refused", err)
	}
}
