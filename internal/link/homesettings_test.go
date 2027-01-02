package link

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type settingsLog struct {
	mu   sync.Mutex
	sets []HomeSettings
}

func (l *settingsLog) record(s HomeSettings, _ RoutingRevision) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sets = append(l.sets, s)
	return !s.Empty()
}

func (l *settingsLog) last() HomeSettings {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.sets) == 0 {
		return HomeSettings{}
	}
	return l.sets[len(l.sets)-1]
}

func TestTheHomeSendsItsSettingsAndTheDeviceKeepsThemUntilTheLinkEnds(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	var got settingsLog
	p.node.OnSettings(got.record)
	p.home.ShareSettings(HomeSettings{
		Config:   json.RawMessage(`{"routing": {"strategy": "fill-first"}}`),
		Packages: []HomePackage{{ID: "pluxy/codex", Enabled: true, Version: "1.4.0"}, {ID: "no-slash"}, {ID: "pluxy/codex"}, {ID: "pluxy/claude", Version: "../1"}},
	})
	p.approve(t, p.link(t).Match)
	eventually(t, "the device gets the home's settings on connect", func() bool {
		return string(got.last().Config) == `{"routing":{"strategy":"fill-first"}}`
	})
	if pk := got.last().Packages; len(pk) != 2 || pk[0] != (HomePackage{ID: "pluxy/codex", Enabled: true, Version: "1.4.0"}) || pk[1] != (HomePackage{ID: "pluxy/claude"}) {
		t.Errorf("the device kept packages %+v, want pluxy/codex at the home's version and pluxy/claude with no version", pk)
	}
	p.home.ShareSettings(HomeSettings{Config: json.RawMessage(`{"routing":{"strategy":"round-robin"}}`), Packages: []HomePackage{}})
	eventually(t, "the device gets the change", func() bool {
		return string(got.last().Config) == `{"routing":{"strategy":"round-robin"}}`
	})

	p.node.Stop()
	p.home.Stop()
	n := newNodeIn(p.nodeDir, Self{CoreID: nodeID, Name: "laptop", Version: "1.0.1", OS: "darwin"})
	if s := n.HomeSettings(); string(s.Config) != `{"routing":{"strategy":"round-robin"}}` {
		t.Fatalf("a device restarted while its home is away has settings %s, want the last ones its home sent", s.Config)
	}
	n.OnSettings(got.record)
	if _, err := n.Unlink(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s := n.HomeSettings(); !s.Empty() || !got.last().Empty() {
		t.Errorf("after unlinking the device keeps settings %+v and was last told of %+v", s, got.last())
	}
	if _, err := os.Stat(filepath.Join(p.nodeDir, HomeSettingsFile)); !os.IsNotExist(err) {
		t.Errorf("%s stays after unlinking: %v", HomeSettingsFile, err)
	}
}

func TestADeviceKeepsItsSettingsWhenTheHomeSendsAFormatItDoesNotRead(t *testing.T) {
	p := newPair(t)
	var got settingsLog
	p.node.OnSettings(got.record)
	p.home.ShareSettings(HomeSettings{Config: json.RawMessage(`{"routing":{}}`), Packages: []HomePackage{}})
	p.approve(t, p.link(t).Match)
	eventually(t, "the device gets the home's settings", func() bool { return string(got.last().Config) == `{"routing":{}}` })

	p.node.mu.Lock()
	h := p.node.fromHome(p.node.online, p.node.link)[msgSettings]
	p.node.mu.Unlock()
	newer, _ := json.Marshal(map[string]any{"type": msgSettings, "format": SettingsFormat + 1, "config": map[string]any{"routing": map[string]any{"strategy": "x"}}})
	if err := h(context.Background(), newer); err != nil {
		t.Fatal(err)
	}
	if got := p.node.Status().RoutingSync.State; got != "incompatible" {
		t.Fatalf("unknown settings format: %s", got)
	}
	if s := p.node.HomeSettings(); string(s.Config) != `{"routing":{}}` {
		t.Errorf("after a settings message of another format the device has %s, want the ones it had", s.Config)
	}
}

func TestHomeSettingsThatDoNotCheckAreNeitherKeptNorSaved(t *testing.T) {
	path := filepath.Join(t.TempDir(), HomeSettingsFile)
	valid := func(raw json.RawMessage) error {
		if strings.Contains(string(raw), `"name":""`) {
			return errors.New("a model alias needs a name")
		}
		return nil
	}
	good := HomeSettings{Config: json.RawMessage(`{"routing":{"strategy":"fill-first"}}`), Packages: []HomePackage{{ID: "pluxy/codex", Enabled: true}}}
	k := newKeptSettings(path, valid)
	k.set("home-1", "", good)
	for _, bad := range []HomeSettings{
		{Config: json.RawMessage(`{"extensions":{"pluxy/codex":{"model_alias":[{"name":"","alias":"fast"}]}}}`), Packages: []HomePackage{}},
		{Packages: []HomePackage{}},
		{Config: json.RawMessage(`{"routing":{"strategy":"` + strings.Repeat("a", maxHomeConfig) + `"}}`), Packages: []HomePackage{}},
		{Config: json.RawMessage(`{"routing":{}}`), Packages: make([]HomePackage, maxHomePackages+1)},
	} {
		k.set("home-1", "", bad)
		if !k.value.equal(good.checked()) {
			t.Fatalf("a settings message that does not check replaced the kept settings: %+v", k.value)
		}
	}
	if b, _ := os.ReadFile(path); strings.Contains(string(b), "fast") || !strings.Contains(string(b), "fill-first") {
		t.Errorf("%s after the refused messages = %s, want the last valid settings only", HomeSettingsFile, b)
	}

	restarted := newKeptSettings(path, valid)
	restarted.load("home-1", "")
	if !restarted.value.equal(good.checked()) {
		t.Errorf("settings after a restart = %+v, want the last valid ones", restarted.value)
	}
}

func TestRoutingSyncBelongsToOneLinkAcrossReconnects(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	n := p.node
	fastStatus(n)
	var received atomic.Uint64
	n.OnSettings(func(s HomeSettings, rev RoutingRevision) bool {
		received.Store(uint64(rev))
		return !s.Empty()
	})
	p.approve(t, p.link(t).Match)
	check := func(state string, at *time.Time) {
		t.Helper()
		got := n.Status().RoutingSync
		if got == nil || got.State != state || !reflect.DeepEqual(got.LastAppliedAt, at) {
			t.Fatalf("routing_sync = %+v, want %s at %v", got, state, at)
		}
		eventually(t, "the home sees routing "+state, func() bool {
			s := list(t, p.home).Devices[0].Status
			return s != nil && s.Current != nil && *s.Current && s.RoutingState == state
		})
	}
	check("unknown", nil)
	n.mu.Lock()
	h := n.fromHome(n.online, n.link)[msgSettings]
	n.mu.Unlock()
	send := func(raw string) {
		t.Helper()
		if err := h(t.Context(), json.RawMessage(raw)); err != nil {
			t.Fatal(err)
		}
	}
	const first = `{"type":"settings","format":1,"config":{"routing":{}}}`
	send(first)
	check("applying", nil)
	firstRevision := RoutingRevision(received.Load())
	n.RoutingResult(firstRevision, true)
	at := n.Status().RoutingSync.LastAppliedAt
	if at == nil {
		t.Fatal("no successful application time")
	}
	send(`{"type":"settings","format":1,"config":[]}`)
	check("rejected", at)
	send(`{"type":"settings","format":1,"packages":"bad"}`)
	check("rejected", at)
	send(`{"type":"settings","format":2,"config":{}}`)
	check("incompatible", at)
	send(first)
	check("applied", at)
	const second = `{"type":"settings","format":1,"config":{"routing":{"max_attempts":2}}}`
	send(second)
	old := RoutingRevision(received.Load())
	n.RoutingResult(old, false)
	send(second)
	check("failed", at)
	restartHome(p)
	eventually(t, "the device reconnects", func() bool { return online(n) && p.home.AnyOnline() })
	check("failed", at)

	if _, err := n.Unlink(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n.Status().RoutingSync != nil {
		t.Fatal("routing history after unlink")
	}
	p.home.ShareSettings(HomeSettings{Config: json.RawMessage(`{"routing":{"max_attempts":2}}`)})
	p.approve(t, p.link(t).Match)
	eventually(t, "same routing on a new link", func() bool { return n.Status().RoutingSync.State == "applying" })
	send(`{"type":"settings","format":2}`)
	n.RoutingResult(firstRevision, true)
	n.RoutingResult(old, true)
	n.RoutingResult(old, false)
	check("applying", nil)
	n.RoutingResult(RoutingRevision(received.Load()), true)
	if got := n.Status().RoutingSync; got.State != "applied" || got.LastAppliedAt == nil || !got.LastAppliedAt.After(*at) {
		t.Fatalf("same home relink: %+v", got)
	}
	check("applied", n.Status().RoutingSync.LastAppliedAt)
	n.Stop()
	n = p.newNode(t)
	fastStatus(n)
	eventually(t, "the device reconnects with cached settings", func() bool { return online(n) && p.home.AnyOnline() })
	check("unknown", nil)
	if s := list(t, p.home).Devices[0].Status; s.RoutingCurrent == nil || !*s.RoutingCurrent {
		t.Fatal("the new connection never confirmed receipt of the cached settings")
	}
}

func TestSavedHomeDataBelongsToOneLink(t *testing.T) {
	p := newPair(t)
	p.home.ShareKeys(HomeKeys{Client: []HomeKey{{ID: "work", SHA256: sumA}}})
	p.home.ShareSettings(HomeSettings{Config: json.RawMessage(`{"routing":{}}`)})
	p.approve(t, p.link(t).Match)
	eventually(t, "the device keeps both settings and keys", func() bool {
		return !p.node.HomeSettings().Empty() && len(p.node.HomeKeys().Client) == 1
	})
	p.node.Stop()
	saved := newLinkFile(filepath.Join(p.nodeDir, "home-link.json"))
	l, ok, err := saved.read()
	if err != nil || !ok || l.LeaseLink == "" {
		t.Fatalf("reading the saved link: %v", err)
	}
	l.LeaseLink = randomText(16)
	if err := saved.SaveJSON(l); err != nil {
		t.Fatal(err)
	}
	n := newNodeIn(p.nodeDir, Self{CoreID: nodeID, Name: "laptop"})
	defer n.Stop()
	if !n.HomeSettings().Empty() || len(n.HomeKeys().Client) != 0 {
		t.Fatal("a fresh link to the same home restored data from an older link")
	}
}

func TestRestoredRoutingNeedsAMatchingDeliveryOnThisLink(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	n := p.node
	n.mu.Lock()
	send := n.fromHome(n.online, n.link)[msgSettings]
	n.mu.Unlock()
	deliver := func(raw, want string) {
		t.Helper()
		if err := send(t.Context(), json.RawMessage(raw)); err != nil {
			t.Fatal(err)
		}
		if s := n.Status().RoutingSync; s.State != want || s.LastAppliedAt != nil {
			t.Fatalf("routing after %s: %+v, want %s without an application time", raw, s, want)
		}
	}
	const old = `{"type":"settings","format":1,"config":{"routing":{}}}`
	const current = `{"type":"settings","format":1,"routing_receipt":"current","config":{"routing":{}}}`
	deliver(old, "unknown")
	n.CheckRestoredRouting(func(raw json.RawMessage) bool { return string(raw) == `{"routing":{}}` })
	deliver(old, "unknown")
	deliver(`{"type":"settings","format":1,"routing_receipt":"different","config":{"routing":{"max_attempts":3}}}`, "unknown")
	deliver(`{"type":"settings","format":1,"routing_receipt":"bad","config":[]}`, "rejected")
	deliver(`{"type":"settings","format":2,"routing_receipt":"new","config":{"routing":{}}}`, "incompatible")
	deliver(current, "applied")
	if _, err := n.Unlink(t.Context()); err != nil {
		t.Fatal(err)
	}
	p.approve(t, p.link(t).Match)
	deliver(current, "unknown")
	n.mu.Lock()
	send = n.fromHome(n.online, n.link)[msgSettings]
	n.mu.Unlock()
	deliver(current, "unknown")
}
