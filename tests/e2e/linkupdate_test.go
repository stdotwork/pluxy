//go:build unix

package e2e

import (
	"net/http"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/packages"
	mgmt "github.com/stdotwork/pluxy/management"
)

func TestHomeUpdatesOnlyWithPermissionAndVerifiedRelease(t *testing.T) {
	t.Parallel()
	s := fakeReleases(t)
	start := func(version string) linkCore {
		in := installRelease(t, s, version)
		cfg, base := undoConfig(t)
		env := append(outsideContainer(), testHomeEnv(t.TempDir())...)
		if version == "1.0.0" {
			startUpdateService(t, in, cfg, base, env)
		} else {
			startInstalledCore(t, env, in.link, cfg)
		}
		return linkCore{base: base, env: []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}}
	}
	home, dev := start("1.1.0"), start("1.0.0")
	linkDevice(t, home, dev)
	wait := func(version, state string, allow bool) {
		t.Helper()
		var d mgmt.Device
		for until := time.Now().Add(time.Minute); time.Now().Before(until); time.Sleep(100 * time.Millisecond) {
			var view mgmt.DevicesReply
			(&runningCore{base: home.base}).get(t, "/devices", &view)
			d = view.Devices[0]
			if d.Version == version && d.Update != nil && d.Update.Allowed == allow && d.Update.State == state {
				return
			}
		}
		t.Fatalf("wanted %s %s %t, got %s %+v", version, state, allow, d.Version, d.Update)
	}
	wait("1.0.0", "ready", false)
	link := dev.linkStatus(t)
	request := func(want int) {
		t.Helper()
		if code, b := managedJSON(t, home.base, managementKey, http.MethodPost, "/devices/"+link.CoreID+"/update", nil); code != want {
			t.Fatalf("update: %d %s", code, b)
		}
	}
	request(409)
	if r := dev.cli(t, "link", "updates", "allow"); r.code != 0 {
		t.Fatalf("allow: %+v", r)
	}
	wait("1.0.0", "ready", true)
	wrong, err := packages.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	archive := s.archive(t, "1.1.0")
	s.publish(t, "1.1.0", archive, wrong)
	request(202)
	wait("1.0.0", "refused", true)
	s.publish(t, "1.1.0", archive, s.key)
	if r := home.cli(t, "device", "update", link.CoreID); r.code != 0 {
		t.Fatalf("update: %+v", r)
	}
	wait("1.1.0", "ready", true)
	s.buildExitsAfterStart(t)
	s.publish(t, exitsAfterStart, s.archive(t, exitsAfterStart), s.key)
	request(202)
	wait("1.1.0", "restored", true)
	request(409)
	if r := dev.cli(t, "link", "updates", "deny"); r.code != 0 {
		t.Fatalf("deny: %+v", r)
	}
	wait("1.1.0", "restored", false)
}
