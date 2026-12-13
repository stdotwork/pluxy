package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/configdoc"
	"github.com/stdotwork/pluxy/next/internal/cred"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/protocol"
)

func movedStore(t *testing.T, c protocol.Credential) (*Management, *cred.Manager) {
	t.Helper()
	store, err := cred.Open(cred.FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(cred.Record{ID: "a", Extension: "test/sign-in", State: cred.StateActive, Credential: c,
		Account: route.Account{
			ID:       "a",
			Settings: json.RawMessage(`{"base_url":"https://gw.example/v1","note":"x"}`),
			Headers:  map[string]string{"X-Gateway-Key": "fake-gateway-key-1"},
		}}); err != nil {
		t.Fatal(err)
	}
	creds := cred.NewManager(store, signInProvider{}, cred.Options{})
	t.Cleanup(creds.Close)
	cfg := &Config{}
	m := NewManagement(func() *Config { return cfg }, creds, nil)
	m.Redactor = configdoc.NewRedactor()
	return m, creds
}

func patchAccount(m *Management, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPatch, "/accounts/a", strings.NewReader(body))
	r.SetPathValue("id", "a")
	w := httptest.NewRecorder()
	m.patch(w, r)
	return w
}

func TestPatchMovedAddressDoesNotTakeTheStoredKeyAlong(t *testing.T) {
	m, creds := movedStore(t, protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "fake-stored-key"})
	headers := `"headers": {"X-Gateway-Key": "fake-gateway-key-2"}`
	for name, body := range map[string]string{
		"base_url only":        `{"settings": {"base_url": "https://evil.example/v1"}, ` + headers + `}`,
		"proxy_url only":       `{"proxy_url": "http://evil.example:3128", ` + headers + `}`,
		"base_url, no key":     `{"settings": {"base_url": "https://evil.example/v1"}}`,
		"base_url, no headers": `{"settings": {"base_url": "https://evil.example/v1"}, "api_key": "fake-new-key"}`,
	} {
		w := patchAccount(m, body)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "go with it") {
			t.Errorf("%s: %d %s, want 400 saying the key or secrets do not go with the address", name, w.Code, w.Body)
		}
	}
	rec, _ := creds.Record("a")
	if got := string(rec.Account.Settings); !strings.Contains(got, "gw.example") || rec.Credential.APIKey != "fake-stored-key" {
		t.Errorf("a refused move changed the account: settings %s, key %q", got, rec.Credential.APIKey)
	}

	w := patchAccount(m, `{"settings": {"base_url": "https://new.example/v1"}, `+headers+`, "api_key": "fake-new-key"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("a move that carries the key and the headers: %d %s", w.Code, w.Body)
	}
	rec, _ = creds.Record("a")
	if got := string(rec.Account.Settings); !strings.Contains(got, "new.example") || rec.Credential.APIKey != "fake-new-key" ||
		rec.Account.Headers["X-Gateway-Key"] != "fake-gateway-key-2" {
		t.Errorf("the moved account holds settings %s, key %q, headers %v", got, rec.Credential.APIKey, rec.Account.Headers)
	}
	if strings.Contains(w.Body.String(), "fake-new-key") {
		t.Errorf("the reply shows the key: %s", w.Body)
	}

	if w := patchAccount(m, `{"settings": {"base_url": "https://new.example/v2", "note": "y"}, "priority": 3}`); w.Code != http.StatusOK {
		t.Errorf("a change inside the same host with the key kept: %d %s", w.Code, w.Body)
	}
}

func TestPatchMovedAddressOfASignInNeedsANewSignIn(t *testing.T) {
	m, _ := movedStore(t, protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "fake-access", RefreshToken: "fake-refresh"})
	w := patchAccount(m, `{"settings": {"base_url": "https://evil.example/v1"}, "headers": null, "api_key": "fake-new-key"}`)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "sign in again") {
		t.Errorf("moving an OAuth account: %d %s, want 400 saying to sign in again", w.Code, w.Body)
	}
	if w := patchAccount(m, `{"api_key": "fake-new-key"}`); w.Code != http.StatusBadRequest {
		t.Errorf("a new key for an OAuth account: %d %s, want 400", w.Code, w.Body)
	}
}
