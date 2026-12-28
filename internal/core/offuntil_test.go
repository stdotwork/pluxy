package core

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func (r *rulesCore) turnOffUntil(id string, until time.Time) management.Account {
	r.t.Helper()
	body := fmt.Sprintf(`{"disabled":true,"disabled_until":%q}`, until.Format(time.RFC3339Nano))
	rec := manageCall(r.t, r.core.Management(), http.MethodPatch, "/accounts/"+id, body)
	var reply management.AccountReply
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &reply) != nil {
		r.t.Fatalf("PATCH /accounts/%s %s: %d %s", id, body, rec.Code, rec.Body)
	}
	return reply.Account
}

func (r *rulesCore) restart() {
	r.t.Helper()
	r.core.Stop()
	c, err := Start(Options{ConfigPath: r.core.opts.ConfigPath})
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(c.Stop)
	r.core, r.handler = c, server.NewHandler(c, c.Bindings())
}

func (r *rulesCore) signedIn(id string) {
	r.t.Helper()
	acct := r.core.cur.Load().Config.Accounts()[0]
	acct.ID, acct.Credential = id, nil
	if _, err := r.core.creds.Create(cred.Record{ID: id, Extension: acct.Extension, State: cred.StateActive, Account: acct,
		Credential: protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-fake-" + id}}); err != nil {
		r.t.Fatal(err)
	}
}

func TestAnAccountTurnedOffUntilATimeComesBackByItself(t *testing.T) {
	r := startEchoCore(t, twoConfigAccounts)
	r.signedIn("signed-in")
	later := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	for _, id := range []string{"a", "signed-in"} {
		if a := r.turnOffUntil(id, later); !a.Disabled || a.DisabledUntil == nil || !a.DisabledUntil.Equal(later) || a.Health.Until == nil {
			t.Fatalf("%s turned off until %s is %+v", id, later, a)
		}
	}
	r.restart()
	sub := r.core.events.Subscribe([]string{management.EventAccountChanged}, "")
	defer sub.Close()
	for _, id := range []string{"a", "signed-in"} {
		if a := r.account(id); !a.Disabled || a.DisabledUntil == nil || !a.DisabledUntil.Equal(later) {
			t.Fatalf("after a restart %s is %+v", id, a)
		}
		r.turnOffUntil(id, time.Now().Add(300*time.Millisecond))
	}
	told := map[string]bool{}
	for deadline := time.After(10 * time.Second); len(told) < 2; {
		select {
		case e := <-sub.Events():
			var change management.AccountChanged
			if e.Type == management.EventAccountChanged && json.Unmarshal(e.Data, &change) == nil && change.TurnedBackOn {
				told[change.ID] = true
			}
		case <-deadline:
			t.Fatalf("told of %v, want both accounts back", told)
		}
	}
	for _, id := range []string{"a", "signed-in"} {
		if a := r.account(id); a.Disabled || a.DisabledUntil != nil {
			t.Errorf("%s is %+v after its time", id, a)
		}
	}
}

func TestAnAccountDueWhileCoreWasStoppedIsOnAfterStart(t *testing.T) {
	r := startEchoCore(t, twoConfigAccounts)
	r.signedIn("signed-in")
	soon := time.Now().Add(5 * time.Second)
	r.turnOffUntil("a", soon)
	r.turnOffUntil("signed-in", soon)
	r.core.Stop()
	time.Sleep(time.Until(soon))
	r.restart()
	for deadline := time.Now().Add(10 * time.Second); r.account("a").Disabled || r.account("signed-in").Disabled; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("an account due while core was stopped is still off")
		}
	}
}

func TestTurningAnAccountOnOrOffAgainForgetsItsTime(t *testing.T) {
	r := startEchoCore(t, twoConfigAccounts)
	r.turnOffUntil("a", time.Now().Add(time.Hour))
	if a := r.turn("a", true); !a.Disabled || a.DisabledUntil != nil {
		t.Errorf("turned off without a time a is %+v", a)
	}
	for _, body := range []string{
		`{"disabled":false,"disabled_until":"2999-01-01T00:00:00Z"}`,
		`{"disabled":true,"disabled_until":"2001-01-01T00:00:00Z"}`,
		`{"disabled":true,"disabled_until":"tomorrow"}`,
		`{"disabled_until":"2999-01-01T00:00:00Z"}`,
	} {
		if rec := manageCall(t, r.core.Management(), http.MethodPatch, "/accounts/a", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", body, rec.Code, rec.Body)
		}
	}
}

func TestPauseUndoKeepsANewerPauseAtTheSameTime(t *testing.T) {
	r := startEchoCore(t, nil)
	r.signedIn("local")
	m := r.core.Management()
	for _, id := range []string{"a", "local"} {
		for _, timed := range []bool{false, true} {
			until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
			pause := func() management.Account {
				if timed {
					return r.turnOffUntil(id, until)
				}
				return *r.turn(id, true)
			}
			first := pause()
			if first.PauseRevision == "" || pause().PauseRevision != first.PauseRevision {
				t.Fatalf("%s needs a stable revision for an unchanged pause", id)
			}
			if timed {
				if back, failed := r.core.turnOnDue(m, until); failed || !back[id] {
					t.Fatalf("%s stayed paused after the deadline", id)
				}
			} else {
				r.turn(id, false)
			}
			newer := pause()
			if newer.SettingsRevision != first.SettingsRevision {
				t.Fatalf("%s pause invalidated a settings draft", id)
			}
			undo := func(a management.Account) int {
				body := fmt.Sprintf(`{"disabled":false,"pause_revision":%q}`, a.PauseRevision)
				return manageCall(t, m, http.MethodPatch, "/accounts/"+id, body).Code
			}
			if code := undo(first); code != http.StatusConflict || !r.account(id).Disabled || r.account(id).PauseRevision != newer.PauseRevision {
				t.Errorf("%s timed=%t: stale Undo returned %d, want 409 and the later pause intact", id, timed, code)
			}
			if code := undo(newer); code != http.StatusOK || r.account(id).Disabled {
				t.Errorf("%s timed=%t: current Undo returned %d, want the account on", id, timed, code)
			}
		}
	}
}

func TestPauseUndoUsesTheRevisionCommittedBeforeAnotherPause(t *testing.T) {
	r := startEchoCore(t, nil)
	m := r.core.Management()
	write := m.TurnOff
	var saved string
	m.TurnOff = func(id string, turn cred.Switch, check func(cred.Switch) error) (cred.Switch, error) {
		committed, err := write(id, turn, check)
		if err != nil {
			t.Fatal(err)
		}
		saved = r.account(id).PauseRevision
		r.turn(id, false)
		r.turn(id, true)
		return committed, nil
	}
	body := fmt.Sprintf(`{"disabled":true,"pause_revision":%q}`, r.account("a").PauseRevision)
	w := manageCall(t, m, http.MethodPatch, "/accounts/a", body)
	var reply management.AccountReply
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.Account.PauseRevision != saved {
		t.Fatalf("pause did not return its own revision, status %d", w.Code)
	}
	undo := fmt.Sprintf(`{"disabled":false,"pause_revision":%q}`, reply.Account.PauseRevision)
	w = manageCall(t, r.core.Management(), http.MethodPatch, "/accounts/a", undo)
	if w.Code != http.StatusConflict || errorCodeOf(t, w) != "conflict" || !r.account("a").Disabled {
		t.Fatalf("Undo returned %d, want 409 and the second pause intact", w.Code)
	}
}
