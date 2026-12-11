package core

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/cred"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/management"
	"github.com/stdotwork/pluxy/next/protocol"
)

func seedLeaseStore(t *testing.T, dir string, records ...cred.Record) {
	t.Helper()
	store, err := cred.Open(cred.FileBackend{Dir: filepath.Join(dir, "credentials")})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range records {
		if _, err := store.Create(r); err != nil {
			_ = store.Close()
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestCoreDropsStaleLeasedAccountsAtStartAndOnUnlink(t *testing.T) {
	const homeA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const homeB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	makeRecords := func() []cred.Record {
		exp := time.Now().Add(time.Hour).Unix()
		return []cred.Record{
			{ID: "local", Extension: "test/ext", State: cred.StateActive, Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "local-tok", ExpiresAt: exp}},
			{ID: "lease-a", Extension: "test/ext", Home: homeA, State: cred.StateActive, Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "lease-a-tok", ExpiresAt: exp}},
			{ID: "lease-b", Extension: "test/ext", Home: homeB, State: cred.StateActive, Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "lease-b-tok", ExpiresAt: exp}},
		}
	}

	t.Run("standalone start removes all leased accounts", func(t *testing.T) {
		dir := t.TempDir()
		cfgPath := filepath.Join(dir, "config.json")
		if err := os.WriteFile(cfgPath, []byte(managementTestConfig), 0o600); err != nil {
			t.Fatal(err)
		}
		seedLeaseStore(t, dir, makeRecords()...)
		c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Stop()
		if _, ok := c.creds.Record("local"); !ok {
			t.Fatal("local account was dropped at standalone start")
		}
		for _, id := range []string{"lease-a", "lease-b"} {
			if _, ok := c.creds.Record(id); ok {
				t.Errorf("leased account %q stayed at standalone start", id)
			}
		}
	})

	t.Run("linked start keeps its home's leases, drops others, exposes source and 409 guards, and drops on unlink", func(t *testing.T) {
		dir := t.TempDir()
		cfgPath := filepath.Join(dir, "config.json")
		if err := os.WriteFile(cfgPath, []byte(managementTestConfig), 0o600); err != nil {
			t.Fatal(err)
		}
		stateDir := filepath.Join(dir, "state")
		if err := os.MkdirAll(stateDir, 0o700); err != nil {
			t.Fatal(err)
		}
		linkJSON := `{"home_id":"` + homeA + `","home_name":"home-a","name":"laptop","address":"http://127.0.0.1:1","token":"pxd_1234567890123456789012345678901234567890123456789012345678901234","core_id":"cccccccccccccccccccccccccccccccc","match":"amber-otter-maple","linked_at":"2026-12-09T00:00:00Z"}`
		if err := os.WriteFile(filepath.Join(stateDir, homeLinkFile), []byte(linkJSON), 0o600); err != nil {
			t.Fatal(err)
		}
		seedLeaseStore(t, dir, makeRecords()...)

		c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Stop()

		if _, ok := c.creds.Record("local"); !ok {
			t.Fatal("local account was dropped")
		}
		if _, ok := c.creds.Record("lease-a"); !ok {
			t.Fatal("lease-a from the linked home was dropped")
		}
		if _, ok := c.creds.Record("lease-b"); ok {
			t.Fatal("lease-b from another home stayed at start")
		}

		h := c.Management()
		rec := manageCall(t, h, http.MethodGet, "/accounts", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /accounts = %d (%s)", rec.Code, rec.Body)
		}
		var reply management.AccountsReply
		if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
			t.Fatal(err)
		}
		sources := map[string]string{}
		for _, a := range reply.Accounts {
			sources[a.ID] = a.Source
		}
		if sources["lease-a"] != "home" || sources["local"] != "login" {
			t.Fatalf("sources = %v, want lease-a=home and local=login", sources)
		}

		for _, tc := range []struct {
			method, path, body string
		}{
			{http.MethodDelete, "/accounts/lease-a", ""},
			{http.MethodPost, "/accounts/lease-a/login", `{"method":"device"}`},
			{http.MethodPost, "/accounts/lease-a/refresh", ""},
			{http.MethodPatch, "/accounts/lease-a", `{"priority":2}`},
			{http.MethodPatch, "/accounts/lease-a", `{"label":"renamed"}`},
			{http.MethodPatch, "/accounts/lease-a", `{"disabled":true,"priority":2}`},
		} {
			r := manageCall(t, h, tc.method, tc.path, tc.body)
			if r.Code != http.StatusConflict || errorCodeOf(t, r) != "conflict" {
				t.Errorf("%s %s %s = %d (%s), want 409 conflict", tc.method, tc.path, tc.body, r.Code, r.Body)
			}
		}

		if r := manageCall(t, h, http.MethodPatch, "/accounts/lease-a", `{"disabled":true}`); r.Code != http.StatusOK {
			t.Fatalf("PATCH disabled=true = %d (%s), want 200", r.Code, r.Body)
		}

		if r := manageCall(t, h, http.MethodDelete, "/link", ""); r.Code != http.StatusOK {
			t.Fatalf("DELETE /link = %d (%s), want 200", r.Code, r.Body)
		}
		if _, ok := c.creds.Record("lease-a"); ok {
			t.Fatal("lease-a stayed after unlink")
		}
		if _, ok := c.creds.Record("local"); !ok {
			t.Fatal("local account was dropped on unlink")
		}
	})
}

func linkJSONFor(home string) string {
	return `{"home_id":"` + home + `","home_name":"home","name":"laptop","address":"http://127.0.0.1:1","token":"pxd_1234567890123456789012345678901234567890123456789012345678901234","core_id":"cccccccccccccccccccccccccccccccc","match":"amber-otter-maple","linked_at":"2026-12-09T00:00:00Z"}`
}

func TestAccountCheckSkipsALeaseWhoseTokenRanOut(t *testing.T) {
	const home = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	lease := func(id string, expires time.Time) cred.Record {
		return cred.Record{ID: id, Extension: echoFakeID, Home: home, State: cred.StateActive,
			Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: id + "-tok", ExpiresAt: expires.Unix()}}
	}
	r := startEchoCoreAfter(t, nil, func(configPath string) {
		dir := filepath.Dir(configPath)
		stateDir := StateDir(configPath)
		if err := os.MkdirAll(stateDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stateDir, homeLinkFile), []byte(linkJSONFor(home)), 0o600); err != nil {
			t.Fatal(err)
		}
		seedLeaseStore(t, dir,
			lease("lease-fresh", time.Now().Add(time.Hour)),
			lease("lease-soon", time.Now().Add(time.Minute)),
			lease("lease-gone", time.Now().Add(-time.Hour)),
		)
	})
	checkOf := func(id string) *management.AccountCheck {
		rec := manageCall(t, r.core.Management(), http.MethodGet, "/accounts", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /accounts = %d (%s)", rec.Code, rec.Body)
		}
		var reply management.AccountsReply
		if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
			t.Fatal(err)
		}
		for _, a := range reply.Accounts {
			if a.ID == id {
				return a.Check
			}
		}
		t.Fatalf("no account %q in %s", id, rec.Body)
		return nil
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		if c := checkOf("lease-fresh"); c != nil && c.State == management.CheckOK {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("lease-fresh check = %+v, want ok", checkOf("lease-fresh"))
		}
		time.Sleep(50 * time.Millisecond)
	}
	for _, id := range []string{"lease-soon", "lease-gone"} {
		if c := checkOf(id); c != nil {
			t.Errorf("%s check = %+v, want none while it waits for its home", id, c)
		}
	}
	b, err := os.ReadFile(filepath.Join(r.dir, checksLog))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"lease-soon", "lease-gone"} {
		if strings.Contains(string(b), id) {
			t.Errorf("the extension was asked to check %s: %q", id, b)
		}
	}
	if !strings.Contains(string(b), "lease-fresh") {
		t.Errorf("the extension was not asked to check lease-fresh: %q", b)
	}
}

func TestARestartedDeviceHoldsALeaseOnceItRunsOut(t *testing.T) {
	const home = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	r := startEchoCoreAfter(t, nil, func(configPath string) {
		stateDir := StateDir(configPath)
		if err := os.MkdirAll(stateDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stateDir, homeLinkFile), []byte(linkJSONFor(home)), 0o600); err != nil {
			t.Fatal(err)
		}
		seedLeaseStore(t, filepath.Dir(configPath), cred.Record{ID: "lent", Extension: echoFakeID, Home: home, State: cred.StateActive,
			Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "lent-tok", ExpiresAt: time.Now().Add(2*time.Minute + 3*time.Second).Unix()}})
	})
	reach := func() route.Reach {
		s, release := r.core.acquire()
		defer release()
		return s.Router.Reach("lent")
	}
	ranOut := func() bool {
		recs := r.core.creds.Records()
		i := slices.IndexFunc(recs, func(rec cred.Record) bool { return rec.ID == "lent" })
		waiting, _ := r.core.creds.WaitingForHome(recs[i], time.Now())
		return waiting
	}
	if got := reach(); got != route.Routed && !ranOut() {
		t.Fatalf("a lease with time left reaches routing as %v at start, want routed", got)
	}
	deadline := time.Now().Add(10 * time.Second)
	for reach() != route.RoutedOnceBack {
		if time.Now().After(deadline) {
			t.Fatalf("the lease ran out and routing still has it as %v, want held", reach())
		}
		time.Sleep(50 * time.Millisecond)
	}
}
