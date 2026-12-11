package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/cred"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/management"
)

func TestAccountSetInTheConfigAnswersInConfig(t *testing.T) {
	store, err := cred.Open(cred.FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")})
	if err != nil {
		t.Fatal(err)
	}
	creds := cred.NewManager(store, signInProvider{}, cred.Options{Reserved: func(id string) bool { return id == "cfg-acct" || id == "cfg-late" }})
	t.Cleanup(creds.Close)
	cfg := &Config{
		ManagementKey: testHash(t, "fake-right-key"),
		Extension:     ExtensionConfig{ID: "test/sign-in", Accounts: []route.Account{{ID: "cfg-acct", Extension: "test/sign-in"}}},
	}
	m := NewManagement(func() *Config { return cfg }, creds, nil)
	m.ConfigFileOnly = func() string { return "it is in config.yaml" }

	for _, c := range []struct{ method, path, body string }{
		{http.MethodPost, "/accounts", `{"id":"cfg-acct","method":"browser"}`},
		{http.MethodPost, "/accounts", `{"id":"cfg-late","method":"browser"}`},
		{http.MethodPost, "/accounts/cfg-acct/login", `{"method":"browser"}`},
		{http.MethodDelete, "/accounts/cfg-acct", ""},
		{http.MethodPost, "/accounts/cfg-acct/refresh", ""},
		{http.MethodPatch, "/accounts/cfg-acct", `{"priority":3}`},
	} {
		r := httptest.NewRequest(c.method, ManagementPrefix+c.path, strings.NewReader(c.body))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("Authorization", "Bearer fake-right-key")
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		var reply management.ErrorBody
		_ = json.Unmarshal(w.Body.Bytes(), &reply)
		if w.Code != http.StatusConflict || reply.Error.Code != "in_config" || !strings.Contains(reply.Error.Message, "set in core's config") {
			t.Errorf("%s %s %s: %d %s, want 409 in_config", c.method, c.path, c.body, w.Code, w.Body)
		}
	}

	w := httptest.NewRecorder()
	writeCredError(w, fmt.Errorf("%w: account %q is disabled", cred.ErrConflict, "x"))
	var reply management.ErrorBody
	_ = json.Unmarshal(w.Body.Bytes(), &reply)
	if w.Code != http.StatusConflict || reply.Error.Code != "conflict" {
		t.Errorf("another conflict: %d %s, want 409 conflict", w.Code, w.Body)
	}
}
