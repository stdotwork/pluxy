package e2e

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/examples/oauth/oauthtest"
	mgmt "github.com/stdotwork/pluxy/next/management"
)

func (c linkCore) usageEvents(t *testing.T, args ...string) mgmt.UsageEventsReply {
	t.Helper()
	r := c.cli(t, append([]string{"usage", "events", "--json"}, args...)...)
	var out mgmt.UsageEventsReply
	if r.code != 0 || json.Unmarshal([]byte(r.stdout), &out) != nil {
		t.Fatalf("pluxy usage events %s: %+v", strings.Join(args, " "), r)
	}
	return out
}

func (c linkCore) publicID(t *testing.T, id string) string {
	t.Helper()
	var list mgmt.AccountsReply
	if code := manage(t, c.base, http.MethodGet, "/accounts", nil, &list); code != http.StatusOK {
		t.Fatalf("GET /accounts: %d", code)
	}
	for _, a := range list.Accounts {
		if a.ID == id {
			return a.PublicID
		}
	}
	t.Fatalf("no account %s", id)
	return ""
}

func TestADevicesRequestsShowInItsHomesUsage(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home, dev := oauthLinkCore(t), oauthLinkCore(t)
	deviceLogin(t, home.base, srv, "work")
	linkDevice(t, home, dev)
	within(t, 10*time.Second, "the device lists the home's account", func() bool { return dev.sources(t)["work"] == "home" })
	if pub := home.publicID(t, "work"); dev.publicID(t, "work") != pub {
		t.Fatalf("the lent account's public ID is %s on the device and %s on the home, want one", dev.publicID(t, "work"), pub)
	}

	for range 2 {
		if status := plainChat(t, dev); status != http.StatusOK {
			t.Fatalf("a chat request to the device: status %d", status)
		}
	}
	if status := plainChat(t, home); status != http.StatusOK {
		t.Fatalf("a chat request to the home: status %d", status)
	}
	name := home.devices(t).Devices[0].Name
	var events mgmt.UsageEventsReply
	within(t, 10*time.Second, "the home lists the device's two requests", func() bool {
		events = home.usageEvents(t, "--device", name)
		return len(events.Events) == 2
	})
	for _, e := range events.Events {
		if e.Account != "work" || e.DeviceName != name || e.Device == "" || e.Failed {
			t.Errorf("a device's request on the home: %+v, want it under the home's account work, from %s", e, name)
		}
	}
	if all := home.usageEvents(t); len(all.Events) != 3 {
		t.Errorf("the home lists %d requests in all, want its own one and the device's two", len(all.Events))
	}
	if r := home.cli(t, "usage", "events", "--device", name); r.code != 0 || !strings.Contains(r.stdout, "DEVICE") || !strings.Contains(r.stdout, name) {
		t.Errorf("pluxy usage events --device %s: %+v, want a DEVICE column naming it", name, r)
	}
	within(t, 10*time.Second, "the Devices list counts the device's requests", func() bool {
		n := home.devices(t).Devices[0].Requests
		return n != nil && n.LastHour == 2 && n.Today == 2
	})
}

func TestRequestsThroughADeviceWhileItsHomeIsAwayArriveOnce(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home, dev := startStoppableHome(t), oauthLinkCore(t)
	deviceLogin(t, home.base, srv, "work")
	linkDevice(t, home.linkCore, dev)
	within(t, 10*time.Second, "the device lists the home's account", func() bool { return dev.sources(t)["work"] == "home" })
	if status := plainChat(t, dev); status != http.StatusOK {
		t.Fatalf("a chat request to the device: status %d", status)
	}
	name := home.devices(t).Devices[0].Name
	within(t, 10*time.Second, "the home has the first request", func() bool { return len(home.usageEvents(t, "--device", name).Events) == 1 })

	home.stop()
	within(t, 10*time.Second, "the device sees its home go", func() bool { return dev.linkStatus(t).Connection != mgmt.ConnectionOnline })
	for range 3 {
		if status := plainChat(t, dev); status != http.StatusOK {
			t.Fatalf("a chat request to the device while its home is away: status %d", status)
		}
	}
	home.start(t)
	within(t, 90*time.Second, "the home has the requests made while it was away", func() bool {
		return len(home.usageEvents(t, "--device", name).Events) >= 4
	})
	time.Sleep(2 * time.Second)
	if n := len(home.usageEvents(t, "--device", name).Events); n != 4 {
		t.Fatalf("the home lists %d of the device's requests, want each of the 4 once", n)
	}
}
