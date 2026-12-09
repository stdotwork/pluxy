package server

import (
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
		if w := clientCall(h, "198.51.100.7", "wrong"); w.Code != http.StatusUnauthorized {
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
			clientCall(h, "198.51.100.7", "wrong")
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
			if w := clientCall(h, from, "wrong"); w.Code != http.StatusUnauthorized {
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
		clientCall(h, "198.51.100.7", "wrong")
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
