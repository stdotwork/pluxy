package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/next/bounded"
)

const (
	fallbackVersion    = "2.29.0"
	fallbackChangelist = "1013060670"

	versionPullTimeout = 10 * time.Second
	versionRefresh     = 3 * time.Hour
	versionKeep        = 6 * time.Hour
	versionRetryGap    = time.Minute
	maxManifest        = 4 << 10
)

var (
	manifestURL = "https://antigravity-hub-auto-updater-974169037036.us-central1.run.app/manifest/latest-arm64-mac.yml"
	versionNow  = time.Now
	semver      = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
)

var pulled struct {
	mu       sync.Mutex
	version  string
	at       time.Time
	failedAt time.Time
	pulling  bool
}

func userAgentFor(version string) string {
	meta := "aidev_client; os_type=darwin; arch=arm64"
	if version == fallbackVersion {
		meta += "; cl=" + fallbackChangelist
	}
	return "antigravity/hub/" + version + " (" + meta + ")"
}

func pullsVersion(baseURL string) bool {
	u, err := url.Parse(baseURL)
	return err == nil && strings.HasSuffix(strings.ToLower(u.Hostname()), ".googleapis.com")
}

func appVersion(baseURL string) string {
	if !pullsVersion(baseURL) {
		return fallbackVersion
	}
	pulled.mu.Lock()
	defer pulled.mu.Unlock()
	now := versionNow()
	stale := pulled.version == "" || now.Sub(pulled.at) >= versionRefresh
	if stale && !pulled.pulling && now.Sub(pulled.failedAt) >= versionRetryGap {
		pulled.pulling = true
		go pullVersion()
	}
	if pulled.version != "" && now.Sub(pulled.at) < versionKeep {
		return pulled.version
	}
	return fallbackVersion
}

func pullVersion() {
	v, ok := fetchVersion(context.Background())
	pulled.mu.Lock()
	defer pulled.mu.Unlock()
	if ok {
		pulled.version, pulled.at, pulled.failedAt = v, versionNow(), time.Time{}
	} else {
		pulled.failedAt = versionNow()
	}
	pulled.pulling = false
}

func fetchVersion(ctx context.Context) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, versionPullTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, manifestURL, nil)
	if err != nil {
		return "", false
	}
	req.Header.Set("User-Agent", "electron-builder")
	resp, err := client.Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	raw, err := bounded.ReadAll(resp.Body, maxManifest)
	if err != nil && !errors.Is(err, bounded.ErrTooLarge) {
		return "", false
	}
	return manifestVersion(raw)
}

func manifestVersion(raw []byte) (string, bool) {
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		rest, ok := strings.CutPrefix(sc.Text(), "version:")
		if !ok {
			continue
		}
		v := strings.Trim(strings.TrimSpace(rest), `"'`)
		return v, semver.MatchString(v)
	}
	return "", false
}
