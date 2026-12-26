package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func TestAKeyReplacedWhileAClientKeepsSendingItDoesNotBlockTheClient(t *testing.T) {
	const panel = "198.51.100.7"
	var runs atomic.Int32
	cfg := &Config{ManagementKey: testHash(t, "fake-old-key"), ManagementAllowRemote: true}
	m := pingManagement(cfg)
	m.Keys = countingCheck(&runs)
	if got := managementCall(m, panel, "fake-old-key"); got != http.StatusNoContent {
		t.Fatalf("the key before it was replaced: %d, want 204", got)
	}

	cfg.ManagementKey = testHash(t, "fake-new-key")
	runs.Store(0)
	for i := range 20 {
		if got := managementCall(m, panel, "fake-old-key"); got != http.StatusUnauthorized {
			t.Fatalf("the replaced key, call %d: %d, want 401", i+1, got)
		}
	}
	if n := runs.Load(); n != 1 {
		t.Errorf("bcrypt ran %d times for one wrong key sent 20 times, want 1", n)
	}
	if got := managementCall(m, panel, "fake-new-key"); got != http.StatusNoContent {
		t.Errorf("the new key after 20 calls with the replaced one: %d, want 204", got)
	}

	managementCall(m, panel, "fake-old-key")
	cfg.ManagementKey = testHash(t, "fake-old-key")
	if got := managementCall(m, panel, "fake-old-key"); got != http.StatusNoContent {
		t.Errorf("the replaced key once it is the management key again: %d, want 204", got)
	}
}

func TestOneWrongKeySentManyTimesAtOnceRunsFewBcrypts(t *testing.T) {
	const calls = 80
	var runs atomic.Int32
	m := pingManagement(&Config{ManagementKey: testHash(t, "fake-right-key"), ManagementAllowRemote: true})
	m.Keys.compare = func(_, _ []byte) error {
		runs.Add(1)
		time.Sleep(20 * time.Millisecond)
		return bcrypt.ErrMismatchedHashAndPassword
	}
	var wg sync.WaitGroup
	for range calls {
		wg.Go(func() { managementCall(m, "198.51.100.7", "fake-wrong-key") })
	}
	wg.Wait()
	if n := runs.Load(); n > calls/4 {
		t.Errorf("bcrypt ran %d times for one wrong key sent %d times at once, want the calls that wait their turn refused without it", n, calls)
	}
}

func TestReplacingTheKeyAgainAndAgainDoesNotBlockAClientThatKeepsSendingAnOldOne(t *testing.T) {
	const panel = "198.51.100.7"
	cfg := &Config{ManagementAllowRemote: true}
	m := pingManagement(cfg)
	for i := range 2 * lockoutFailures {
		cfg.ManagementKey = testHash(t, fmt.Sprintf("fake-key-%d", i))
		if got := managementCall(m, panel, "fake-old-key"); got != http.StatusUnauthorized {
			t.Fatalf("the old key after %d replacements: %d, want 401", i+1, got)
		}
	}
}

func TestDifferentWrongKeysBlockWithRepeatsBetweenThem(t *testing.T) {
	const from = "198.51.100.7"
	m := lockoutManagement()
	var keys []string
	for i := range lockoutFailures {
		keys = append(keys, fmt.Sprintf("wrong-%d", i))
		for _, key := range keys {
			if w := lockoutCall(m, from, key); w.Code != http.StatusUnauthorized {
				t.Fatalf("%s: %d, want 401", key, w.Code)
			}
		}
	}
	if w := lockoutCall(m, from, "right-key"); w.Code != http.StatusForbidden || w.Header().Get("Retry-After") != "1800" {
		t.Errorf("the right key after %d different wrong ones: %d, Retry-After %q; want 403 and 1800", lockoutFailures, w.Code, w.Header().Get("Retry-After"))
	}
}

func TestOneWrongKeyFromManyCallersOfARootProxyRunsBcryptOnce(t *testing.T) {
	fakeSocketOwner(t, true)
	var runs atomic.Int32
	m := pingManagement(&Config{ManagementKey: testHash(t, "fake-right-key"), ManagementAllowRemote: true})
	m.Keys = countingCheck(&runs)
	clock := &fakeClock{time.Unix(1_800_000_000, 0)}
	m.throttle.proxy.now = clock.now
	for i := range 2 * lockoutProxyFailures {
		if w := proxiedCall(m, fmt.Sprintf("198.51.100.%d", i+1), "fake-wrong-key"); w.Code != http.StatusUnauthorized {
			t.Fatalf("caller %d with the one wrong key: %d %s, want 401", i+1, w.Code, w.Body)
		}
	}
	if n := runs.Load(); n != 1 {
		t.Errorf("bcrypt ran %d times for one wrong key named by %d callers, want 1", n, 2*lockoutProxyFailures)
	}
	if w := proxiedCall(m, "100.64.0.2", "fake-right-key"); w.Code != http.StatusNoContent {
		t.Errorf("the right key through the proxy: %d %s, want 204", w.Code, w.Body)
	}
}

func linkTokenCall(m *Management, from, token string) int {
	w := httptest.NewRecorder()
	if _, ok := m.CheckToken(w, managementRequest(from, token), "link tokens", func(string) bool { return false }); ok {
		return http.StatusOK
	}
	return w.Code
}

func TestAWrongLinkTokenBetweenRepeatsOfAWrongManagementKeyRunsNoMoreBcrypt(t *testing.T) {
	const from = "198.51.100.7"
	var runs atomic.Int32
	m := pingManagement(&Config{ManagementKey: testHash(t, "fake-right-key"), ManagementAllowRemote: true})
	m.Keys = countingCheck(&runs)
	for range 10 {
		if got := managementCall(m, from, "fake-wrong-key"); got != http.StatusUnauthorized {
			t.Fatalf("the wrong management key: %d, want 401", got)
		}
		if got := linkTokenCall(m, from, "fake-wrong-key"); got != http.StatusUnauthorized {
			t.Fatalf("the same key as a link token: %d, want 401", got)
		}
	}
	if n := runs.Load(); n != 1 {
		t.Errorf("bcrypt ran %d times for one wrong key, want 1", n)
	}
}

func TestAWrongLinkTokenDoesNotRefuseTheSameTextAsAManagementKey(t *testing.T) {
	const from = "198.51.100.7"
	m := pingManagement(&Config{ManagementKey: testHash(t, "fake-right-key"), ManagementAllowRemote: true})
	if got := linkTokenCall(m, from, "fake-right-key"); got != http.StatusUnauthorized {
		t.Fatalf("the management key as a link token: %d, want 401", got)
	}
	if got := managementCall(m, from, "fake-right-key"); got != http.StatusNoContent {
		t.Errorf("the management key after it was refused as a link token: %d, want 204", got)
	}
}

func TestARemovedKeySentAgainAndAgainBlocksNoRouteOfTheClientAPI(t *testing.T) {
	const from = "198.51.100.7"
	clients := testHandler(t, &Config{ClientKeys: []string{quotaTestClientKey}, QuotaKeys: []string{quotaTestQuotaKey}}, hello)
	agents, _ := mcpTestHandler(t)
	for name, c := range map[string]struct {
		right string
		call  func(key string) int
	}{
		"client key": {quotaTestClientKey, func(key string) int { return clientCall(clients, from, key).Code }},
		"quota key":  {quotaTestQuotaKey, func(key string) int { return quotaCall(clients, from, key).Code }},
		"agent key": {mcpTestAgentKey, func(key string) int {
			return mcpRequest(agents, http.MethodPost, from, key, mcpTestStatus, nil).Code
		}},
	} {
		t.Run(name, func(t *testing.T) {
			for i := range 20 {
				if got := c.call("fake-removed-key"); got != http.StatusUnauthorized {
					t.Fatalf("the removed key, call %d: %d, want 401", i+1, got)
				}
			}
			if got := c.call(c.right); got != http.StatusOK {
				t.Errorf("the right key after 20 calls with the removed one: %d, want 200", got)
			}
		})
	}
}

func TestAClockSetBackKeepsTheSharedCount(t *testing.T) {
	now := time.Now()
	l := newThrottle("management").proxy
	l.now = func() time.Time { return now }
	for i := range lockoutProxyFailures - 1 {
		l.attempt(thisMachine, sent(fmt.Sprint("wrong", i)), false)
	}
	now = now.Add(-time.Hour)
	if _, blocked := l.attempt(thisMachine, sent("one more"), false); !blocked {
		t.Error("the last wrong key of the count did not block after the clock was set back")
	}
}
