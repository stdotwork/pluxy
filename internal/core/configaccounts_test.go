package core

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestEditConfigAccountRefusesAnAccountReadBeforeAReload(t *testing.T) {
	r := startEchoCore(t, func(doc map[string]any) {
		acct := doc["extension"].(map[string]any)["accounts"].([]any)[0].(map[string]any)
		acct["settings"] = map[string]any{"api_key": "fake-old-key"}
	})
	read := r.core.Config()

	path := r.core.opts.ConfigPath
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(b), "fake-old-key", "fake-new-key", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.core.reload(false, "test: hand edit"); err != nil {
		t.Fatal(err)
	}
	if r.core.Config() == read {
		t.Fatal("the edit was not loaded")
	}

	fields := map[string]json.RawMessage{"settings": json.RawMessage(`{"api_key":"fake-old-key","base_url":"https://gw.example/v1"}`)}
	rec := httptest.NewRecorder()
	if r.core.editConfigAccount(rec, read, "a", fields) {
		t.Fatal("the edit went through on an account read before the reload")
	}
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"conflict"`) {
		t.Fatalf("reply %d %s, want 409 conflict", rec.Code, rec.Body)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "fake-new-key") || strings.Contains(string(got), "fake-old-key") || strings.Contains(string(got), "gw.example") {
		t.Fatalf("the file was changed: %s", got)
	}

	rec = httptest.NewRecorder()
	if !r.core.editConfigAccount(rec, r.core.Config(), "a", map[string]json.RawMessage{"settings": json.RawMessage(`{"api_key":"fake-new-key","base_url":"https://gw.example/v1"}`)}) {
		t.Fatalf("the edit on a current read was refused: %d %s", rec.Code, rec.Body)
	}
	if got, _ := os.ReadFile(path); !strings.Contains(string(got), "gw.example") || !strings.Contains(string(got), "fake-new-key") {
		t.Fatalf("the file after a current edit: %s", got)
	}
}

func TestAccountSettingsRevisionProtectsTheAccountThatWasRead(t *testing.T) {
	r := startEchoCore(t, twoConfigAccounts)
	r.signedIn("local")
	m := r.core.Management()
	for i, id := range []string{"a", "local"} {
		t.Run(id, func(t *testing.T) {
			path := "/accounts/" + id
			revision := r.account(id).SettingsRevision
			if revision == "" {
				t.Fatal("the account list gave no settings revision")
			}
			if w := manageCall(t, m, http.MethodPatch, "/accounts/b", fmt.Sprintf(`{"priority":%d}`, i+1)); w.Code != http.StatusOK {
				t.Fatalf("edit of another account: %d %s", w.Code, w.Body)
			}
			edit := func(fields string) *httptest.ResponseRecorder {
				return manageCall(t, m, http.MethodPatch, path, fmt.Sprintf(`{"settings_revision":%q,%s}`, revision, fields))
			}
			if w := edit(`"priority":0`); w.Code != http.StatusOK || r.account(id).SettingsRevision != revision {
				t.Fatalf("unchanged settings after unrelated reload: %d %s", w.Code, w.Body)
			}
			if w := edit(`"only_for":["codex"],"spend_paid_usage":true`); w.Code != http.StatusOK {
				t.Fatalf("current edit: %d %s", w.Code, w.Body)
			}
			before := r.account(id)
			if w := edit(`"only_for":null,"spend_paid_usage":false,"priority":9`); w.Code != http.StatusConflict || errorCodeOf(t, w) != "settings_changed" {
				t.Fatalf("stale edit: %d %s", w.Code, w.Body)
			}
			if got := r.account(id); got.SettingsRevision != before.SettingsRevision || got.Version != before.Version || got.Priority != 0 || len(got.OnlyFor) != 1 || got.OnlyFor[0] != "codex" || !got.SpendPaidUsage {
				t.Fatal("the stale edit changed the account")
			}
		})
	}
	r.restart()
	for _, id := range []string{"a", "local"} {
		if got := r.account(id); got.Priority != 0 || len(got.OnlyFor) != 1 || got.OnlyFor[0] != "codex" || !got.SpendPaidUsage {
			t.Errorf("the first edit of %s did not survive a restart", id)
		}
	}
}

func TestAccountSettingsRevisionRejectsAReplacementWithTheSameID(t *testing.T) {
	r := startEchoCore(t, nil)
	r.signedIn("local")
	for _, id := range []string{"a", "local"} {
		revision := r.account(id).SettingsRevision
		if id == "a" {
			r.editConfig(func(doc map[string]any) {
				a := doc["extension"].(map[string]any)["accounts"].([]any)[0].(map[string]any)
				a["credential"].(map[string]any)["api_key"] = "fake-replacement"
			})
			if err := r.core.Reload("another credential"); err != nil {
				t.Fatal(err)
			}
		} else {
			if err := r.core.creds.Remove(id); err != nil {
				t.Fatal(err)
			}
			r.signedIn(id)
		}
		w := manageCall(t, r.core.Management(), http.MethodPatch, "/accounts/"+id, fmt.Sprintf(`{"settings_revision":%q,"spend_paid_usage":true}`, revision))
		if w.Code != http.StatusConflict || errorCodeOf(t, w) != "settings_changed" || r.account(id).SpendPaidUsage {
			t.Errorf("consent for the previous %s: %d %s", id, w.Code, w.Body)
		}
	}
}
