package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const lentHome = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func lendTo(t *testing.T, c *Core, extensions ...string) {
	t.Helper()
	if err := c.creds.SetLeaseHome(lentHome); err != nil {
		t.Fatal(err)
	}
	leases := []cred.Record{}
	for i, extension := range extensions {
		leases = append(leases, cred.Record{ID: fmt.Sprintf("lent-%d", i+1), Extension: extension, State: cred.StateActive,
			Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "tok", ExpiresAt: time.Now().Add(time.Hour).Unix()}})
	}
	if errs := c.creds.SetLeased(lentHome, leases, nil); len(errs) > 0 {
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
	return slices.Clone(c.lentProviders.missing)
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
	waitUntil(t, "the log to say the device installed it", func() bool {
		return strings.Contains(logged.String(), "link: installed the "+lentPackage+" extension for the accounts your home lends")
	})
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

func TestReconnectRetriesAFailedProviderWithoutWaitingForBackoff(t *testing.T) {
	c := &Core{}
	c.cur.Store(&snapshot{})
	l := newLentProviders(c)
	l.done(lentPackage, &lentFailure{
		state: management.ProviderFailed, tries: 2, at: time.Now().Add(-lentFirstRetry - time.Second),
	})
	if l.backoff(lentPackage) <= 0 {
		t.Fatal("second failure should still be in backoff")
	}

	l.online()
	if delay := l.backoff(lentPackage); delay != 0 {
		t.Fatalf("retry after reconnect delayed by %s", delay)
	}
	if why, action := l.gap(lentPackage, true); action != route.ActionWait {
		t.Fatalf("gap = %q, %q; want wait for the immediate retry", why, action)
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

type slowDownloads struct {
	release map[string]func()
	letGo   map[string]chan struct{}

	mu        sync.Mutex
	started   []string
	cancelled []string
}

func (d *slowDownloads) record(list *[]string, id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	*list = append(*list, id)
}

func (d *slowDownloads) seen(list *[]string, id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Contains(*list, id)
}

func startSlowLentDevice(t *testing.T, ids ...string) (trustHarness, *slowDownloads, *syncBuffer) {
	t.Helper()
	logged := captureCoreLog(t)
	d := &slowDownloads{release: map[string]func(){}, letGo: map[string]chan struct{}{}}
	archives := map[string][]byte{}
	for _, id := range ids {
		archives[id] = archiveOf(t, []struct {
			name, body string
			mode       int64
		}{{"pluxy-extension.json", strings.Replace(themeManifestAt("1.0.0"), lentPackage, id, 1), 0o644}, {"themes/dusk.json", `{"name": "Dusk"}`, 0o644}})
		ch := make(chan struct{})
		d.letGo[id], d.release[id] = ch, sync.OnceFunc(func() { close(ch) })
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("id")
		d.record(&d.started, id)
		select {
		case <-d.letGo[id]:
			_, _ = w.Write(archives[id])
		case <-r.Context().Done():
			d.record(&d.cancelled, id)
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() {
		for _, release := range d.release {
			release()
		}
	})
	entries := map[string]any{}
	for id, arc := range archives {
		entries[id] = map[string]any{"title": id, "summary": "One theme.", "kinds": []string{"theme"},
			"releases": []any{map[string]any{"version": "1.0.0", "artifacts": map[string]any{"any": map[string]any{
				"url": srv.URL + "/package.tar.gz?id=" + id, "sha256": sha256Of(arc), "size": len(arc)}}}}}
	}
	build := newBundledBuild(t)
	body, err := json.Marshal(map[string]any{"registry_version": 1, "packages": entries})
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(build.dir, "index.json"), string(body))
	h := newBuildCores(t, build, map[string]any{}).start(sha256Of(body))
	if !h.c.buildFollowed(context.Background()) {
		t.Fatal("core did not finish reading the packages that come with it")
	}
	h.c.registryClient = srv.Client()
	return h, d, logged
}

func TestADeviceStopsInstallingAProviderWhoseLeaseIsGone(t *testing.T) {
	h, downloads, logged := startSlowLentDevice(t, lentPackage)
	lendTo(t, h.c, lentPackage)
	waitUntil(t, "the device to start downloading the package it was lent an account of", func() bool { return downloads.seen(&downloads.started, lentPackage) })
	lendTo(t, h.c)
	waitUntil(t, "the device to stop the download whose lease is gone", func() bool { return downloads.seen(&downloads.cancelled, lentPackage) })
	waitUntil(t, "the device to say it stopped", func() bool {
		return strings.Contains(logged.String(), "link: your home no longer lends accounts of the "+lentPackage+" extension nor has it turned on, so this device stops installing it")
	})
	if _, ok := h.c.cur.Load().pkgs[lentPackage]; ok {
		t.Fatal("the device installed a package whose lease is gone")
	}
	if h.c.lentProviders.gaveUp(lentPackage) {
		t.Error("the stopped install counts as a failure to retry later")
	}
	if strings.Contains(logged.String(), "installing it failed") {
		t.Errorf("the stopped install is logged as a failure: %q", logged.String())
	}
	if left, _ := os.ReadDir(filepath.Join(h.c.pkgDir, ".staging")); len(left) > 0 {
		t.Errorf("the stopped install left %d staged folders behind", len(left))
	}
	waitUntil(t, "the device to tell its home it lacks nothing", func() bool { return len(reportedMissing(h.c)) == 0 })
	lendTo(t, h.c, lentPackage)
	waitUntil(t, "the lent account to say its provider is being installed again", func() bool {
		got := lentHealth(t, h)
		return got.State == route.HealthNoProvider && strings.Contains(got.Why, "installing it now")
	})
	downloads.release[lentPackage]()
	waitUntil(t, "the device to install the package once it is lent an account of it again", func() bool {
		p, ok := h.c.cur.Load().pkgs[lentPackage]
		return ok && p.Enabled
	})
}

type delayedCancellation struct {
	http.RoundTripper
	release <-chan struct{}
}

func (d delayedCancellation) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := d.RoundTripper.RoundTrip(req)
	if req.Context().Err() != nil {
		<-d.release
	}
	return resp, err
}

func TestSwitchDropsProvidersEvenWhenAnOldInstallFinishesLate(t *testing.T) {
	switchDuringProviderInstall(t, "https://example.invalid/private/index.json", false)
}

func TestSwitchRejectsAProviderConfirmationFromThePreviousHome(t *testing.T) {
	reg := newVersionedRegistry(t)
	reg.publish("1.0.0")
	switchDuringProviderInstall(t, reg.path, true)
}

func switchDuringProviderInstall(t *testing.T, private string, review bool) {
	t.Helper()
	const busy = "acme/busy"
	h, downloads, _ := startSlowLentDevice(t, busy)
	transport := h.c.registryClient.Transport
	from := packages.Source{Kind: packages.SourceURL, ID: lentPackage, URL: private}
	h.c = restartLinked(t, h.c, link.HomePackage{ID: lentPackage, Source: from})
	h.h = h.c.Management()
	if !h.c.buildFollowed(t.Context()) {
		t.Fatal("core did not finish reading the bundled packages")
	}
	release := make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	t.Cleanup(resume)
	h.c.registryClient = &http.Client{Transport: delayedCancellation{transport, release}}

	token := protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: newKey(), ExpiresAt: time.Now().Add(time.Hour).Unix()}
	if _, err := h.c.creds.PutLeased(atticID, cred.Record{ID: "work", Extension: lentPackage, Credential: token}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "old report names its registry", func() bool { return strings.Contains(h.lacks(t).Why, private) })
	var consent management.InstallProvidersRequest
	if review {
		h.expect(t, http.MethodPost, "/link/providers", nil, http.StatusAccepted)
		waitUntil(t, "old provider ready to confirm", func() bool { return h.lacks(t).Gate != nil })
		offer := h.lacks(t)
		if offer.Gate.SHA256 == "" {
			t.Fatal("old provider offered without a digest")
		}
		consent.Allow = []management.ProviderConsent{{ID: offer.ID, SHA256: offer.Gate.SHA256}}
	}
	if _, err := h.c.creds.PutLeased(atticID, cred.Record{ID: "busy", Extension: busy, Credential: token}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "second download started", func() bool { return downloads.seen(&downloads.started, busy) })
	other := startLinkCore(t)
	code, err := other.home.NewCode(1, 0, []string{serveLink(t, other)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	path := "/link/switch/" + linkOf(t, h.c).SwitchRevision
	var s management.LinkStatus
	decodeReply(t, h.expect(t, http.MethodPost, path, management.LinkToHomeRequest{Address: code.Join}, http.StatusOK), &s)
	if s.Home == nil || s.Home.CoreID != other.CoreID() || len(s.Providers) != 0 {
		t.Errorf("switch returned home %+v, providers %+v", s.Home, s.Providers)
	}
	waitUntil(t, "old download cancelled", func() bool { return downloads.seen(&downloads.cancelled, busy) })
	waitFor(t, "online at the new home", func() bool { return linkOf(t, h.c).Connection == management.ConnectionOnline })
	if review {
		h.expect(t, http.MethodPost, "/link/providers", consent, http.StatusConflict)
	}
	raw, err := json.Marshal(lentAccount{ID: "again", Extension: lentPackage, Credential: token})
	if err != nil {
		t.Fatal(err)
	}
	other.home.Lend([]json.RawMessage{raw}, nil, nil)
	waitFor(t, "new loan for the same provider", func() bool { _, ok := h.c.creds.Record("again"); return ok })
	var account management.AccountReply
	decodeReply(t, h.expect(t, http.MethodGet, "/accounts/again", nil, http.StatusOK), &account)
	if strings.Contains(account.Account.Health.Why, private) {
		t.Errorf("new loan shows the old provider failure: %+v", account.Account.Health)
	}
	resume()
	waitUntil(t, "both sides show only the new loan's provider", func() bool {
		got := devicesOf(t, other).Devices[0].Providers
		return len(got) == 1 && got[0].ID == lentPackage && got[0].State == management.ProviderUnavailable && h.lacks(t).State == management.ProviderUnavailable
	})
}

func TestADeviceChecksItsLeasesAgainBeforeEachMissingProviderItInstalls(t *testing.T) {
	const busy, dropped = "acme/busy", "acme/zthemes"
	h, downloads, logged := startSlowLentDevice(t, busy, lentPackage, dropped)
	lendTo(t, h.c, busy)
	waitUntil(t, "the device to start downloading the first package", func() bool { return downloads.seen(&downloads.started, busy) })
	lendTo(t, h.c, busy, lentPackage, dropped)
	downloads.release[busy]()
	waitUntil(t, "the device to start downloading the next package", func() bool { return downloads.seen(&downloads.started, lentPackage) })
	lendTo(t, h.c, busy, lentPackage)
	downloads.release[lentPackage]()
	waitUntil(t, "the device to install the package it is still lent", func() bool {
		p, ok := h.c.cur.Load().pkgs[lentPackage]
		return ok && p.Enabled
	})
	waitUntil(t, "the device to look at its leases again", func() bool {
		return slices.Equal(reportedMissing(h.c), []string{busy, lentPackage}) || downloads.seen(&downloads.started, dropped)
	})
	if downloads.seen(&downloads.started, dropped) {
		t.Errorf("the device went on to download %s after its lease was gone", dropped)
	}
	if n := strings.Count(logged.String(), "installing it from the packages pluxy vouches for"); n != 2 {
		t.Errorf("the device started %d installs, want 2: %q", n, logged.String())
	}
}

func TestAnAccountOfThisPluxyWhoseExtensionIsNotInstalledSaysSo(t *testing.T) {
	c := &Core{}
	c.cur.Store(&snapshot{pkgs: packages.State{}})
	why, action := newLentProviders(c).gap(lentPackage, false)
	if action != route.ActionInstallExtension || !strings.Contains(why, "not installed on this pluxy") {
		t.Fatalf("gap = %q, %q; want install_extension and that it is not installed on this pluxy", why, action)
	}
}
