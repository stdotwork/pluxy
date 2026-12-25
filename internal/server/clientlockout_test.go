package server

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func clientCall(h http.Handler, from, key string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(chatBody))
	r.RemoteAddr = net.JoinHostPort(from, "1234")
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestClientKeyLockout(t *testing.T) {
	h := testHandler(t, &Config{ClientKeys: []string{"right-key"}}, hello)
	for i := range lockoutFailures {
		if w := clientCall(h, "198.51.100.7", anotherWrongKey()); w.Code != http.StatusUnauthorized {
			t.Fatalf("wrong key %d answered %d %s, want 401", i+1, w.Code, w.Body)
		}
	}
	w := clientCall(h, "198.51.100.7", "right-key")
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "1800" || !strings.Contains(w.Body.String(), "too many failed client keys") {
		t.Errorf("blocked caller with the right key: %d %s, Retry-After %q; want 429, too many failed client keys, 1800", w.Code, w.Body, w.Header().Get("Retry-After"))
	}
	if w := clientCall(h, "198.51.100.8", "right-key"); w.Code != http.StatusOK {
		t.Errorf("another caller with the right key: %d %s, want 200", w.Code, w.Body)
	}
}

func TestClientKeyLockoutIgnoresMissingKeysAndResetsOnARightKey(t *testing.T) {
	h := testHandler(t, &Config{ClientKeys: []string{"right-key"}}, hello)
	for range lockoutFailures + 1 {
		clientCall(h, "198.51.100.7", "")
	}
	for range 2 {
		for range lockoutFailures - 1 {
			clientCall(h, "198.51.100.7", anotherWrongKey())
		}
		if w := clientCall(h, "198.51.100.7", "right-key"); w.Code != http.StatusOK {
			t.Fatalf("right key after %d wrong ones and keyless calls: %d %s, want 200", lockoutFailures-1, w.Code, w.Body)
		}
	}
}

func TestClientKeyLockoutSparesThisMachine(t *testing.T) {
	h := testHandler(t, &Config{ClientKeys: []string{"right-key"}}, hello)
	for _, from := range []string{"127.0.0.1", "::1"} {
		for range lockoutFailures + 1 {
			if w := clientCall(h, from, anotherWrongKey()); w.Code != http.StatusUnauthorized {
				t.Fatalf("wrong key from %s answered %d, want 401", from, w.Code)
			}
		}
		if w := clientCall(h, from, "right-key"); w.Code != http.StatusOK {
			t.Errorf("%s after %d wrong keys, with the right key: %d %s, want 200", from, lockoutFailures+1, w.Code, w.Body)
		}
	}
}

func TestClientAndManagementKeysAreCountedApart(t *testing.T) {
	h := testHandler(t, &Config{ClientKeys: []string{"right-key"}}, hello)
	m := lockoutManagement()
	for range lockoutFailures {
		clientCall(h, "198.51.100.7", anotherWrongKey())
	}
	if w := lockoutCall(m, "198.51.100.7", "right-key"); w.Code != http.StatusNoContent {
		t.Errorf("management key after %d wrong client keys: %d %s, want 204", lockoutFailures, w.Code, w.Body)
	}
}

func TestLockoutMakesRoomWithTheOldestCallerNotBlocked(t *testing.T) {
	clock := &fakeClock{time.Unix(1_800_000_000, 0)}
	l := newLockout(lockoutFailures)
	l.now = clock.now
	l.max = 3
	blockedEarly := netip.MustParseAddr("198.51.100.1")
	oldest := netip.MustParseAddr("198.51.100.2")
	newer := netip.MustParseAddr("198.51.100.3")
	for range lockoutFailures {
		l.fail(blockedEarly)
	}
	clock.t = clock.t.Add(time.Minute)
	l.fail(oldest)
	clock.t = clock.t.Add(time.Minute)
	l.fail(newer)
	l.fail(oldest)
	clock.t = clock.t.Add(time.Minute)
	l.fail(netip.MustParseAddr("198.51.100.4"))
	if _, ok := l.clients[lockoutKey(newer)]; ok {
		t.Error("kept the caller whose last failure is oldest")
	}
	if l.blockedFor(blockedEarly) == 0 {
		t.Error("dropped a blocked caller while one not blocked was there")
	}

	clock.t = clock.t.Add(lockoutFor)
	l.fail(netip.MustParseAddr("198.51.100.5"))
	if _, ok := l.clients[lockoutKey(blockedEarly)]; ok {
		t.Error("kept a caller whose block ended, and whose last failure is the oldest")
	}
	if len(l.clients) != l.max {
		t.Errorf("%d callers kept, want %d", len(l.clients), l.max)
	}
}

func TestLockoutCountsAFailureAfterAnIdleCountWasSwept(t *testing.T) {
	clock := &fakeClock{time.Unix(1_800_000_000, 0)}
	l := newLockout(lockoutFailures)
	l.now = clock.now
	a := netip.MustParseAddr("198.51.100.7")
	l.fail(a)
	clock.t = clock.t.Add(lockoutIdle + lockoutSweep + time.Minute)
	for i := range lockoutFailures - 1 {
		if l.fail(a) {
			t.Fatalf("blocked after %d failures following an idle count", i+1)
		}
	}
	if !l.fail(a) {
		t.Fatalf("not blocked after %d failures following an idle count", lockoutFailures)
	}
	if n := l.counting.Len() + l.blocking.Len(); n != len(l.clients) {
		t.Errorf("%d entries in the lists, %d callers kept", n, len(l.clients))
	}
	clock.t = clock.t.Add(lockoutSweep + time.Minute)
	l.fail(netip.MustParseAddr("198.51.100.8"))
	if l.blockedFor(a) == 0 {
		t.Error("a sweep lifted a block that had not ended")
	}
}

func proxiedClientCall(h http.Handler, forwardedFor, key string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(chatBody))
	r.RemoteAddr = "127.0.0.1:40000"
	r.Header.Set("X-Forwarded-For", forwardedFor)
	r.Header.Set("Authorization", "Bearer "+key)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestClientKeyLockoutLeavesCallersOfAnUnknownLocalProxyApart(t *testing.T) {
	fakeSocketOwner(t, false)
	h := testHandler(t, &Config{ClientKeys: []string{"right-key"}}, hello)
	for range lockoutFailures + 1 {
		if w := proxiedClientCall(h, "203.0.113.66", anotherWrongKey()); w.Code != http.StatusUnauthorized {
			t.Fatalf("wrong key through a local proxy answered %d, want 401", w.Code)
		}
	}
	if w := proxiedClientCall(h, "198.51.100.20", "right-key"); w.Code != http.StatusOK {
		t.Errorf("another caller through the same proxy: %d %s, want 200", w.Code, w.Body)
	}
}

func TestClientKeyLockoutPerCallerBehindARootProxy(t *testing.T) {
	fakeSocketOwner(t, true)
	h := testHandler(t, &Config{ClientKeys: []string{"right-key"}}, hello)
	for range lockoutFailures {
		proxiedClientCall(h, "203.0.113.66", anotherWrongKey())
	}
	if w := proxiedClientCall(h, "203.0.113.66", "right-key"); w.Code != http.StatusTooManyRequests {
		t.Errorf("the caller with the wrong keys: %d %s, want 429", w.Code, w.Body)
	}
	if w := proxiedClientCall(h, "198.51.100.20", "right-key"); w.Code != http.StatusOK {
		t.Errorf("another caller through the same proxy: %d %s, want 200", w.Code, w.Body)
	}
}

func TestClientKeyLockoutCountsEveryCallTailscaleHandsOverTogether(t *testing.T) {
	fakeSocketOwner(t, false)
	fakeTailscaleHandOver(t, true)
	h := testHandler(t, &Config{ClientKeys: []string{"right-key"}}, hello)
	for range lockoutFailures {
		clientCall(h, "127.0.0.1", anotherWrongKey())
	}
	if w := clientCall(h, "127.0.0.1", "right-key"); w.Code != http.StatusOK {
		t.Fatalf("the right key after %d wrong ones Tailscale handed over: %d %s, want 200", lockoutFailures, w.Code, w.Body)
	}
	for i := range lockoutProxyFailures - lockoutFailures {
		call := func() *httptest.ResponseRecorder { return clientCall(h, "127.0.0.1", anotherWrongKey()) }
		if i%2 == 1 {
			call = func() *httptest.ResponseRecorder {
				return proxiedClientCall(h, fmt.Sprintf("198.51.100.%d", i), anotherWrongKey())
			}
		}
		w := call()
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("wrong key %d Tailscale handed over answered %d %s, want 401", i+1, w.Code, w.Body)
		}
	}
	w := clientCall(h, "127.0.0.1", "right-key")
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "1800" {
		t.Errorf("the right key after %d wrong ones Tailscale handed over, with and without X-Forwarded-For, and a right one after the first %d: %d %s, Retry-After %q; want 429 and 1800", lockoutProxyFailures, lockoutFailures, w.Code, w.Body, w.Header().Get("Retry-After"))
	}
	fakeTailscaleHandOver(t, false)
	if w := clientCall(h, "127.0.0.1", "right-key"); w.Code != http.StatusOK {
		t.Errorf("a call from this machine that Tailscale did not hand over: %d %s, want 200", w.Code, w.Body)
	}
}

func TestClientKeyLockoutCountsGeminiKeysInTheQuery(t *testing.T) {
	h := testHandler(t, &Config{ClientKeys: []string{"right-key"}}, hello)
	call := func(key string) int {
		r := httptest.NewRequest(http.MethodGet, "/v1beta/models?key="+key, nil)
		r.RemoteAddr = "198.51.100.7:1234"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for range lockoutFailures {
		call(anotherWrongKey())
	}
	if got := call("right-key"); got != http.StatusTooManyRequests {
		t.Errorf("right key in the query after %d wrong ones: %d, want 429", lockoutFailures, got)
	}
}
