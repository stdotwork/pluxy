package core

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/cred"
	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/management"
	"github.com/stdotwork/pluxy/next/protocol"
)

const lentHome = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func lendTo(t *testing.T, c *Core, extension string) {
	t.Helper()
	if err := c.creds.SetLeaseHome(lentHome); err != nil {
		t.Fatal(err)
	}
	lease := cred.Record{ID: "lent-1", Extension: extension, State: cred.StateActive,
		Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "tok", ExpiresAt: time.Now().Add(time.Hour).Unix()}}
	if errs := c.creds.SetLeased(lentHome, []cred.Record{lease}, nil); len(errs) > 0 {
		t.Fatal(errs)
	}
}

func lentHealth(t *testing.T, h trustHarness) management.Health {
	t.Helper()
	var r management.AccountReply
	decodeReply(t, h.expect(t, http.MethodGet, "/accounts/lent-1", nil, http.StatusOK), &r)
	return r.Account.Health
}

func (l *lentProviders) gaveUp(ext string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, failed := l.failed[ext]
	return failed
}

func reportedMissing(c *Core) []string {
	c.lentProviders.mu.Lock()
	defer c.lentProviders.mu.Unlock()
	return slices.Clone(c.lentProviders.reported)
}

const lentPackage = "acme/themes"

func startLentDevice(t *testing.T, digestOf func(*bundledBuild) string) (trustHarness, *bundledBuild, *syncBuffer) {
	t.Helper()
	logged := captureCoreLog(t)
	build := newBundledBuild(t)
	build.ship("one")
	h := newBuildCores(t, build, map[string]any{}).start(digestOf(build))
	return h, build, logged
}

func TestADeviceInstallsTheBundledPackageOfAnAccountItIsLent(t *testing.T) {
	h, _, logged := startLentDevice(t, func(b *bundledBuild) string { return b.digest })
	lendTo(t, h.c, lentPackage)
	waitUntil(t, "the device to install the package it was lent an account of", func() bool {
		p, ok := h.c.cur.Load().pkgs[lentPackage]
		return ok && p.Enabled
	})
	if p := h.c.cur.Load().pkgs[lentPackage]; p.Tier != packages.TierBundled {
		t.Errorf("installed as %q, want the bundled tier", p.Tier)
	}
	if !strings.Contains(logged.String(), "link: installed the "+lentPackage+" extension for the accounts the home lends") {
		t.Errorf("the log does not say the device installed it: %q", logged.String())
	}
}

func TestADeviceDoesNotInstallAPackagePluxyDoesNotVouchForAndSaysWhatToDo(t *testing.T) {
	h, _, logged := startLentDevice(t, func(*bundledBuild) string { return "" })
	lendTo(t, h.c, lentPackage)
	waitUntil(t, "the device to report the package it lacks", func() bool { return slices.Equal(reportedMissing(h.c), []string{lentPackage}) })
	waitUntil(t, "the device to give up installing it", func() bool { return h.c.lentProviders.gaveUp(lentPackage) })
	for range 3 {
		h.c.lentProviders.poke()
		time.Sleep(50 * time.Millisecond)
	}
	if _, ok := h.c.cur.Load().pkgs[lentPackage]; ok {
		t.Fatal("the device installed a package pluxy does not vouch for")
	}
	got := lentHealth(t, h)
	if got.State != route.HealthNoProvider || got.Action != route.ActionInstallExtension || !strings.Contains(got.Why, "vouch for") || !strings.Contains(got.Why, lentPackage) {
		t.Errorf("health = %+v, want no_provider with install_extension and why it is not installed", got)
	}
	if n := strings.Count(logged.String(), "which this device does not have; installing it"); n != 1 {
		t.Errorf("the device tried to install it %d times in a short while, want once", n)
	}
}

func TestADeviceKeepsAPackageTheUserTurnedOffTurnedOff(t *testing.T) {
	h, _, logged := startLentDevice(t, func(b *bundledBuild) string { return b.digest })
	h.expect(t, http.MethodPost, "/packages", map[string]any{"id": lentPackage, "registry": "bundled", "enable": false}, http.StatusOK)
	lendTo(t, h.c, lentPackage)
	waitUntil(t, "the device to report the package it lacks", func() bool { return slices.Equal(reportedMissing(h.c), []string{lentPackage}) })
	time.Sleep(200 * time.Millisecond)
	if p := h.c.cur.Load().pkgs[lentPackage]; p.Enabled {
		t.Fatal("the device turned a package on that the user turned off")
	}
	if strings.Contains(logged.String(), "installing it") {
		t.Errorf("the device tried to install a package that is installed: %q", logged.String())
	}
	got := lentHealth(t, h)
	if got.State != route.HealthNoProvider || got.Action != route.ActionEnableExtension || !strings.Contains(got.Why, "turned off") {
		t.Errorf("health = %+v, want no_provider with enable_extension and that it is turned off", got)
	}
}

func TestAnInstalledProviderThatDidNotStartIsSaidSo(t *testing.T) {
	c := &Core{}
	c.cur.Store(&snapshot{pkgs: packages.State{lentPackage: {ID: lentPackage, Enabled: true}}, failed: map[string]string{lentPackage: "exec: no such file"}})
	why, action := newLentProviders(c).gap(lentPackage, true)
	if action != route.ActionCheckExtension || !strings.Contains(why, "did not start: exec: no such file") {
		t.Fatalf("gap = %q, %q; want check_extension and why it did not start", why, action)
	}
}

func TestADeviceTriesToInstallAProviderAgainAfterTheRetryWait(t *testing.T) {
	restore := lentInstallRetry
	t.Cleanup(func() { lentInstallRetry = restore })
	h, _, logged := startLentDevice(t, func(*bundledBuild) string { return "" })
	lentInstallRetry = 100 * time.Millisecond
	lendTo(t, h.c, lentPackage)
	waitUntil(t, "the device to try installing the package a second time", func() bool {
		return strings.Count(logged.String(), "installing it from the packages pluxy vouches for") >= 2
	})
}

func TestAnAccountOfThisPluxyWhoseExtensionIsNotInstalledSaysSo(t *testing.T) {
	c := &Core{}
	c.cur.Store(&snapshot{pkgs: packages.State{}})
	why, action := newLentProviders(c).gap(lentPackage, false)
	if action != route.ActionInstallExtension || !strings.Contains(why, "not installed on this pluxy") {
		t.Fatalf("gap = %q, %q; want install_extension and that it is not installed on this pluxy", why, action)
	}
}
