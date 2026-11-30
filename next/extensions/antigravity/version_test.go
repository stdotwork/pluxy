package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/antigravity/agtest"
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
	pulled.version, pulled.at, pulled.failedAt, pulled.pulling = "", time.Time{}, time.Time{}, false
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
		busy := pulled.pulling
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

	if n := u.hits.Load(); n != 0 {
		t.Fatalf("%d updater requests before the first use, want none", n)
	}
	if got := appVersion(googleBase); got != fallbackVersion {
		t.Fatalf("first use gave %q, want %s while the pull runs", got, fallbackVersion)
	}
	pullDone(t)
	if got := appVersion(googleBase + "/"); got != "2.31.0" || u.hits.Load() != 1 {
		t.Errorf("after the pull: %q after %d requests, want 2.31.0 after 1", got, u.hits.Load())
	}
	if u.agent != "electron-builder" {
		t.Errorf("updater saw User-Agent %q, want electron-builder", u.agent)
	}

	clock = clock.Add(versionRefresh + time.Minute)
	u.set(http.StatusOK, "version: 2.32.1\n")
	if got := appVersion(googleBase); got != "2.31.0" {
		t.Errorf("past the refresh time: %q, want the kept 2.31.0 while it refreshes", got)
	}
	pullDone(t)
	if got := appVersion(googleBase); got != "2.32.1" || u.hits.Load() != 2 {
		t.Errorf("after the refresh: %q after %d requests, want 2.32.1 after 2", got, u.hits.Load())
	}

	clock = clock.Add(versionRefresh + time.Minute)
	u.set(http.StatusInternalServerError, "down")
	appVersion(googleBase)
	pullDone(t)
	if got := appVersion(googleBase); got != "2.32.1" || u.hits.Load() != 3 {
		t.Errorf("after a failed refresh: %q after %d requests, want the kept 2.32.1 after 3", got, u.hits.Load())
	}

	clock = clock.Add(versionRetryGap + time.Second)
	appVersion(googleBase)
	pullDone(t)
	if n := u.hits.Load(); n != 4 {
		t.Errorf("past the retry gap: %d requests, want 4", n)
	}

	clock = clock.Add(versionKeep)
	if got := appVersion(googleBase); got != fallbackVersion {
		t.Errorf("past the keep time: %q, want %s", got, fallbackVersion)
	}
	pullDone(t)
}

func TestAppVersionFallsBack(t *testing.T) {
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
		appVersion(googleBase)
		pullDone(t)
		if got := appVersion(googleBase); got != fallbackVersion {
			t.Errorf("%s: version %q, want %s", name, got, fallbackVersion)
		}
		if n := u.hits.Load(); n != 1 {
			t.Errorf("%s: %d requests, want 1", name, n)
		}
	}
	manifestURL = "http://127.0.0.1:1/none"
	resetVersion()
	appVersion(googleBase)
	pullDone(t)
	if got := appVersion(googleBase); got != fallbackVersion {
		t.Errorf("unreachable updater: version %q, want %s", got, fallbackVersion)
	}
}

func TestAppVersionNeverWaitsForTheUpdater(t *testing.T) {
	u := newUpdater(t, "version: 2.33.0\n")
	u.release = make(chan struct{})
	var wg sync.WaitGroup
	got := make([]string, 8)
	start := time.Now()
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i] = appVersion(googleBase)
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
	if got := appVersion(googleBase); got != "2.33.0" {
		t.Errorf("after the pull: %q, want 2.33.0", got)
	}
}

func TestOnlyGoogleHostsPullTheVersion(t *testing.T) {
	u := newUpdater(t, "version: 2.31.0\n")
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
		if got := appVersion(base); got != fallbackVersion {
			t.Errorf("base %q: version %q, want %s", base, got, fallbackVersion)
		}
	}
	if n := u.hits.Load(); n != 0 {
		t.Errorf("%d updater requests for other base URLs, want none", n)
	}
}

func TestSettingsCarryThePulledVersion(t *testing.T) {
	u := newUpdater(t, "version: 2.31.0\n")
	appVersion(googleBase)
	pullDone(t)
	s, err := readSettings([]byte(`{"base_url":"` + googleBase + `"}`))
	if err != nil {
		t.Fatal(err)
	}
	if s.AppVersion != "2.31.0" || s.UserAgent != "antigravity/hub/2.31.0 (aidev_client; os_type=darwin; arch=arm64)" {
		t.Errorf("settings hold version %q and user agent %q, want the pulled 2.31.0", s.AppVersion, s.UserAgent)
	}
	s, _ = readSettings([]byte(`{"base_url":"` + googleBase + `","user_agent":"mine/1"}`))
	if s.UserAgent != "mine/1" {
		t.Errorf("user agent %q, want the account's own", s.UserAgent)
	}
	srv := agtest.New(t)
	before := u.hits.Load()
	s, _ = readSettings(srv.Settings())
	if s.AppVersion != fallbackVersion || s.UserAgent != userAgentFor(fallbackVersion) || u.hits.Load() != before {
		t.Errorf("a fake base URL gave version %q, user agent %q and %d new updater requests, want the fallback and none", s.AppVersion, s.UserAgent, u.hits.Load()-before)
	}
}

func TestOnboardSendsTheAppVersion(t *testing.T) {
	srv := agtest.New(t)
	srv.NoProject = true
	access, _ := srv.Grant()
	set, _ := readSettings(srv.Settings())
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
