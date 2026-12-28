package pkgstate

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/sdk/protocol"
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

func TestNoCallFollowsASymlinkOutOfAPackagesFolder(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, ".state")
	outside := filepath.Join(base, "outside")
	s := New(dir, nil)
	if err := s.Put("acme/b", "secret", json.RawMessage(`"b's"`)); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("other/x", "secret", json.RawMessage(`"x's"`)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(outside, "name"), 0o700); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(outside, "name", "keep.txt")
	if err := os.WriteFile(keep, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	links := map[string]string{
		filepath.Join(dir, "acme", "a"): "b",
		filepath.Join(dir, "evil"):      "other",
		filepath.Join(dir, "far"):       outside,
	}
	for link, target := range links {
		testenv.Symlink(t, target, link)
	}
	s = New(dir, nil)
	for _, p := range []string{"acme/a", "evil/x", "far/name"} {
		if v, found, err := s.Get(p, "secret"); found {
			t.Errorf("%s read %s through a symlink (err %v)", p, v, err)
		}
		if keys, _ := s.List(p, ""); len(keys) != 0 {
			t.Errorf("%s listed %q through a symlink", p, keys)
		}
		if err := s.Remove(p); err != nil {
			t.Errorf("remove %s: %v", p, err)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("removing far/name reached a file outside the state folder: %v", err)
	}
	for p, want := range map[string]string{"acme/b": `"b's"`, "other/x": `"x's"`} {
		if v, found, err := s.Get(p, "secret"); err != nil || !found || string(v) != want {
			t.Errorf("%s after the symlinked packages were removed = %s, %v, %v", p, v, found, err)
		}
	}
}

func TestAPackagesStateNeverComesBackWhenDeletingItFails(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(func() { testenv.UnlockTree(t, dir) })
	s := New(dir, nil)
	put(t, s, "k", `"old"`)
	testenv.LockFolder(t, filepath.Join(dir, "acme", "quota-alerts"))
	if err := s.Remove(pkg); !errors.Is(err, ErrSetAside) {
		t.Fatalf("remove of a folder whose files cannot be deleted = %v, want set aside", err)
	}
	for _, store := range []*Store{s, New(dir, nil)} {
		if _, found := get(t, store, "k"); found {
			t.Fatal("the state of a removed package came back")
		}
		if keys, err := store.List(pkg, ""); err != nil || len(keys) != 0 {
			t.Fatalf("list after removal = %q, %v", keys, err)
		}
	}
	put(t, s, "fresh", "1")
	testenv.UnlockTree(t, dir)
	if err := New(dir, nil).Purge(); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "acme"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "quota-alerts" {
		t.Fatalf("after a purge the publisher's folder holds %v, want only the package's new state", entries)
	}
	if got, err := New(dir, nil).List(pkg, ""); err != nil || !slices.Equal(got, []string{"fresh"}) {
		t.Fatalf("list after a purge = %q, %v", got, err)
	}
}

func TestAPackagesStateIsNotReadWhileItCannotBeSetAside(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(func() { testenv.UnlockTree(t, dir) })
	s := New(dir, nil)
	put(t, s, "k", `"old"`)
	testenv.LockFolder(t, filepath.Join(dir, "acme"))
	if err := s.Remove(pkg); err == nil || errors.Is(err, ErrSetAside) {
		t.Fatalf("remove when the folder cannot be moved = %v, want an error that it was not set aside", err)
	}
	if v, found, err := s.Get(pkg, "k"); found || err == nil {
		t.Fatalf("get while the old state could not be set aside = %s, %v, %v; want an error", v, found, err)
	}
	testenv.UnlockTree(t, dir)
	if _, found := get(t, s, "k"); found {
		t.Fatal("the state of a removed package came back once it could be set aside")
	}
}

func TestNothingFollowsTheStateFolderItselfBeingASymlink(t *testing.T) {
	base := t.TempDir()
	outside := filepath.Join(base, "outside")
	keep := filepath.Join(outside, "acme", ".removed-victim", "keep")
	if err := os.MkdirAll(filepath.Dir(keep), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keep, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, ".state")
	testenv.Symlink(t, outside, dir)
	s := New(dir, nil)
	if err := s.Put("acme/a", "k", json.RawMessage(`true`)); err == nil {
		t.Error("a put went through a symlinked state folder")
	}
	_ = s.Purge()
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("purging reached a file outside the state folder: %v", err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 1 {
		t.Errorf("the folder outside holds %v, want only what was there", entries)
	}
}

func TestStateWithHTMLCharactersFitsAndKeepsItsSizeAfterRestart(t *testing.T) {
	s := New(t.TempDir(), nil)
	value := `"` + strings.Repeat("&", 400000) + "\u2028\u2029" + `"`
	put(t, s, "a", value)
	b, err := os.ReadFile(filepath.Join(s.folder(pkg), fileName("a")))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), value) {
		t.Errorf("the compact value expanded from %d bytes to a %d-byte record", len(value), len(b))
	}
	for _, store := range []*Store{s, New(s.dir, nil)} {
		if got, found, err := store.Get(pkg, "a"); err != nil || !found || string(got) != value {
			t.Errorf("Get returned %d bytes, found %v, err %v", len(got), found, err)
		}
	}
	again := New(s.dir, nil)
	again.maxBytes = int64(1 + len(value) + 2)
	put(t, again, "b", "1")
	if err := again.Put(pkg, "b", json.RawMessage("10")); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("one byte over quota = %v", err)
	}
}

func TestReadLegacyHTMLEscapedState(t *testing.T) {
	s := New(t.TempDir(), nil)
	put(t, s, "a", "null")
	value := `{"literal":"\\u0026","text":"` + strings.Repeat("<&>", 140000) + "\u2028\u2029" + `"}`
	b, err := json.Marshal(record{Key: "a", Value: json.RawMessage(value)})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.folder(pkg), fileName("a")), b, 0o600); err != nil {
		t.Fatal(err)
	}
	again := New(s.dir, nil)
	got, found := get(t, again, "a")
	if !found || got != value {
		t.Fatalf("legacy state read back as %d bytes, found %v", len(got), found)
	}
	again.maxBytes = int64(1 + len(value) + 2)
	put(t, again, "b", "1")
}
