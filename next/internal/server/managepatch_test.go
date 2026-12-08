package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/cred"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/protocol"
)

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
