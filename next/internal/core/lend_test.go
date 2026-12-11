package core

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/link"
	"github.com/stdotwork/pluxy/next/management"
)

func TestTheHomeKeepsAnAccountItCouldNotLeaseYetOnItsDevices(t *testing.T) {
	c := &Core{home: link.NewHome(filepath.Join(t.TempDir(), "devices.json"), link.Self{CoreID: "11111111111111111111111111111111"})}
	t.Cleanup(c.home.Stop)
	l := newLender(c)
	l.loans["a"] = loan{raw: json.RawMessage(`{"id":"a"}`)}
	l.failing["b"] = "the extension is starting"
	l.notLent["c"] = "it needs a new sign-in here"
	l.publish()
	if !slices.Equal(l.kept, []string{"b"}) {
		t.Errorf("kept = %q, want [b]", l.kept)
	}
	want := []management.LentAccount{{ID: "a", Lent: true}, {ID: "b", Why: "the home could not make a lease of it yet: the extension is starting"},
		{ID: "c", Why: "it needs a new sign-in here"}}
	if got := l.accounts(); !slices.Equal(got, want) {
		t.Errorf("accounts = %+v, want %+v", got, want)
	}
}

func TestTheHomeLendsNoMoreAccountsThanADeviceTakes(t *testing.T) {
	c := &Core{home: link.NewHome(filepath.Join(t.TempDir(), "devices.json"), link.Self{CoreID: "11111111111111111111111111111111"})}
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
