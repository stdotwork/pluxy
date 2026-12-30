package core

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/events"
	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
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
	awaitChange(t, deviceSub, management.EventLinkChanged, "your home unlinked the device", func() bool {
		s := linkOf(t, device)
		return s.State == management.LinkNone && s.Ended != nil && s.Ended.Why == management.EndedUnlinkedByHome
	})
}

func TestLinkChangedWhenALinkStartsAndFailsBeforeTheHomeHasIt(t *testing.T) {
	setTestHome(t)
	device := startLinkCore(t)
	answer := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-answer
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(slow.Close)
	stopWaiting := sync.OnceFunc(func() { close(answer) })
	t.Cleanup(stopWaiting)
	sub := device.events.Subscribe([]string{management.EventLinkChanged}, "")
	t.Cleanup(sub.Close)
	linked := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		linked <- manageCall(t, device.Management(), http.MethodPost, "/link", `{"address":"`+slow.URL+`"}`)
	}()
	awaitChange(t, sub, management.EventLinkChanged, "your home is asked", func() bool {
		a := linkOf(t, device).Attempt
		return a != nil && a.EndedAt == nil && a.Address == slow.URL
	})
	if rec := manageCall(t, device.Management(), http.MethodDelete, "/link", ""); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "cannot be cancelled") {
		t.Errorf("DELETE /link while the home is asked = %d %s, want 409 that says it cannot be cancelled", rec.Code, rec.Body)
	}
	for path, body := range map[string]string{"/devices/linking": "", "/devices/codes": `{"computers":5}`} {
		if rec := manageCall(t, device.Management(), http.MethodPost, path, body); rec.Code != http.StatusConflict || errorCodeOf(t, rec) != "conflict" || !strings.Contains(rec.Body.String(), "asking a home to link") {
			t.Errorf("POST %s while the home is asked = %d %s, want 409 that says why", path, rec.Code, rec.Body)
		}
	}
	stopWaiting()
	awaitChange(t, sub, management.EventLinkChanged, "the attempt failed", func() bool {
		a := linkOf(t, device).Attempt
		return a != nil && a.EndedAt != nil && a.Error != ""
	})
	if rec := <-linked; rec.Code != http.StatusBadGateway {
		t.Errorf("POST /link = %d %s, want 502", rec.Code, rec.Body)
	}
}

func TestAFailedAttemptKeepsTheCodeAndReasonThatPOSTLinkAnswered(t *testing.T) {
	setTestHome(t)
	device, closed := startLinkCore(t), startLinkCore(t)
	notAHome := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(notAHome.Close)
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	for address, want := range map[string]string{
		serveLink(t, closed):      "link_closed",
		serveLink(t, device):      "conflict",
		notAHome.URL:              "home_refused",
		gone.URL:                  "home_not_running",
		"http://203.0.113.5:7589": "invalid_request",
	} {
		rec := manageCall(t, device.Management(), http.MethodPost, "/link", `{"address":"`+address+`"}`)
		a := linkOf(t, device).Attempt
		if a == nil || a.Code != want || errorCodeOf(t, rec) != want || a.Address != address || a.Error == "" {
			t.Errorf("%s: POST /link = %d %s with attempt %+v; want %s in both", address, rec.Code, rec.Body, a, want)
		}
	}
}

func TestOnlyAJoinCodeForAnotherHomeExplainsTheLinkConflict(t *testing.T) {
	setTestHome(t)
	device, home, other := startLinkCore(t), startLinkCore(t), startLinkCore(t)
	code, err := other.home.NewCode(1, 0, []string{serveLink(t, other)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	check := func(want error, reason string) {
		t.Helper()
		rec := manageCall(t, device.Management(), http.MethodPost, "/link", `{"address":"`+code.Join+`"}`)
		var body struct {
			management.ErrorBody
			Reason string `json:"reason"`
		}
		if rec.Code != http.StatusConflict || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
			t.Fatalf("POST /link = %d, want a JSON conflict", rec.Code)
		}
		if body.Error.Code != "conflict" || body.Error.Message != want.Error() || body.Reason != reason {
			t.Fatalf("POST /link = %q (%q), reason %q, want conflict (%q), reason %q", body.Error.Code, body.Error.Message, body.Reason, want, reason)
		}
	}
	approve := askToLink(t, home, device)
	check(link.ErrWaiting, "")
	approve()
	check(link.ErrLinked, "already_linked")
	if s := linkOf(t, device); s.Home == nil || s.Home.CoreID != home.CoreID() {
		t.Fatal("the conflict changed the current home")
	}
}

func TestAPieceOfAJoinCodeIsNotInWhatManagementShows(t *testing.T) {
	setTestHome(t)
	device := startLinkCore(t)
	const start, middle = "AVqm7xT2vKp9ZrLw4sNcY8bHd3FgJ6", "Qm7xT2vKp9ZrLw4sNcY8bHd3"
	for _, c := range []struct{ call, address, code string }{
		{"/link", start, "invalid_request"}, {"/link", "http://pxj-" + start + ":7589", "invalid_request"}, {"/link", "https://home.invalid/pxj_" + start, "invalid_request"},
		{"/devices/codes", start, "invalid_request"}, {"/link", "http://" + middle + ".invalid", "home_unreachable"},
	} {
		rec := manageCall(t, device.Management(), http.MethodPost, c.call, `{"address":"`+c.address+`"}`)
		if errorCodeOf(t, rec) != c.code || strings.Contains(strings.ToLower(rec.Body.String()), strings.ToLower(middle)) {
			t.Errorf("POST %s = %d %s, want %s and what was typed not repeated", c.call, rec.Code, rec.Body, c.code)
		}
		for _, path := range []string{"/link", "/status", "/glance", "/devices"} {
			if rec := manageCall(t, device.Management(), http.MethodGet, path, ""); rec.Code != http.StatusOK || strings.Contains(strings.ToLower(rec.Body.String()), strings.ToLower(middle)) {
				t.Errorf("GET %s = %d %s, want it without what was typed", path, rec.Code, rec.Body)
			}
		}
	}
	if a := linkOf(t, device).Attempt; a == nil || a.EndedAt == nil || a.Error == "" {
		t.Errorf("the last try is shown as %+v, want that it failed", a)
	}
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

func TestADeviceThatAsksToLinkIsAnnounced(t *testing.T) {
	setTestHome(t)
	home, device := startLinkCore(t), startLinkCore(t)
	address := serveLink(t, home)
	sub := home.events.Subscribe([]string{management.EventDeviceAsked}, "")
	t.Cleanup(sub.Close)
	if rec := manageCall(t, home.Management(), http.MethodPost, "/devices/linking", ""); rec.Code != http.StatusOK {
		t.Fatalf("POST /devices/linking = %d %s", rec.Code, rec.Body)
	}
	if rec := manageCall(t, device.Management(), http.MethodPost, "/link", `{"address":"`+address+`","name":"laptop"}`); rec.Code != http.StatusAccepted {
		t.Fatalf("POST /link = %d %s", rec.Code, rec.Body)
	}
	want := devicesOf(t, home).Requests[0]
	if want.DeviceLimit == nil || want.LimitedTo != nil {
		t.Fatalf("a new request should show every account by default, got %+v", want.DeviceLimit)
	}
	select {
	case ev := <-sub.Events():
		var asked management.LinkRequest
		if ev.Type != management.EventDeviceAsked || json.Unmarshal(ev.Data, &asked) != nil || !reflect.DeepEqual(asked, want) {
			t.Fatalf("event %s %s, want %s with %+v", ev.Type, ev.Data, management.EventDeviceAsked, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no event says that a device asks to link")
	}
	waiting := func() [2][]management.LinkRequest {
		var status management.Status
		var glance management.GlanceReply
		for path, into := range map[string]any{"/status": &status, "/glance": &glance} {
			if rec := manageCall(t, home.Management(), http.MethodGet, path, ""); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), into) != nil {
				t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body)
			}
		}
		return [2][]management.LinkRequest{status.LinkRequests, glance.LinkRequests}
	}
	for _, got := range waiting() {
		if len(got) != 1 || !reflect.DeepEqual(got[0], want) {
			t.Errorf("the requests waiting are %+v, want %+v", got, want)
		}
	}
	if rec := manageCall(t, home.Management(), http.MethodPost, "/devices/requests/"+want.ID+"/decline", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("decline = %d %s", rec.Code, rec.Body)
	}
	for _, got := range waiting() {
		if len(got) != 0 {
			t.Errorf("a declined request still waits: %+v", got)
		}
	}
}

func offlineJoinCode(t *testing.T, home *Core, accounts *[]string) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+link.WellKnown, home.ServeDescriptor)
	mux.Handle("POST "+link.Prefix, home.LinkHandler(home.Management()))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	code, err := home.home.NewCode(1, 0, []string{srv.URL}, accounts)
	if err != nil {
		t.Fatal(err)
	}
	return code.Join
}

func disconnectedPair(t *testing.T) (*Core, *Core) {
	t.Helper()
	setTestHome(t)
	home, device := startLinkCore(t), startLinkCore(t)
	code := offlineJoinCode(t, home, nil)
	h := device.Management()
	if rec := manageCall(t, h, http.MethodPost, "/link", `{"address":"`+code+`"}`); rec.Code != http.StatusOK {
		t.Fatalf("join = %d", rec.Code)
	}
	waitFor(t, "joined but offline", func() bool { return linkOf(t, device).Connection == management.ConnectionOffline })
	return home, device
}

func TestSwitchUnlinksOnlyTheOfflineLinkShownToThePanel(t *testing.T) {
	home, device := disconnectedPair(t)
	h := device.Management()
	revision := linkOf(t, device).SwitchRevision
	if revision == "" {
		t.Fatal("no revision for the offline link")
	}
	path := "/link/switch/" + revision
	if rec := manageCall(t, h, http.MethodDelete, path, ""); rec.Code != http.StatusOK || linkOf(t, device).State != management.LinkNone {
		t.Fatalf("confirmed switch = %d, want unlinked", rec.Code)
	}

	approve := askToLink(t, home, device)
	for _, want := range []string{management.LinkWaiting, management.LinkLinked} {
		rec := manageCall(t, h, http.MethodDelete, path, "")
		if rec.Code != http.StatusConflict || errorCodeOf(t, rec) != "conflict" || linkOf(t, device).State != want {
			t.Fatalf("stale switch = %d, want conflict and still %s", rec.Code, want)
		}
		if want == management.LinkWaiting {
			approve()
		}
	}
	if rec := manageCall(t, h, http.MethodDelete, "/link", ""); rec.Code != http.StatusOK || linkOf(t, device).State != management.LinkNone {
		t.Fatalf("manual unlink = %d, want unlinked", rec.Code)
	}
}

func TestSwitchBackDoesNotRestoreLeasesFromThePreviousLink(t *testing.T) {
	home, device := disconnectedPair(t)
	other := startLinkCore(t)
	lease := cred.Record{ID: "work", Extension: "test/sign-in", Credential: protocol.Credential{
		Kind: protocol.CredentialOAuth, AccessToken: newKey(), ExpiresAt: time.Now().Add(time.Hour).Unix(),
	}}
	if _, err := device.creds.PutLeased(home.CoreID(), lease); err != nil {
		t.Fatal(err)
	}
	dir := device.Config().CredentialsDir
	if err := os.Rename(dir, dir+".held"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, next := range []*Core{other, home} {
		code := offlineJoinCode(t, next, &[]string{})
		path := "/link/switch/" + linkOf(t, device).SwitchRevision
		if rec := manageCall(t, device.Management(), http.MethodPost, path, `{"address":"`+code+`"}`); rec.Code != http.StatusOK {
			t.Fatalf("switch = %d", rec.Code)
		}
		if _, ok := device.creds.Record(lease.ID); ok {
			t.Error("the old lease was kept when its file could not be removed")
		}
		waitFor(t, "joined but offline", func() bool { return linkOf(t, device).Connection == management.ConnectionOffline })
	}
	device.Stop()
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir+".held", dir); err != nil {
		t.Fatal(err)
	}
	restarted, err := Start(device.opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restarted.Stop)
	if s := linkOf(t, restarted); s.Home == nil || s.Home.CoreID != home.CoreID() {
		t.Fatal("the saved link did not lead back to the original home")
	}
	if rec := manageCall(t, restarted.Management(), http.MethodGet, "/accounts/work", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("old account after restart = %d, want 404", rec.Code)
	}
}
