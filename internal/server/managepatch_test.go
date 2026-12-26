package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestTurningAnAccountOnAndKeepingItHereNeverOffersItToTheHome(t *testing.T) {
	store, err := cred.Open(cred.FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(cred.Record{ID: "a", Extension: "test/sign-in", State: cred.StateActive, Disabled: true, ToHome: "home-1",
		Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "fake-access"}}); err != nil {
		t.Fatal(err)
	}
	creds := cred.NewManager(store, signInProvider{}, cred.Options{})
	t.Cleanup(creds.Close)
	if err := creds.SetLeaseHome("home-1"); err != nil {
		t.Fatal(err)
	}
	offered := false
	creds.OnChange(func() {
		rec, _ := creds.Record("a")
		offered = offered || !rec.Disabled && rec.ToHome != ""
	})
	cfg := &Config{ManagementKey: testHash(t, "fake-right-key")}
	m := NewManagement(func() *Config { return cfg }, creds, nil)

	r := httptest.NewRequest(http.MethodPatch, ManagementPrefix+"/accounts/a", strings.NewReader(`{"disabled": false, "only_here": true}`))
	r.RemoteAddr = "127.0.0.1:1234"
	r.Header.Set("Authorization", "Bearer fake-right-key")
	w := httptest.NewRecorder()
	m.ServeHTTP(w, r)

	if rec, _ := store.Get("a"); w.Code != http.StatusOK || rec.Disabled || rec.ToHome != "" {
		t.Fatalf("PATCH = %d %s; the account is %+v, want it on and kept here", w.Code, w.Body, rec)
	}
	if offered {
		t.Error("the account was on and marked for the home at once, so it could have gone")
	}
}

func TestPatchAccountReportsAFailingSecondStep(t *testing.T) {
	store, err := cred.Open(cred.FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(cred.Record{ID: "a", Extension: "test/sign-in", State: cred.StateActive,
		Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "fake-access"}}); err != nil {
		t.Fatal(err)
	}
	creds := cred.NewManager(store, signInProvider{}, cred.Options{})
	t.Cleanup(creds.Close)
	cfg := &Config{ManagementKey: testHash(t, "fake-right-key")}
	m := NewManagement(func() *Config { return cfg }, creds, nil)

	runs := 0
	patchFields["test_changes_under_us"] = func(a *route.Account, raw json.RawMessage) error {
		runs++
		if runs > 1 {
			return errors.New("the account changed since it was checked")
		}
		return unmarshalSet(raw, &a.Priority)
	}
	t.Cleanup(func() { delete(patchFields, "test_changes_under_us") })

	r := httptest.NewRequest(http.MethodPatch, ManagementPrefix+"/accounts/a", strings.NewReader(`{"test_changes_under_us": 7}`))
	r.RemoteAddr = "127.0.0.1:1234"
	r.Header.Set("Authorization", "Bearer fake-right-key")
	w := httptest.NewRecorder()
	m.ServeHTTP(w, r)

	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"code":"conflict"`) ||
		!strings.Contains(w.Body.String(), "the account changed since it was checked") {
		t.Errorf("PATCH whose change fails when applied = %d %s, want 409 conflict naming the failure", w.Code, w.Body)
	}
	if runs != 2 {
		t.Fatalf("the change ran %d times, want the check and the write", runs)
	}
	if rec, _ := store.Get("a"); rec.Account.Priority != 0 {
		t.Errorf("the failed PATCH still wrote priority %d", rec.Account.Priority)
	}
}

func TestPatchAccountChangesOnlyTheSignInAndHomeItNames(t *testing.T) {
	store, err := cred.Open(cred.FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")})
	if err != nil {
		t.Fatal(err)
	}
	made, err := store.Create(cred.Record{ID: "a", Extension: "test/sign-in", State: cred.StateActive,
		Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "fake-access"}})
	if err != nil {
		t.Fatal(err)
	}
	creds := cred.NewManager(store, signInProvider{}, cred.Options{})
	t.Cleanup(creds.Close)
	if err := creds.SetLeaseHome("home-1"); err != nil {
		t.Fatal(err)
	}
	cfg := &Config{ManagementKey: testHash(t, "fake-right-key")}
	m := NewManagement(func() *Config { return cfg }, creds, nil)
	signIn := `"sign_in": "` + made.SignInID() + `"`
	for _, tc := range []struct {
		name, body string
		status     int
		toHome     string
	}{
		{"another sign-in", `{"only_here": false, "only_if": {"sign_in": "00ff", "home": "home-1"}}`, http.StatusPreconditionFailed, ""},
		{"another home", `{"only_here": false, "only_if": {` + signIn + `, "home": "home-2"}}`, http.StatusPreconditionFailed, ""},
		{"no sign-in", `{"only_here": false, "only_if": {"home": "home-1"}}`, http.StatusBadRequest, ""},
		{"null", `{"only_here": false, "only_if": null}`, http.StatusBadRequest, ""},
		{"a condition this core does not know", `{"only_here": false, "only_if": {` + signIn + `, "label": "x"}}`, http.StatusBadRequest, ""},
		{"without only_here", `{"only_if": {` + signIn + `}}`, http.StatusBadRequest, ""},
		{"with another change", `{"only_here": false, "disabled": true, "only_if": {` + signIn + `}}`, http.StatusBadRequest, ""},
		{"the sign-in and home it has", `{"only_here": false, "only_if": {` + signIn + `, "home": "home-1"}}`, http.StatusOK, "home-1"},
	} {
		r := httptest.NewRequest(http.MethodPatch, ManagementPrefix+"/accounts/a", strings.NewReader(tc.body))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("Authorization", "Bearer fake-right-key")
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		if rec, _ := store.Get("a"); w.Code != tc.status || rec.ToHome != tc.toHome || rec.Disabled {
			t.Errorf("%s: PATCH = %d %s, going to %q, off %v; want %d and %q", tc.name, w.Code, w.Body, rec.ToHome, rec.Disabled, tc.status, tc.toHome)
		}
	}
}
