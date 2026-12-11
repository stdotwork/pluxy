package core

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/stdotwork/pluxy/next/management"
)

func TestManagementNotFoundMessages(t *testing.T) {
	setTestHome(t)
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, cfgPath, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key"}`)
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()

	for _, tc := range []struct {
		method string
		path   string
		body   string
		want   string
	}{
		{http.MethodPatch, "/accounts/nope", `{"priority":1}`, `no account "nope"`},
		{http.MethodDelete, "/accounts/nope", "", `no account "nope"`},
		{http.MethodPost, "/accounts/nope/refresh", "", `no account "nope"`},
		{http.MethodPost, "/accounts/nope/login", `{"method":"api_key"}`, `no account "nope"`},
		{http.MethodPost, "/accounts/nope/cooldown/reset", "", `no account "nope"`},
		{http.MethodGet, "/accounts/nope/models", "", `no account "nope"`},
		{http.MethodGet, "/accounts/nope/quota", "", `no account "nope"`},
		{http.MethodGet, "/accounts/nope/quota/history", "", `no account "nope"`},
		{http.MethodPost, "/accounts/nope/test", `{"model":"m"}`, `no account "nope"`},
		{http.MethodPost, "/models/refresh", `{"account":"nope"}`, `no account "nope"`},
		{http.MethodGet, "/pieces?slot=account.detail&account=nope", "", `no account "nope"`},
		{http.MethodGet, "/route?model=m&account=nope", "", `no account "nope"`},
		{http.MethodGet, "/logins/login-nope", "", `no sign-in "login-nope"`},
		{http.MethodPost, "/logins/login-nope/input", `{"input":{}}`, `no sign-in "login-nope"`},
		{http.MethodDelete, "/logins/login-nope", "", `no sign-in "login-nope"`},
		{http.MethodPost, "/client-keys/key-nope/reveal", "", `no client key "key-nope"`},
		{http.MethodPatch, "/client-keys/key-nope", `{"label":"x"}`, `no client key "key-nope"`},
		{http.MethodDelete, "/client-keys/key-nope", "", `no client key "key-nope"`},
		{http.MethodGet, "/setup/clients/claude-code/paste?key_id=key-nope", "", `no client key "key-nope"`},
		{http.MethodPost, "/setup/clients/claude-code/test", `{"key_id":"key-nope"}`, `no client key "key-nope"`},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			rec := manageCall(t, c.Management(), tc.method, tc.path, tc.body)
			var reply management.ErrorBody
			if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil ||
				rec.Code != http.StatusNotFound || reply.Error.Code != "not_found" || reply.Error.Message != tc.want {
				t.Errorf("%s %s: %d %s, want 404 not_found %q", tc.method, tc.path, rec.Code, rec.Body, tc.want)
			}
		})
	}
}
