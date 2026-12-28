package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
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
	if r.core.editConfigAccount(rec, read, "a", fields) != nil {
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
	if r.core.editConfigAccount(rec, r.core.Config(), "a", map[string]json.RawMessage{"settings": json.RawMessage(`{"api_key":"fake-new-key","base_url":"https://gw.example/v1"}`)}) == nil {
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
		first := r.account(id)
		revision := first.SettingsRevision
		if id == "a" {
			r.editConfig(func(doc map[string]any) {
				a := doc["extension"].(map[string]any)["accounts"].([]any)[0].(map[string]any)
				a["credential"].(map[string]any)["api_key"] = "fake-replacement"
			})
			if err := r.core.Reload("another credential"); err != nil {
				t.Fatal(err)
			}
			current := r.account(id)
			if first.SettingsIdentity == "" || current.SettingsIdentity == "" || first.SettingsIdentity == current.SettingsIdentity || current.SignIn != "" {
				t.Fatal("a replaced config credential needs a new settings identity without a login sign-in")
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
		w = manageCall(t, r.core.Management(), http.MethodPatch, "/accounts/"+id, fmt.Sprintf(`{"pause_revision":%q,"disabled":true}`, first.PauseRevision))
		if w.Code != http.StatusConflict || errorCodeOf(t, w) != "conflict" || r.account(id).Disabled {
			t.Errorf("pause for the previous %s: %d %s", id, w.Code, w.Body)
		}
	}
}

func TestRevokingPaidUsageInvalidatesAnEarlierDraft(t *testing.T) {
	r := startEchoCore(t, nil)
	r.signedIn("local")
	m := r.core.Management()
	for _, id := range []string{"a", "local"} {
		path := "/accounts/" + id
		before := r.account(id)
		first := before.SettingsRevision
		for _, paid := range []bool{true, false} {
			w := manageCall(t, m, http.MethodPatch, path, fmt.Sprintf(`{"spend_paid_usage":%t}`, paid))
			if w.Code != http.StatusOK || r.account(id).SpendPaidUsage != paid {
				t.Fatalf("%s consent change to %t: %d %s", id, paid, w.Code, w.Body)
			}
		}
		if r.account(id).SettingsIdentity != before.SettingsIdentity {
			t.Errorf("a settings change replaced the identity of %s", id)
		}
		w := manageCall(t, m, http.MethodPatch, path, fmt.Sprintf(`{"settings_revision":%q,"spend_paid_usage":true}`, first))
		if w.Code != http.StatusConflict || errorCodeOf(t, w) != "settings_changed" || r.account(id).SpendPaidUsage {
			t.Errorf("%s accepted consent from before revocation: %d", id, w.Code)
		}
	}
}

func TestReloadingAnIdenticalAccountAfterRemovalInvalidatesItsDraft(t *testing.T) {
	r := startEchoCore(t, twoConfigAccounts)
	first := r.account("a")
	var account any
	for _, remove := range []bool{true, false} {
		r.editConfig(func(doc map[string]any) {
			x := doc["extension"].(map[string]any)
			accounts := x["accounts"].([]any)
			if remove {
				account, x["accounts"] = accounts[0], accounts[1:]
			} else {
				x["accounts"] = append(accounts, account)
			}
		})
		if err := r.core.Reload("edit accounts"); err != nil {
			t.Fatal(err)
		}
	}
	if r.account("a").SettingsIdentity == first.SettingsIdentity {
		t.Error("a replacement reused the previous account's settings identity")
	}
	w := manageCall(t, r.core.Management(), http.MethodPatch, "/accounts/a", fmt.Sprintf(`{"settings_revision":%q,"spend_paid_usage":true}`, first.SettingsRevision))
	if w.Code != http.StatusConflict || errorCodeOf(t, w) != "settings_changed" || r.account("a").SpendPaidUsage {
		t.Errorf("an identical replacement accepted old consent: %d", w.Code)
	}
}

func TestAccountPatchKeepsAnEditMadeJustBeforeTheConfigIsReplaced(t *testing.T) {
	r := startEchoCore(t, nil)
	before := r.account("a")
	path := r.core.opts.ConfigPath
	var edited []byte
	beforeConfigRename = func() {
		r.editConfig(func(doc map[string]any) {
			a := doc["extension"].(map[string]any)["accounts"].([]any)[0].(map[string]any)
			a["priority"] = 123
		})
		var err error
		edited, err = os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { beforeConfigRename = func() {} })

	body := fmt.Sprintf(`{"settings_revision":%q,"weight":3}`, before.SettingsRevision)
	w := manageCall(t, r.core.Management(), http.MethodPatch, "/accounts/a", body)
	if w.Code != http.StatusConflict || errorCodeOf(t, w) != "conflict" {
		t.Errorf("PATCH after another program saved the file = %d, want 409 conflict", w.Code)
	}
	if got, err := os.ReadFile(path); err != nil || len(edited) == 0 || !bytes.Equal(got, edited) {
		t.Errorf("the other program's edit did not survive intact: %v", err)
	}
	if got := r.account("a"); got.SettingsRevision != before.SettingsRevision || got.Weight != nil {
		t.Error("the refused change became active")
	}
	r.restart()
	if got := r.account("a"); got.Priority != 123 || got.Weight != nil {
		t.Errorf("after restart priority = %d, weight set = %t, want the editor's priority alone", got.Priority, got.Weight != nil)
	}
}

func TestAccountPatchRepliesWithItsOwnRevisionForUndo(t *testing.T) {
	r := startEchoCore(t, nil)
	first, second := r.core.Management(), r.core.Management()
	original := r.account("a")
	var saved management.Account
	write := first.EditConfigAccount
	first.EditConfigAccount = func(w http.ResponseWriter, cfg *server.Config, id string, fields map[string]json.RawMessage) *server.Config {
		committed := write(w, cfg, id, fields)
		if committed == nil {
			t.Fatal("first edit failed")
		}
		saved = r.account(id)
		body := fmt.Sprintf(`{"settings_revision":%q,"only_for":["claude-code"]}`, saved.SettingsRevision)
		if next := manageCall(t, second, http.MethodPatch, "/accounts/a", body); next.Code != http.StatusOK {
			t.Fatalf("second edit: %d %s", next.Code, next.Body)
		}
		return committed
	}
	body := fmt.Sprintf(`{"settings_revision":%q,"only_for":["codex"]}`, original.SettingsRevision)
	w := manageCall(t, first, http.MethodPatch, "/accounts/a", body)
	var reply management.AccountReply
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &reply) != nil {
		t.Fatalf("first edit: %d %s", w.Code, w.Body)
	}
	if a := reply.Account; len(a.OnlyFor) != 1 || a.OnlyFor[0] != "codex" || a.SettingsRevision != saved.SettingsRevision {
		t.Errorf("first edit returned %v with its own revision = %t", a.OnlyFor, a.SettingsRevision == saved.SettingsRevision)
	}
	undo := fmt.Sprintf(`{"settings_revision":%q,"only_for":null}`, reply.Account.SettingsRevision)
	w = manageCall(t, second, http.MethodPatch, "/accounts/a", undo)
	if a := r.account("a"); w.Code != http.StatusConflict || errorCodeOf(t, w) != "settings_changed" || len(a.OnlyFor) != 1 || a.OnlyFor[0] != "claude-code" {
		t.Errorf("Undo returned %d and left only_for = %v, want 409 and the second edit", w.Code, a.OnlyFor)
	}
}
