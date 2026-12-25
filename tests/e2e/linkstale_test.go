package e2e

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/examples/oauth/oauthtest"
	"github.com/stdotwork/pluxy/internal/testenv/halfopen"
)

func TestARequestOnADeviceWhoseLinkWentStaleWaitsForTheLeaseItsHomeHas(t *testing.T) {
	t.Parallel()
	const untilHeld = 20 * time.Second
	srv := oauthtest.New(t)
	var life atomic.Int64
	life.Store(int64(time.Hour))
	srv.AccessTTL = func(int) time.Duration { return time.Duration(life.Load()) }
	home, dev := startStoppableHome(t), oauthLinkCore(t)
	deviceLogin(t, home.base, srv, "work")
	if r := home.cli(t, "devices", "add"); r.code != 0 {
		t.Fatalf("pluxy devices add: %+v", r)
	}
	relay := halfopen.Listen(t, strings.TrimPrefix(home.base, "http://"))
	linkDeviceAt(t, home.linkCore, dev, "http://"+relay.Addr())
	within(t, 10*time.Second, "the device serves a chat request on its home's account", func() bool {
		return dev.sources(t)["work"] == "home" && plainChat(t, dev) == http.StatusOK
	})

	life.Store(int64(2*time.Minute + untilHeld))
	before := lastChatToken(t, srv)
	if code := manage(t, home.base, http.MethodPost, "/accounts/work/refresh", nil, nil); code != http.StatusOK {
		t.Fatalf("POST /accounts/work/refresh on the home: %d", code)
	}
	within(t, 15*time.Second, "the device serves a chat request on the short lease", func() bool {
		return plainChat(t, dev) == http.StatusOK && lastChatToken(t, srv) != before
	})
	relay.Freeze()
	life.Store(int64(time.Hour))
	if code := manage(t, home.base, http.MethodPost, "/accounts/work/refresh", nil, nil); code != http.StatusOK {
		t.Fatalf("POST /accounts/work/refresh on the home: %d", code)
	}
	within(t, 2*untilHeld, "the device holds the account once its lease runs out", func() bool {
		return accountHealth(t, dev.base, "work").State == "waiting_for_home"
	})

	start := time.Now()
	if code := plainChat(t, dev); code != http.StatusOK {
		t.Fatalf("the first request after the lease ran out: %d after %s, want an answer on the lease its home has ready", code, time.Since(start))
	}
	t.Logf("the first request after the lease ran out took %s", time.Since(start).Round(time.Millisecond))
}
