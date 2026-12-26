package link

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
)

func lentIDs(t *testing.T, lent []json.RawMessage) []string {
	t.Helper()
	ids := []string{}
	for _, raw := range lent {
		var a struct{ ID string }
		if err := json.Unmarshal(raw, &a); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, a.ID)
	}
	return ids
}

func TestAnOlderDeviceGetsNoAccountWithARuleAndNoKeyWithALimit(t *testing.T) {
	p := newPair(t)
	p.home.Lend([]json.RawMessage{json.RawMessage(`{"id":"open"}`), json.RawMessage(`{"id":"ruled"}`)}, []string{"ruled-later"}, []LentKey{{ID: "ruled"}})
	p.home.Ruled([]string{"ruled", "ruled-later"})
	ends := time.Now().Add(time.Hour)
	keys := HomeKeys{Client: []HomeKey{{ID: "plain", SHA256: sumA}, {ID: "limited", SHA256: sumA, Limit: &KeyLimit{EndsAt: &ends}}}}
	p.home.ShareKeys(keys)

	for _, limits := range []bool{false, true} {
		lent, keep, lentKeys, _ := p.home.lending(nil, limits)
		sent := keysFor(nil, nil, limits)(keys).(keysMessage).HomeKeys
		wantAccounts, wantKeys, wantKeep := []string{"open"}, []string{"plain"}, 0
		if limits {
			wantAccounts, wantKeys, wantKeep = []string{"open", "ruled"}, []string{"plain", "limited"}, 1
		}
		if got := lentIDs(t, lent); !slices.Equal(got, wantAccounts) || len(keep) != wantKeep || len(lentKeys) != wantKeep {
			t.Errorf("a device that tells limits=%v gets accounts %v, keep %v, keys of %v", limits, got, keep, lentKeys)
		}
		if got := clientIDs(sent); !slices.Equal(got, wantKeys) {
			t.Errorf("a device that tells limits=%v gets client keys %v, want %v", limits, got, wantKeys)
		}
	}

	if got := p.home.heldBack(&homeConn{}, nil, nil); got == nil || *got != (management.DeviceHeldBack{Accounts: 2, Keys: 1}) {
		t.Errorf("held back from an older device = %+v", got)
	}
	if got := p.home.heldBack(&homeConn{limits: true}, nil, nil); got != nil {
		t.Errorf("held back from a device that follows the rules = %+v", got)
	}
}

func TestADeviceWithChosenAccountsIsNotToldOfTheOthersInAKeysList(t *testing.T) {
	l := &KeyLimit{Accounts: &[]string{"mine", "hidden"}}
	if got := l.forDevice(&[]string{"mine"}); !slices.Equal(*got.Accounts, []string{"mine"}) {
		t.Errorf("the key's list on the device = %v", *got.Accounts)
	}
	if !slices.Equal(*l.Accounts, []string{"mine", "hidden"}) {
		t.Errorf("the home's own list changed to %v", *l.Accounts)
	}
}

func TestAKeysLimitReachesTheDeviceAndEachSideKnowsTheOtherFollowsIt(t *testing.T) {
	p := newPair(t)
	var got keysLog
	p.node.OnKeys(got.record)
	ends := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	p.home.ShareKeys(HomeKeys{Client: []HomeKey{{ID: "k1", SHA256: sumA, Tools: []string{"codex"}, Limit: &KeyLimit{EndsAt: &ends, Accounts: &[]string{"work"}}}}})
	p.home.Ruled([]string{"work"})
	p.approve(t, p.link(t).Match)
	eventually(t, "the device gets the key and its limit", func() bool {
		k, _ := got.last()
		return len(k.Client) == 1 && k.Client[0].Limit != nil && k.Client[0].Limit.EndsAt.Equal(ends) &&
			slices.Equal(*k.Client[0].Limit.Accounts, []string{"work"}) && slices.Equal(k.Client[0].Tools, []string{"codex"})
	})
	if !p.node.HomeKeepsLimits() {
		t.Error("the device does not know that its home follows limits")
	}
	if d := list(t, p.home).Devices[0]; d.HeldBack != nil {
		t.Errorf("held back from the device = %+v", d.HeldBack)
	}
}
