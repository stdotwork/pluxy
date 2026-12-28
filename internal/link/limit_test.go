package link

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func idsOf(set []string) []string {
	out := []string{}
	for _, raw := range set {
		var a struct{ ID string }
		_ = json.Unmarshal([]byte(raw), &a)
		out = append(out, a.ID)
	}
	return out
}

func lendWorkAndPlay(h *Home) {
	h.Lend([]json.RawMessage{json.RawMessage(`{"id":"play"}`), json.RawMessage(`{"id":"work"}`)}, []string{"play-2", "work-2"}, []LentKey{
		{ID: "play", Extension: "pluxy/xai", Name: "play", Kind: protocol.CredentialAPIKey, Print: "p"},
		{ID: "work", Extension: "pluxy/claude", Name: "work", Kind: protocol.CredentialAPIKey, Print: "w"},
	})
}

func TestALimitedDeviceGetsOnlyTheAccountsChosenForIt(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	var leases leaseLog
	var keys atomic.Pointer[HomeKeys]
	var settings settingsLog
	p.node.OnLeases(leases.record)
	p.node.OnKeys(func(k HomeKeys) { keys.Store(&k) })
	p.node.OnSettings(settings.record)
	p.home.OnLimited(func(s HomeSettings, accounts []string) HomeSettings {
		s.Config = json.RawMessage(`{"for":"` + strings.Join(accounts, "+") + `"}`)
		return s
	})
	p.home.ShareKeys(HomeKeys{Client: []HomeKey{{ID: "k1", SHA256: strings.Repeat("ab", 32), Masked: "sk-…1", Label: "play only"}}})
	p.home.ShareSettings(HomeSettings{Config: json.RawMessage(`{"for":"everyone"}`)})
	lendWorkAndPlay(p.home)
	p.approve(t, p.link(t).Match)
	got := func() []string { set, _ := leases.last(); return idsOf(set) }
	eventually(t, "a device nobody limited gets everything", func() bool {
		return slices.Equal(got(), []string{"play", "work"}) && string(settings.last().Config) == `{"for":"everyone"}`
	})
	if list(t, p.home).Devices[0].LimitedTo != nil {
		t.Fatal("a device nobody limited is shown as limited")
	}

	d, err := p.home.Limit(nodeID, &[]string{"work", "work-2"})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Keys) != 1 || d.Keys[0].ID != "play" || d.Device.LimitedTo == nil || len(*d.Device.LimitedTo) != 2 {
		t.Fatalf("limiting it replies %+v, want play as the key it keeps knowing, and the two accounts", d)
	}
	limited := func() bool {
		leases.mu.Lock()
		keep := slices.Clone(leases.keeps[len(leases.keeps)-1])
		leases.mu.Unlock()
		k := keys.Load()
		return slices.Equal(got(), []string{"work"}) && slices.Equal(keep, []string{"work-2"}) &&
			string(settings.last().Config) == `{"for":"work+work-2"}` && k != nil && len(k.Client) == 1 && k.Client[0].Label == ""
	}
	eventually(t, "the limited device has only what it was chosen", limited)

	lendWorkAndPlay(p.home)
	var asked atomic.Int32
	p.home.OnAsk(func(_, account string) {
		if account == "play" {
			t.Error("a device asked the home to renew an account it does not get, and the home did")
		}
		asked.Add(1)
	})
	p.node.Ask("play")
	p.node.Ask("work")
	eventually(t, "the device may ask for its own account", func() bool { return asked.Load() == 1 })
	if !limited() {
		t.Fatal("the next list the home lends brought back what was held back")
	}

	p.home.Stop()
	p.home = NewHome(filepath.Join(p.homeDir, "devices.json"), Self{CoreID: homeID, Name: "server-x", Version: "1.0.0", OS: "linux"})
	if l, linked := p.home.LimitOf(nodeID); !linked || l == nil || len(*l) != 2 {
		t.Fatalf("after a restart of the home the device's limit is %v", l)
	}

	p.home.ForgetAccount("work-2")
	if l, _ := p.home.LimitOf(nodeID); l == nil || !slices.Equal(*l, []string{"work"}) {
		t.Fatalf("once the home has no account work-2 the limit is %v, want only work: another account may take the ID later", l)
	}
	if d, err := p.home.Limit(nodeID, nil); err != nil || d.Device.LimitedTo != nil || len(d.Keys) != 0 {
		t.Fatalf("giving it every account again: %+v, %v", d, err)
	}
	if _, err := p.home.Limit("nobody", nil); err != ErrNotFound {
		t.Fatalf("limiting a device that is not linked: %v, want ErrNotFound", err)
	}
}

func TestALimitedDeviceThatLinksAgainStaysLimited(t *testing.T) {
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	if _, err := p.home.Limit(nodeID, &[]string{"work"}); err != nil {
		t.Fatal(err)
	}
	p.node.Stop()
	again := newNodeIn(t.TempDir(), Self{CoreID: nodeID, Name: "laptop"})
	again.SetIsHome(func() error { return nil })
	t.Cleanup(again.Stop)
	if _, err := p.home.Open(time.Minute); err != nil {
		t.Fatal(err)
	}
	s, err := again.Link(t.Context(), p.srv.URL, list(t, p.home).Devices[0].Name)
	if err != nil {
		t.Fatal(err)
	}
	q, _ := p.home.Find(s.Match)
	if q.DeviceLimit == nil || q.LimitedTo == nil || !slices.Equal(*q.LimitedTo, []string{"work"}) {
		t.Fatalf("the replacement should get only work, got %+v", q.DeviceLimit)
	}
	if _, err := p.home.Limit(nodeID, &[]string{}); err != nil {
		t.Fatal(err)
	}
	if b, err := json.Marshal(p.home.Waiting()); err != nil || !strings.Contains(string(b), `"limited_to":[]`) {
		t.Fatalf("the pending replacement should keep no accounts, got %s, %v", b, err)
	}
	before := list(t, p.home).Devices[0]
	d, err := p.home.Approve(q.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.LimitedTo == nil || len(*d.LimitedTo) != 0 {
		t.Fatalf("a device limited to no accounts that asked to link again gets %v", d.LimitedTo)
	}
	if _, err := p.home.LimitAt(nodeID, nil, before.AccessRevision); err != ErrAccessChanged {
		t.Fatalf("editing the previous link: %v, want ErrAccessChanged", err)
	}
	if b, err := json.Marshal(management.DeviceReply{Device: d}); err != nil || !strings.Contains(string(b), `"limited_to":[]`) {
		t.Fatalf("the device is written as %s, %v; want limited_to [] to be told from no limit", b, err)
	}
}

func TestALimitedDeviceThatJoinsAgainWithACodeStaysLimited(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	lendWorkAndPlay(p.home)
	p.approve(t, p.link(t).Match)
	if _, err := p.home.Limit(nodeID, &[]string{"work"}); err != nil {
		t.Fatal(err)
	}
	p.node.Stop()
	eventually(t, "the device is offline", func() bool { return !list(t, p.home).Devices[0].Online })

	again := newNodeIn(t.TempDir(), Self{CoreID: nodeID, Name: "laptop"})
	again.Start()
	t.Cleanup(again.Stop)
	if s, err := again.Link(t.Context(), madeCode(t, p, 1).Join, ""); err != nil || s.State != management.LinkLinked {
		t.Fatalf("joining again with a code: %+v, %v", s, err)
	}
	if limit, linked := p.home.LimitOf(nodeID); !linked || limit == nil || !slices.Equal(*limit, []string{"work"}) {
		t.Fatalf("a device limited to work that joined again with a code gets %v, linked %v; want only work", limit, linked)
	}
}

func TestAComputerGetsOnlyTheAccountsChosenForItsJoinCode(t *testing.T) {
	p := newPair(t)
	lendWorkAndPlay(p.home)
	made, err := p.home.NewCode(3, 0, []string{p.srv.URL}, &[]string{"play", "work"})
	if err != nil || made.Code.LimitedTo == nil || len(*made.Code.LimitedTo) != 2 {
		t.Fatalf("a code for two accounts: %+v, %v", made.Code, err)
	}
	p.home.ForgetAccount("play")
	if codes := list(t, p.home).Codes; len(codes) != 1 || !slices.Equal(*codes[0].LimitedTo, []string{"work"}) {
		t.Fatalf("after play was removed the code is %+v, want it to give only work", codes)
	}

	only := func(n *Node, want []string) {
		t.Helper()
		if s, err := n.Link(t.Context(), made.Join, ""); err != nil || s.State != management.LinkLinked {
			t.Fatalf("joining with the code: %+v, %v", s, err)
		}
		if limit, linked := p.home.LimitOf(n.self.CoreID); !linked || limit == nil || !slices.Equal(*limit, want) {
			t.Fatalf("a computer that joined with the code gets %v, linked %v; want only %v", limit, linked, want)
		}
	}
	only(p.node, []string{"work"})

	if _, err := p.home.Limit(nodeID, &[]string{}); err != nil {
		t.Fatal(err)
	}
	p.node.Stop()
	eventually(t, "the device is offline", func() bool { return !list(t, p.home).Devices[0].Online })
	again := newNodeIn(t.TempDir(), Self{CoreID: nodeID, Name: "laptop"})
	again.Start()
	t.Cleanup(again.Stop)
	only(again, []string{})
}

func TestAJoinCodeWithChosenAccountsReplacesAnEarlierChoice(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	lendWorkAndPlay(p.home)
	p.approve(t, p.link(t).Match)
	if _, err := p.home.Limit(nodeID, &[]string{"work"}); err != nil {
		t.Fatal(err)
	}
	p.node.Stop()
	eventually(t, "the device is offline", func() bool { return !list(t, p.home).Devices[0].Online })
	made, err := p.home.NewCode(1, 0, []string{p.srv.URL}, &[]string{"play"})
	if err != nil {
		t.Fatal(err)
	}
	again := newNodeIn(t.TempDir(), Self{CoreID: nodeID, Name: "laptop"})
	again.Start()
	t.Cleanup(again.Stop)
	if _, err := again.Link(t.Context(), made.Join, ""); err != nil {
		t.Fatal(err)
	}
	if limit, _ := p.home.LimitOf(nodeID); limit == nil || !slices.Equal(*limit, []string{"play"}) {
		t.Fatalf("a device limited to work that joined with a code for play gets %v, want only play", limit)
	}
}

func TestADeviceRemovedWhileItIsSentAccountsIsLetGo(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	lendWorkAndPlay(p.home)
	p.approve(t, p.link(t).Match)
	eventually(t, "the device is online", func() bool { return list(t, p.home).Devices[0].Online })
	p.home.mu.Lock()
	c := p.home.conns[nodeID]
	p.home.mu.Unlock()

	if _, err := p.home.Remove(nodeID); err != nil {
		t.Fatal(err)
	}
	c.poke()
	eventually(t, "the device knows it was unlinked by its home", func() bool {
		s := p.node.Status()
		return s.State == management.LinkNone && s.Ended != nil && s.Ended.Why == management.EndedUnlinkedByHome
	})
	eventually(t, "the home has no connection left to it", func() bool {
		p.home.mu.Lock()
		defer p.home.mu.Unlock()
		return len(p.home.conns) == 0
	})
}

func TestAJoinCodeForSomeAccountsGivesNoMoreToWhoeverTakesAComputersPlace(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	lendWorkAndPlay(p.home)
	made, err := p.home.NewCode(3, 0, []string{p.srv.URL}, &[]string{"play"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.node.Link(t.Context(), made.Join, ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the device is online", func() bool { return online(p.node) })
	if _, err := p.home.Limit(nodeID, nil); err != nil {
		t.Fatal(err)
	}
	p.node.Stop()
	eventually(t, "the device is offline", func() bool { return !list(t, p.home).Devices[0].Online })

	other := newNodeIn(t.TempDir(), Self{CoreID: nodeID, Name: "laptop"})
	other.Start()
	t.Cleanup(other.Stop)
	if _, err := other.Link(t.Context(), made.Join, ""); err != nil {
		t.Fatal(err)
	}
	if limit, _ := p.home.LimitOf(nodeID); limit == nil || !slices.Equal(*limit, []string{"play"}) {
		t.Errorf("a code for play alone gives %v to who took the place of a computer that gets every account", limit)
	}
}
