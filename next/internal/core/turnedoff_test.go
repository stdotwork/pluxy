package core

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/internal/usage"
	"github.com/stdotwork/pluxy/next/management"
)

func twoConfigAccounts(doc map[string]any) {
	ext := doc["extension"].(map[string]any)
	ext["accounts"] = append(ext["accounts"].([]any), map[string]any{
		"id": "b", "models": []string{"m"}, "credential": map[string]any{"kind": "api_key", "api_key": "sk-fake-9876543210"},
	})
}

func (r *rulesCore) turn(id string, off bool) *management.Account {
	r.t.Helper()
	body, _ := json.Marshal(map[string]bool{"disabled": off})
	rec := manageCall(r.t, r.core.Management(), http.MethodPatch, "/accounts/"+id, string(body))
	if rec.Code != http.StatusOK {
		r.t.Fatalf("PATCH /accounts/%s %s: %d %s", id, body, rec.Code, rec.Body)
	}
	var reply management.AccountReply
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
		r.t.Fatal(err)
	}
	return &reply.Account
}

func (r *rulesCore) servedBy(n int) map[string]int {
	r.t.Helper()
	before := r.usageEvents()
	for range n {
		r.chat()
	}
	served := map[string]int{}
	for _, e := range r.usageEvents()[len(before):] {
		served[e.Account]++
	}
	return served
}

func (r *rulesCore) usageEvents() []usage.Event {
	r.t.Helper()
	rec := manageCall(r.t, r.core.Management(), http.MethodGet, "/usage/events?after=0&limit=1000", "")
	var reply management.UsageEventsReply
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
		r.t.Fatal(err)
	}
	return reply.Events
}

func (r *rulesCore) chatStatus(model string) (int, string) {
	r.t.Helper()
	body := `{"model":"` + model + `","messages":[{"role":"user","content":"hi"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer fake-client-key-1")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.handler.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func TestTurningOffAnAccountSetInTheConfig(t *testing.T) {
	r := startEchoCore(t, twoConfigAccounts)
	sub := r.core.Events().Subscribe([]string{management.EventAccountChanged}, "")
	defer sub.Close()

	a := r.turn("a", true)
	if !a.Disabled || a.Health.State != "disabled" || a.Source != "config" {
		t.Fatalf("PATCH disabled:true replied %+v, health %+v", a, a.Health)
	}
	changed, _ := awaitEvent[management.AccountChanged](t, sub, management.EventAccountChanged)
	if changed.ID != "a" || changed.OldState != "ok" || changed.State != "disabled" {
		t.Fatalf("event = %+v, want a: ok → disabled", changed)
	}
	if shown := r.account("a"); !shown.Disabled || shown.Health.State != "disabled" {
		t.Fatalf("GET /accounts shows a as %+v", shown)
	}
	if got := r.servedBy(4); len(got) != 1 || got["b"] != 4 {
		t.Fatalf("with a turned off, requests were served by %v, want only b", got)
	}

	b := r.turn("b", true)
	if !b.Disabled {
		t.Fatalf("b not turned off: %+v", b)
	}
	if code, body := r.chatStatus("m"); code == http.StatusOK || !strings.Contains(body, "is turned off") {
		t.Fatalf("with every account turned off, chat answered %d %s, want a refusal that says so", code, body)
	}

	if a := r.turn("a", false); a.Disabled || a.Health.State != "ok" {
		t.Fatalf("PATCH disabled:false replied %+v, health %+v", a, a.Health)
	}
	if got := r.servedBy(3); len(got) != 1 || got["a"] != 3 {
		t.Fatalf("with only a turned on, requests were served by %v, want only a", got)
	}
}

func TestAnAccountTurnedOffStaysOffAcrossReloadAndRestart(t *testing.T) {
	r := startEchoCore(t, twoConfigAccounts)
	r.turn("a", true)

	if err := r.core.Reload("test"); err != nil {
		t.Fatal(err)
	}
	if a := r.account("a"); !a.Disabled || a.Health.State != "disabled" {
		t.Fatalf("after a reload a is %+v", a)
	}
	if got := r.servedBy(2); len(got) != 1 || got["b"] != 2 {
		t.Fatalf("after a reload requests were served by %v, want only b", got)
	}

	file := filepath.Join(StateDir(r.core.opts.ConfigPath), turnedOffFileName)
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var saved turnedOffFile
	if err := json.Unmarshal(b, &saved); err != nil || saved.Format == nil || *saved.Format != 0 || len(saved.Accounts) != 1 || saved.Accounts[0] != "a" {
		t.Fatalf("%s holds %s (%v), want format 0 and [a]", file, b, err)
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("%s: %v %v, want mode 0600", file, info, err)
	}

	r.core.Stop()
	c, err := Start(Options{ConfigPath: r.core.opts.ConfigPath})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	r.core, r.handler = c, server.NewHandler(c)
	if a := r.account("a"); !a.Disabled || a.Health.State != "disabled" {
		t.Fatalf("after a restart a is %+v", a)
	}
	if got := r.servedBy(2); len(got) != 1 || got["b"] != 2 {
		t.Fatalf("after a restart requests were served by %v, want only b", got)
	}

	r.turn("a", false)
	b, err = os.ReadFile(file)
	if err != nil || json.Unmarshal(b, &saved) != nil || len(saved.Accounts) != 0 || !strings.Contains(string(b), `"accounts": []`) {
		t.Fatalf("%s holds %s (%v) after turning a on, want an empty list of accounts", file, b, err)
	}
}

func TestTheTurnedOffFileDropsAnAccountTheConfigNoLongerHas(t *testing.T) {
	r := startEchoCore(t, twoConfigAccounts)
	r.turn("b", true)
	r.editConfig(func(doc map[string]any) {
		ext := doc["extension"].(map[string]any)
		ext["accounts"] = ext["accounts"].([]any)[:1]
	})
	if err := r.core.Reload("test"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(StateDir(r.core.opts.ConfigPath), turnedOffFileName))
	if err != nil {
		t.Fatal(err)
	}
	var saved turnedOffFile
	if err := json.Unmarshal(b, &saved); err != nil || len(saved.Accounts) != 0 {
		t.Fatalf("after b left the config the file holds %s (%v), want no accounts", b, err)
	}

	r.editConfig(twoConfigAccounts)
	if err := r.core.Reload("test"); err != nil {
		t.Fatal(err)
	}
	if a := r.account("b"); a.Disabled || a.Health.State != "ok" {
		t.Fatalf("b added to the config again is %+v, want on", a)
	}
}

func TestTurningOffAnAccountTheConfigDoesNotHaveIsRefused(t *testing.T) {
	off := newTurnedOff(t.TempDir())
	if err := off.set("gone", true, func(string) bool { return false }); err == nil || off.has("gone") {
		t.Fatalf("set(gone) = %v, has = %v, want an error and nothing turned off", err, off.has("gone"))
	}
}

func TestAnUnreadableTurnedOffFileLeavesEveryAccountOn(t *testing.T) {
	for name, content := range map[string]string{
		"not JSON":       `{"accounts": ["a"`,
		"no format":      `{"accounts": ["a"]}`,
		"null format":    `{"format": null, "accounts": ["a"]}`,
		"a later format": `{"format": 1, "accounts": ["a"]}`,
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, turnedOffFileName), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if newTurnedOff(dir).has("a") {
			t.Errorf("%s: %s turned a off", name, content)
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, turnedOffFileName), []byte(`{"format": 0, "accounts": ["a"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if !newTurnedOff(dir).has("a") {
		t.Error("format 0 did not turn a off")
	}
}

func TestAConfigAccountStillRefusesOtherChanges(t *testing.T) {
	r := startEchoCore(t, nil)
	for _, body := range []string{`{"priority": 2}`, `{"disabled": true, "priority": 2}`, `{"disabled": null}`, `{"label": "x"}`} {
		rec := manageCall(t, r.core.Management(), http.MethodPatch, "/accounts/a", body)
		if rec.Code != http.StatusConflict || errorCodeOf(t, rec) != "conflict" {
			t.Errorf("PATCH %s: %d %s, want 409 conflict", body, rec.Code, rec.Body)
		}
	}
	if a := r.account("a"); a.Disabled {
		t.Fatalf("a refused change turned a off: %+v", a)
	}
}
