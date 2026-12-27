package core

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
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
	files := 0
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		files++
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, secret := range append([]string{"fake-client-key-1", "mgmt-key"}, accountSecrets...) {
			if strings.Contains(string(b), secret) {
				t.Errorf("%s holds %q:\n%s", path, secret, b)
			}
		}
		return nil
	})
	if err != nil || files == 0 {
		t.Fatalf("reading the history: %d files, %v", files, err)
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
	if v := h.version(t, before.ID); !v.Gone {
		t.Errorf("a revision of an account removed and added again with the same ID = %+v, want gone", v)
	}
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
	var refused struct {
		Error struct{ Message string } `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &refused); err != nil {
		t.Fatal(err)
	}
	if msg := refused.Error.Message; strings.HasPrefix(msg, "invalid request") || strings.Contains(msg, "send the key again") ||
		!strings.Contains(msg, "another address") || !strings.Contains(msg, "pluxy account set keyed") || !strings.Contains(msg, "api_key=-") {
		t.Errorf("the refusal says %q; want what was refused and how to move the account with its key", msg)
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
	files := 0
	for _, folder := range []string{dir, filepath.Join(dir, settingsHistoryFolder)} {
		names, err := os.ReadDir(folder)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" {
			fi, err := os.Stat(folder)
			if err != nil || fi.Mode().Perm() != 0o700 {
				t.Errorf("%s's mode = %v, %v; want 0700", folder, fi.Mode(), err)
			}
		}
		for _, n := range names {
			if n.IsDir() {
				continue
			}
			files++
			fi, err := os.Stat(filepath.Join(folder, n.Name()))
			if runtime.GOOS != "windows" && (err != nil || fi.Mode().Perm() != 0o600) {
				t.Errorf("%s's mode = %v, %v; want 0600", n.Name(), fi.Mode(), err)
			}
		}
	}
	if files != 2*configHistoryKeep {
		t.Fatalf("history folders hold %d files; want %d", files, 2*configHistoryKeep)
	}
	again := openConfigHistory(StateDir(h.path))
	if list := again.list(func(string, string) string { return "" }); len(list) != 2*configHistoryKeep {
		t.Errorf("reading the folder again gives %d entries, want %d", len(list), 2*configHistoryKeep)
	}
}

func baseLoaderIDs(t *testing.T, dir string) []uint64 {
	t.Helper()
	names, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var ids []uint64
	for _, n := range names {
		id, err := strconv.ParseUint(strings.TrimSuffix(n.Name(), ".json"), 10, 64)
		if err != nil || !strings.HasSuffix(n.Name(), ".json") || n.Name() != fmt.Sprintf("%08d.json", id) {
			continue
		}
		ids = append(ids, id)
	}
	return ids
}

func TestAnOlderPluxyWritesItsConfigVersionsBesideTheOtherEntriesAndChangesNoneOfThem(t *testing.T) {
	h := newHistoryHarness(t)
	addSignedIn(t, h, "work-max")
	h.mark(t, "cli", "one")
	for i := range 10 {
		if rec := h.do(http.MethodPatch, "/accounts/work-max", fmt.Sprintf(`{"priority": %d}`, i+1), "cli"); rec.Code != http.StatusOK {
			t.Fatalf("PATCH = %d (%s)", rec.Code, rec.Body)
		}
	}
	config := h.ofKind(t, management.HistoryConfig)
	accounts := h.ofKind(t, management.HistoryAccount)
	if len(accounts) != 11 || accounts[len(accounts)-1].ID != settingsIDBase+1 {
		t.Fatalf("account entries = %d, the first %d; want 11 from %d", len(accounts), accounts[len(accounts)-1].ID, settingsIDBase+1)
	}
	dir := filepath.Join(StateDir(h.path), configHistoryFolder)
	older := baseLoaderIDs(t, dir)
	if len(older) != len(config) {
		t.Fatalf("an older pluxy would read %d versions from %s, want only the %d config versions", len(older), dir, len(config))
	}
	for _, id := range older {
		b, err := os.ReadFile(filepath.Join(dir, historyName(id)))
		if err != nil {
			t.Fatal(err)
		}
		var f historyFile
		if err := json.Unmarshal(b, &f); err != nil || f.Kind != "" {
			t.Errorf("an older pluxy would read %s as a config version: kind %q, %v", historyName(id), f.Kind, err)
		}
	}

	next := slices.Max(older) + 1
	writeByOlder(t, StateDir(h.path), next, next+1, next+2)
	if n := len(baseLoaderIDs(t, dir)); n != len(config)+3 {
		t.Errorf("an older pluxy now reads %d versions, want its %d config versions only", n, len(config)+3)
	}
	again := openConfigHistory(StateDir(h.path))
	list := again.list(func(string, string) string { return "" })
	got := map[uint64]string{}
	for _, e := range list {
		if _, twice := got[e.ID]; twice {
			t.Errorf("ID %d is listed twice", e.ID)
		}
		got[e.ID] = e.Kind
		if _, err := again.get(e.ID); err != nil {
			t.Errorf("entry %d (%s) is listed but cannot be read", e.ID, e.Kind)
		}
	}
	for _, e := range append(config, accounts...) {
		if got[e.ID] != e.Kind {
			t.Errorf("entry %d (%s) is %q after an older pluxy ran; want it kept under its ID", e.ID, e.Kind, got[e.ID])
		}
	}
	for _, id := range []uint64{next, next + 1, next + 2} {
		if f, err := again.get(id); err != nil || f.Why != fmt.Sprint("marker older ", id) {
			t.Errorf("version %d = %+v, want the one the older pluxy wrote", id, f)
		}
	}
	if len(list) != len(config)+len(accounts)+3 {
		t.Errorf("%d entries listed, want %d", len(list), len(config)+len(accounts)+3)
	}
}

func TestAnAccountNowSetInTheConfigFileIsNotRestored(t *testing.T) {
	h := newHistoryHarness(t)
	addSignedIn(t, h, "dup")
	if rec := h.do(http.MethodPatch, "/accounts/dup", `{"priority": 3}`, "cli"); rec.Code != http.StatusOK {
		t.Fatalf("PATCH = %d (%s)", rec.Code, rec.Body)
	}
	before := h.ofKind(t, management.HistoryAccount)[1]
	err := h.core.writeConfig("cli", nil, "add dup", func(cur []byte) ([]byte, error) {
		var doc map[string]any
		if err := json.Unmarshal(cur, &doc); err != nil {
			return nil, err
		}
		doc["extensions"] = map[string]any{"test/sign-in": map[string]any{"accounts": []any{map[string]any{"id": "dup", "credential": map[string]any{"kind": "api_key", "api_key": "fake-config-key-6b2d"}}}}}
		return json.Marshal(doc)
	})
	if err != nil {
		t.Fatal(err)
	}
	if v := h.version(t, before.ID); !v.Gone {
		t.Errorf("a revision of an account now set in the config file = %+v, want gone", v)
	}
	code, _, body := h.restore(t, before.ID, "")
	if rec, _ := h.core.creds.Record("dup"); code != http.StatusConflict || !strings.Contains(body, "set in the config file now") || rec.Account.Priority != 3 {
		t.Errorf("restore = %d (%s), priority %d; want 409 and nothing changed", code, body, rec.Account.Priority)
	}
}

func TestRestoringALentAccountPutsBackOnlyWhetherItIsOff(t *testing.T) {
	h := newHistoryHarness(t)
	const home = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if err := h.core.creds.SetLeaseHome(home); err != nil {
		t.Fatal(err)
	}
	if _, err := h.core.creds.PutLeased(home, cred.Record{ID: "lent", Extension: "test/sign-in", Home: home, State: cred.StateActive,
		Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "fake-lent-token-4c1e", ExpiresAt: time.Now().Add(time.Hour).Unix()},
		Account:    route.Account{ID: "lent", Priority: 4}}); err != nil {
		t.Fatal(err)
	}
	if rec := h.do(http.MethodPatch, "/accounts/lent", `{"disabled": true}`, "panel"); rec.Code != http.StatusOK {
		t.Fatalf("PATCH = %d (%s)", rec.Code, rec.Body)
	}
	got := h.ofKind(t, management.HistoryAccount)
	if len(got) != 2 {
		t.Fatalf("entries = %+v", got)
	}
	shown := h.version(t, got[1].ID)
	if code, _, body := h.restore(t, got[1].ID, `"sha256:0000"`); code != http.StatusPreconditionFailed {
		t.Errorf("restore with a stale If-Match = %d (%s), want 412", code, body)
	}
	if rec, _ := h.core.creds.Record("lent"); !rec.Disabled {
		t.Errorf("a refused restore turned the account on")
	}
	code, out, body := h.restore(t, got[1].ID, `"`+shown.NowHash+`"`)
	rec, _ := h.core.creds.Record("lent")
	if code != http.StatusOK || !out.Changed || rec.Disabled || len(out.Notes) != 1 || !strings.Contains(out.Notes[0], "lent by its home") {
		t.Errorf("restore = %d (%s), disabled %v; want it on again and a note", code, body, rec.Disabled)
	}
	h.noSecretKept(t)
}

func TestRestoringSettingsWithAListSecretThatIsGoneStillPutsBackTheRest(t *testing.T) {
	h := newHistoryHarness(t)
	if _, err := h.core.creds.Create(cred.Record{ID: "pooled", Extension: "test/sign-in", State: cred.StateActive,
		Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "fake-access-token-7f3a"},
		Account:    route.Account{ID: "pooled", Settings: json.RawMessage(`{"region":"eu","pool":[{"api_key":"fake-setting-secret-5e8c"}]}`)}}); err != nil {
		t.Fatal(err)
	}
	if rec := h.do(http.MethodPatch, "/accounts/pooled", `{"settings": null}`, "cli"); rec.Code != http.StatusOK {
		t.Fatalf("PATCH = %d (%s)", rec.Code, rec.Body)
	}
	before := h.ofKind(t, management.HistoryAccount)[1]
	code, out, body := h.restore(t, before.ID, "")
	rec, _ := h.core.creds.Record("pooled")
	if code != http.StatusOK || !out.Changed || string(rec.Account.Settings) != `{"region":"eu"}` {
		t.Errorf("restore = %d (%s), settings %s; want region back", code, body, rec.Account.Settings)
	}
	if len(out.Notes) != 1 || !strings.Contains(out.Notes[0], "setting pool") || !strings.Contains(out.Notes[0], "list stays out") {
		t.Errorf("notes = %q, want one saying the pool list stays out", out.Notes)
	}
	h.noSecretKept(t)
}

func looks(n int) [][]byte {
	out := make([][]byte, n)
	for i := range out {
		out[i] = fmt.Appendf(nil, `{"density":"%d"}`, i)
	}
	return out
}

func writeByOlder(t *testing.T, stateDir string, ids ...uint64) {
	t.Helper()
	for _, id := range ids {
		f := historyFile{ID: id, At: time.Now().UTC(), By: "cli", Why: fmt.Sprint("marker older ", id), Hash: fmt.Sprint("sha256:older-", id), Format: "json", Content: `{"marker":"older"}`}
		b, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stateDir, configHistoryFolder, historyName(id)), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func lookEntries(h *configHistory) []management.ConfigHistoryEntry {
	var out []management.ConfigHistoryEntry
	for _, e := range h.list(func(string, string) string { return "" }) {
		if e.Kind == management.HistoryAppearance {
			out = append(out, e)
		}
	}
	return out
}

func setAt(t *testing.T, h *configHistory, id uint64, at time.Time) {
	t.Helper()
	f, err := h.get(id)
	if err != nil {
		t.Fatalf("entry %d is not kept", id)
	}
	f.At = at
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.path(f.kind(), id), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAClockGoingBackwardChangesNoIDAndPruningGoesByID(t *testing.T) {
	state := t.TempDir()
	h := openConfigHistory(state)
	steps := looks(60)
	for i := 1; i < 5; i++ {
		why := "changed density"
		if i == 4 {
			why = fmt.Sprint("restored revision ", settingsIDBase+3)
		}
		h.recordChange(management.HistoryAppearance, "", steps[i-1], steps[i], "panel", why, []string{"density"})
	}
	start := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for i, offset := range []int{0, 1, 5, 2, 3} {
		setAt(t, h, settingsIDBase+1+uint64(i), start.Add(time.Duration(offset)*time.Second))
	}

	again := openConfigHistory(state)
	listed := lookEntries(again)
	var ids []uint64
	for _, e := range listed {
		ids = append(ids, e.ID)
	}
	if want := []uint64{settingsIDBase + 3, settingsIDBase + 5, settingsIDBase + 4, settingsIDBase + 2, settingsIDBase + 1}; !slices.Equal(ids, want) {
		t.Errorf("listed %v, want %v: newest first by time, IDs as they were made", ids, want)
	}
	restored, err := again.get(settingsIDBase + 5)
	if f, readErr := again.get(settingsIDBase + 3); err != nil || readErr != nil || restored.Why != fmt.Sprint("restored revision ", f.ID) {
		t.Errorf("%q no longer names the entry it restored", restored.Why)
	}

	for i := 5; i < 60; i++ {
		again.recordChange(management.HistoryAppearance, "", steps[i-1], steps[i], "panel", "changed density", []string{"density"})
	}
	kept := lookEntries(again)
	if len(kept) != configHistoryKeep {
		t.Fatalf("kept %d appearance entries, want %d", len(kept), configHistoryKeep)
	}
	lowest := slices.MinFunc(kept, byID).ID
	if made := uint64(5 + 55); lowest != settingsIDBase+made-configHistoryKeep+1 {
		t.Errorf("the lowest ID kept is %d, want the %d highest of %d entries kept", lowest, configHistoryKeep, made)
	}
	if newest := again.newestLocked(management.HistoryAppearance, ""); newest == nil || newest.Hash != fileHash(steps[59]) || newest.ID != settingsIDBase+60 {
		t.Errorf("the newest appearance entry = %+v, want the last change", newest)
	}
}
