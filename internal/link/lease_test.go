package link

import (
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
)

type leaseLog struct {
	mu    sync.Mutex
	homes []string
	sets  [][]string
	keeps [][]string
}

func (l *leaseLog) record(home string, accounts []json.RawMessage, keep []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	set := []string{}
	for _, a := range accounts {
		set = append(set, string(a))
	}
	l.homes = append(l.homes, home)
	l.sets = append(l.sets, set)
	l.keeps = append(l.keeps, keep)
}

func (l *leaseLog) last() ([]string, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.sets) == 0 {
		return nil, 0
	}
	return l.sets[len(l.sets)-1], len(l.sets)
}

func TestTheHomeSendsWhatItLendsOnConnectAndOnEachChange(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	var got leaseLog
	p.node.OnLeases(got.record)
	p.approve(t, p.link(t).Match)
	p.home.Lend([]json.RawMessage{json.RawMessage(`{"id":"work"}`)}, nil, nil)
	eventually(t, "the device gets the home's set", func() bool {
		set, _ := got.last()
		return len(set) == 1 && set[0] == `{"id":"work"}`
	})
	if _, n := got.last(); n != 1 {
		t.Fatalf("the device got %d lease sets, want only the one the home decided on", n)
	}
	p.home.Lend(nil, []string{"kept"}, nil)
	eventually(t, "the device gets the empty set", func() bool {
		set, n := got.last()
		return n >= 2 && len(set) == 0
	})
	got.mu.Lock()
	if k := got.keeps[len(got.keeps)-1]; len(k) != 1 || k[0] != "kept" {
		t.Errorf("the device was told to keep %q, want [kept]", k)
	}
	for _, h := range got.homes {
		if h != homeID {
			t.Errorf("leases came in as from home %q, want %q", h, homeID)
		}
	}
	got.mu.Unlock()

	p.home.Lend([]json.RawMessage{json.RawMessage(`{"id":"again"}`)}, nil, nil)
	eventually(t, "the device gets the third set", func() bool {
		set, _ := got.last()
		return len(set) == 1 && set[0] == `{"id":"again"}`
	})
	_, before := got.last()
	p.node.Stop()
	n := newNodeIn(p.nodeDir, Self{CoreID: nodeID, Name: "laptop", Version: "1.0.1", OS: "darwin"})
	n.OnLeases(got.record)
	n.Start()
	t.Cleanup(n.Stop)
	eventually(t, "a device that connects again gets the whole set again", func() bool {
		set, count := got.last()
		return count > before && len(set) == 1 && set[0] == `{"id":"again"}`
	})
}

func lacks(ids ...string) []management.MissingProvider {
	var out []management.MissingProvider
	for _, id := range ids {
		out = append(out, management.MissingProvider{ID: id, State: management.ProviderQueued})
	}
	return out
}

func TestTheHomeListsTheProvidersADeviceSaysItLacks(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	p.node.SetMissing(lacks("pluxy/kimi", "pluxy/codex", "pluxy/codex", "bad\x07", ""))
	p.approve(t, p.link(t).Match)
	missing := func() []string { return list(t, p.home).Devices[0].MissingProviders }
	eventually(t, "the home lists what the device lacked when it connected, without the IDs it cannot take", func() bool {
		return slices.Equal(missing(), []string{"pluxy/codex", "pluxy/kimi"})
	})
	p.node.SetMissing(lacks("pluxy/kimi"))
	eventually(t, "the home lists the change", func() bool { return slices.Equal(missing(), []string{"pluxy/kimi"}) })
	p.node.SetMissing(nil)
	eventually(t, "the home lists nothing once the device lacks nothing", func() bool { return len(missing()) == 0 })
}

func TestTheHomeEndsWithTheLatestListWhenTheDeviceChangesItQuickly(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	for i := range 200 {
		p.node.SetMissing(lacks(fmt.Sprintf("pluxy/p%03d", i)))
	}
	want := []string{"pluxy/p199"}
	missing := func() []string { return list(t, p.home).Devices[0].MissingProviders }
	eventually(t, "the home lists the latest list", func() bool { return slices.Equal(missing(), want) })
	time.Sleep(200 * time.Millisecond)
	if got := missing(); !slices.Equal(got, want) {
		t.Fatalf("the home lists %q after the device's last change, want %q", got, want)
	}
}

func TestTheDeviceSendsAtMostSixtyFourProvidersInOrder(t *testing.T) {
	p := newPair(t)
	var ids []string
	for i := range 70 {
		ids = append(ids, fmt.Sprintf("pluxy/p%02d", 69-i))
	}
	p.node.SetMissing(lacks(ids...))
	p.approve(t, p.link(t).Match)
	var want []string
	for i := range maxMissing {
		want = append(want, fmt.Sprintf("pluxy/p%02d", i))
	}
	eventually(t, "the home lists the first 64 IDs in order", func() bool {
		return slices.Equal(list(t, p.home).Devices[0].MissingProviders, want)
	})
}

func TestTheHomeAnnouncesAChangeInWhatADeviceLacks(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	var changes atomic.Int32
	p.home.OnChange(func() { changes.Add(1) })
	p.approve(t, p.link(t).Match)
	eventually(t, "the device is online", func() bool { return len(list(t, p.home).Devices) == 1 && list(t, p.home).Devices[0].Online })
	settled := func() int32 {
		time.Sleep(200 * time.Millisecond)
		return changes.Load()
	}
	before := settled()
	p.node.SetMissing(lacks("pluxy/kimi"))
	eventually(t, "the home says the list changed", func() bool { return changes.Load() > before })
	before = settled()
	p.node.SetMissing(lacks("pluxy/kimi"))
	if got := settled(); got != before {
		t.Errorf("the same list again announced %d more changes", got-before)
	}
	p.node.SetMissing(nil)
	eventually(t, "the home says the list is empty", func() bool { return changes.Load() > before })
}

func TestTheHomeKeepsWhatADeviceLackedWhileItIsOffline(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	p.node.SetMissing(lacks("pluxy/kimi"))
	p.approve(t, p.link(t).Match)
	device := func() management.Device { return list(t, p.home).Devices[0] }
	eventually(t, "the home lists what the device lacks", func() bool { return slices.Equal(device().MissingProviders, []string{"pluxy/kimi"}) })
	reported := device().MissingReportedAt
	if reported == nil {
		t.Fatal("the home does not say when the device reported it")
	}

	p.node.Stop()
	eventually(t, "the device is offline", func() bool { return !device().Online })
	if d := device(); !slices.Equal(d.MissingProviders, []string{"pluxy/kimi"}) || d.MissingReportedAt == nil || !d.MissingReportedAt.Equal(*reported) {
		t.Fatalf("offline device = %+v, want the last report kept with its time %v", d, reported)
	}

	reopened := NewHome(p.homeDir+"/devices.json", Self{CoreID: homeID, Name: "server-x", Version: "1.0.0", OS: "linux"})
	t.Cleanup(reopened.Stop)
	if got := list(t, reopened).Devices[0].MissingProviders; !slices.Equal(got, []string{"pluxy/kimi"}) {
		t.Fatalf("after the home restarted the list is %v, want the last report", got)
	}

	n := newNodeIn(p.nodeDir, Self{CoreID: nodeID, Name: "laptop", Version: "1.0.1", OS: "darwin"})
	n.SetIsHome(func() error { return nil })
	n.Start()
	t.Cleanup(n.Stop)
	eventually(t, "a device that connects again with nothing missing clears the list", func() bool {
		d := device()
		return d.Online && len(d.MissingProviders) == 0 && d.MissingReportedAt == nil
	})
}
