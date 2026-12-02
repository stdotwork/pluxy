package cred

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/private"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/protocol"
)

func recordFor(id string) Record {
	return Record{ID: id, Extension: provID, State: StateActive, Account: route.Account{Models: []route.ModelEntry{{Name: "m"}}},
		Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "a", RefreshToken: "r"}}
}

func writeRecordFile(t *testing.T, path string, r Record) {
	t.Helper()
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestFileBackendRefusesASwappedFolder(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "credentials")
	store, err := openStore(t, FileBackend{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(recordFor("acct")); err != nil {
		t.Fatal(err)
	}
	store.Close()
	planted, old := filepath.Join(base, "planted"), filepath.Join(base, "old")
	if err := os.Mkdir(planted, 0o700); err != nil {
		t.Fatal(err)
	}
	writeRecordFile(t, filepath.Join(planted, "planted.json"), recordFor("planted"))
	rename := func(from, to string) {
		if err := os.Rename(from, to); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { beforeRoot = func(string) {} })
	beforeRoot = func(string) {
		rename(dir, old)
		rename(planted, dir)
	}
	back := func() {
		rename(dir, planted)
		rename(old, dir)
	}
	if _, err := openStore(t, FileBackend{Dir: dir}); err == nil || !strings.Contains(err.Error(), "was replaced while it was being opened") {
		t.Errorf("loading from a swapped folder: error %v, want one saying it was replaced", err)
	}
	back()
	if err := (FileBackend{Dir: dir}).Save(recordFor("other")); err == nil || !strings.Contains(err.Error(), "was replaced while it was being opened") {
		t.Errorf("saving into a swapped folder: error %v, want one saying it was replaced", err)
	}
	back()
	if got := names(t, planted); !slices.Equal(got, []string{"planted.json"}) {
		t.Errorf("the swapped-in folder holds %v, want only planted.json", got)
	}
	if got := names(t, dir); !slices.Equal(got, []string{".lock", "acct.json"}) {
		t.Errorf("the credentials folder holds %v, want only .lock and acct.json", got)
	}

	beforeRoot = func(string) {}
	again, err := openStore(t, FileBackend{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := again.Get("acct"); !ok {
		t.Error("acct was not loaded")
	}
	if _, err := again.Create(recordFor("other")); err != nil {
		t.Fatal(err)
	}
	if got := names(t, dir); !slices.Equal(got, []string{".lock", "acct.json", "other.json"}) {
		t.Errorf("after a save the folder holds %v, want .lock, acct.json and other.json", got)
	}
}

func TestFileBackendRefusesAFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	want := "credential store: " + path + " is not a folder"
	if _, err := openStore(t, FileBackend{Dir: path}); err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Errorf("loading: error %v, want %q", err, want)
	}
	if err := (FileBackend{Dir: path}).Save(recordFor("acct")); err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Errorf("saving: error %v, want %q", err, want)
	}
}

func TestFileBackendSkipsALinkedRecord(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "credentials")
	store, err := openStore(t, FileBackend{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(recordFor("acct")); err != nil {
		t.Fatal(err)
	}
	elsewhere := filepath.Join(base, "linked.json")
	writeRecordFile(t, elsewhere, recordFor("linked"))
	link := filepath.Join(dir, "linked.json")
	if err := os.Symlink(elsewhere, link); err != nil {
		if runtime.GOOS == "windows" && os.Getenv("CI") == "" {
			t.Skipf("cannot make a link here: %v", err)
		}
		t.Fatal(err)
	}
	var logged bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&logged)
	store.Close()
	again, err := openStore(t, FileBackend{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := again.Get("linked"); ok {
		t.Error("the linked record was loaded")
	}
	if _, ok := again.Get("acct"); !ok {
		t.Error("the store's own record was not loaded")
	}
	if want := "skipped " + link + ": it is not a regular file"; !strings.Contains(logged.String(), want) {
		t.Errorf("log:\n%s\nwant a line with %q", logged.String(), want)
	}
}

func TestCreatePrivate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := CreatePrivate(path, []byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := CreatePrivate(path, []byte("second")); !errors.Is(err, fs.ErrExist) {
		t.Errorf("over an existing file: %v, want fs.ErrExist", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "first" {
		t.Errorf("the file holds %q", b)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("the folder holds %d entries, want the file only", len(entries))
	}
	if info, _ := os.Stat(path); runtime.GOOS != "windows" && info.Mode().Perm() != private.FileMode {
		t.Errorf("mode %v, want %v", info.Mode().Perm(), private.FileMode)
	}
}

func TestLoadRemovesTheRecordsOwnSecretsAndSecretShapesFromItsReason(t *testing.T) {
	const key = "Qx7Rv2Lm9Tz4Wp8Ys3"
	const jwt = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ0ZXN0LXVzZXIifQ.c2lnbmF0dXJlLXZhbHVlLTAxMjM0NTY3"
	dir := filepath.Join(t.TempDir(), "credentials")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	r := recordFor("acct")
	r.Credential = protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key}
	r.Reason = "Incorrect API key provided: " + key + "; also Bearer " + jwt
	writeRecordFile(t, filepath.Join(dir, "acct.json"), r)
	store, err := openStore(t, FileBackend{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	got, ok := store.Get("acct")
	if !ok {
		t.Fatal("acct was not loaded")
	}
	if strings.Contains(got.Reason, key) || strings.Contains(got.Reason, "eyJhbGci") || strings.Contains(got.Reason, "c2lnbmF0") {
		t.Errorf("reason %q still holds a secret", got.Reason)
	}
	if !strings.Contains(got.Reason, "Incorrect API key provided:") {
		t.Errorf("reason %q lost the provider's words", got.Reason)
	}
	r.Reason = "Incorrect API key provided: sk-proj-" + key + ". Find your key on the provider's page."
	writeRecordFile(t, filepath.Join(dir, "acct.json"), r)
	store.Close()
	store, err = openStore(t, FileBackend{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := store.Get("acct"); got.Reason != "Incorrect API key provided: [redacted]. Find your key on the provider's page." {
		t.Errorf("reason = %q, want the sentence kept whole around the removed key", got.Reason)
	}
}
