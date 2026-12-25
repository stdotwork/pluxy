package e2e

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/examples/oauth/oauthtest"
	"github.com/stdotwork/pluxy/internal/testenv/halfopen"
	mgmt "github.com/stdotwork/pluxy/management"
)

func TestADeviceWhoseLinkWentStaleGetsItsLeasesSecondsAfterARequest(t *testing.T) {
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

	stale := dev.linkStatus(t)
	start := time.Now()
	wantWaitingForHomeReply(t, dev)
	refused := time.Since(start)
	if now := dev.linkStatus(t); now.Connection != mgmt.ConnectionOnline || !now.Since.Equal(*stale.Since) {
		t.Errorf("after the 503, which took %s, the link is %s since %s, want still the unchecked one online since %s: a request must not wait for the check",
			refused, now.Connection, now.Since, stale.Since)
	}
	within(t, 20*time.Second, "the device serves requests again after the first one it refused", func() bool {
		return plainChat(t, dev) == http.StatusOK
	})
	t.Logf("the first refused request took %s; serving again %s after it was sent", refused.Round(time.Millisecond), time.Since(start).Round(time.Millisecond))
}
