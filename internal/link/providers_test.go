package link

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
)

func TestTheHomeShowsHowADeviceGetsOnWithEachProviderAndCanAskItToInstallThem(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	var asked atomic.Int32
	p.node.OnInstall(func() { asked.Add(1) })
	retry := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	p.node.SetMissing([]management.MissingProvider{{ID: "pluxy/kimi", State: management.ProviderFailed, Why: "no\x07 network", RetryAt: &retry}})
	p.approve(t, p.link(t).Match)
	device := func() management.Device { return list(t, p.home).Devices[0] }
	eventually(t, "the home shows why", func() bool {
		d := device().Providers
		return len(d) == 1 && d[0].State == management.ProviderFailed && d[0].Why == "no network" && d[0].RetryAt.Equal(retry)
	})
	if _, err := p.home.AskToInstall(t.Context(), nodeID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the device was asked", func() bool { return asked.Load() == 1 })
	p.node.Stop()
	eventually(t, "the device is offline", func() bool { return !device().Online })
	if _, err := p.home.AskToInstall(t.Context(), nodeID); !errors.Is(err, ErrDeviceAway) {
		t.Errorf("asking a device that is away = %v", err)
	}
}

func TestADeviceWithAnOlderPluxyIsNotAskedToInstall(t *testing.T) {
	p := newPair(t)
	token := approvedToken(t, p)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	connectWith(t, ctx, p, token)
	eventually(t, "the device is connected", func() bool { return p.home.connOf(nodeID) != nil })
	if err := p.home.fromDevice(p.home.connOf(nodeID), nodeID)[msgMissing](ctx, json.RawMessage(`{"extensions":["pluxy/kimi"]}`)); err != nil {
		t.Fatal(err)
	}
	if d := list(t, p.home).Devices[0]; len(d.MissingProviders) != 1 || d.Providers != nil {
		t.Errorf("the home lists %+v", d)
	}
	if _, err := p.home.AskToInstall(ctx, nodeID); !errors.Is(err, ErrDeviceOld) {
		t.Errorf("asking an older pluxy = %v", err)
	}
}
