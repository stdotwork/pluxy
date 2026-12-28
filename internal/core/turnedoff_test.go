package core

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/keptfile"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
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
	if private, err := testenv.PrivateFile(file); err != nil || !private {
		t.Fatalf("%s: private %v, %v", file, private, err)
	}

	r.core.Stop()
	c, err := Start(Options{ConfigPath: r.core.opts.ConfigPath})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	r.core, r.handler = c, server.NewHandler(c, c.Bindings())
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
	if _, err := off.set("gone", cred.Switch{Off: true}, func(string) bool { return false }, nil); err == nil || off.has("gone") {
		t.Fatalf("set(gone) = %v, has = %v, want an error and nothing turned off", err, off.has("gone"))
	}
}

func TestADamagedTurnedOffFileNeverTurnsAnAccountOn(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		copied, saves bool
	}{
		{name: "damaged with a good copy", content: `{"accounts": ["a"`, copied: true, saves: true},
		{name: "damaged with no copy", content: `{"accounts": ["a"`, saves: true},
		{name: "blank", content: "", saves: true},
		{name: "no format", content: `{"accounts": ["a"]}`, saves: true},
		{name: "written by a newer pluxy", content: `{"format": 1, "accounts": ["a"]}`, copied: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := startEchoCore(t, twoConfigAccounts)
			r.turn("a", true)
			r.core.Stop()
			file := filepath.Join(StateDir(r.core.opts.ConfigPath), turnedOffFileName)
			writeTestFile(t, file, tc.content)
			if !tc.copied {
				if err := os.Remove(keptfile.Copy(file)); err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
			}
			restart := func() {
				t.Helper()
				c, err := Start(Options{ConfigPath: r.core.opts.ConfigPath})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(c.Stop)
				r.core, r.handler = c, server.NewHandler(c, c.Bindings())
			}
			restart()
			if a := r.account("a"); !a.Disabled || a.Health.State != "disabled" {
				t.Fatalf("a, turned off before, is %+v", a)
			}
			if b := r.account("b"); b.Disabled != !(tc.copied && tc.saves) {
				t.Fatalf("b is %+v", b)
			}
			if told := strings.Join(r.core.stateTrouble(), "\n"); !strings.Contains(told, file) {
				t.Fatalf("the person is told %q, want it to name %s", told, file)
			}
			rec := manageCall(t, r.core.Management(), http.MethodPatch, "/accounts/b", `{"disabled": false}`)
			if !tc.saves {
				if b, _ := os.ReadFile(file); rec.Code == http.StatusOK || !strings.Contains(rec.Body.String(), turnedOffFileName) || string(b) != tc.content {
					t.Fatalf("turning b on replied %d %s, and the file holds %s", rec.Code, rec.Body, b)
				}
				return
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("turning b on: %d %s", rec.Code, rec.Body)
			}
			r.core.Stop()
			restart()
			if a, b := r.account("a"), r.account("b"); !a.Disabled || b.Disabled {
				t.Fatalf("after another restart a is %+v and b %+v, want only a off", a, b)
			}
		})
	}
}

func indentConfig(path string) {
	b, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	var out bytes.Buffer
	if err := json.Indent(&out, b, "", "  "); err != nil {
		panic(err)
	}
	if err := os.WriteFile(path, out.Bytes(), 0o600); err != nil {
		panic(err)
	}
}

func TestEditingAnAccountSetInTheConfigWritesTheFile(t *testing.T) {
	r := startEchoCoreAfter(t, twoConfigAccounts, indentConfig)
	path := r.core.opts.ConfigPath
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := r.chatStatus("p/n"); code == http.StatusOK {
		t.Fatalf("p/n is served before the change")
	}

	rec := manageCall(t, r.core.Management(), http.MethodPatch, "/accounts/a", `{"models": ["m", "n"], "prefix": "p", "priority": 3}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH a: %d %s", rec.Code, rec.Body)
	}
	var reply management.AccountReply
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil || reply.Account.Prefix != "p" || reply.Account.Priority != 3 || len(reply.Account.Models) != 2 {
		t.Fatalf("PATCH a replied %s", rec.Body)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cut := bytes.Index(before, []byte(`"id": "a"`))
	rest := bytes.Index(before, []byte(`"id": "b"`))
	if cut < 0 || rest < 0 || !bytes.HasPrefix(after, before[:cut]) {
		t.Fatalf("the file changed before account a:\n%s", after)
	}
	tail := before[bytes.LastIndexByte(before[:rest], '{'):]
	if !bytes.HasSuffix(after, tail) {
		t.Fatalf("the file changed after account a:\n%s", after)
	}
	for _, want := range []string{"\"prefix\": \"p\"", "\"priority\": 3", "\"n\""} {
		if !bytes.Contains(after, []byte(want)) {
			t.Errorf("the file lacks %s:\n%s", want, after)
		}
	}
	if code, body := r.chatStatus("p/n"); code != http.StatusOK {
		t.Fatalf("p/n after the change: %d %s", code, body)
	}

	r.core.Stop()
	c, err := Start(Options{ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	r.core, r.handler = c, server.NewHandler(c, c.Bindings())
	if a := r.account("a"); a.Prefix != "p" || a.Priority != 3 {
		t.Fatalf("after a restart a is %+v", a)
	}
	if code, body := r.chatStatus("p/n"); code != http.StatusOK {
		t.Fatalf("p/n after a restart: %d %s", code, body)
	}
}

func TestEditingAConfigAccountLeavesAFileCoreCouldNotLoad(t *testing.T) {
	r := startEchoCore(t, nil)
	path := r.core.opts.ConfigPath
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	broken := bytes.Replace(good, []byte(`"models":["m","limited"]`), []byte(`"models":["m","limited"],"max_concurrency":-4`), 1)
	if bytes.Equal(broken, good) {
		t.Fatalf("the test config changed shape: %s", good)
	}
	if err := os.WriteFile(path, broken, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.core.Reload("test"); err == nil {
		t.Fatal("a config with a negative max_concurrency loaded")
	}
	rec := manageCall(t, r.core.Management(), http.MethodPatch, "/accounts/a", `{"priority": 2}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "could not load") {
		t.Fatalf("PATCH over a hand edit core could not load: %d %s", rec.Code, rec.Body)
	}
	if now, _ := os.ReadFile(path); !bytes.Equal(now, broken) {
		t.Fatalf("the hand edit was overwritten:\n%s", now)
	}

	if err := os.WriteFile(path, bytes.Replace(good, []byte(`"m","limited"`), []byte(`"m"`), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	rec = manageCall(t, r.core.Management(), http.MethodPatch, "/accounts/a", `{"priority": 2}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "not loaded yet") {
		t.Fatalf("PATCH over a change core has not loaded: %d %s", rec.Code, rec.Body)
	}
}

func TestAConfigAccountRefusesWhatTheFileCannotTake(t *testing.T) {
	r := startEchoCore(t, nil)
	for body, code := range map[string]int{
		`{"label": "x"}`:                       http.StatusConflict,
		`{"disabled": null}`:                   http.StatusBadRequest,
		`{"disabled": true, "priority": -0.5}`: http.StatusBadRequest,
		`{"credential": {"kind": "api_key"}}`:  http.StatusBadRequest,
	} {
		rec := manageCall(t, r.core.Management(), http.MethodPatch, "/accounts/a", body)
		if rec.Code != code {
			t.Errorf("PATCH %s: %d %s, want %d", body, rec.Code, rec.Body, code)
		}
	}
	if a := r.account("a"); a.Disabled || a.Priority != 0 {
		t.Fatalf("a refused change changed a: %+v", a)
	}
}
