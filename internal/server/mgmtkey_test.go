package server

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func testHash(t *testing.T, key string) string {
	t.Helper()
	b, err := bcrypt.GenerateFromPassword([]byte(key), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestManagementKeyHashInConfig(t *testing.T) {
	hash := testHash(t, "fake-right-key")
	cfg, err := ParseConfig([]byte(`{"listen": "127.0.0.1:0", "client_keys": ["c"], "management_key": "`+hash+`", "management_allow_remote": true}`), "/srv/pluxy/config.json")
	if err != nil {
		t.Fatal(err)
	}
	m := pingManagement(cfg)
	for token, want := range map[string]int{
		"fake-right-key":  http.StatusNoContent,
		"fake-right-ke":   http.StatusUnauthorized,
		"fake-right-keyy": http.StatusUnauthorized,
		hash:              http.StatusUnauthorized,
	} {
		if got := managementCall(m, "198.51.100.1", token); got != want {
			t.Errorf("token %q answered %d, want %d", token, got, want)
		}
	}
}

func TestCPAConfigWithBcryptKey(t *testing.T) {
	hash := testHash(t, "fake-right-key")
	cfg, err := ParseConfig([]byte("port: 9100\napi-keys: [k]\nremote-management: {secret-key: \""+hash+"\"}\n"), "/srv/pluxy/config.yaml")
	if err != nil {
		t.Fatalf("a config.yaml with a bcrypt secret-key: %v", err)
	}
	if cfg.ManagementKey != hash {
		t.Errorf("management key %q, want the hash as written", cfg.ManagementKey)
	}
	if got := managementCall(pingManagement(cfg), "127.0.0.1", "fake-right-key"); got != http.StatusNoContent {
		t.Errorf("the key of the hash answered %d", got)
	}
}

func TestLabelIsHashedKey(t *testing.T) {
	hash := testHash(t, "fake-right-key")
	for label, refused := range map[string]bool{"fake-right-key": true, "my laptop": false} {
		_, err := ParseConfig([]byte(`{"listen": "127.0.0.1:0", "client_keys": ["c"], "management_key": "`+hash+`", "client_key_labels": {"abc": "`+label+`"}}`), "/srv/pluxy/config.json")
		if got := errors.Is(err, ErrLabelIsKey); got != refused {
			t.Errorf("label %q: %v, want refused %v", label, err, refused)
		}
	}
}

func TestBcryptLookalikeKeyIsRefused(t *testing.T) {
	t.Parallel()
	hash := testHash(t, "fake-right-key")
	salt := "abcdefghijklmnopqrstuuAbCdEfGhIjKlMnOpQrStUvWxYz01234"
	for _, bad := range []string{
		"$2x$10$" + salt,
		"$2$10$" + salt,
		"$2a$10$" + salt[:52],
		hash[:len(hash)-1],
		hash + "A",
		"$2a$99$" + salt,
		"$2a$03$" + salt,
		"$2",
	} {
		for _, doc := range []struct{ body, path, field string }{
			{`{"listen": "127.0.0.1:0", "client_keys": ["c"], "management_key": "` + bad + `"}`, "/srv/pluxy/config.json", "management_key"},
			{"port: 9100\napi-keys: [k]\nremote-management: {secret-key: \"" + bad + "\"}\n", "/srv/pluxy/config.yaml", "remote-management.secret-key"},
		} {
			_, err := ParseConfig([]byte(doc.body), doc.path)
			if err == nil {
				t.Errorf("%q in %s was loaded", bad, doc.path)
				continue
			}
			for _, want := range []string{doc.field, "looks like a bcrypt hash", "put a new management key there", "pluxy key rotate-management --show-key"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("%q in %s: %q does not say %q", bad, doc.path, err, want)
				}
			}
			if len(bad) > len("$2") && strings.Contains(err.Error(), bad) {
				t.Errorf("the error holds the value: %q", err)
			}
		}
		m := pingManagement(&Config{ManagementKey: bad, ManagementAllowRemote: true})
		if got := managementCall(m, "198.51.100.1", bad); got != http.StatusUnauthorized {
			t.Errorf("%q sent as itself answered %d, want 401", bad, got)
		}
	}
	for _, good := range []string{hash, "$2b$" + hash[4:], "$2y$" + hash[4:]} {
		cfg, err := ParseConfig([]byte(`{"listen": "127.0.0.1:0", "client_keys": ["c"], "management_key": "`+good+`", "management_allow_remote": true}`), "/srv/pluxy/config.json")
		if err != nil {
			t.Errorf("%q: %v", good[:4], err)
			continue
		}
		m := pingManagement(cfg)
		if got := managementCall(m, "198.51.100.1", "fake-right-key"); got != http.StatusNoContent {
			t.Errorf("the key of a %s hash answered %d", good[:4], got)
		}
		if got := managementCall(m, "198.51.100.3", good); got != http.StatusUnauthorized {
			t.Errorf("a %s hash sent as itself answered %d", good[:4], got)
		}
	}
	cfg, err := ParseConfig([]byte(`{"listen": "127.0.0.1:0", "client_keys": ["c"], "management_key": "fake-clear-$2-key", "management_allow_remote": true}`), "/srv/pluxy/config.json")
	if err != nil {
		t.Fatal(err)
	}
	if got := managementCall(pingManagement(cfg), "198.51.100.1", "fake-clear-$2-key"); got != http.StatusNoContent {
		t.Errorf("a clear key answered %d", got)
	}
}

func countingCheck(runs *atomic.Int32) *KeyCheck {
	k := NewKeyCheck()
	k.compare = func(hash, key []byte) error {
		runs.Add(1)
		return bcrypt.CompareHashAndPassword(hash, key)
	}
	return k
}

func TestKeyCheckRunsBcryptOncePerKey(t *testing.T) {
	var runs atomic.Int32
	k := countingCheck(&runs)
	first, second := testHash(t, "fake-key-a"), testHash(t, "fake-key-b")
	for range 3 {
		if !k.Matches(first, "fake-key-a") {
			t.Fatal("the key of the hash was refused")
		}
	}
	if n := runs.Load(); n != 1 {
		t.Errorf("bcrypt ran %d times for one key, want 1", n)
	}
	for range 2 {
		if k.Matches(first, "fake-key-wrong") {
			t.Fatal("a wrong key was accepted")
		}
	}
	if n := runs.Load(); n != 3 {
		t.Errorf("bcrypt ran %d times after two wrong keys, want 3: a wrong key is never remembered", n)
	}
	if k.Matches(second, "fake-key-a") {
		t.Error("after the hash changed, the old hash's key was accepted")
	}
	for range 2 {
		if !k.Matches(second, "fake-key-b") {
			t.Error("the new hash's key was refused")
		}
	}
	if n := runs.Load(); n != 5 {
		t.Errorf("bcrypt ran %d times, want 5", n)
	}
	if k.Matches(first, "fake-key-a"); runs.Load() != 6 {
		t.Error("going back to the first hash used what was remembered for it, not bcrypt")
	}
}

func TestKeyCheckForgetsTheOldestPastItsLimit(t *testing.T) {
	var runs atomic.Int32
	k := countingCheck(&runs)
	hash := testHash(t, "fake-key")
	k.Remember(hash, "fake-key")
	for i := range keyCacheSize {
		k.Remember(hash, strings.Repeat("x", i+1))
	}
	if !k.Matches(hash, "fake-key") || runs.Load() != 1 {
		t.Errorf("past %d remembered keys, the first was still remembered (bcrypt runs %d)", keyCacheSize, runs.Load())
	}
}

func TestKeyCheckClearKeys(t *testing.T) {
	var runs atomic.Int32
	k := countingCheck(&runs)
	long := strings.Repeat("k", 80)
	for _, c := range []struct {
		stored, sent string
		want         bool
	}{
		{"fake-clear-key", "fake-clear-key", true},
		{"fake-clear-key", "fake-clear-ke", false},
		{long, long, true},
		{long, long[:72], false},
		{"", "", false},
	} {
		if got := k.Matches(c.stored, c.sent); got != c.want {
			t.Errorf("Matches(%q, %q) = %v, want %v", c.stored, c.sent, got, c.want)
		}
	}
	if runs.Load() != 0 {
		t.Errorf("bcrypt ran %d times for clear keys", runs.Load())
	}
}

func TestHashKey(t *testing.T) {
	t.Parallel()
	hash, err := HashKey("fake-new-key")
	if err != nil || !IsKeyHash(hash) || bcrypt.CompareHashAndPassword([]byte(hash), []byte("fake-new-key")) != nil {
		t.Fatalf("HashKey: %q %v", hash, err)
	}
	if cost, _ := bcrypt.Cost([]byte(hash)); cost != bcrypt.DefaultCost {
		t.Errorf("cost %d, want %d", cost, bcrypt.DefaultCost)
	}
	if _, err := HashKey(strings.Repeat("k", 73)); err == nil {
		t.Error("a 73-byte key was hashed")
	}
}

func TestLocalKeyOnlyFromThisMachine(t *testing.T) {
	cfg := &Config{ManagementKey: testHash(t, "fake-right-key"), ManagementAllowRemote: true}
	m := pingManagement(cfg)
	m.LocalKey = "fake-local-key"
	if got := managementCall(m, "127.0.0.1", "fake-local-key"); got != http.StatusNoContent {
		t.Errorf("the local key from this machine: %d", got)
	}
	if got := managementCall(m, "198.51.100.1", "fake-local-key"); got != http.StatusUnauthorized {
		t.Errorf("the local key from another machine: %d, want 401", got)
	}
	r := managementRequest("127.0.0.1", "fake-local-key")
	r.Header.Set("X-Forwarded-For", "198.51.100.1")
	if got := serveManagement(m, r); got != http.StatusUnauthorized {
		t.Errorf("the local key in a forwarded request: %d, want 401", got)
	}
	for i := range lockoutFailures {
		m.LocalKey = fmt.Sprintf("fake-local-key-%d", i)
		managementCall(m, "198.51.100.2", m.LocalKey)
	}
	if got := managementCall(m, "198.51.100.2", "fake-right-key"); got != http.StatusForbidden {
		t.Errorf("after %d tries of the local key from another machine, the right key: %d, want 403", lockoutFailures, got)
	}
	m.LocalKey = ""
	if got := managementCall(m, "127.0.0.1", ""); got != http.StatusUnauthorized {
		t.Errorf("no key with no local key: %d", got)
	}
}

func TestABlockedAddressCostsNoBcrypt(t *testing.T) {
	var runs atomic.Int32
	m := pingManagement(&Config{ManagementKey: testHash(t, "fake-right-key"), ManagementAllowRemote: true})
	m.Keys = countingCheck(&runs)
	for i := range lockoutFailures {
		managementCall(m, "198.51.100.7", fmt.Sprintf("fake-wrong-key-%d", i))
	}
	runs.Store(0)
	for _, key := range []string{"fake-wrong-key-again", "fake-right-key"} {
		if got := managementCall(m, "198.51.100.7", key); got != http.StatusForbidden {
			t.Errorf("%s from a blocked address: %d, want 403", key, got)
		}
	}
	if n := runs.Load(); n != 0 {
		t.Errorf("bcrypt ran %d times for a blocked address, want 0", n)
	}
}

func TestBusyKeyChecksAnswerUnavailable(t *testing.T) {
	keySlotWait = 200 * time.Millisecond
	t.Cleanup(func() { keySlotWait = 2 * time.Second })
	hash := testHash(t, "fake-right-key")
	m := pingManagement(&Config{ManagementKey: hash, ManagementAllowRemote: true})
	m.LocalKey = "fake-local-key"
	m.Keys.Remember(hash, "fake-remembered-key")
	for range cap(bcryptSlots) {
		bcryptSlots <- struct{}{}
	}
	t.Cleanup(func() {
		for range cap(bcryptSlots) {
			<-bcryptSlots
		}
	})
	call := func(from, key string) (*httptest.ResponseRecorder, time.Duration) {
		done := make(chan *httptest.ResponseRecorder, 1)
		start := time.Now()
		go func() {
			w := httptest.NewRecorder()
			m.ServeHTTP(w, managementRequest(from, key))
			done <- w
		}()
		select {
		case w := <-done:
			return w, time.Since(start)
		case <-time.After(5 * time.Second):
			t.Fatalf("%s from %s: no answer while every bcrypt slot is taken", key, from)
			return nil, 0
		}
	}
	w, took := call("198.51.100.8", "fake-new-key")
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "unavailable") || !strings.Contains(w.Body.String(), "busy checking management keys") {
		t.Errorf("a key to check while busy: %d %s, want 503 unavailable", w.Code, w.Body)
	}
	if took > time.Second {
		t.Errorf("the busy answer took %s, past the %s wait", took, keySlotWait)
	}
	for _, c := range []struct{ from, key string }{{"127.0.0.1", "fake-local-key"}, {"198.51.100.9", "fake-remembered-key"}} {
		if w, _ := call(c.from, c.key); w.Code != http.StatusNoContent {
			t.Errorf("%s from %s while busy: %d, want 204", c.key, c.from, w.Code)
		}
	}
	for range lockoutFailures {
		call("198.51.100.10", anotherWrongKey())
	}
	if w, _ := call("198.51.100.10", "fake-remembered-key"); w.Code != http.StatusNoContent {
		t.Errorf("busy answers counted as failed keys: %d", w.Code)
	}
}
