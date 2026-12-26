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
