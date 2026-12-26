package link

import (
	"errors"
	"sync/atomic"
	"testing"

	"github.com/stdotwork/pluxy/management"
)

func TestUpdateNeedsPermissionOnTheCurrentLink(t *testing.T) {
	p := newPair(t)
	var calls atomic.Int32
	p.node.OnUpdate(func(func() bool) { calls.Add(1) })
	p.node.SetUpdate("ready", "1.2.0")
	p.approve(t, p.link(t).Match)
	device := func() *management.DeviceUpdate { return list(t, p.home).Devices[0].Update }
	eventually(t, "ready", func() bool { return device() != nil })
	if err := p.home.AskToUpdate(t.Context(), nodeID); !errors.Is(err, ErrUpdateUnavailable) {
		t.Fatal(err)
	}
	ask := management.UpdatePermission{HomeID: "other", Allow: true}
	if err := p.node.AllowUpdates(ask); !errors.Is(err, ErrNotLinked) {
		t.Fatal(err)
	}
	ask.HomeID = p.node.Status().Home.CoreID
	if err := p.node.AllowUpdates(ask); err != nil {
		t.Fatal(err)
	}
	eventually(t, "permission reached home", func() bool { return device().Allowed })
	if err := p.home.AskToUpdate(t.Context(), nodeID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "updating", func() bool { return calls.Load() == 1 && device().State == "checking" })
	if err := p.home.AskToUpdate(t.Context(), nodeID); !errors.Is(err, ErrUpdateUnavailable) {
		t.Fatal(err)
	}
	ask.Allow = false
	if err := p.node.AllowUpdates(ask); err != nil {
		t.Fatal(err)
	}
	p.node.SetUpdate("ready", "1.2.0")
	p.node.mu.Lock()
	l, peer := p.node.link, p.node.online
	p.node.mu.Unlock()
	p.node.requestUpdate(l, peer)
	if calls.Load() != 1 {
		t.Fatal("accepted after permission withdrawn")
	}
	kept, found, err := p.node.file.read()
	if err != nil || !found || kept.AllowUpdates {
		t.Fatal("permission persisted after withdrawal")
	}
}
