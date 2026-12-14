package core

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/cred"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/management"
	"github.com/stdotwork/pluxy/next/protocol"
)

var accountSecrets = []string{"fake-access-token-7f3a", "fake-refresh-token-9c2e", "fake-id-token-1d4b",
	"fake-setting-secret-5e8c", "fake-header-secret-2b6f", "fake-proxy-pass-8a1d", "fake-header-secret-later"}

func addSignedIn(t *testing.T, h historyHarness, id string) cred.Record {
	t.Helper()
	rec, err := h.core.creds.Create(cred.Record{ID: id, Extension: "test/sign-in", State: cred.StateActive,
		Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "fake-access-token-7f3a",
			RefreshToken: "fake-refresh-token-9c2e", Data: json.RawMessage(`{"id_token":"fake-id-token-1d4b"}`)},
		Account: route.Account{ID: id, Priority: 10,
			Settings: json.RawMessage(`{"region":"eu","client_secret":"fake-setting-secret-5e8c","nested":{"api_key":"fake-setting-secret-5e8c"}}`),
			Headers:  map[string]string{"X-Team": "red", "Authorization": "Bearer fake-header-secret-2b6f"},
			ProxyURL: "http://proxy-user:fake-proxy-pass-8a1d@proxy.example:3128",
		}})
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func (h historyHarness) ofKind(t *testing.T, kind string) []management.ConfigHistoryEntry {
	t.Helper()
	var out []management.ConfigHistoryEntry
	for _, e := range h.entries(t) {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

func (h historyHarness) noSecretKept(t *testing.T) {
	t.Helper()
	dir := filepath.Join(StateDir(h.path), configHistoryFolder)
	names, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join(dir, n.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range append([]string{"fake-client-key-1", "mgmt-key"}, accountSecrets...) {
			if strings.Contains(string(b), secret) {
				t.Errorf("%s holds %q:\n%s", n.Name(), secret, b)
			}
		}
	}
}

func (h historyHarness) restore(t *testing.T, id uint64, ifMatch string) (int, management.ConfigRestored, string) {
	t.Helper()
	req := fmt.Sprintf("/config/history/%d/restore", id)
	rec := h.doWith(http.MethodPost, req, "", "cli", ifMatch)
	var out management.ConfigRestored
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out, rec.Body.String()
}

func (h historyHarness) version(t *testing.T, id uint64) management.ConfigHistoryVersion {
	t.Helper()
	rec := h.do(http.MethodGet, fmt.Sprintf("/config/history/%d", id), "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET revision %d = %d (%s)", id, rec.Code, rec.Body)
	}
	var v management.ConfigHistoryVersion
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestAccountSettingsChangeIsKeptWithoutSecretsAndRestoredWithoutTouchingThem(t *testing.T) {
	h := newHistoryHarness(t)
	added := addSignedIn(t, h, "work-max")

	if rec := h.do(http.MethodPatch, "/accounts/work-max", `{"priority": 7, "label": "Work", "headers": {"X-Team": "blue", "Authorization": "Bearer fake-header-secret-later"}, "settings": {"region": "us", "client_secret": "fake-setting-secret-5e8c", "nested": {"api_key": "fake-setting-secret-5e8c"}}}`, "cli"); rec.Code != http.StatusOK {
		t.Fatalf("PATCH = %d (%s)", rec.Code, rec.Body)
	}
	got := h.ofKind(t, management.HistoryAccount)
	if len(got) != 2 {
		t.Fatalf("account entries = %+v, want the change and the settings before it", got)
	}
	change, before := got[0], got[1]
	if change.Account != "work-max" || change.By != "cli" || !change.Current || before.Current {
		t.Errorf("entries = %+v", got)
	}
	if want := "headers label priority settings"; strings.Join(change.Sections, " ") != want || change.Why != "changed headers, label, priority and 1 more" {
		t.Errorf("the change's sections %v and why %q, want %s", change.Sections, change.Why, want)
	}
	h.noSecretKept(t)

	shown := h.version(t, before.ID)
	if !strings.Contains(shown.Content, `"priority": 10`) || !strings.Contains(shown.Now, `"priority": 7`) || shown.NowHash != change.Hash {
		t.Errorf("revision shown = %+v", shown)
	}

	if code, _, body := h.restore(t, before.ID, `"sha256:0000"`); code != http.StatusPreconditionFailed {
		t.Errorf("restore with a stale If-Match = %d (%s), want 412", code, body)
	}
	code, out, body := h.restore(t, before.ID, `"`+shown.NowHash+`"`)
	if code != http.StatusOK || !out.Changed || out.Kind != management.HistoryAccount || out.Account != "work-max" {
		t.Fatalf("restore = %d (%s)", code, body)
	}
	rec, _ := h.core.creds.Record("work-max")
	a := rec.Account
	if a.Priority != 10 || rec.Named || a.Headers["X-Team"] != "red" {
		t.Errorf("after restoring, priority %d, label %q (named %v), X-Team %q; want them as they were", a.Priority, rec.Label, rec.Named, a.Headers["X-Team"])
	}
	if a.Headers["Authorization"] != "Bearer fake-header-secret-later" {
		t.Errorf("a restore changed the secret header to %q; secrets stay as they are now", a.Headers["Authorization"])
	}
	var settings map[string]any
	if err := json.Unmarshal(a.Settings, &settings); err != nil || settings["region"] != "eu" || settings["client_secret"] != "fake-setting-secret-5e8c" ||
		settings["nested"].(map[string]any)["api_key"] != "fake-setting-secret-5e8c" {
		t.Errorf("settings after restoring = %s, %v", a.Settings, err)
	}
	if a.ProxyURL != added.Account.ProxyURL {
		t.Errorf("proxy URL after restoring = %q", a.ProxyURL)
	}
	if !reflect.DeepEqual(rec.Credential, added.Credential) {
		t.Errorf("the credential changed: %+v, want %+v", rec.Credential, added.Credential)
	}
	newest := h.ofKind(t, management.HistoryAccount)[0]
	if newest.Why != fmt.Sprintf("restored revision %d", before.ID) || newest.By != "cli" || !newest.Current {
		t.Errorf("newest entry after a restore = %+v", newest)
	}
	h.noSecretKept(t)

	if code, out, body := h.restore(t, newest.ID, ""); code != http.StatusOK || out.Changed {
		t.Errorf("restoring what the account has now = %d (%s), want 200 and changed false", code, body)
	}
}

func TestRestoringAnAccountThatIsGoneChangesNothingAndSaysSo(t *testing.T) {
	h := newHistoryHarness(t)
	addSignedIn(t, h, "gone")
	if rec := h.do(http.MethodPatch, "/accounts/gone", `{"priority": 3}`, "panel"); rec.Code != http.StatusOK {
		t.Fatalf("PATCH = %d (%s)", rec.Code, rec.Body)
	}
	before := h.ofKind(t, management.HistoryAccount)[1]
	if rec := h.do(http.MethodDelete, "/accounts/gone", "", "panel"); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE = %d (%s)", rec.Code, rec.Body)
	}
	if v := h.version(t, before.ID); !v.Gone || v.Now != "" {
		t.Errorf("a gone account's revision = %+v, want gone", v)
	}
	code, _, body := h.restore(t, before.ID, "")
	if code != http.StatusConflict || !strings.Contains(body, `"message":"account \"gone\" was removed after this revision was kept, so nothing was put back"`) {
		t.Errorf("restore = %d (%s), want 409 saying the account was removed", code, body)
	}

	addSignedIn(t, h, "gone")
	code, _, body = h.restore(t, before.ID, "")
	if rec, _ := h.core.creds.Record("gone"); code != http.StatusConflict || rec.Account.Priority != 10 {
		t.Errorf("restore onto an account added again with the same ID = %d (%s), priority %d; want 409 and the new account untouched", code, body, rec.Account.Priority)
	}
}

func TestRestoringAnAccountNeverMovesItsKeyToAnotherAddress(t *testing.T) {
	h := newHistoryHarness(t)
	if _, err := h.core.creds.Create(cred.Record{ID: "keyed", Extension: "test/key", State: cred.StateActive,
		Credential: protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "fake-api-key-3c9d"},
		Account:    route.Account{ID: "keyed", Settings: json.RawMessage(`{"base_url":"https://one.example/v1"}`)}}); err != nil {
		t.Fatal(err)
	}
	if rec := h.do(http.MethodPatch, "/accounts/keyed", `{"settings": {"base_url": "https://two.example/v1"}, "api_key": "fake-api-key-4e1a"}`, "cli"); rec.Code != http.StatusOK {
		t.Fatalf("PATCH = %d (%s)", rec.Code, rec.Body)
	}
	before := h.ofKind(t, management.HistoryAccount)[1]
	code, _, body := h.restore(t, before.ID, "")
	rec, _ := h.core.creds.Record("keyed")
	if code != http.StatusConflict || !strings.Contains(string(rec.Account.Settings), "two.example") || rec.Credential.APIKey != "fake-api-key-4e1a" {
		t.Errorf("restore = %d (%s), settings %s; want 409 and nothing changed", code, body, rec.Account.Settings)
	}
}

func TestAppearanceChangeIsKeptAndRestored(t *testing.T) {
	h := newHistoryHarness(t)
	if rec := h.do(http.MethodPatch, "/appearance", `{"mode": "light", "layout": {"nav": "rail"}}`, "app"); rec.Code != http.StatusOK {
		t.Fatalf("PATCH = %d (%s)", rec.Code, rec.Body)
	}
	if rec := h.do(http.MethodPatch, "/appearance", `{"mode": "dark", "density": "0.8"}`, "panel"); rec.Code != http.StatusOK {
		t.Fatalf("PATCH = %d (%s)", rec.Code, rec.Body)
	}
	got := h.ofKind(t, management.HistoryAppearance)
	if len(got) != 3 || got[0].By != "panel" || got[0].Why != "changed density, mode" || !got[0].Current {
		t.Fatalf("appearance entries = %+v", got)
	}
	light := got[1]
	if code, _, body := h.restore(t, light.ID, `"sha256:0000"`); code != http.StatusPreconditionFailed {
		t.Errorf("restore with a stale If-Match = %d (%s), want 412", code, body)
	}
	code, out, body := h.restore(t, light.ID, "")
	if code != http.StatusOK || !out.Changed || out.Kind != management.HistoryAppearance {
		t.Fatalf("restore = %d (%s)", code, body)
	}
	a := h.core.appearance.view("")
	if a.Mode != "light" || a.Density != "" || a.Layout["nav"] != "rail" {
		t.Errorf("appearance after restoring = %+v, want light, no density, rail", a)
	}
	if code, _, body := h.restore(t, got[2].ID, ""); code != http.StatusOK {
		t.Fatalf("restore of the look before any change = %d (%s)", code, body)
	}
	if a := h.core.appearance.view(""); a.Mode != "" || len(a.Layout) != 0 {
		t.Errorf("appearance after restoring the first = %+v, want the theme's own", a)
	}
}

func TestHistoryKeepsFiftyConfigRevisionsAndFiftyOtherEntries(t *testing.T) {
	h := newHistoryHarness(t)
	for i := range configHistoryKeep + 5 {
		mode := "light"
		if i%2 == 1 {
			mode = "dark"
		}
		if rec := h.do(http.MethodPatch, "/appearance", `{"mode": "`+mode+`"}`, "panel"); rec.Code != http.StatusOK {
			t.Fatalf("PATCH = %d (%s)", rec.Code, rec.Body)
		}
	}
	h.mark(t, "cli", "after")
	entries := h.entries(t)
	config := h.ofKind(t, management.HistoryConfig)
	look := h.ofKind(t, management.HistoryAppearance)
	if len(config) != 2 || len(look) != configHistoryKeep || len(entries) != configHistoryKeep+2 {
		t.Fatalf("kept %d config revisions and %d appearance entries; want the 2 config ones and %d", len(config), len(look), configHistoryKeep)
	}
	for range configHistoryKeep {
		h.mark(t, "cli", fmt.Sprint(len(h.entries(t))))
	}
	if n := len(h.ofKind(t, management.HistoryConfig)); n != configHistoryKeep {
		t.Errorf("kept %d config revisions, want %d", n, configHistoryKeep)
	}
	if n := len(h.ofKind(t, management.HistoryAppearance)); n != configHistoryKeep {
		t.Errorf("config revisions pushed out appearance entries: %d left, want %d", n, configHistoryKeep)
	}
	dir := filepath.Join(StateDir(h.path), configHistoryFolder)
	names, err := os.ReadDir(dir)
	if err != nil || len(names) != 2*configHistoryKeep {
		t.Fatalf("history folder holds %d files, %v; want %d", len(names), err, 2*configHistoryKeep)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(dir)
		if err != nil || fi.Mode().Perm() != 0o700 {
			t.Errorf("the history folder's mode = %v, %v; want 0700", fi.Mode(), err)
		}
		for _, n := range names {
			fi, err := os.Stat(filepath.Join(dir, n.Name()))
			if err != nil || fi.Mode().Perm() != 0o600 {
				t.Errorf("%s's mode = %v, %v; want 0600", n.Name(), fi.Mode(), err)
			}
		}
	}
	again := openConfigHistory(StateDir(h.path))
	if list := again.list(func(string, string) string { return "" }); len(list) != 2*configHistoryKeep {
		t.Errorf("reading the folder again gives %d entries, want %d", len(list), 2*configHistoryKeep)
	}
}
