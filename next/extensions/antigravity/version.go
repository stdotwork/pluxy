package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	fallbackVersion    = "2.29.0"
	fallbackChangelist = "1013060670"

	versionPullTimeout = 10 * time.Second
	versionRefresh     = 3 * time.Hour
	versionKeep        = 6 * time.Hour
	versionRetryGap    = time.Minute
	maxManifest        = 4 << 10
	maxVersionEntries  = 32
)

var (
	manifestURL = "https://antigravity-hub-auto-updater-974169037036.us-central1.run.app/manifest/latest-arm64-mac.yml"
	versionNow  = time.Now
	semver      = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
)

type versionKey struct {
	proxy   string
	updater string
}

type versionEntry struct {
	version  string
	at       time.Time
	failedAt time.Time
	lastUsed uint64
	pulling  bool
}

var pulled struct {
	mu      sync.Mutex
	entries map[versionKey]*versionEntry
	seq     uint64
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

func appVersion(ctx context.Context, baseURL, updaterURL string) string {
	target := updaterURL
	if target == "" {
		if !pullsVersion(baseURL) {
			return fallbackVersion
		}
		target = manifestURL
	}
	info, _ := sdk.UpstreamInfo(ctx)
	key := versionKey{proxy: info.ProxyURL, updater: target}

	pulled.mu.Lock()
	defer pulled.mu.Unlock()
	if pulled.entries == nil {
		pulled.entries = map[versionKey]*versionEntry{}
	}
	pulled.seq++
	e := pulled.entries[key]
	if e == nil {
		if len(pulled.entries) >= maxVersionEntries && !evictIdle() {
			return fallbackVersion
		}
		e = &versionEntry{}
		pulled.entries[key] = e
	}
	e.lastUsed = pulled.seq
	now := versionNow()
	stale := e.version == "" || now.Sub(e.at) >= versionRefresh
	if stale && !e.pulling && now.Sub(e.failedAt) >= versionRetryGap {
		e.pulling = true
		go pullVersion(key, e)
	}
	if e.version != "" && now.Sub(e.at) < versionKeep {
		return e.version
	}
	return fallbackVersion
}

func evictIdle() bool {
	var oldest *versionKey
	var oldestSeq uint64
	for k, e := range pulled.entries {
		if !e.pulling && (oldest == nil || e.lastUsed < oldestSeq) {
			oldest, oldestSeq = &k, e.lastUsed
		}
	}
	if oldest == nil {
		return false
	}
	delete(pulled.entries, *oldest)
	return true
}

func pullVersion(key versionKey, e *versionEntry) {
	v, ok := fetchVersion(context.Background(), key)
	pulled.mu.Lock()
	defer pulled.mu.Unlock()
	if ok {
		e.version, e.at, e.failedAt = v, versionNow(), time.Time{}
	} else {
		e.failedAt = versionNow()
	}
	e.pulling = false
}

func versionClient(proxy string) (*http.Client, error) {
	t := &http.Transport{
		DialContext:         (&net.Dialer{Timeout: versionPullTimeout}).DialContext,
		TLSHandshakeTimeout: versionPullTimeout,
		DisableKeepAlives:   true,
	}
	if proxy != "" {
		u, err := protocol.ParseProxyURL(proxy)
		if err != nil {
			return nil, err
		}
		t.Proxy = http.ProxyURL(u)
	}
	return &http.Client{Transport: sdk.Upstream(t), CheckRedirect: client.CheckRedirect}, nil
}

func fetchVersion(ctx context.Context, key versionKey) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, versionPullTimeout)
	defer cancel()
	c, err := versionClient(key.proxy)
	if err != nil {
		return "", false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, key.updater, nil)
	if err != nil {
		return "", false
	}
	req.Header.Set("User-Agent", "electron-builder")
	resp, err := c.Do(req)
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
