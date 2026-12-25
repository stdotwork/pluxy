package main

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	floorRetryAfter   = 5 * time.Minute
	floorRecheckAfter = time.Minute
	floorReadTimeout  = 10 * time.Second
)

var versionShape = regexp.MustCompile(`^[0-9]{1,6}(\.[0-9]{1,6}){0,3}$`)

type floorReading struct {
	version string
	read    time.Time
	failed  bool
	zstd    bool
}

type floorCache struct {
	mu       sync.Mutex
	readings map[string]floorReading
	now      func() time.Time
}

var floors = &floorCache{readings: map[string]floorReading{}, now: time.Now}

func (f *floorCache) known(base string) (floorReading, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.readings[base]
	return r, ok
}

func (f *floorCache) store(base string, r floorReading) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.readings[base] = r
}

func (f *floorCache) fresh(r floorReading) bool {
	wait := floorRecheckAfter
	if r.failed {
		wait = floorRetryAfter
	}
	return f.now().Sub(r.read) < wait
}

func (f *floorCache) cachedClientVersion(base string, s settings) string {
	r, _ := f.known(base)
	return newerVersion(s.ClientVersion, r.version)
}

func (f *floorCache) reread(ctx context.Context, tg target, s settings) string {
	if r, ok := f.known(tg.base); ok && f.fresh(r) {
		return r.version
	}
	return f.read(ctx, tg, s).version
}

func (f *floorCache) read(ctx context.Context, tg target, s settings) floorReading {
	rctx, cancel := context.WithTimeout(ctx, floorReadTimeout)
	defer cancel()
	body, err := proxyGet(rctx, tg, s, "/settings")
	if ctx.Err() != nil {
		r, _ := f.known(tg.base)
		return r
	}
	if err != nil {
		return f.markFailed(tg.base)
	}
	return f.learn(tg.base, body)
}

func (f *floorCache) markFailed(base string) floorReading {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.readings[base]
	r.read, r.failed = f.now(), true
	f.readings[base] = r
	return r
}

func (f *floorCache) learn(base string, settingsBody []byte) floorReading {
	r := floorReading{version: minClientVersion(settingsBody), read: f.now(), zstd: takesZstd(settingsBody)}
	f.store(base, r)
	return r
}

func takesZstd(settingsBody []byte) bool {
	var s struct {
		Encodings []string `json:"accept_request_encodings"`
	}
	return json.Unmarshal(settingsBody, &s) == nil && slices.Contains(s.Encodings, "zstd")
}

func minClientVersion(body []byte) string {
	var s struct {
		Min string `json:"min_client_version"`
	}
	if json.Unmarshal(body, &s) != nil {
		return ""
	}
	if v := strings.TrimSpace(s.Min); versionShape.MatchString(v) {
		return v
	}
	return ""
}

func newerVersion(inUse, floor string) string {
	if floor != "" && compareVersions(floor, inUse) > 0 {
		return floor
	}
	return inUse
}

func compareVersions(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(as), len(bs)) {
		x, y := versionPart(as, i), versionPart(bs, i)
		switch {
		case x > y:
			return 1
		case x < y:
			return -1
		}
	}
	return 0
}

func versionPart(parts []string, i int) int {
	if i >= len(parts) {
		return 0
	}
	digits := parts[i]
	if cut := strings.IndexFunc(digits, func(r rune) bool { return r < '0' || r > '9' }); cut >= 0 {
		digits = digits[:cut]
	}
	n, _ := strconv.Atoi(digits)
	return n
}
