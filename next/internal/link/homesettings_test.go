package link

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

type settingsLog struct {
	mu   sync.Mutex
	sets []HomeSettings
}

func (l *settingsLog) record(s HomeSettings) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sets = append(l.sets, s)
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
	p := newPair(t)
	var got settingsLog
	p.node.OnSettings(got.record)
	p.home.ShareSettings(HomeSettings{
		Config:   json.RawMessage(`{"routing": {"strategy": "fill-first"}}`),
		Packages: []HomePackage{{ID: "pluxy/codex", Enabled: true}, {ID: "no-slash"}, {ID: "pluxy/codex"}},
	})
	p.approve(t, p.link(t).Match)
	eventually(t, "the device gets the home's settings on connect", func() bool {
		return string(got.last().Config) == `{"routing":{"strategy":"fill-first"}}`
	})
	if pk := got.last().Packages; len(pk) != 1 || pk[0] != (HomePackage{ID: "pluxy/codex", Enabled: true}) {
		t.Errorf("the device kept packages %+v, want only pluxy/codex", pk)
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
	l := p.node.link
	p.node.mu.Unlock()
	h := p.node.fromHome(nil, l)[msgSettings]
	newer, _ := json.Marshal(map[string]any{"type": msgSettings, "format": SettingsFormat + 1, "config": map[string]any{"routing": map[string]any{"strategy": "x"}}})
	if err := h(context.Background(), newer); err != nil {
		t.Fatal(err)
	}
	if s := p.node.HomeSettings(); string(s.Config) != `{"routing":{}}` {
		t.Errorf("after a settings message of another format the device has %s, want the ones it had", s.Config)
	}
}
