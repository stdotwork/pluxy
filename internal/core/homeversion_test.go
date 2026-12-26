package core

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/internal/packages"
)

const themesID = "acme/themes"

func homeAt(version string) link.HomePackage {
	return link.HomePackage{ID: themesID, Enabled: true, Version: version}
}

func trustedRegistryCore(t *testing.T, versions ...string) trustHarness {
	t.Helper()
	acme := newKeyPair(t)
	reg := newVersionedRegistry(t)
	reg.key, reg.tier = &acme, packages.TierVerified
	reg.publish(versions...)
	h := startUpkeepCore(t, homeRegistry(reg), nil)
	h.expect(t, http.MethodPost, "/trusted-keys", map[string]string{"name": "acme", "key": acme.Public}, http.StatusOK)
	return h
}

func themesVersion(c *Core) string {
	return c.cur.Load().pkgs[themesID].Version
}

func settle(c *Core) {
	for range 3 {
		c.lentProviders.poke()
		time.Sleep(100 * time.Millisecond)
	}
}

func TestTheHomeSharesTheVersionOfEachPackageExceptATrial(t *testing.T) {
	got := sharedPackages(packages.State{
		"acme/one":   {ID: "acme/one", Version: "1.2.0", Enabled: true, Registry: "acme"},
		"acme/mine":  {ID: "acme/mine", Version: "1.0.0", Source: packages.Source{Kind: packages.SourceFolder, Path: "/home/me/mine"}},
		"acme/tried": {ID: "acme/tried", Version: "0.9.0", Trial: true},
	})
	want := []link.HomePackage{{ID: "acme/mine", Version: "1.0.0"},
		{ID: "acme/one", Enabled: true, Version: "1.2.0", Source: packages.Source{Kind: packages.SourceRegistry, ID: "acme/one", Registry: "acme"}}, {ID: "acme/tried"}}
	if !slices.Equal(got, want) {
		t.Errorf("the home shares %+v, want %+v", got, want)
	}
}

func TestADeviceInstallsTheVersionItsHomeRuns(t *testing.T) {
	h := trustedRegistryCore(t, "1.1.0", "1.0.0")
	logged := captureCoreLog(t)
	c := restartLinked(t, h.c, homeAt("1.0.0"))
	waitUntil(t, "the device to install your home's extension", func() bool { _, ok := c.cur.Load().pkgs[themesID]; return ok })
	if v := themesVersion(c); v != "1.0.0" {
		t.Errorf("the device installed %s, want 1.0.0 as the home runs", v)
	}
	waitUntil(t, "the log to say the device installed it", func() bool {
		return strings.Contains(logged.String(), "link: installed the "+themesID+" extension your home has installed")
	})
}

func TestADeviceMovesToTheVersionItsHomeRunsDownAndUp(t *testing.T) {
	h := trustedRegistryCore(t, "1.1.0", "1.0.0")
	h.installThemes(t, "1.1.0")
	logged := captureCoreLog(t)
	c := restartLinked(t, h.c, homeAt("1.0.0"))
	waitUntil(t, "the device to move down to your home's version", func() bool { return themesVersion(c) == "1.0.0" })
	waitUntil(t, "the log to say the device moved", func() bool {
		return strings.Contains(logged.String(), "link: this device now runs the "+themesID+" extension 1.0.0, as your home does (it ran 1.1.0)")
	})
	if p := c.cur.Load().pkgs[themesID]; !p.Enabled || p.Tier != packages.TierVerified {
		t.Errorf("after the move the package is %+v, want it on and verified", p)
	}
	c = restartLinked(t, c, homeAt("1.1.0"))
	waitUntil(t, "the device to move up to your home's version", func() bool { return themesVersion(c) == "1.1.0" })
}

func TestAPinOnTheDeviceWinsOverTheHomesVersionUntilUnpinned(t *testing.T) {
	h := trustedRegistryCore(t, "1.1.0", "1.0.0")
	h.installThemes(t, "1.1.0")
	h.expect(t, http.MethodPost, "/packages/acme/themes/pin", nil, http.StatusOK)
	logged := captureCoreLog(t)
	c := restartLinked(t, h.c, homeAt("1.0.0"))
	waitUntil(t, "the device to say why it keeps its version", func() bool {
		return strings.Contains(logged.String(), "and this device keeps 1.1.0 because it is pinned here")
	})
	settle(c)
	if v := themesVersion(c); v != "1.1.0" {
		t.Fatalf("the device moved a pinned package to %s", v)
	}
	if n := strings.Count(logged.String(), "because it is pinned here"); n != 1 {
		t.Errorf("the device said %d times why it keeps its version, want once", n)
	}
	if _, err := c.Unpin(themesID); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the device to follow your home once unpinned", func() bool { return themesVersion(c) == "1.0.0" })
}

func (l *lentProviders) failedAt(ext string) time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.failed[ext].at
}

func TestADeviceKeepsItsVersionWhileNoRegistryOffersTheHomesAndSaysSoOnce(t *testing.T) {
	restore := lentInstallRetry
	t.Cleanup(func() { lentInstallRetry = restore })
	lentInstallRetry = 100 * time.Millisecond
	h := trustedRegistryCore(t, "1.1.0", "1.0.0")
	h.installThemes(t, "1.1.0")
	logged := captureCoreLog(t)
	c := restartLinked(t, h.c, homeAt("2.0.0"))
	waitUntil(t, "the device to give up for now", func() bool { return c.lentProviders.gaveUp(themesID) })
	first := c.lentProviders.failedAt(themesID)
	waitUntil(t, "the device to try again after the wait", func() bool { return c.lentProviders.failedAt(themesID).After(first) })
	if v := themesVersion(c); v != "1.1.0" {
		t.Fatalf("the device runs %s, want it to keep 1.1.0", v)
	}
	if n := strings.Count(logged.String(), "error: link: your home runs the "+themesID+" extension 2.0.0, and this device keeps 1.1.0: no registry this device uses offers"); n != 1 {
		t.Errorf("the device logged %d times why it keeps its version, want once:\n%s", n, logged.String())
	}
	if strings.Contains(logged.String(), "comes with pluxy") {
		t.Errorf("the log tells a package from a registry to match the pluxy versions:\n%s", logged.String())
	}
	c = restartLinked(t, c, homeAt("1.0.0"))
	waitUntil(t, "the device to follow a version a registry offers", func() bool { return themesVersion(c) == "1.0.0" })
}

func TestADeviceWithAPackageThatComesWithPluxySaysToMatchThePluxyVersions(t *testing.T) {
	restore := lentInstallRetry
	t.Cleanup(func() { lentInstallRetry = restore })
	lentInstallRetry = 100 * time.Millisecond
	device := startBundledDevice(t, themesID)
	installBundled(t, device, themesID, true)
	before := themesVersion(device)
	logged := captureCoreLog(t)
	c := restartLinked(t, device, homeAt("9.9.9"))
	waitUntil(t, "the device to give up for now", func() bool { return c.lentProviders.gaveUp(themesID) })
	first := c.lentProviders.failedAt(themesID)
	waitUntil(t, "the device to try again after the wait", func() bool { return c.lentProviders.failedAt(themesID).After(first) })
	if v := themesVersion(c); v != before {
		t.Fatalf("the device runs %s, want it to keep %s", v, before)
	}
	const line = "error: link: your home runs the " + themesID + " extension 9.9.9, and this device keeps "
	for _, want := range []string{"no registry this device uses offers the " + themesID + " extension 9.9.9", "it comes with pluxy", "update pluxy on this device or on your home so both run the same version", "pluxy link status"} {
		if !strings.Contains(logged.String(), want) {
			t.Errorf("the log lacks %q:\n%s", want, logged.String())
		}
	}
	if n := strings.Count(logged.String(), line); n != 1 {
		t.Errorf("the device logged %d times why it keeps its version, want once:\n%s", n, logged.String())
	}
}

func TestADeviceDoesNotMoveToAVersionPluxyDoesNotVouchFor(t *testing.T) {
	reg := newVersionedRegistry(t)
	reg.publish("1.1.0", "1.0.0")
	h := startUpkeepCore(t, homeRegistry(reg), nil)
	h.installThemes(t, "1.1.0")
	logged := captureCoreLog(t)
	c := restartLinked(t, h.c, homeAt("1.0.0"))
	waitUntil(t, "the device to give up for now", func() bool { return c.lentProviders.gaveUp(themesID) })
	if v := themesVersion(c); v != "1.1.0" {
		t.Errorf("the device moved to %s from a registry it does not trust", v)
	}
	waitUntil(t, "the log to say why the device keeps its version", func() bool {
		return strings.Contains(logged.String(), "error: link: your home runs the "+themesID+" extension 1.0.0, and this device keeps 1.1.0")
	})
}

func TestADeviceOfAHomeThatSendsNoVersionsKeepsWhatItRuns(t *testing.T) {
	h := trustedRegistryCore(t, "1.1.0", "1.0.0")
	h.installThemes(t, "1.0.0")
	c := restartLinked(t, h.c, homePackage(themesID, true))
	settle(c)
	if v := themesVersion(c); v != "1.0.0" {
		t.Errorf("the device moved to %s, though its home names no version", v)
	}

	fresh := trustedRegistryCore(t, "1.1.0", "1.0.0")
	d := restartLinked(t, fresh.c, homePackage(themesID, true))
	waitUntil(t, "the device to install your home's extension", func() bool { _, ok := d.cur.Load().pkgs[themesID]; return ok })
	if v := themesVersion(d); v != "1.1.0" {
		t.Errorf("the device installed %s, want the newest its registry offers when the home names no version", v)
	}
}

func TestADeviceHoldsAVersionItRolledBackAndRetriesAtOnceForANewHomeVersion(t *testing.T) {
	l := newLentProviders(&Core{})
	s := &snapshot{pkgs: packages.State{
		"acme/pinned":  {ID: "acme/pinned", Version: "1.0.0", Pinned: true},
		"acme/crashed": {ID: "acme/crashed", Version: "1.0.0", RolledBack: &packages.RolledBack{From: "1.1.0", Reason: "it crashed"}},
		"acme/behind":  {ID: "acme/behind", Version: "1.0.0", RolledBack: &packages.RolledBack{From: "1.0.5"}},
		"acme/same":    {ID: "acme/same", Version: "1.1.0"},
	}}
	home := map[string]link.HomePackage{}
	for _, id := range []string{"acme/pinned", "acme/crashed", "acme/behind", "acme/same", "acme/absent"} {
		home[id] = link.HomePackage{ID: id, Enabled: true, Version: "1.1.0"}
	}
	if got := l.versionMoves(s, home); len(got) != 1 || got[0] != "acme/behind" {
		t.Errorf("the device moves %v, want only acme/behind", got)
	}

	l.failed["acme/behind"] = lentFailure{why: "no registry offers it", version: "1.0.9", at: time.Now()}
	l.forget([]string{"acme/behind"}, home)
	if l.gaveUp("acme/behind") {
		t.Error("a failure for an older home version still holds back the home's new version")
	}
}
