package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mgmt "github.com/stdotwork/pluxy/management"
)

const lentChatBody = `{"model":"fake-model","messages":[{"role":"user","content":"hi"}]}`

type lendingHome struct {
	*stoppableHome
	pkg string
}

func startLendingHome(t *testing.T) lendingHome {
	t.Helper()
	dir := t.TempDir()
	pkg := testPackageID(t, "test/lend", "0.1.0")
	cfg, err := json.Marshal(map[string]any{
		"listen":          fmt.Sprintf("127.0.0.1:%d", freePort(t)),
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(dir, "credentials"),
		"extension":       map[string]any{"manifest": filepath.Join(pkg, "pluxy-extension.json"), "accounts": []any{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	h := &stoppableHome{path: filepath.Join(dir, "config.json")}
	if err := os.WriteFile(h.path, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	h.start(t)
	return lendingHome{h, pkg}
}

func startLendingDevice(t *testing.T) linkCore {
	t.Helper()
	pkg := testPackageID(t, "test/lend", "0.1.0")
	base, path, _ := runCoreArgs(t, map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
		"extension":       map[string]any{"manifest": filepath.Join(pkg, "pluxy-extension.json"), "accounts": []any{}},
	})
	return linkCore{base: base, state: filepath.Join(filepath.Dir(path), "state"),
		env: []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}}
}

func addTestKeyAccount(t *testing.T, base, id string) {
	t.Helper()
	var l loginReply
	body := map[string]any{"id": id, "method": "api_key", "input": map[string]string{"api_key": "lend-key-" + id}}
	if code := manage(t, base, http.MethodPost, "/accounts", body, &l); code != http.StatusAccepted {
		t.Fatalf("adding the key account: status %d", code)
	}
	for deadline := time.Now().Add(15 * time.Second); l.Login.State == "pending" && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
		manage(t, base, http.MethodGet, "/logins/"+l.Login.ID, nil, &l)
	}
	if l.Login.State != "done" {
		t.Fatalf("adding the key account: %+v", l.Login)
	}
}

func lentChat(t *testing.T, c linkCore) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	resp := post(t, ctx, c.base, clientKey, lentChatBody)
	defer resp.Body.Close()
	return resp.StatusCode
}

func touch(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

func startedWithQueuedUsage(t *testing.T, restartWith string) (home lendingHome, name string) {
	t.Helper()
	home = startLendingHome(t)
	dev := startLendingDevice(t)
	addTestKeyAccount(t, home.base, "work")
	linkDevice(t, home.linkCore, dev)
	within(t, 15*time.Second, "the device lists your home's account", func() bool { return dev.sources(t)["work"] == "home" })
	name = home.devices(t).Devices[0].Name

	home.stop()
	within(t, 10*time.Second, "the device sees its home go", func() bool { return dev.linkStatus(t).Connection != mgmt.ConnectionOnline })
	for range 3 {
		if status := lentChat(t, dev); status != http.StatusOK {
			t.Fatalf("a chat request to the device while its home is away: status %d", status)
		}
	}
	touch(t, filepath.Join(home.pkg, restartWith))
	home.start(t)
	return home, name
}

func requireUsageUnderTheLentAccount(t *testing.T, home lendingHome, name string) {
	t.Helper()
	var events mgmt.UsageEventsReply
	within(t, 60*time.Second, "your home has the device's three requests", func() bool {
		events = home.usageEvents(t, "--device", name)
		return len(events.Events) >= 3
	})
	public := home.publicID(t, "work")
	for _, e := range events.Events {
		if e.Account != "work" {
			t.Errorf("the home stored a request the device made on the account it lent under %q, want its account ID work (its public ID is %s)", e.Account, public)
		}
	}
	if n := len(events.Events); n != 3 {
		t.Errorf("the home stored %d of the device's requests, want 3", n)
	}
}

func TestAHomeStoresADevicesUsageUnderAnAccountItCannotLeaseRightNow(t *testing.T) {
	t.Parallel()
	home, name := startedWithQueuedUsage(t, "lease-fail")
	within(t, 30*time.Second, "your home says it could not make a lease of work yet", func() bool {
		for _, a := range home.devices(t).Accounts {
			if a.ID == "work" && !a.Lent && a.Why != "" {
				return true
			}
		}
		return false
	})
	requireUsageUnderTheLentAccount(t, home, name)
}

func TestAHomeStoresADevicesUsageThatArrivesBeforeItsLenderKnowsWhatItLends(t *testing.T) {
	t.Parallel()
	home, name := startedWithQueuedUsage(t, "lease-hold")
	within(t, 30*time.Second, "your home's lender to reach the lease", func() bool {
		_, err := os.Stat(filepath.Join(home.pkg, "lease-held"))
		return err == nil
	})
	within(t, 30*time.Second, "the device to connect to your home", func() bool {
		d := home.devices(t).Devices
		return len(d) == 1 && d[0].Online
	})
	time.Sleep(time.Second)
	touch(t, filepath.Join(home.pkg, "release-lease"))
	requireUsageUnderTheLentAccount(t, home, name)
}

func TestRoutingChangesReachDevicesWhileALeaseIsBlocked(t *testing.T) {
	t.Parallel()
	home, dev := startLendingHome(t), startLendingDevice(t)
	linkDevice(t, home.linkCore, dev)
	var before time.Time
	within(t, 15*time.Second, "the device confirms its first routing", func() bool {
		s := home.devices(t).Devices[0].Status
		if s == nil || s.RoutingCurrent == nil || !*s.RoutingCurrent || s.RoutingState != "applied" {
			return false
		}
		before = s.ReportedAt
		return true
	})

	touch(t, filepath.Join(home.pkg, "lease-hold"))
	defer touch(t, filepath.Join(home.pkg, "release-lease"))
	addTestKeyAccount(t, home.base, "work")
	within(t, 10*time.Second, "the provider is preparing a lease", func() bool {
		_, err := os.Stat(filepath.Join(home.pkg, "lease-held"))
		return err == nil
	})
	if r := home.cli(t, "settings", "set", "routing.max_attempts=8"); r.code != 0 {
		t.Fatalf("changing routing: %+v", r)
	}
	s := home.devices(t).Devices[0].Status
	if s == nil || s.RoutingCurrent == nil || *s.RoutingCurrent && s.ReportedAt.Equal(before) {
		t.Fatalf("home still credits the previous routing report after the edit: %+v", s)
	}
	within(t, 5*time.Second, "the device uses the new routing before the lease is released", func() bool {
		var settings mgmt.Settings
		return manage(t, dev.base, http.MethodGet, "/settings", nil, &settings) == http.StatusOK && settings.Routing.MaxAttempts == 8
	})
}

func TestARequestRunningWhenTheHomeTurnsItsAccountOffIsFiledUnderThatAccount(t *testing.T) {
	t.Parallel()
	upstream := newGate(t)
	home, dev := startLendingHome(t), startLendingDevice(t)
	addTestKeyAccount(t, home.base, "work")
	change := func(fields map[string]any) {
		t.Helper()
		if code := manage(t, home.base, http.MethodPatch, "/accounts/work", fields, nil); code != http.StatusOK {
			t.Fatalf("changing work on the home to %v: status %d", fields, code)
		}
	}
	change(map[string]any{"models": []string{"gated"}, "settings": map[string]any{"gate": upstream.URL}})
	linkDevice(t, home.linkCore, dev)
	within(t, 15*time.Second, "the device lists your home's account", func() bool { return dev.sources(t)["work"] == "home" })

	running := streamUntil(t, context.Background(), dev.base, "gated", "v=0.1.0")
	change(map[string]any{"disabled": true})
	within(t, 15*time.Second, "the device drops the account", func() bool { return len(dev.sources(t)) == 0 })
	upstream.open()
	if reply := rest(running); !strings.Contains(reply, "done") {
		t.Fatalf("the running request ended with %q, want its whole reply", reply)
	}

	name := home.devices(t).Devices[0].Name
	var events mgmt.UsageEventsReply
	within(t, 15*time.Second, "your home has the device's request", func() bool {
		events = home.usageEvents(t, "--device", name)
		return len(events.Events) == 1
	})
	if got := events.Events[0].Account; got != "work" {
		t.Errorf("the home filed the request under %q, want work", got)
	}
}
