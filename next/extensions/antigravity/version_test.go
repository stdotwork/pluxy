package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/antigravity/agtest"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const googleBase = "https://daily-cloudcode-pa.googleapis.com"

func TestMain(m *testing.M) {
	manifestURL = "http://127.0.0.1:1/manifest/latest-arm64-mac.yml"
	m.Run()
}

type updater struct {
	*httptest.Server
	hits    atomic.Int32
	mu      sync.Mutex
	status  int
	body    string
	agent   string
	release chan struct{}
}

func newUpdater(t *testing.T, body string) *updater {
	t.Helper()
	u := &updater{status: http.StatusOK, body: body}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.hits.Add(1)
		u.mu.Lock()
		status, body, release := u.status, u.body, u.release
		u.agent = r.Header.Get("User-Agent")
		u.mu.Unlock()
		if release != nil {
			<-release
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(u.Close)
	old, oldNow := manifestURL, versionNow
	manifestURL = u.URL + "/manifest/latest-arm64-mac.yml"
	t.Cleanup(func() {
		manifestURL, versionNow = old, oldNow
		resetVersion()
	})
	resetVersion()
	return u
}

func (u *updater) set(status int, body string) {
	u.mu.Lock()
	u.status, u.body = status, body
	u.mu.Unlock()
}

func resetVersion() {
	pulled.mu.Lock()
	pulled.entries = nil
	pulled.seq = 0
	pulled.mu.Unlock()
}

func TestManifestVersion(t *testing.T) {
	for in, want := range map[string]string{
		"version: 2.31.0\npath: Antigravity-2.31.0.zip\nsha512: abc\n": "2.31.0",
		"version: '2.31.0'\n":                    "2.31.0",
		"files:\n  - url: a\nversion: 10.0.12\n": "10.0.12",
		"version: 2.31\n":                        "",
		"version: 2.31.0-beta.1\n":               "",
		"version: v2.31.0\n":                     "",
		"version: \n":                            "",
		"path: a.zip\n":                          "",
		"":                                       "",
		"<html>nope</html>":                      "",
	} {
		got, ok := manifestVersion([]byte(in))
		if ok != (want != "") || ok && got != want {
			t.Errorf("manifest %q gave %q, %v; want %q", in, got, ok, want)
		}
	}
}

func TestUserAgentFor(t *testing.T) {
	if got, want := userAgentFor(fallbackVersion), "antigravity/hub/2.29.0 (aidev_client; os_type=darwin; arch=arm64; cl=1013060670)"; got != want {
		t.Errorf("fallback user agent %q, want %q", got, want)
	}
	if got, want := userAgentFor("2.31.0"), "antigravity/hub/2.31.0 (aidev_client; os_type=darwin; arch=arm64)"; got != want {
		t.Errorf("pulled user agent %q, want %q", got, want)
	}
}

func pullDone(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		pulled.mu.Lock()
		busy := false
		for _, e := range pulled.entries {
			busy = busy || e.pulling
		}
		pulled.mu.Unlock()
		if !busy {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the version pull did not finish")
}

func TestAppVersionIsPulledInTheBackgroundAndKept(t *testing.T) {
	u := newUpdater(t, "version: 2.31.0\npath: x.zip\n")
	clock := time.Now()
	versionNow = func() time.Time { return clock }
	ctx := context.Background()

	if n := u.hits.Load(); n != 0 {
		t.Fatalf("%d updater requests before the first use, want none", n)
	}
	if got := appVersion(ctx, googleBase, ""); got != fallbackVersion {
		t.Fatalf("first use gave %q, want %s while the pull runs", got, fallbackVersion)
	}
	pullDone(t)
	if got := appVersion(ctx, googleBase+"/", ""); got != "2.31.0" || u.hits.Load() != 1 {
		t.Errorf("after the pull: %q after %d requests, want 2.31.0 after 1", got, u.hits.Load())
	}
	if u.agent != "electron-builder" {
		t.Errorf("updater saw User-Agent %q, want electron-builder", u.agent)
	}

	clock = clock.Add(versionRefresh + time.Minute)
	u.set(http.StatusOK, "version: 2.32.1\n")
	if got := appVersion(ctx, googleBase, ""); got != "2.31.0" {
		t.Errorf("past the refresh time: %q, want the kept 2.31.0 while it refreshes", got)
	}
	pullDone(t)
	if got := appVersion(ctx, googleBase, ""); got != "2.32.1" || u.hits.Load() != 2 {
		t.Errorf("after the refresh: %q after %d requests, want 2.32.1 after 2", got, u.hits.Load())
	}

	clock = clock.Add(versionRefresh + time.Minute)
	u.set(http.StatusInternalServerError, "down")
	appVersion(ctx, googleBase, "")
	pullDone(t)
	if got := appVersion(ctx, googleBase, ""); got != "2.32.1" || u.hits.Load() != 3 {
		t.Errorf("after a failed refresh: %q after %d requests, want the kept 2.32.1 after 3", got, u.hits.Load())
	}

	clock = clock.Add(versionRetryGap + time.Second)
	appVersion(ctx, googleBase, "")
	pullDone(t)
	if n := u.hits.Load(); n != 4 {
		t.Errorf("past the retry gap: %d requests, want 4", n)
	}

	clock = clock.Add(versionKeep)
	if got := appVersion(ctx, googleBase, ""); got != fallbackVersion {
		t.Errorf("past the keep time: %q, want %s", got, fallbackVersion)
	}
	pullDone(t)
}

func TestAppVersionFallsBack(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"server error": {http.StatusInternalServerError, "version: 2.31.0\n"},
		"not found":    {http.StatusNotFound, "version: 2.31.0\n"},
		"not a semver": {http.StatusOK, "version: latest\n"},
		"no version":   {http.StatusOK, "path: x.zip\n"},
		"too big":      {http.StatusOK, strings.Repeat("# filler\n", 600) + "version: 2.31.0\n"},
	} {
		u := newUpdater(t, "")
		u.set(tc.status, tc.body)
		appVersion(ctx, googleBase, "")
		pullDone(t)
		if got := appVersion(ctx, googleBase, ""); got != fallbackVersion {
			t.Errorf("%s: version %q, want %s", name, got, fallbackVersion)
		}
		if n := u.hits.Load(); n != 1 {
			t.Errorf("%s: %d requests, want 1", name, n)
		}
	}
	manifestURL = "http://127.0.0.1:1/none"
	resetVersion()
	appVersion(ctx, googleBase, "")
	pullDone(t)
	if got := appVersion(ctx, googleBase, ""); got != fallbackVersion {
		t.Errorf("unreachable updater: version %q, want %s", got, fallbackVersion)
	}
}

func TestAppVersionNeverWaitsForTheUpdater(t *testing.T) {
	u := newUpdater(t, "version: 2.33.0\n")
	u.release = make(chan struct{})
	ctx := context.Background()
	var wg sync.WaitGroup
	got := make([]string, 8)
	start := time.Now()
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i] = appVersion(ctx, googleBase, "")
		}()
	}
	wg.Wait()
	if d := time.Since(start); d > time.Second {
		t.Errorf("8 callers took %v while the updater hung", d)
	}
	for i, v := range got {
		if v != fallbackVersion {
			t.Errorf("caller %d got %q while the pull ran, want %s", i, v, fallbackVersion)
		}
	}
	close(u.release)
	pullDone(t)
	if n := u.hits.Load(); n != 1 {
		t.Errorf("%d updater requests for 8 callers, want 1", n)
	}
	if got := appVersion(ctx, googleBase, ""); got != "2.33.0" {
		t.Errorf("after the pull: %q, want 2.33.0", got)
	}
}

func TestOnlyGoogleHostsPullTheVersion(t *testing.T) {
	u := newUpdater(t, "version: 2.31.0\n")
	ctx := context.Background()
	for base, pulls := range map[string]bool{
		"https://daily-cloudcode-pa.googleapis.com":     true,
		"https://cloudcode-pa.googleapis.com/":          true,
		"https://DAILY-cloudcode-pa.GOOGLEAPIS.com:443": true,
		"http://127.0.0.1:8080":                         false,
		"https://googleapis.com":                        false,
		"https://example.com/x.googleapis.com":          false,
		"https://x.googleapis.com.evil.example":         false,
		"https://evil-googleapis.com":                   false,
		"":                                              false,
		"://bad":                                        false,
	} {
		if got := pullsVersion(base); got != pulls {
			t.Errorf("pullsVersion(%q) = %v, want %v", base, got, pulls)
		}
	}
	resetVersion()
	for _, base := range []string{"http://127.0.0.1:8080", "https://example.com", ""} {
		if got := appVersion(ctx, base, ""); got != fallbackVersion {
			t.Errorf("base %q: version %q, want %s", base, got, fallbackVersion)
		}
	}
	if n := u.hits.Load(); n != 0 {
		t.Errorf("%d updater requests for other base URLs, want none", n)
	}
}

func TestSettingsCarryThePulledVersion(t *testing.T) {
	u := newUpdater(t, "version: 2.31.0\n")
	ctx := context.Background()
	appVersion(ctx, googleBase, "")
	pullDone(t)
	s, err := readSettings(ctx, []byte(`{"base_url":"`+googleBase+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	if s.AppVersion != "2.31.0" || s.UserAgent != "antigravity/hub/2.31.0 (aidev_client; os_type=darwin; arch=arm64)" {
		t.Errorf("settings hold version %q and user agent %q, want the pulled 2.31.0", s.AppVersion, s.UserAgent)
	}
	s, _ = readSettings(ctx, []byte(`{"base_url":"`+googleBase+`","user_agent":"mine/1"}`))
	if s.UserAgent != "mine/1" {
		t.Errorf("user agent %q, want the account's own", s.UserAgent)
	}
	srv := agtest.New(t)
	before := u.hits.Load()
	s, _ = readSettings(ctx, srv.Settings())
	if s.AppVersion != fallbackVersion || s.UserAgent != userAgentFor(fallbackVersion) || u.hits.Load() != before {
		t.Errorf("a fake base URL gave version %q, user agent %q and %d new updater requests, want the fallback and none", s.AppVersion, s.UserAgent, u.hits.Load()-before)
	}
}

func TestOnboardSendsTheAppVersion(t *testing.T) {
	srv := agtest.New(t)
	srv.NoProject = true
	access, _ := srv.Grant()
	set, _ := readSettings(context.Background(), srv.Settings())
	set.AppVersion = "2.31.0"
	if _, err := findProject(context.Background(), set, access); err != nil {
		t.Fatal(err)
	}
	for _, r := range srv.Requests() {
		if r.Path == "/v1internal:onboardUser" {
			if !strings.Contains(string(r.Body), `"ide_version":"2.31.0"`) {
				t.Errorf("onboardUser body %s, want ide_version 2.31.0", r.Body)
			}
			return
		}
	}
	t.Error("no onboardUser request")
}

type manifestProxy struct {
	*httptest.Server
	hits    atomic.Int32
	mu      sync.Mutex
	body    string
	urls    []string
	secret  []string
	release chan struct{}
}

func newManifestProxy(t *testing.T, body string) *manifestProxy {
	t.Helper()
	p := &manifestProxy{body: body}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.hits.Add(1)
		p.mu.Lock()
		body, release := p.body, p.release
		p.urls = append(p.urls, r.URL.String())
		p.secret = append(p.secret, r.Header.Get("X-Account-Secret"))
		p.mu.Unlock()
		if release != nil {
			<-release
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(p.Close)
	return p
}

func useUnreachableManifest(t *testing.T) string {
	t.Helper()
	const target = "http://updater.invalid/manifest/latest-arm64-mac.yml"
	old := manifestURL
	manifestURL = target
	t.Cleanup(func() {
		manifestURL = old
		resetVersion()
	})
	resetVersion()
	return target
}

type versionDispatcher struct {
	socket  string
	headers map[string]string
}

func newVersionDispatcher(t *testing.T) *versionDispatcher {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "ext.sock")
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		inR.Close()
		inW.Close()
		t.Fatal(err)
	}
	t.Setenv(protocol.EnvProtocolVersions, strconv.Itoa(protocol.Version))
	t.Setenv(protocol.EnvSocket, socket)
	oldIn, oldOut := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = inR, outW
	restored := false
	restore := func() {
		if !restored {
			os.Stdin, os.Stdout, restored = oldIn, oldOut, true
		}
	}
	defer restore()

	done := make(chan error, 1)
	go func() {
		done <- sdk.Serve(sdk.Extension{
			ID:      id,
			Version: version,
			Check: func(ctx context.Context, call sdk.CheckCall) (*protocol.CheckResult, error) {
				s, err := readSettings(ctx, call.Account.Settings)
				if err != nil {
					return nil, err
				}
				return &protocol.CheckResult{Detail: s.AppVersion}, nil
			},
		})
	}()

	type handshake struct {
		line string
		err  error
	}
	lines := make(chan handshake, 1)
	go func() {
		line, err := bufio.NewReader(outR).ReadString('\n')
		lines <- handshake{line, err}
	}()
	var line string
	select {
	case h := <-lines:
		line, err = h.line, h.err
	case err = <-done:
		restore()
		outW.Close()
		outR.Close()
		inW.Close()
		inR.Close()
		t.Fatalf("sdk.Serve returned before its handshake: %v", err)
	case <-time.After(10 * time.Second):
		restore()
		t.Fatal("no sdk handshake within 10s")
	}
	restore()
	outR.Close()
	outW.Close()
	if err != nil || !strings.Contains(line, socket) {
		inW.Close()
		<-done
		inR.Close()
		t.Fatalf("sdk handshake %q: %v", line, err)
	}
	t.Cleanup(func() {
		inW.Close()
		<-done
		inR.Close()
	})
	return &versionDispatcher{socket: socket}
}

func (d *versionDispatcher) checkVersion(t *testing.T, proxyURL string, rawSettings json.RawMessage) string {
	t.Helper()
	conn, err := net.Dial("unix", d.socket)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	call := protocol.Call{
		Type: protocol.TypeCall,
		ID:   "v",
		Op:   protocol.OpCheck,
		Account: &protocol.Account{
			ID:       "a",
			ProxyURL: proxyURL,
			Headers:  d.headers,
			Settings: rawSettings,
		},
	}
	if err := protocol.WriteFrame(conn, call); err != nil {
		t.Fatal(err)
	}
	var reply protocol.Reply
	if err := protocol.ReadFrame(conn, &reply); err != nil {
		t.Fatal(err)
	}
	if reply.Type != protocol.TypeCheckResult || reply.Check == nil {
		t.Fatalf("check reply = %+v, want check_result", reply)
	}
	return reply.Check.Detail
}

func TestAppVersionPullsThroughAccountProxy(t *testing.T) {
	target := useUnreachableManifest(t)
	proxy := newManifestProxy(t, "version: 2.34.0\n")
	proxy.release = make(chan struct{})
	d := newVersionDispatcher(t)
	d.headers = map[string]string{"X-Account-Secret": "for-cloud-code-only"}
	raw := json.RawMessage(`{"base_url":"` + googleBase + `"}`)

	if got := d.checkVersion(t, proxy.URL, raw); got != fallbackVersion {
		t.Fatalf("first call gave %q, want %s while the pull runs", got, fallbackVersion)
	}
	close(proxy.release)
	pullDone(t)

	if n := proxy.hits.Load(); n != 1 {
		t.Fatalf("proxy saw %d requests, want 1", n)
	}
	proxy.mu.Lock()
	urls := append([]string(nil), proxy.urls...)
	proxy.mu.Unlock()
	if len(urls) != 1 || urls[0] != target {
		t.Errorf("proxy saw URLs %v, want [%s]", urls, target)
	}
	proxy.mu.Lock()
	secret := append([]string(nil), proxy.secret...)
	proxy.mu.Unlock()
	if len(secret) != 1 || secret[0] != "" {
		t.Errorf("the updater request carried the account's headers: %q", secret)
	}
	if got := d.checkVersion(t, proxy.URL, raw); got != "2.34.0" {
		t.Errorf("after the proxied pull: %q, want 2.34.0", got)
	}
}

func TestAppVersionCachesPerProxy(t *testing.T) {
	useUnreachableManifest(t)
	proxyA := newManifestProxy(t, "version: 2.31.0\n")
	proxyB := newManifestProxy(t, "version: 2.32.0\n")
	d := newVersionDispatcher(t)
	raw := json.RawMessage(`{"base_url":"` + googleBase + `"}`)

	if got := d.checkVersion(t, proxyA.URL, raw); got != fallbackVersion {
		t.Fatalf("proxy A first call gave %q, want %s", got, fallbackVersion)
	}
	pullDone(t)
	if got := d.checkVersion(t, proxyA.URL, raw); got != "2.31.0" {
		t.Fatalf("proxy A after pull gave %q, want 2.31.0", got)
	}

	if got := d.checkVersion(t, proxyB.URL, raw); got != fallbackVersion {
		t.Fatalf("proxy B first call gave %q, want %s", got, fallbackVersion)
	}
	pullDone(t)
	if got := d.checkVersion(t, proxyB.URL, raw); got != "2.32.0" {
		t.Fatalf("proxy B after pull gave %q, want 2.32.0", got)
	}

	if got := d.checkVersion(t, proxyA.URL, raw); got != "2.31.0" {
		t.Errorf("proxy A cached version became %q, want 2.31.0", got)
	}
	if proxyA.hits.Load() != 1 || proxyB.hits.Load() != 1 {
		t.Errorf("proxy hits = (%d, %d), want (1, 1)", proxyA.hits.Load(), proxyB.hits.Load())
	}
}

func TestSettingsUpdaterURLOnlyUnderTest(t *testing.T) {
	u1 := newUpdater(t, "version: 2.35.0\n")
	u2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("version: 2.36.0\n"))
	}))
	t.Cleanup(u2.Close)

	raw1 := []byte(`{"base_url":"http://127.0.0.1:9","updater_url":"` + u1.URL + `/manifest.yml"}`)
	raw2 := []byte(`{"base_url":"http://127.0.0.1:9","updater_url":"` + u2.URL + `/manifest.yml"}`)
	ctx := context.Background()

	t.Setenv(protocol.EnvTestLoginHosts, "")
	s, err := readSettings(ctx, raw1)
	if err != nil {
		t.Fatal(err)
	}
	pullDone(t)
	if s.UpdaterURL != "" || s.AppVersion != fallbackVersion || u1.hits.Load() != 0 {
		t.Fatalf("without %s: updater=%q version=%q hits=%d, want empty/fallback/0", protocol.EnvTestLoginHosts, s.UpdaterURL, s.AppVersion, u1.hits.Load())
	}

	t.Setenv(protocol.EnvTestLoginHosts, "1")
	s, err = readSettings(ctx, raw1)
	if err != nil {
		t.Fatal(err)
	}
	if s.AppVersion != fallbackVersion {
		t.Fatalf("first call under test gave %q, want %s", s.AppVersion, fallbackVersion)
	}
	pullDone(t)
	s, err = readSettings(ctx, raw1)
	if err != nil {
		t.Fatal(err)
	}
	if s.AppVersion != "2.35.0" || s.UserAgent != userAgentFor("2.35.0") || u1.hits.Load() != 1 {
		t.Fatalf("under test after pull: version=%q ua=%q hits=%d, want 2.35.0 after 1 hit", s.AppVersion, s.UserAgent, u1.hits.Load())
	}

	s2, err := readSettings(ctx, raw2)
	if err != nil {
		t.Fatal(err)
	}
	if s2.AppVersion != fallbackVersion {
		t.Fatalf("second updater_url first call gave %q, want %s", s2.AppVersion, fallbackVersion)
	}
	pullDone(t)
	s2, err = readSettings(ctx, raw2)
	if err != nil {
		t.Fatal(err)
	}
	if s2.AppVersion != "2.36.0" {
		t.Errorf("second updater_url after pull gave %q, want 2.36.0", s2.AppVersion)
	}
}

func TestAppVersionEvictsLeastRecentlyUsedProxy(t *testing.T) {
	useUnreachableManifest(t)
	proxy := newManifestProxy(t, "version: 2.31.0\n")
	parsed, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxyURLFor := func(i int) string {
		return fmt.Sprintf("http://u%d:pw@%s", i, parsed.Host)
	}
	d := newVersionDispatcher(t)
	raw := json.RawMessage(`{"base_url":"` + googleBase + `"}`)

	for i := 1; i <= maxVersionEntries; i++ {
		if got := d.checkVersion(t, proxyURLFor(i), raw); got != fallbackVersion {
			t.Fatalf("proxy %d first call gave %q, want %s", i, got, fallbackVersion)
		}
		pullDone(t)
	}
	if got := d.checkVersion(t, proxyURLFor(1), raw); got != "2.31.0" {
		t.Fatalf("proxy 1 refresh touch gave %q, want 2.31.0", got)
	}

	if got := d.checkVersion(t, proxyURLFor(maxVersionEntries+1), raw); got != fallbackVersion {
		t.Fatalf("33rd proxy first call gave %q, want %s", got, fallbackVersion)
	}
	pullDone(t)

	pulled.mu.Lock()
	count := len(pulled.entries)
	pulled.mu.Unlock()
	if count != maxVersionEntries {
		t.Errorf("cache holds %d entries, want %d", count, maxVersionEntries)
	}

	before := proxy.hits.Load()
	if got := d.checkVersion(t, proxyURLFor(1), raw); got != "2.31.0" || proxy.hits.Load() != before {
		t.Errorf("recently used proxy 1 gave %q with %d new hits, want 2.31.0 with 0", got, proxy.hits.Load()-before)
	}

	before = proxy.hits.Load()
	if got := d.checkVersion(t, proxyURLFor(2), raw); got != fallbackVersion {
		t.Errorf("evicted proxy 2 gave %q, want %s", got, fallbackVersion)
	}
	pullDone(t)
	if proxy.hits.Load() != before+1 {
		t.Errorf("evicted proxy 2 made %d new hits, want 1", proxy.hits.Load()-before)
	}
	if got := d.checkVersion(t, proxyURLFor(2), raw); got != "2.31.0" {
		t.Errorf("proxy 2 after re-pull gave %q, want 2.31.0", got)
	}
}

func TestAppVersionStartsNoPullBeyondTheCapWhileAllPull(t *testing.T) {
	useUnreachableManifest(t)
	proxy := newManifestProxy(t, "version: 2.31.0\n")
	proxy.release = make(chan struct{})
	parsed, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxyURLFor := func(i int) string {
		return fmt.Sprintf("http://u%d:pw@%s", i, parsed.Host)
	}
	d := newVersionDispatcher(t)
	raw := json.RawMessage(`{"base_url":"` + googleBase + `"}`)

	for i := 1; i <= maxVersionEntries; i++ {
		d.checkVersion(t, proxyURLFor(i), raw)
	}
	deadline := time.Now().Add(5 * time.Second)
	for proxy.hits.Load() < maxVersionEntries && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := d.checkVersion(t, proxyURLFor(maxVersionEntries+1), raw); got != fallbackVersion {
		t.Errorf("a proxy past the cap gave %q, want %s", got, fallbackVersion)
	}
	pulled.mu.Lock()
	count := len(pulled.entries)
	pulled.mu.Unlock()
	close(proxy.release)
	pullDone(t)
	if count != maxVersionEntries || proxy.hits.Load() != maxVersionEntries {
		t.Errorf("with every slot pulling: %d entries and %d pulls, want %d of each", count, proxy.hits.Load(), maxVersionEntries)
	}
}
