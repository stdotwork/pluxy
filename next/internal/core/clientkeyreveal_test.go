package core

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/management"
)

func revealFrom(h http.Handler, peer, key, id string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, management.Prefix+"/client-keys/"+id+"/reveal", nil)
	req.RemoteAddr = peer
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func firstKeyID(t *testing.T, h http.Handler) string {
	t.Helper()
	rec := manageCall(t, h, http.MethodGet, "/client-keys", "")
	var keys management.ClientKeysReply
	if err := json.Unmarshal(rec.Body.Bytes(), &keys); err != nil || len(keys.Keys) != 1 {
		t.Fatalf("GET /client-keys: %d %s", rec.Code, rec.Body)
	}
	return keys.Keys[0].ID
}

func TestAClientKeyIsShownOnlyWithTheManagementKey(t *testing.T) {
	const secret = "fake-client-key-1"
	local, _ := startManagementCore(t, managementTestConfig)
	id := firstKeyID(t, local)

	rec := revealFrom(local, "127.0.0.1:1", "mgmt-key", id)
	var got management.NewClientKeyReply
	if err := json.Unmarshal(rec.Body.Bytes(), &got); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("reveal from this machine: %d %s", rec.Code, rec.Body)
	}
	if got.Value != secret || got.Key.ID != id || got.Key.Masked == secret {
		t.Errorf("reveal = %+v, want the key %q with ID %s", got, secret, id)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}

	for _, c := range []struct {
		name, peer, key, id string
		status              int
		code                string
	}{
		{"no management key", "127.0.0.1:1", "", id, http.StatusUnauthorized, "unauthorized"},
		{"a wrong management key", "127.0.0.1:1", "not-the-key", id, http.StatusUnauthorized, "unauthorized"},
		{"the client key itself", "127.0.0.1:1", secret, id, http.StatusUnauthorized, "unauthorized"},
		{"another machine while remote management is off", "192.0.2.10:1", "mgmt-key", id, http.StatusForbidden, "remote_disabled"},
		{"an ID no key has", "127.0.0.1:1", "mgmt-key", "no-such-key", http.StatusNotFound, "not_found"},
	} {
		t.Run(c.name, func(t *testing.T) {
			rec := revealFrom(local, c.peer, c.key, c.id)
			if rec.Code != c.status || errorCodeOf(t, rec) != c.code {
				t.Fatalf("reveal: %d %s, want %d %s", rec.Code, rec.Body, c.status, c.code)
			}
			if strings.Contains(rec.Body.String(), secret) {
				t.Fatalf("a refused reveal carries the key: %s", rec.Body)
			}
		})
	}

	remote, _ := startManagementCore(t, strings.Replace(managementTestConfig, `{`, `{"management_allow_remote":true,`, 1))
	rec = revealFrom(remote, "192.0.2.20:1", "mgmt-key", firstKeyID(t, remote))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), secret) {
		t.Fatalf("reveal from another machine with remote management on: %d %s", rec.Code, rec.Body)
	}
}
