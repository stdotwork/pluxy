package core

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
)

func startCoreWithAccount(t *testing.T) (*Core, http.Handler) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key",
		"extensions":{"pluxy/fake":{"accounts":[{"id":"fake-one","credential":{"kind":"api_key","api_key":"fake-upstream-key"}}]}}}`
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Start(Options{ConfigPath: path, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	return c, c.Management()
}

func TestManagementIndexListsEveryRoute(t *testing.T) {
	h, _ := startManagementCore(t, managementTestConfig)
	rec := manageCall(t, h, http.MethodGet, "/", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s/: %d %s", management.Prefix, rec.Code, rec.Body)
	}
	var idx management.IndexReply
	if err := json.Unmarshal(rec.Body.Bytes(), &idx); err != nil {
		t.Fatal(err)
	}
	if idx.ManagementAPI != management.APIVersion {
		t.Errorf("management_api = %d, want %d", idx.ManagementAPI, management.APIVersion)
	}
	has := func(method, path string) bool {
		return slices.Contains(idx.Routes, management.RouteEntry{Method: method, Path: management.Prefix + path})
	}
	for _, want := range [][2]string{{"GET", "/status"}, {"GET", "/accounts/{id}"}, {"PATCH", "/client-keys/{id}"}, {"GET", "/glance"}, {"GET", "/"}} {
		if !has(want[0], want[1]) {
			t.Errorf("the index lacks %s %s: %+v", want[0], want[1], idx.Routes)
		}
	}
	served := h.(interface{ Routes() []string }).Routes()
	if len(idx.Routes) != len(served)+1 {
		t.Errorf("the index lists %d routes, core serves %d and the index itself", len(idx.Routes), len(served))
	}
	if !slices.IsSortedFunc(idx.Routes, func(a, b management.RouteEntry) int {
		if a.Path != b.Path {
			return map[bool]int{true: -1, false: 1}[a.Path < b.Path]
		}
		return map[bool]int{true: -1, false: 1}[a.Method < b.Method]
	}) {
		t.Errorf("the index is not sorted by path and method: %+v", idx.Routes)
	}
}

func TestManagementShowAccountAndFilters(t *testing.T) {
	_, h := startCoreWithAccount(t)
	if rec := manageCall(t, h, http.MethodGet, "/accounts/nope", ""); rec.Code != http.StatusNotFound || errorCodeOf(t, rec) != "not_found" {
		t.Errorf("GET /accounts/nope: %d %s, want 404 not_found", rec.Code, rec.Body)
	}
	var one management.AccountReply
	if rec := manageCall(t, h, http.MethodGet, "/accounts/fake-one", ""); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &one) != nil || one.Account.ID != "fake-one" {
		t.Fatalf("GET /accounts/fake-one: %d %s", rec.Code, rec.Body)
	}
	count := func(query string) int {
		var r management.AccountsReply
		rec := manageCall(t, h, http.MethodGet, "/accounts"+query, "")
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &r) != nil {
			t.Fatalf("GET /accounts%s: %d %s", query, rec.Code, rec.Body)
		}
		return len(r.Accounts)
	}
	if n := count(""); n != 1 {
		t.Fatalf("GET /accounts lists %d, want 1", n)
	}
	for query, want := range map[string]int{
		"?extension=pluxy/fake":               1,
		"?extension=pluxy/other":              0,
		"?kind=key":                           1,
		"?kind=api_key":                       1,
		"?kind=subscription":                  0,
		"?health=" + one.Account.Health.State: 1,
		"?health=no_such_state":               0,
		"?extension=pluxy/fake&kind=oauth":    0,
	} {
		if got := count(query); got != want {
			t.Errorf("GET /accounts%s lists %d, want %d", query, got, want)
		}
	}
}

func TestRenamingAKeyPreservesAllowPause(t *testing.T) {
	setTestHome(t)
	for _, tc := range []struct {
		name string
		path string
		body string
		want bool
	}{
		{"allowed", "/agent-keys", `{"label":"old","allow_pause":true}`, true},
		{"ordinary", "/agent-keys", `{"label":"old"}`, false},
		{"quota", "/quota-keys", `{"label":"old"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := startCoreWith(t, managementTestConfig)
			key := sendKey(t, c, http.MethodPost, tc.path, tc.body, http.StatusCreated)
			if key.AllowPause != tc.want {
				t.Fatalf("POST allow_pause = %t, want %t", key.AllowPause, tc.want)
			}
			renamed := sendKey(t, c, http.MethodPatch, tc.path+"/"+key.ID, `{"label":"new"}`, http.StatusOK)
			list := keysOf(t, c, tc.path)
			if len(list) != 1 {
				t.Fatalf("GET returned %d keys, want 1", len(list))
			}
			for method, got := range map[string]management.ClientKey{"PATCH": renamed, "GET": list[0]} {
				if got.ID != key.ID || got.Masked != key.Masked || got.Label != "new" {
					t.Errorf("%s did not return the same key labelled new", method)
				}
				if got.AllowPause != tc.want {
					t.Errorf("%s allow_pause = %t, want %t", method, got.AllowPause, tc.want)
				}
			}
		})
	}
}

func TestUsageNamesClientKeys(t *testing.T) {
	c, h := startCoreWithAccount(t)
	var keys management.ClientKeysReply
	if rec := manageCall(t, h, http.MethodGet, "/client-keys", ""); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &keys) != nil || len(keys.Keys) != 1 {
		t.Fatalf("GET /client-keys: %d %s", rec.Code, rec.Body)
	}
	id := keys.Keys[0].ID
	if rec := manageCall(t, h, http.MethodPatch, "/client-keys/"+id, `{"label":"ci"}`); rec.Code != http.StatusOK {
		t.Fatalf("PATCH label: %d %s", rec.Code, rec.Body)
	}
	now := time.Now().UTC()
	c.usage.Add(usage.Event{Timestamp: now, Model: "m", KeyID: id})
	c.usage.Add(usage.Event{Timestamp: now, Model: "m", Package: "pluxy/some-package"})
	var u management.UsageReply
	if rec := manageCall(t, h, http.MethodGet, "/usage?by=key", ""); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &u) != nil {
		t.Fatalf("GET /usage?by=key: %d %s", rec.Code, rec.Body)
	}
	if len(u.Breakdown) != 1 || u.Breakdown[0].Name != id || u.Breakdown[0].Label != "ci" {
		t.Errorf("by=key breakdown = %+v, want the key %s labelled ci", u.Breakdown, id)
	}
	if len(u.Keys) != 1 || u.Keys[0].Label != "ci" {
		t.Errorf("keys = %+v, want the label there too", u.Keys)
	}
	if u.Requests != 2 || u.Breakdown[0].Requests != 1 {
		t.Errorf("requests = %d, key's = %d, want 2 in all and 1 with the key: a request with no client key is in no key's group", u.Requests, u.Breakdown[0].Requests)
	}
}
