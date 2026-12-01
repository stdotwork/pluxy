package pkgstate

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
)

const pkg = "acme/quota-alerts"

func put(t *testing.T, s *Store, key, value string) {
	t.Helper()
	if err := s.Put(pkg, key, json.RawMessage(value)); err != nil {
		t.Fatalf("put %q: %v", key, err)
	}
}

func get(t *testing.T, s *Store, key string) (string, bool) {
	t.Helper()
	v, found, err := s.Get(pkg, key)
	if err != nil {
		t.Fatalf("get %q: %v", key, err)
	}
	return string(v), found
}

func TestStateSurvivesANewStoreAndKeysOfAnyTextAreSafe(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".state")
	s := New(dir, nil)
	keys := []string{"plain", "a/../../b", "..", "dots.and spaces", "ünïcødé ☃", strings.Repeat("k", protocol.MaxStateKey), "\\windows\\path:"}
	for i, k := range keys {
		put(t, s, k, `{"n": `+strings.Repeat(" ", i)+`1}`)
	}
	again := New(dir, nil)
	for _, k := range keys {
		if v, found := get(t, again, k); !found || v != `{"n":1}` {
			t.Errorf("after a restart %q = %s, %v; want the compacted value", k, v, found)
		}
	}
	got, err := again.List(pkg, "")
	if err != nil {
		t.Fatal(err)
	}
	want := slices.Sorted(slices.Values(keys))
	if !slices.Equal(got, want) {
		t.Fatalf("list = %q, want %q", got, want)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "acme", "quota-alerts"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(keys) {
		t.Fatalf("%d files for %d keys", len(entries), len(keys))
	}
	if _, err := os.Stat(filepath.Join(dir, "acme", "b")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a key with .. reached a file outside the package's folder: %v", err)
	}
}

func TestListTakesAPrefixAndDeleteSaysWhetherTheKeyWasThere(t *testing.T) {
	s := New(t.TempDir(), nil)
	for _, k := range []string{"alert/b", "alert/a", "seen", "alerts"} {
		put(t, s, k, "true")
	}
	if got, _ := s.List(pkg, "alert/"); !slices.Equal(got, []string{"alert/a", "alert/b"}) {
		t.Fatalf("list alert/ = %q", got)
	}
	if found, err := s.Delete(pkg, "seen"); err != nil || !found {
		t.Fatalf("delete seen = %v, %v", found, err)
	}
	if found, err := s.Delete(pkg, "seen"); err != nil || found {
		t.Fatalf("second delete = %v, %v; want not found", found, err)
	}
	if _, found := get(t, New(s.dir, nil), "seen"); found {
		t.Fatal("a deleted key is back after a restart")
	}
	if got, _ := s.List(pkg, "nothing"); got == nil || len(got) != 0 {
		t.Fatalf("list of no keys = %#v, want an empty list", got)
	}
}

func TestLimitsCountTheWholeStateAndAReplacedValueOnce(t *testing.T) {
	s := New(t.TempDir(), nil)
	s.maxKeys, s.maxBytes = 2, 21
	put(t, s, "a", `"1234567"`)
	put(t, s, "a", `"12345678"`)
	put(t, s, "b", `"1234567"`)
	if err := s.Put(pkg, "c", json.RawMessage("1")); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("a third key = %v, want too large", err)
	}
	if err := s.Put(pkg, "b", json.RawMessage(`"12345678"`)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("22 bytes of state = %v, want too large", err)
	}
	if _, err := s.Delete(pkg, "a"); err != nil {
		t.Fatal(err)
	}
	put(t, s, "b", `"12345678"`)
	again := New(s.dir, nil)
	again.maxKeys, again.maxBytes = 3, 21
	put(t, again, "c", `"1234567"`)
	if err := again.Put(pkg, "d", json.RawMessage("1")); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("after a restart the totals were not read back: %v", err)
	}
	big := json.RawMessage(`"` + strings.Repeat("x", protocol.MaxStateValue) + `"`)
	if err := New(t.TempDir(), nil).Put(pkg, "big", big); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("a value over 1 MiB = %v, want too large", err)
	}
}

func TestRemoveDeletesTheStateAndLiveGuardsEveryCall(t *testing.T) {
	dir := t.TempDir()
	live := true
	s := New(dir, func(string) bool { return live })
	put(t, s, "k", "1")
	if err := s.Remove(pkg); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "acme")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the package's folder is still there: %v", err)
	}
	if _, found := get(t, s, "k"); found {
		t.Fatal("the key is still there after the package was removed")
	}
	live = false
	if err := s.Put(pkg, "k", json.RawMessage("1")); !errors.Is(err, ErrGone) {
		t.Fatalf("put for a package that is gone = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "acme")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a put for a package that is gone wrote its folder")
	}
}

func TestALeftoverTempFileIsRemovedAndNotCounted(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, nil)
	put(t, s, "k", "1")
	leftover := filepath.Join(dir, "acme", "quota-alerts", tempPrefix+"0123")
	if err := os.WriteFile(leftover, []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := New(dir, nil).List(pkg, ""); err != nil || !slices.Equal(got, []string{"k"}) {
		t.Fatalf("list = %q, %v", got, err)
	}
	if _, err := os.Stat(leftover); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the leftover of a write that never finished is still there")
	}
}

func TestCheckKey(t *testing.T) {
	for key, ok := range map[string]bool{"a": true, "": false, strings.Repeat("é", 128): true, strings.Repeat("é", 129): false, "line\nbreak": false, "\xff": false, "tab\there": false} {
		if err := CheckKey(key); (err == nil) != ok {
			t.Errorf("CheckKey(%q) = %v, want ok %v", key, err, ok)
		}
	}
}
