package core

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/events"
	"github.com/stdotwork/pluxy/next/internal/link"
	"github.com/stdotwork/pluxy/next/management"
)

func startLinkCore(t *testing.T) *Core {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(managementTestConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Start(Options{ConfigPath: path, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	return c
}

func serveLink(t *testing.T, c *Core) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle(link.Prefix, c.LinkHandler(c.Management()))
	mux.HandleFunc("GET "+link.WellKnown, c.ServeDescriptor)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

func awaitChange(t *testing.T, sub *events.Subscription, typ, what string, done func() bool) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case ev, ok := <-sub.Events():
			if !ok {
				t.Fatalf("%s: the event stream closed", what)
			}
			if ev.Type != typ {
				t.Fatalf("%s: event %q, want %s", what, ev.Type, typ)
			}
			if done() {
				return
			}
		case <-deadline:
			t.Fatalf("%s: no %s event", what, typ)
		}
	}
}

func devicesOf(t *testing.T, c *Core) management.DevicesReply {
	t.Helper()
	rec := manageCall(t, c.Management(), http.MethodGet, "/devices", "")
	var l management.DevicesReply
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &l) != nil {
		t.Fatalf("GET /devices = %d %s", rec.Code, rec.Body)
	}
	return l
}

func linkOf(t *testing.T, c *Core) management.LinkStatus {
	t.Helper()
	rec := manageCall(t, c.Management(), http.MethodGet, "/link", "")
	var s management.LinkStatus
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &s) != nil {
		t.Fatalf("GET /link = %d %s", rec.Code, rec.Body)
	}
	return s
}

func TestDevicesAndLinkChangedFollowALinkFromAskToRemove(t *testing.T) {
	setTestHome(t)
	home, device := startLinkCore(t), startLinkCore(t)
	address := serveLink(t, home)
	homeSub := home.events.Subscribe([]string{management.EventDevicesChanged}, "")
	t.Cleanup(homeSub.Close)
	deviceSub := device.events.Subscribe([]string{management.EventLinkChanged}, "")
	t.Cleanup(deviceSub.Close)

	if rec := manageCall(t, home.Management(), http.MethodPost, "/devices/linking", `{"seconds":600}`); rec.Code != http.StatusOK {
		t.Fatalf("POST /devices/linking = %d %s", rec.Code, rec.Body)
	}
	awaitChange(t, homeSub, management.EventDevicesChanged, "linking opened", func() bool { return devicesOf(t, home).Linking.Open })

	if rec := manageCall(t, device.Management(), http.MethodPost, "/link", `{"address":"`+address+`","name":"laptop"}`); rec.Code != http.StatusAccepted {
		t.Fatalf("POST /link = %d %s", rec.Code, rec.Body)
	}
	awaitChange(t, deviceSub, management.EventLinkChanged, "the device waits", func() bool { return linkOf(t, device).State == management.LinkWaiting })
	awaitChange(t, homeSub, management.EventDevicesChanged, "a request arrived", func() bool { return len(devicesOf(t, home).Requests) == 1 })

	id := devicesOf(t, home).Requests[0].ID
	if rec := manageCall(t, home.Management(), http.MethodPost, "/devices/requests/"+id+"/approve", ""); rec.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	awaitChange(t, homeSub, management.EventDevicesChanged, "the device came online", func() bool {
		l := devicesOf(t, home)
		return len(l.Devices) == 1 && l.Devices[0].Online
	})
	awaitChange(t, deviceSub, management.EventLinkChanged, "the device is online", func() bool {
		s := linkOf(t, device)
		return s.State == management.LinkLinked && s.Connection == management.ConnectionOnline
	})

	if rec := manageCall(t, home.Management(), http.MethodDelete, "/devices/"+device.CoreID(), ""); rec.Code != http.StatusOK {
		t.Fatalf("DELETE /devices = %d %s", rec.Code, rec.Body)
	}
	awaitChange(t, homeSub, management.EventDevicesChanged, "the device was removed", func() bool { return len(devicesOf(t, home).Devices) == 0 })
	awaitChange(t, deviceSub, management.EventLinkChanged, "the home unlinked the device", func() bool {
		s := linkOf(t, device)
		return s.State == management.LinkNone && s.Ended != nil && s.Ended.Why == management.EndedUnlinkedByHome
	})
}

func TestDevicesChangedWhenLinkingClosesByItselfAndWhenADeclineIsSent(t *testing.T) {
	setTestHome(t)
	home, device := startLinkCore(t), startLinkCore(t)
	address := serveLink(t, home)
	homeSub := home.events.Subscribe([]string{management.EventDevicesChanged}, "")
	t.Cleanup(homeSub.Close)
	deviceSub := device.events.Subscribe([]string{management.EventLinkChanged}, "")
	t.Cleanup(deviceSub.Close)

	if rec := manageCall(t, home.Management(), http.MethodPost, "/devices/linking", `{"seconds":2}`); rec.Code != http.StatusOK {
		t.Fatalf("POST /devices/linking = %d %s", rec.Code, rec.Body)
	}
	awaitChange(t, homeSub, management.EventDevicesChanged, "linking opened", func() bool { return devicesOf(t, home).Linking.Open })
	if rec := manageCall(t, device.Management(), http.MethodPost, "/link", `{"address":"`+address+`"}`); rec.Code != http.StatusAccepted {
		t.Fatalf("POST /link = %d %s", rec.Code, rec.Body)
	}
	awaitChange(t, homeSub, management.EventDevicesChanged, "a request arrived", func() bool { return len(devicesOf(t, home).Requests) == 1 })
	id := devicesOf(t, home).Requests[0].ID
	if rec := manageCall(t, home.Management(), http.MethodPost, "/devices/requests/"+id+"/decline", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("decline = %d %s", rec.Code, rec.Body)
	}
	awaitChange(t, homeSub, management.EventDevicesChanged, "the request was declined", func() bool { return len(devicesOf(t, home).Requests) == 0 })
	awaitChange(t, deviceSub, management.EventLinkChanged, "the device hears the decline", func() bool {
		s := linkOf(t, device)
		return s.State == management.LinkNone && s.Ended != nil && s.Ended.Why == management.EndedDeclined
	})
	awaitChange(t, homeSub, management.EventDevicesChanged, "linking closed by itself", func() bool { return !devicesOf(t, home).Linking.Open })
}
