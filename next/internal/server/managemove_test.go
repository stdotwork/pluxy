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
	return movedStoreWith(t, c, `{"base_url":"https://gw.example/v1","note":"x"}`)
}

func movedStoreWith(t *testing.T, c protocol.Credential, settings string) (*Management, *cred.Manager) {
	t.Helper()
	store, err := cred.Open(cred.FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(cred.Record{ID: "a", Extension: "test/sign-in", State: cred.StateActive, Credential: c,
		Account: route.Account{
			ID:       "a",
			Settings: json.RawMessage(settings),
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

func TestPatchMovedAddressRefusesAPaddedPlaceholder(t *testing.T) {
	m, creds := movedStore(t, protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "fake-stored-key"})
	ph := m.Redactor.Headers(map[string]string{"X-Gateway-Key": "fake-gateway-key-1"})["X-Gateway-Key"]
	for _, padded := range []string{" " + ph + " ", "\t" + ph, ph + "\n"} {
		body := `{"settings": {"base_url": "https://evil.example/v1"}, "api_key": "fake-new-key", "headers": {"X-Gateway-Key": ` + mustJSON(padded) + `}}`
		if w := patchAccount(m, body); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "go with it") {
			t.Errorf("a header placeholder padded as %q: %d %s, want 400", padded, w.Code, w.Body)
		}
	}
	if rec, _ := creds.Record("a"); rec.Account.Headers["X-Gateway-Key"] != "fake-gateway-key-1" || !strings.Contains(string(rec.Account.Settings), "gw.example") {
		t.Errorf("a refused move changed the account: %v %s", rec.Account.Headers, rec.Account.Settings)
	}
}

func TestPatchMovedAddressKeepsNoShortSettingsSecret(t *testing.T) {
	m, creds := movedStoreWith(t, protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "fake-stored-key"},
		`{"base_url":"https://gw.example/v1","api_key":"abc"}`)
	w := patchAccount(m, `{"proxy_url": "http://evil.example:3128", "api_key": "fake-new-key", "headers": {"X-Gateway-Key": "fake-gateway-key-2"}}`)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "settings") {
		t.Errorf("moving the proxy and leaving a 3-byte settings secret in place: %d %s, want 400 asking for settings", w.Code, w.Body)
	}
	if rec, _ := creds.Record("a"); rec.Account.ProxyURL != "" {
		t.Errorf("the refused move set the proxy %q", rec.Account.ProxyURL)
	}
}

func TestPatchMovedAddressOfAKeyBoundToItsAddress(t *testing.T) {
	m, creds := movedStore(t, protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "fake-stored-key",
		Data: json.RawMessage(`{"base_url":"https://gw.example/v1"}`)})
	headers := `"headers": {"X-Gateway-Key": "fake-gateway-key-2"}`
	for name, body := range map[string]string{
		"moved to another gateway": `{"settings": {"base_url": "https://new.example/v1"}, ` + headers + `, "api_key": "fake-new-key"}`,
		"base_url taken away":      `{"settings": {"note": "x"}, ` + headers + `, "api_key": "fake-new-key"}`,
	} {
		if w := patchAccount(m, body); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "bound") {
			t.Errorf("%s: %d %s, want 400 saying the key is bound to its address", name, w.Code, w.Body)
		}
	}
	if rec, _ := creds.Record("a"); rec.Credential.APIKey != "fake-stored-key" {
		t.Errorf("the key became %q", rec.Credential.APIKey)
	}
	if w := patchAccount(m, `{"api_key": "fake-new-key"}`); w.Code != http.StatusOK {
		t.Errorf("a new key at the same address: %d %s", w.Code, w.Body)
	}
	if rec, _ := creds.Record("a"); rec.Credential.APIKey != "fake-new-key" || !strings.Contains(string(rec.Credential.Data), "gw.example") {
		t.Errorf("the key is %q with data %s, want the new key still bound to gw.example", rec.Credential.APIKey, rec.Credential.Data)
	}
}

func TestPatchMovedAddressByAFoldedKeyNeedsTheKey(t *testing.T) {
	m, creds := movedStore(t, protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "fake-stored-key"})
	headers := `"headers": {"X-Gateway-Key": "fake-gateway-key-2"}`
	for name, settings := range map[string]string{
		"an alias beside base_url": `{"base_url": "https://gw.example/v1", "ba\u017fe_url": "https://evil.example/v1"}`,
		"only the alias":           `{"BA\u017fE_URL": "https://evil.example/v1"}`,
	} {
		w := patchAccount(m, `{"settings": `+settings+`, `+headers+`}`)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "go with it") {
			t.Errorf("%s: %d %s, want 400", name, w.Code, w.Body)
		}
	}
	if rec, _ := creds.Record("a"); strings.Contains(string(rec.Account.Settings), "evil") {
		t.Errorf("the settings became %s", rec.Account.Settings)
	}
}
