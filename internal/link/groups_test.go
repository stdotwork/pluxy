package link

import (
	"errors"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/management"
)

func TestGroupAppliesTogetherAndLeavingNeverAddsAnAccount(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	h := p.home
	h.mu.Lock()
	other := storedDevice{ID: "second", Name: "other", TokenSHA256: "second"}
	err := h.putDevices(append(slices.Clone(h.devices.list), other))
	h.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	g := management.DeviceGroup{Name: "work", Devices: []string{nodeID, "missing"}, LimitedTo: &[]string{"work"}}
	if _, err := h.SetGroup(g); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if d := list(t, h).Devices[0]; d.Group != "" || d.LimitedTo != nil {
		t.Fatal("partly applied group")
	}
	g.Devices[1] = "second"
	if _, err := h.SetGroup(g); err != nil {
		t.Fatal(err)
	}
	for _, d := range list(t, h).Devices {
		if d.Group != "work" || d.LimitedTo == nil || !slices.Equal(*d.LimitedTo, []string{"work"}) {
			t.Fatalf("member: %+v", d)
		}
	}
	h.ForgetAccount("work")
	g.Devices = []string{nodeID}
	g.LimitedTo = nil
	if _, err := h.SetGroup(g); err != nil {
		t.Fatal(err)
	}
	if accounts, ok := h.LimitOf("second"); !ok || accounts == nil || len(*accounts) != 0 {
		t.Fatal("leaving a group added an account")
	}
	if d, err := h.Limit(nodeID, &[]string{}); err != nil || d.Device.Group != "" {
		t.Fatalf("individual change: %+v %v", d, err)
	}
}

func TestGroupToolKeysApplyLiveAndStayLimitedOutsideGroup(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	keys := HomeKeys{Client: []HomeKey{{ID: "work", SHA256: sumA}, {ID: "play", SHA256: sumA}}, Quota: []HomeKey{{ID: "quota", SHA256: sumA}}}
	p.home.ShareKeys(keys)
	p.approve(t, p.link(t).Match)
	check := func(want ...string) {
		t.Helper()
		eventually(t, "only chosen tool keys, quota keys unchanged", func() bool {
			got := p.node.HomeKeys()
			return slices.Equal(clientIDs(got), want) && len(got.Quota) == 1
		})
	}
	check("work", "play")
	g := management.DeviceGroup{Name: "work", Devices: []string{nodeID}, ClientKeyIDs: &[]string{"work"}}
	save := func() {
		t.Helper()
		if _, err := p.home.SetGroup(g); err != nil {
			t.Fatal(err)
		}
	}
	save()
	check("work")
	g.ClientKeyIDs = nil
	save()
	keys.Client = append(keys.Client, HomeKey{ID: "new", SHA256: sumA})
	p.home.ShareKeys(keys)
	g.ClientKeyIDs = &[]string{"missing"}
	if _, err := p.home.SetGroup(g); !errors.Is(err, ErrGroupKeys) {
		t.Fatal(err)
	}
	if d := list(t, p.home).Devices[0]; d.ClientKeyIDs == nil || !slices.Equal(*d.ClientKeyIDs, []string{"work"}) {
		t.Fatal("lost selection")
	}
	g.ClientKeyIDs = &[]string{}
	save()
	check()
	g.Devices = []string{}
	save()
	if d := list(t, p.home).Devices[0]; d.Group != "" || d.ClientKeyIDs == nil || len(*d.ClientKeyIDs) != 0 {
		t.Fatal("dissolving group restored keys")
	}
	g.Devices = []string{nodeID}
	g.ClientKeyIDs = nil
	if _, err := p.home.SetGroup(g); !errors.Is(err, ErrGroupKeys) {
		t.Fatal(err)
	}
	g.AllClientKeys = true
	save()
	check("work", "play", "new")
}

func TestApprovalUsesTheGroupFromTheFirstSync(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	h := p.home
	lendWorkAndPlay(h)
	keys := HomeKeys{Client: []HomeKey{{ID: "build", SHA256: sumA}, {ID: "private", SHA256: sumA}}}
	h.ShareKeys(keys)
	if _, err := h.Open(0); err != nil {
		t.Fatal(err)
	}
	other, err := h.ask(askBody{CoreID: "other", Name: "office"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Approve(other.ID); err != nil {
		t.Fatal(err)
	}
	g := management.DeviceGroup{Name: "work", Devices: []string{"other"}, LimitedTo: &[]string{"work"}, ClientKeyIDs: &[]string{"build"}}
	if _, err := h.SetGroup(g); err != nil {
		t.Fatal(err)
	}

	var leases leaseLog
	p.node.OnLeases(leases.record)
	firstKeys := make(chan []string, 1)
	p.node.OnKeys(func(k HomeKeys) {
		select {
		case firstKeys <- clientIDs(k):
		default:
		}
	})
	p.link(t)
	l := list(t, h)
	if len(l.ApprovalGroups) != 1 || l.ApprovalGroups[0].Revision == "" {
		t.Fatalf("approval choices: %+v", l.ApprovalGroups)
	}
	d, err := h.ApproveGroup(l.Requests[0].ID, l.ApprovalGroups[0].Revision)
	if err != nil || d.Group != "work" {
		t.Fatalf("approval: %+v, %v", d, err)
	}
	eventually(t, "first accounts and tool keys", func() bool {
		_, n := leases.last()
		return n > 0 && len(firstKeys) > 0
	})
	leases.mu.Lock()
	first := idsOf(leases.sets[0])
	leases.mu.Unlock()
	if got := <-firstKeys; !slices.Equal(first, []string{"work"}) || !slices.Equal(got, []string{"build"}) {
		t.Fatalf("first sync sent accounts %v, keys %v", first, got)
	}
	g.Devices = append(g.Devices, nodeID)
	g.LimitedTo, g.ClientKeyIDs = &[]string{}, &[]string{}
	if _, err := h.SetGroup(g); err != nil {
		t.Fatal(err)
	}
	eventually(t, "later group changes", func() bool {
		set, n := leases.last()
		return n > 1 && len(set) == 0 && len(p.node.HomeKeys().Client) == 0
	})
}

func TestAReplacementJoinsAGroupOnlyWhenChosen(t *testing.T) {
	t.Parallel()
	h := newPair(t).home
	if _, err := h.Open(0); err != nil {
		t.Fatal(err)
	}
	ask := func(id string) string {
		t.Helper()
		r, err := h.ask(askBody{CoreID: id, Name: id}, "")
		if err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	for _, id := range []string{"office", "desk"} {
		if _, err := h.Approve(ask(id)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.SetGroup(management.DeviceGroup{Name: "Studio", Devices: []string{"office", "desk"}, LimitedTo: &[]string{"work"}, ClientKeyIDs: &[]string{}}); err != nil {
		t.Fatal(err)
	}
	other := ask("laptop")
	revision := list(t, h).ApprovalGroups[0].Revision
	d, err := h.Approve(ask("desk"))
	if err != nil || d.Group != "" || d.ClientKeyIDs == nil || len(*d.ClientKeyIDs) != 0 || d.LimitedTo == nil || !slices.Equal(*d.LimitedTo, []string{"work"}) {
		t.Fatalf("default replacement: %+v %v", d, err)
	}
	if _, err := h.ApproveGroup(other, revision); !errors.Is(err, ErrGroupChanged) {
		t.Fatalf("group lost a member: %v", err)
	}
	d, err = h.ApproveFor(ask("desk"), nil)
	if err != nil || d.Group != "" || d.LimitedTo != nil || d.ClientKeyIDs == nil || len(*d.ClientKeyIDs) != 0 {
		t.Fatalf("individual replacement: %+v %v", d, err)
	}
	d, err = h.ApproveGroup(ask("desk"), list(t, h).ApprovalGroups[0].Revision)
	if err != nil || d.Group != "Studio" || d.LimitedTo == nil || !slices.Equal(*d.LimitedTo, []string{"work"}) {
		t.Fatalf("group replacement: %+v %v", d, err)
	}
}
