package link

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/keptfile"
	"github.com/stdotwork/pluxy/management"
)

func damage(t *testing.T, path string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, len(b)), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestADamagedDevicesFileIsPutBackFromItsCopyAndTheDeviceReconnects(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	if _, err := p.home.Limit(nodeID, &[]string{"work"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(p.homeDir, "devices.json")
	p.home.Stop()
	damage(t, path)
	p.restartHome(t, &usageLog{})
	if err := p.home.Broken(); err != nil {
		t.Fatalf("the home does not start from the copy: %v", err)
	}
	if s := p.home.Restored(); !strings.Contains(s, "put it back from its copy") {
		t.Errorf("the home says %q", s)
	}
	if limit, _ := p.home.LimitOf(nodeID); limit == nil || !slices.Equal(*limit, []string{"work"}) {
		t.Errorf("the device is limited to %v", limit)
	}
	eventually(t, "the device connects again", func() bool {
		l, err := p.home.List()
		return err == nil && len(l.Devices) == 1 && l.Devices[0].Online
	})
	p.restartHome(t, &usageLog{})
	if p.home.Broken() != nil || p.home.Restored() != "" {
		t.Errorf("after another restart: %v, %q", p.home.Broken(), p.home.Restored())
	}
}

func TestADeviceRemovedBeforeTheDamageStaysRemoved(t *testing.T) {
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	if _, err := p.home.NewCode(1, time.Hour, []string{"http://127.0.0.1:1"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := p.home.Remove(nodeID); err != nil {
		t.Fatal(err)
	}
	p.home.Stop()
	damage(t, filepath.Join(p.homeDir, "devices.json"))
	p.restartHome(t, &usageLog{})
	l, err := p.home.List()
	if err != nil || len(l.Devices) != 0 || len(l.Codes) != 1 {
		t.Fatalf("after the damage: %+v, %v", l, err)
	}
}

func TestTheCopyIsMadeForADevicesFileFromBeforeItExisted(t *testing.T) {
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	p.home.Stop()
	second := filepath.Join(p.homeDir, "devices-copy.json")
	if err := os.Remove(second); err != nil {
		t.Fatal(err)
	}
	p.restartHome(t, &usageLog{})
	p.home.Stop()
	damage(t, filepath.Join(p.homeDir, "devices.json"))
	p.restartHome(t, &usageLog{})
	if l, err := p.home.List(); err != nil || len(l.Devices) != 1 {
		t.Fatalf("after the damage: %+v, %v", l, err)
	}
	if err := os.Remove(filepath.Join(p.homeDir, "devices.json")); err != nil {
		t.Fatal(err)
	}
	p.restartHome(t, &usageLog{})
	if l, err := p.home.List(); err != nil || len(l.Devices) != 0 {
		t.Fatalf("with the file deleted: %+v, %v", l, err)
	}
	if _, err := os.Stat(second); !os.IsNotExist(err) {
		t.Errorf("the copy stays after the file was deleted: %v", err)
	}
}

func TestADeviceKeepsItsLinkWhenItsFileIsDamaged(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	path := filepath.Join(p.nodeDir, "home-link.json")
	p.node.Stop()
	damage(t, path)
	if got, _ := LinkedHome(path); got != homeID {
		t.Errorf("LinkedHome = %q", got)
	}
	p.node = p.newNode(t)
	eventually(t, "the device is linked", func() bool { return p.node.Status().Connection == management.ConnectionOnline })
	if _, err := p.node.Unlink(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{path, filepath.Join(p.nodeDir, "home-link-copy.json")} {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Errorf("%s stays after unlinking: %v", f, err)
		}
	}
}

func TestAHomeThatLostItsListLetsDevicesLinkAgain(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	path := filepath.Join(p.homeDir, "devices.json")
	p.home.Stop()
	damage(t, path)
	damage(t, keptfile.Copy(path))
	for range 2 {
		p.restartHome(t, &usageLog{})
		if err := p.home.Broken(); err != nil {
			t.Fatalf("the home is locked: %v", err)
		}
		if s := p.home.Restored(); !strings.Contains(s, "link them again") || !strings.Contains(s, "devices-damaged.json") {
			t.Errorf("the home says %q", s)
		}
		eventually(t, "the device hears that the home lost its list", func() bool {
			return strings.Contains(p.node.Status().LastError, "lost its list of linked devices")
		})
		if s := p.node.Status(); s.State != management.LinkLinked {
			t.Fatalf("the device dropped its link: %+v", s)
		}
	}
	if b, err := os.ReadFile(keptfile.Aside(path)); err != nil || len(b) == 0 {
		t.Errorf("the damaged file is not kept: %v", err)
	}
	if _, err := p.node.Unlink(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := p.home.Open(0); err != nil {
		t.Fatal(err)
	}
	p.approve(t, p.link(t).Match)
	eventually(t, "the device is linked again", func() bool { return p.node.Status().Connection == management.ConnectionOnline })
	p.home.now = func() time.Time { return time.Now().Add(lostFor + time.Hour) }
	if s := p.home.Restored(); s != "" {
		t.Errorf("two weeks later the home still says %q", s)
	}
}

func TestAListThatHoldsNothingIsDamaged(t *testing.T) {
	t.Parallel()
	for _, content := range []string{"{}", "null", "", `{"devices":[{"id":"x"}]}`, `{"whole":true,"devices":[{"id":"` + nodeID + `"}]}`} {
		p := newPair(t)
		p.approve(t, p.link(t).Match)
		path := filepath.Join(p.homeDir, "devices.json")
		p.home.Stop()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		p.restartHome(t, &usageLog{})
		if l, err := p.home.List(); err != nil || len(l.Devices) != 1 || p.home.Restored() == "" {
			t.Errorf("%s: %+v, %v, %q", content, l, err, p.home.Restored())
		}
	}
}
