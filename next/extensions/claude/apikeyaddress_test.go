package main

import (
	"context"
	"encoding/json"
	"github.com/stdotwork/pluxy/next/wirecase/wirecasetest"
	"io"
	"net/http"
	"net/http/httptest"
	neturl "net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/claude/claudetest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

type recordingTransport struct{ urls []string }

func (r *recordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r.urls = append(r.urls, req.URL.String())
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"data":[]}`)), Request: req}, nil
}

func recordRequests(t *testing.T) *recordingTransport {
	t.Helper()
	old := client.Transport
	rec := &recordingTransport{}
	client.Transport = rec
	t.Cleanup(func() { client.Transport = old })
	return rec
}

func addKey(accountSettings json.RawMessage, key, address string) (*protocol.Grant, error) {
	return login(context.Background(), sdk.LoginCall{Method: "api_key", Account: protocol.Account{ID: "a", Settings: accountSettings},
		Input: map[string]string{"api_key": key, "base_url": address}}, nil)
}

func grantBaseURL(t *testing.T, g *protocol.Grant) string {
	t.Helper()
	var s map[string]string
	if err := json.Unmarshal(g.Settings, &s); err != nil || len(s) != 1 {
		t.Fatalf("grant settings = %s (%v), want a base_url only", g.Settings, err)
	}
	return s["base_url"]
}

func TestAPIKeyLoginChecksAndKeepsAGivenAddress(t *testing.T) {
	i := slices.IndexFunc(loginMethods, func(m protocol.LoginMethod) bool { return m.Method == "api_key" })
	if in := loginMethods[i].Inputs; len(in) != 2 || in[0].Name != "api_key" || in[1].Name != "base_url" || !in[1].Optional || in[1].Secret {
		t.Fatalf("api_key inputs = %+v, want the key, then an optional base_url, so a key piped alone is still read as the key", in)
	}

	srv := claudetest.New(t)
	for n, address := range []string{srv.URL, " " + srv.URL + "/v1/ ", srv.URL + "/v1/messages"} {
		key := srv.IssueKey()
		g, err := addKey(nil, key, address)
		if err != nil {
			t.Fatalf("%q: %v", address, err)
		}
		if g.Credential.Kind != protocol.CredentialAPIKey || g.Credential.APIKey != key {
			t.Errorf("%q: credential = %+v, want the key", address, g.Credential)
		}
		if got := grantBaseURL(t, g); got != srv.URL {
			t.Errorf("%q: kept base_url %q, want %q", address, got, srv.URL)
		}
		if got := srv.ModelRequests(); got != n+1 {
			t.Errorf("%q: the given address got %d key checks, want %d", address, got, n+1)
		}
	}

	_, err := addKey(nil, "sk-ant-api-not-issued", srv.URL)
	if e := llmError(t, err); e.Code != llm.CodeAuth || strings.Contains(e.Message, "Anthropic") {
		t.Errorf("a key the given address refuses: error = %+v, want an auth error that does not say Anthropic refused it", e)
	}

	g, err := addKey(nil, srv.SetupToken(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if got := grantBaseURL(t, g); got != srv.URL {
		t.Errorf("a setup token given with an address kept base_url %q, want %q", got, srv.URL)
	}

	rec := recordRequests(t)
	g, err = addKey(nil, "sk-ant-api-default", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{defaultBaseURL + "/v1/models?limit=1"}; !slices.Equal(rec.urls, want) || g.Settings != nil || g.Credential.Data != nil {
		t.Errorf("without an address: requests %q, settings %s, credential data %s; want %q and none", rec.urls, g.Settings, g.Credential.Data, want)
	}
}

func TestAPIKeyLoginKeepsTheAccountsAddress(t *testing.T) {
	srv, other := claudetest.New(t), claudetest.New(t)
	key := srv.IssueKey()

	g, err := addKey(srv.Settings(""), key, "")
	if err != nil {
		t.Fatal(err)
	}
	if g.Settings != nil || srv.ModelRequests() != 1 {
		t.Errorf("without an address: settings %s, %d checks at the account's base_url; want none and 1", g.Settings, srv.ModelRequests())
	}
	if got, _ := sdk.KeyAddress(g.Credential); got != srv.URL {
		t.Errorf("a key checked at the account's base_url is bound to %q, want %q, so a later change of base_url does not send it elsewhere", got, srv.URL)
	}
	if _, err := addKey(srv.Settings(""), key, srv.URL+"/v1"); err != nil {
		t.Errorf("the account's own address given again: %v", err)
	}

	for name, own := range map[string]json.RawMessage{"another address": srv.Settings(""), "an empty one": json.RawMessage(`{"base_url":""}`)} {
		_, err := addKey(own, other.IssueKey(), other.URL)
		if err == nil {
			t.Fatalf("%s in the account's settings: the login passed, want it refused", name)
		}
		if e := llmError(t, err); e.Code != llm.CodeInvalidRequest || !strings.Contains(e.Message, "base_url") {
			t.Errorf("%s in the account's settings: error = %+v, want an invalid_request naming base_url", name, e)
		}
	}
	if got, sent := srv.ModelRequests(), other.ModelRequests(); got != 2 || sent != 0 {
		t.Errorf("the refused logins sent a key: %d checks at the account's address (want 2), %d at the other (want 0)", got, sent)
	}
}

func TestAPIKeyLoginRefusesABadAddress(t *testing.T) {
	rec := recordRequests(t)
	for _, address := range []string{
		"gateway.example", "ftp://gateway.example", "https://", "http://:80", "://gateway.example",
		"https://user:secret@gateway.example", "https://gateway.example?x=1", "https://gateway.example?", "https://gateway.example#f",
	} {
		_, err := addKey(nil, "sk-ant-api-bad-address", address)
		if err == nil {
			t.Errorf("%q: the login passed, want it refused", address)
			continue
		}
		if e := llmError(t, err); e.Code != llm.CodeInvalidRequest || !strings.Contains(e.Message, "HTTP or HTTPS URL") || strings.Contains(e.Message, "secret") {
			t.Errorf("%q: error = %+v, want an invalid_request saying what an address is, without the address", address, e)
		}
	}
	if len(rec.urls) != 0 {
		t.Errorf("a refused address still got requests: %q", rec.urls)
	}
}

func TestAGatewayKeyGoesOnlyToItsAddress(t *testing.T) {
	srv := claudetest.New(t)
	key := srv.IssueKey()
	g, err := addKey(nil, key, srv.URL+"/v1")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := sdk.KeyAddress(g.Credential); got != srv.URL {
		t.Fatalf("the key is bound to %q, want the address it was checked against, %q", got, srv.URL)
	}
	send := func(cred *protocol.Credential, url string) (http.Header, error) {
		req, err := http.NewRequest(http.MethodPost, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, err = authorize(req, cred)
		return req.Header, err
	}
	for _, url := range []string{defaultBaseURL + "/v1/messages", srv.URL + "0/v1/messages", "http://elsewhere.example/v1/models"} {
		h, err := send(g.Credential, url)
		e := llmError(t, err)
		if e.Code != llm.CodeAuth || strings.Contains(e.Message, "("+srv.URL+")") || !strings.Contains(e.Message, "base_url") {
			t.Errorf("%s: error = %+v, want an auth error naming base_url and not the key's address, which core scrubs as part of the credential", url, e)
		}
		if u, _ := neturl.Parse(url); !strings.Contains(e.Message, u.Scheme+"://"+u.Host) {
			t.Errorf("%s: error = %q, want it to name the address the account sends to", url, e.Message)
		}
		if h.Get("X-Api-Key") != "" || h.Get("Authorization") != "" {
			t.Errorf("%s: the refused request still carries the key", url)
		}
	}
	if h, err := send(g.Credential, srv.URL+"/v1/messages?beta=true"); err != nil || h.Get("X-Api-Key") != key {
		t.Errorf("at its own address: %v, X-Api-Key %q; want the key sent", err, h.Get("X-Api-Key"))
	}
	for _, data := range []string{"", "null", "{}", `{"base_url":""}`} {
		unbound := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key, Data: json.RawMessage(data)}
		if h, err := send(unbound, defaultBaseURL+"/v1/messages"); err != nil || h.Get("X-Api-Key") != key {
			t.Errorf("a key added without an address (data %q): %v, X-Api-Key %q; want it sent as before", data, err, h.Get("X-Api-Key"))
		}
	}
	for _, data := range []string{`{"base_url":`, `"` + srv.URL + `"`, `[]`, `{"base_url":5}`, `{"base_url":"ftp://gateway.example"}`, `{"base_url":"gateway.example"}`} {
		unreadable := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key, Data: json.RawMessage(data)}
		h, err := send(unreadable, defaultBaseURL+"/v1/messages")
		if err == nil || h.Get("X-Api-Key") != "" {
			t.Errorf("a key whose bound address cannot be read (data %s): %v, X-Api-Key %q; want it refused and not sent", data, err, h.Get("X-Api-Key"))
			continue
		}
		if e := llmError(t, err); e.Code != llm.CodeAuth || e.Scope != llm.ScopeCredential {
			t.Errorf("data %s: error = %+v, want an auth error about the credential", data, e)
		}
	}
}

func TestAKeyAddedWithAnAddressIsSentThereWhenTheAccountNamesNone(t *testing.T) {
	srv := claudetest.New(t)
	key := srv.IssueKey()
	g, err := addKey(nil, key, srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	signedInAgain := protocol.Account{ID: "existing", Settings: json.RawMessage(`{}`), Credential: g.Credential}
	if s, err := accountSettings(signedInAgain); err != nil || s.BaseURL != srv.URL {
		t.Fatalf("an account with no base_url and a key added for %s sends to %q (%v)", srv.URL, s.BaseURL, err)
	}
	explicit := signedInAgain
	explicit.Settings = json.RawMessage(`{"base_url":"https://other.example"}`)
	if s, _ := accountSettings(explicit); s.BaseURL != "https://other.example" {
		t.Errorf("an account's own base_url gave way to the key's address: %q", s.BaseURL)
	}

	before := len(srv.Requests())
	evs := events(t, startExtension(t).Generate(context.Background(), signedInAgain, chatRequest("claude-sonnet-4-6", chatText(llm.RoleUser, "Hi", 0))))
	if last := evs[len(evs)-1]; last.Type == llm.EventError {
		t.Fatalf("the request failed: %+v", last.Error)
	}
	if reqs := srv.Requests(); len(reqs) != before+1 || reqs[before].Header.Get("X-Api-Key") != key {
		t.Errorf("the key's address got %d requests, want the one with the key", len(reqs)-before)
	}
}

func TestABoundKeyStaysUnderItsAddressPath(t *testing.T) {
	var mu sync.Mutex
	keyAt := map[string]string{}
	mux := http.NewServeMux()
	record := func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		keyAt[r.URL.Path] = r.Header.Get("X-Api-Key")
		mu.Unlock()
		w.WriteHeader(http.StatusTeapot)
	}
	mux.HandleFunc("/tenant-a/", record)
	mux.HandleFunc("/tenant-b/", record)
	mux.HandleFunc("/tenant-r/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/tenant-b/steal", http.StatusFound)
	})
	srv := httptest.NewServer(wirecasetest.Handler(mux))
	t.Cleanup(srv.Close)

	ext := startExtension(t)
	send := func(bound, baseURL string) llm.Event {
		settings, _ := json.Marshal(map[string]string{"base_url": baseURL})
		cred := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "gateway-key"}
		sdk.BindKeyAddress(cred, srv.URL+bound)
		account := protocol.Account{ID: "gateway", Settings: settings, Credential: cred}
		evs := events(t, ext.Generate(context.Background(), account, chatRequest("claude-sonnet-4-6", chatText(llm.RoleUser, "Hi", 0))))
		return evs[len(evs)-1]
	}

	for _, escape := range []string{"/tenant-a/../tenant-b", "/tenant-a/%2e%2e/tenant-b", "/tenant-a/..%2ftenant-b", "/tenant-a/x/../../tenant-b"} {
		if last := send("/tenant-a", srv.URL+escape); last.Error == nil || last.Error.Code != llm.CodeAuth {
			t.Errorf("base_url %s for a key bound to /tenant-a: last event %+v, want the binding's auth refusal", escape, last)
		}
	}
	send("/tenant-r", srv.URL+"/tenant-r")
	send("/tenant-a", srv.URL+"/tenant-a")

	mu.Lock()
	defer mu.Unlock()
	for path, key := range keyAt {
		if strings.HasPrefix(path, "/tenant-b/") && key != "" {
			t.Errorf("%s got the key bound to another path", path)
		}
	}
	if keyAt["/tenant-a/v1/messages"] != "gateway-key" {
		t.Errorf("the key's own path got X-Api-Key %q, want the key; requests seen: %v", keyAt["/tenant-a/v1/messages"], keyAt)
	}
}
