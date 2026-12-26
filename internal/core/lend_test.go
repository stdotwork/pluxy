package core

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/management"
)

func emptyStore(t *testing.T) *cred.Store {
	t.Helper()
	store, err := cred.Open(cred.FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func TestTheHomeKeepsAnAccountItCouldNotLeaseYetOnItsDevices(t *testing.T) {
	c := &Core{home: link.NewHome(filepath.Join(t.TempDir(), "devices.json"), link.Self{CoreID: "11111111111111111111111111111111"}), creds: cred.NewManager(emptyStore(t), nil, cred.Options{}), state: route.NewState()}
	t.Cleanup(c.home.Stop)
	l := newLender(c)
	l.loans["a"] = loan{raw: json.RawMessage(`{"id":"a"}`)}
	l.failing["b"] = "the extension is starting"
	l.notLent["c"] = "it needs a new sign-in here"
	l.publish()
	if !slices.Equal(l.kept, []string{"b"}) {
		t.Errorf("kept = %q, want [b]", l.kept)
	}
	if got, want := l.lentPublicIDs()[c.state.PublicID("b")], "b"; got != want {
		t.Errorf("the account the public ID of b maps to = %q, want %q: usage a device sends for an account the home keeps on it is stored under it", got, want)
	}
	if _, has := l.lentPublicIDs()[c.state.PublicID("c")]; has {
		t.Error("the public ID of c, an account the home does not lend, maps to an account")
	}
	want := []management.LentAccount{{ID: "a", Lent: true}, {ID: "b", Why: "your home could not make a lease of it yet: the extension is starting"},
		{ID: "c", Why: "it needs a new sign-in here"}}
	if got := l.accounts(); !slices.Equal(got, want) {
		t.Errorf("accounts = %+v, want %+v", got, want)
	}
}

func TestTheHomeStillKnowsThePublicIDOfAnAccountItNoLongerLends(t *testing.T) {
	c := &Core{home: link.NewHome(filepath.Join(t.TempDir(), "devices.json"), link.Self{CoreID: "11111111111111111111111111111111"}), creds: cred.NewManager(emptyStore(t), nil, cred.Options{}), state: route.NewState()}
	t.Cleanup(c.home.Stop)
	l := newLender(c)
	public := c.state.PublicID("a")
	l.loans["a"] = loan{raw: json.RawMessage(`{"id":"a"}`), public: public}
	l.publish()
	delete(l.loans, "a")
	l.publish()
	if len(l.accounts()) != 0 {
		t.Fatalf("accounts = %+v, want none lent", l.accounts())
	}
	if got := l.lentPublicIDs()[public]; got != "a" {
		t.Errorf("the account the public ID of a maps to = %q, want a: a device may still send usage of requests it began while a was lent", got)
	}
}

func TestTheLenderIsReadyOnceItHasPublishedItsFirstPass(t *testing.T) {
	c := &Core{home: link.NewHome(filepath.Join(t.TempDir(), "devices.json"), link.Self{CoreID: "11111111111111111111111111111111"}), creds: cred.NewManager(emptyStore(t), nil, cred.Options{}), state: route.NewState()}
	t.Cleanup(c.home.Stop)
	l := newLender(c)
	if l.awaitFirstPass(10 * time.Millisecond) {
		t.Fatal("the lender is ready before its first pass")
	}
	l.publish()
	l.publish()
	if !l.awaitFirstPass(time.Second) {
		t.Fatal("the lender is not ready after publishing its first pass")
	}
}

func TestTheHomeLendsNoMoreAccountsThanADeviceTakes(t *testing.T) {
	c := &Core{home: link.NewHome(filepath.Join(t.TempDir(), "devices.json"), link.Self{CoreID: "11111111111111111111111111111111"}), creds: cred.NewManager(emptyStore(t), nil, cred.Options{})}
	t.Cleanup(c.home.Stop)
	l := newLender(c)
	for i := range link.MaxLentAccounts + 1 {
		id := fmt.Sprintf("a%04d", i)
		l.loans[id] = loan{raw: json.RawMessage(`{"id":"` + id + `"}`)}
	}
	l.publish()
	if len(l.sent) != link.MaxLentAccounts {
		t.Fatalf("sent %d accounts, want %d", len(l.sent), link.MaxLentAccounts)
	}
	last := l.accounts()[link.MaxLentAccounts]
	if last.Lent || last.Why == "" {
		t.Errorf("the account over the limit = %+v, want not lent with a reason", last)
	}
}

func TestTheHomeTellsAProviderThatCouldNotStartFromOneTurnedOff(t *testing.T) {
	c := &Core{}
	c.cur.Store(&snapshot{exts: map[string]*host.Managed{}, failed: map[string]string{"pluxy/broken": "exited"}})
	if got := c.providerState("pluxy/broken"); got != providerDown {
		t.Errorf("a provider that could not start = %d, want down", got)
	}
	if got := c.providerState("pluxy/off"); got != providerOff {
		t.Errorf("a provider turned off = %d, want off", got)
	}
}

func TestAnAccountsNewRuleReachesDevicesWhileItsProviderDoesNotAnswer(t *testing.T) {
	r := startLendingCore(t, signIn("work"))
	l := r.core.lender
	eventually(t, 10*time.Second, "the home lends the account", func() bool { return l.lends("work") })
	lent := func() (rule []string, kept bool) {
		l.mu.Lock()
		defer l.mu.Unlock()
		for _, raw := range l.sent {
			var a lentAccount
			if json.Unmarshal(raw, &a) == nil && a.ID == "work" {
				return a.Account.OnlyFor, true
			}
		}
		return nil, slices.Contains(l.kept, "work")
	}
	s := *r.core.cur.Load()
	s.exts, s.failed = map[string]*host.Managed{}, map[string]string{echoFakeID: "exited"}
	r.core.cur.Store(&s)
	if rec := manageCall(t, r.core.Management(), http.MethodPatch, "/accounts/work", `{"only_for":["codex"]}`); rec.Code != http.StatusOK {
		t.Fatalf("PATCH = %d %s", rec.Code, rec.Body)
	}
	eventually(t, 10*time.Second, "no device keeps using the account under its old rule", func() bool {
		rule, has := lent()
		return !has || slices.Equal(rule, []string{"codex"})
	})
}

func TestALeaseTheHomeCannotRenewStillGetsTheNewRule(t *testing.T) {
	raw, err := json.Marshal(lentAccount{ID: "work", Account: route.Account{ID: "work", ProxyURL: "https://one.example.test"}, Credential: signIn("work").Credential})
	if err != nil {
		t.Fatal(err)
	}
	got, err := loan{raw: raw}.withRule(accessRule{notFor: []string{"codex"}})
	var a lentAccount
	if err != nil || json.Unmarshal(got.raw, &a) != nil {
		t.Fatal(err)
	}
	if !slices.Equal(a.Account.NotFor, []string{"codex"}) || a.Account.ProxyURL != "https://one.example.test" || a.Credential.AccessToken != "access-work" {
		t.Errorf("the lease became %+v", a)
	}
}
