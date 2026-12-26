package server

import (
	"crypto/rand"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time { return c.t }

func anotherWrongKey() string { return "wrong-" + rand.Text() }

func (l *lockout) fail(a netip.Addr) bool {
	_, blockedNow := l.attempt(a, sent(anotherWrongKey()), false)
	return blockedNow
}

func (l *lockout) blockedFor(a netip.Addr) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if at := l.clients[lockoutKey(a)]; at != nil && at.until.After(l.now()) {
		return at.until.Sub(l.now())
	}
	return 0
}

func TestLockout(t *testing.T) {
	clock := &fakeClock{time.Unix(1_800_000_000, 0)}
	l := newLockout(lockoutFailures)
	l.now = clock.now
	a := netip.MustParseAddr("198.51.100.7")
	for i := 1; i < lockoutFailures; i++ {
		if l.fail(a) || l.blockedFor(a) != 0 {
			t.Fatalf("blocked after %d failures", i)
		}
	}
	if !l.fail(a) || l.blockedFor(a) != lockoutFor {
		t.Fatalf("not blocked for %s after %d failures: %s", lockoutFor, lockoutFailures, l.blockedFor(a))
	}
	clock.t = clock.t.Add(time.Minute)
	if left, _ := l.attempt(a, sent("right"), true); left != lockoutFor-time.Minute || l.blockedFor(a) != left {
		t.Errorf("right key while blocked: left %s, still blocked %s", left, l.blockedFor(a))
	}
	if other := netip.MustParseAddr("198.51.100.8"); l.blockedFor(other) != 0 {
		t.Error("another address is blocked")
	}
	clock.t = clock.t.Add(lockoutFor)
	if left, _ := l.attempt(a, sent("right"), true); left != 0 {
		t.Error("still blocked after the block ended")
	}
	if l.fail(a) {
		t.Error("blocked again by one failure")
	}

	b := netip.MustParseAddr("203.0.113.1")
	for range lockoutFailures - 1 {
		l.fail(b)
	}
	if left, _ := l.attempt(b, sent("right"), true); left != 0 {
		t.Fatal("right key refused")
	}
	if l.fail(b) {
		t.Error("count not cleared by a right key")
	}

	c := netip.MustParseAddr("203.0.113.2")
	for range lockoutFailures - 1 {
		l.fail(c)
	}
	clock.t = clock.t.Add(lockoutIdle + time.Second)
	if l.fail(c) {
		t.Error("an old count still counted")
	}
}

func TestLockoutCountsIPv6By64(t *testing.T) {
	l := newLockout(lockoutFailures)
	for i := range lockoutFailures {
		l.fail(netip.AddrFrom16([16]byte{0x20, 0x01, 0x0d, 0xb8, 15: byte(i + 1)}))
	}
	if l.blockedFor(netip.MustParseAddr("2001:db8::ffff")) == 0 {
		t.Error("an address in the same /64 is not blocked")
	}
	if l.blockedFor(netip.MustParseAddr("2001:db8:0:1::1")) != 0 {
		t.Error("an address in another /64 is blocked")
	}
}

func TestLockoutCountsEachTailscaleIPv6Device(t *testing.T) {
	l := newLockout(lockoutFailures)
	for range lockoutFailures {
		l.fail(netip.MustParseAddr("fd7a:115c:a1e0::a01:203"))
	}
	if l.blockedFor(netip.MustParseAddr("fd7a:115c:a1e0::a01:203")) == 0 {
		t.Error("the device with the wrong keys is not blocked")
	}
	if l.blockedFor(netip.MustParseAddr("fd7a:115c:a1e0::a01:204")) != 0 {
		t.Error("another device of the tailnet is blocked")
	}
}

func TestLockoutBounded(t *testing.T) {
	l := newLockout(lockoutFailures)
	l.max = 100
	for i := range 3 * l.max {
		l.fail(netip.AddrFrom4([4]byte{10, byte(i >> 16), byte(i >> 8), byte(i)}))
	}
	if n := len(l.clients); n != l.max {
		t.Errorf("%d clients tracked, want %d", n, l.max)
	}
}

func TestLockoutKeepsBlockedClientsWhenFull(t *testing.T) {
	l := newLockout(lockoutFailures)
	l.max = 100
	a := netip.MustParseAddr("198.51.100.7")
	for range lockoutFailures {
		l.fail(a)
	}
	for i := range 3 * l.max {
		l.fail(netip.AddrFrom4([4]byte{10, byte(i >> 16), byte(i >> 8), byte(i)}))
	}
	if l.blockedFor(a) == 0 {
		t.Error("the blocked client was dropped to make room")
	}
}

func lockoutCall(m *Management, from, key string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, ManagementPrefix+"/ping", nil)
	r.RemoteAddr = net.JoinHostPort(from, "1234")
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	w := httptest.NewRecorder()
	m.ServeHTTP(w, r)
	return w
}

func lockoutManagement() *Management {
	cfg := &Config{ManagementKey: "right-key", ManagementAllowRemote: true}
	m := NewManagement(func() *Config { return cfg }, nil, nil)
	m.Handle("GET /ping", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	return m
}

func TestManagementLockout(t *testing.T) {
	m := lockoutManagement()
	for i := range lockoutFailures {
		if w := lockoutCall(m, "198.51.100.7", anotherWrongKey()); w.Code != http.StatusUnauthorized {
			t.Fatalf("failure %d answered %d", i+1, w.Code)
		}
	}
	w := lockoutCall(m, "198.51.100.7", "right-key")
	if w.Code != http.StatusForbidden || w.Header().Get("Retry-After") != "1800" || !strings.Contains(w.Body.String(), `"blocked"`) {
		t.Errorf("blocked client with the right key: %d %s, Retry-After %q; want 403 blocked and 1800", w.Code, w.Body, w.Header().Get("Retry-After"))
	}
	if w := lockoutCall(m, "198.51.100.8", "right-key"); w.Code != http.StatusNoContent {
		t.Errorf("another client answered %d", w.Code)
	}
}

func TestManagementLockoutIgnoresMissingKey(t *testing.T) {
	m := lockoutManagement()
	for i := range lockoutFailures + 1 {
		if w := lockoutCall(m, "198.51.100.7", ""); w.Code != http.StatusUnauthorized {
			t.Fatalf("keyless call %d answered %d, want 401", i+1, w.Code)
		}
	}
	if w := lockoutCall(m, "198.51.100.7", "right-key"); w.Code != http.StatusNoContent {
		t.Errorf("after %d keyless calls, the right key answered %d %s, want 204", lockoutFailures+1, w.Code, w.Body)
	}
}

func TestManagementLockoutBacksOffThisMachineBriefly(t *testing.T) {
	m := lockoutManagement()
	m.LocalKey = "local-key"
	clock := &fakeClock{time.Unix(1_800_000_000, 0)}
	m.throttle.local.now = clock.now
	for _, from := range []string{"127.0.0.1", "::1"} {
		for i := range lockoutFailures {
			if w := lockoutCall(m, from, anotherWrongKey()); w.Code != http.StatusUnauthorized {
				t.Fatalf("wrong key %d from %s answered %d, want 401", i+1, from, w.Code)
			}
		}
		w := lockoutCall(m, from, "right-key")
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"blocked"`) || w.Header().Get("Retry-After") != "10" {
			t.Errorf("%s after %d wrong keys, with the right key: %d %s, Retry-After %q, want 403 blocked for 10 seconds", from, lockoutFailures, w.Code, w.Body, w.Header().Get("Retry-After"))
		}
		if w := lockoutCall(m, from, "local-key"); w.Code != http.StatusNoContent {
			t.Errorf("%s blocked, with the local key: %d %s, want 204", from, w.Code, w.Body)
		}
		clock.t = clock.t.Add(lockoutLocalFor)
		if w := lockoutCall(m, from, "right-key"); w.Code != http.StatusNoContent {
			t.Errorf("%s after the backoff, with the right key: %d %s, want 204", from, w.Code, w.Body)
		}
		for range lockoutFailures - 1 {
			lockoutCall(m, from, anotherWrongKey())
		}
		lockoutCall(m, from, "right-key")
		if w := lockoutCall(m, from, anotherWrongKey()); w.Code != http.StatusUnauthorized {
			t.Errorf("%s: a right key did not clear the count: %d", from, w.Code)
		}
		clock.t = clock.t.Add(3 * time.Hour)
	}
	for range lockoutFailures {
		lockoutCall(m, "198.51.100.9", anotherWrongKey())
	}
	if w := lockoutCall(m, "198.51.100.9", "right-key"); w.Code != http.StatusForbidden || w.Header().Get("Retry-After") != "1800" {
		t.Errorf("another machine after %d wrong keys, with the right key: %d %s, Retry-After %q, want 403 blocked for 1800", lockoutFailures, w.Code, w.Body, w.Header().Get("Retry-After"))
	}
}

func TestManagementLockoutOfThisMachineSkipsTheLocalKey(t *testing.T) {
	var runs atomic.Int32
	m := lockoutManagement()
	m.LocalKey = "local-key"
	m.Keys = countingCheck(&runs)
	for range 3 * lockoutFailures {
		if w := lockoutCall(m, "127.0.0.1", "local-key"); w.Code != http.StatusNoContent {
			t.Fatalf("the local key answered %d", w.Code)
		}
	}
	if runs.Load() != 0 {
		t.Errorf("bcrypt ran %d times for the local key", runs.Load())
	}
	for range lockoutFailures {
		lockoutCall(m, "127.0.0.1", anotherWrongKey())
	}
	runs.Store(0)
	lockoutCall(m, "127.0.0.1", "wrong-again")
	if runs.Load() != 0 {
		t.Errorf("bcrypt ran %d times for a wrong key from a blocked caller", runs.Load())
	}
}

func TestManagementLockoutCountsALoopbackCallAProxyForwarded(t *testing.T) {
	m := lockoutManagement()
	call := func(key string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, ManagementPrefix+"/ping", nil)
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("Cf-Connecting-Ip", "203.0.113.9")
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		return w
	}
	for i := range lockoutFailures {
		if w := call(anotherWrongKey()); w.Code != http.StatusUnauthorized {
			t.Fatalf("failure %d answered %d", i+1, w.Code)
		}
	}
	if w := call("right-key"); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"blocked"`) {
		t.Errorf("a forwarded loopback call after %d wrong keys, with the right key: %d %s, want 403 blocked", lockoutFailures, w.Code, w.Body)
	}
}

func fakeSocketOwner(t *testing.T, root bool) *[]netip.AddrPort {
	var asked []netip.AddrPort
	prev := socketOwner
	socketOwner = func(peer, local netip.AddrPort) bool {
		asked = append(asked, peer, local)
		return root
	}
	t.Cleanup(func() { socketOwner = prev })
	return &asked
}

func proxiedCall(m *Management, forwardedFor, key string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, ManagementPrefix+"/ping", nil)
	r.RemoteAddr = "127.0.0.1:40000"
	r.Header.Set("X-Forwarded-For", forwardedFor)
	r.Header.Set("Tailscale-User-Login", "someone@example.com")
	r.Header.Set("Authorization", "Bearer "+key)
	w := httptest.NewRecorder()
	m.ServeHTTP(w, r)
	return w
}

func TestManagementLockoutPerCallerBehindARootProxy(t *testing.T) {
	fakeSocketOwner(t, true)
	m := lockoutManagement()
	for i := range lockoutFailures {
		if w := proxiedCall(m, "100.64.0.2", anotherWrongKey()); w.Code != http.StatusUnauthorized {
			t.Fatalf("failure %d answered %d", i+1, w.Code)
		}
	}
	if w := proxiedCall(m, "100.64.0.2", "right-key"); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"blocked"`) {
		t.Errorf("the caller with the wrong keys, with the right key: %d %s, want 403 blocked", w.Code, w.Body)
	}
	if w := proxiedCall(m, "100.64.0.3", "right-key"); w.Code != http.StatusNoContent {
		t.Errorf("another caller through the same proxy: %d %s, want 204", w.Code, w.Body)
	}
}

func TestManagementLockoutKeepsARootProxysCallersApartFromDirectCallers(t *testing.T) {
	fakeSocketOwner(t, true)
	m := lockoutManagement()
	for i := range lockoutFailures {
		if w := proxiedCall(m, "100.64.0.5", anotherWrongKey()); w.Code != http.StatusUnauthorized {
			t.Fatalf("failure %d answered %d", i+1, w.Code)
		}
	}
	if w := lockoutCall(m, "100.64.0.5", "right-key"); w.Code != http.StatusNoContent {
		t.Errorf("the named device connecting straight to core: %d %s, want 204", w.Code, w.Body)
	}
	for i := range lockoutFailures {
		if w := lockoutCall(m, "100.64.0.6", anotherWrongKey()); w.Code != http.StatusUnauthorized {
			t.Fatalf("direct failure %d answered %d", i+1, w.Code)
		}
	}
	if w := proxiedCall(m, "100.64.0.6", "right-key"); w.Code != http.StatusNoContent {
		t.Errorf("a device blocked on its own connection, through the root proxy: %d %s, want 204", w.Code, w.Body)
	}
}

func TestManagementLockoutIgnoresAForwardedClientFromALocalProgram(t *testing.T) {
	fakeSocketOwner(t, false)
	m := lockoutManagement()
	for i := range lockoutFailures {
		if w := proxiedCall(m, fmt.Sprintf("100.64.0.%d", i+2), anotherWrongKey()); w.Code != http.StatusUnauthorized {
			t.Fatalf("failure %d answered %d", i+1, w.Code)
		}
	}
	if w := proxiedCall(m, "100.64.0.99", "right-key"); w.Code != http.StatusForbidden {
		t.Errorf("a fresh X-Forwarded-For after %d wrong keys answered %d %s, want 403 blocked", lockoutFailures, w.Code, w.Body)
	}
	fakeSocketOwner(t, true)
	if w := proxiedCall(m, "100.64.0.2", "right-key"); w.Code != http.StatusNoContent {
		t.Errorf("the tailnet caller a local program named, through the real proxy: %d %s, want 204", w.Code, w.Body)
	}
}

func TestManagementLockoutCapsEveryCallerOfARootProxy(t *testing.T) {
	fakeSocketOwner(t, true)
	m := lockoutManagement()
	for i := range lockoutProxyFailures {
		if w := proxiedCall(m, fmt.Sprintf("198.51.100.%d", i+1), anotherWrongKey()); w.Code != http.StatusUnauthorized {
			t.Fatalf("failure %d answered %d", i+1, w.Code)
		}
	}
	w := proxiedCall(m, "100.64.0.2", "right-key")
	if w.Code != http.StatusForbidden || w.Header().Get("Retry-After") != "1800" {
		t.Errorf("after %d wrong keys from as many callers, a new caller: %d %s, Retry-After %q; want 403 blocked and 1800", lockoutProxyFailures, w.Code, w.Body, w.Header().Get("Retry-After"))
	}
	if w := lockoutCall(m, "127.0.0.1", "right-key"); w.Code != http.StatusNoContent {
		t.Errorf("this machine without a proxy: %d %s, want 204", w.Code, w.Body)
	}
}

func TestManagementLockoutProxyCountKeepsWrongKeysBetweenRightOnes(t *testing.T) {
	fakeSocketOwner(t, true)
	m := lockoutManagement()
	blocked := false
	for round := 0; round < 3 && !blocked; round++ {
		for i := range lockoutProxyFailures - 1 {
			proxiedCall(m, fmt.Sprintf("198.51.100.%d", i+1), anotherWrongKey())
		}
		blocked = proxiedCall(m, "100.64.0.2", "right-key").Code == http.StatusForbidden
	}
	if !blocked {
		t.Fatalf("%d wrong keys through a root proxy between right ones never led to a block: a right key clears the proxy's count", lockoutProxyFailures-1)
	}
}

func TestAProxyCountForgetsAFailureEveryThirtySixSeconds(t *testing.T) {
	clock := &fakeClock{time.Unix(1_800_000_000, 0)}
	l := newThrottle("test").proxy
	l.now = clock.now
	proxy := netip.MustParseAddr("127.0.0.1")
	for range lockoutProxyFailures - 1 {
		l.fail(proxy)
	}
	clock.t = clock.t.Add(36 * time.Second)
	if l.fail(proxy) {
		t.Fatalf("the %dth wrong key 36 s after %d in a row blocked the proxy, want the oldest one forgotten", lockoutProxyFailures, lockoutProxyFailures-1)
	}
	if !l.fail(proxy) {
		t.Errorf("the next wrong key at once did not block the proxy")
	}
}

func TestAProxyCountKeepsWhatItForgotBetweenWrongKeysCloserThanThirtySixSeconds(t *testing.T) {
	clock := &fakeClock{time.Unix(1_800_000_000, 0)}
	l := newThrottle("test").proxy
	l.now = clock.now
	proxy := netip.MustParseAddr("127.0.0.1")
	for i := range 240 {
		if l.fail(proxy) {
			t.Fatalf("one wrong key every 30 s blocked the proxy at the %dth, want it held below %d by forgetting one every 36 s", i+1, lockoutProxyFailures)
		}
		clock.t = clock.t.Add(30 * time.Second)
	}
}

func TestManagementLockoutOfThisMachineIsOneBucket(t *testing.T) {
	m := lockoutManagement()
	for i := range lockoutFailures {
		if w := lockoutCall(m, fmt.Sprintf("127.0.0.%d", i+1), anotherWrongKey()); w.Code != http.StatusUnauthorized {
			t.Fatalf("wrong key %d answered %d", i+1, w.Code)
		}
	}
	if w := lockoutCall(m, "127.0.0.77", anotherWrongKey()); w.Code != http.StatusForbidden {
		t.Errorf("a wrong key from another loopback address after %d wrong ones from others: %d, want 403", lockoutFailures, w.Code)
	}
}
