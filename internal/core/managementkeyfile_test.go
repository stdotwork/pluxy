package core

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/stdotwork/pluxy/internal/configdoc"
	"github.com/stdotwork/pluxy/internal/events"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

var hashInFile = regexp.MustCompile(`\$2a\$\d{2}\$[./A-Za-z0-9]{53}`)

func withManagementKey(t *testing.T, b []byte, key string) []byte {
	t.Helper()
	d, err := configdoc.Parse(b, false)
	if err == nil {
		err = d.SetManagementKey(key)
	}
	if err == nil {
		b, err = d.Bytes()
	}
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func startAt(t *testing.T, name, content string) (*Core, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Start(Options{ConfigPath: path, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	return c, path
}

func hashedInPlace(t *testing.T, path, before, key string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	hash := hashInFile.FindString(string(b))
	if hash == "" {
		t.Fatalf("no bcrypt hash in the config file:\n%s", b)
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(key)) != nil {
		t.Errorf("the hash in the file is not the hash of %q", key)
	}
	if got := strings.Replace(string(b), hash, key, 1); got != before {
		t.Errorf("besides the key, the file changed:\n%s\nwant:\n%s", got, before)
	}
	return hash
}

func TestStartHashesAClearKey(t *testing.T) {
	const jsonConfig = "{\n    \"listen\": \"127.0.0.1:0\",\n\n  \"client_keys\": [ \"fake-client-key-1\" ],\n  \"management_key\":   \"fake-clear-key\",\n  \"routing\": {\"strategy\": \"fill-first\"}\n}\n"
	const yamlConfig = "# my old CPA config\nhost: 127.0.0.1\nport: 0\napi-keys:\n  - fake-client-key-1 # the laptop\nremote-management:\n  # set by hand\n  secret-key: \"fake-clear-key\"   # keep it safe\n  allow-remote: false\n"
	for name, tc := range map[string]struct{ file, content string }{
		"config.json": {"config.json", jsonConfig},
		"config.yaml": {"config.yaml", yamlConfig},
	} {
		t.Run(name, func(t *testing.T) {
			c, path := startAt(t, tc.file, tc.content)
			hash := hashedInPlace(t, path, tc.content, "fake-clear-key")
			if c.Config().ManagementKey != hash {
				t.Errorf("core runs on %q, want the hash", c.Config().ManagementKey)
			}
			if !keyWorks(c, "fake-clear-key") || keyWorks(c, hash) {
				t.Errorf("the key works %v, the hash works %v", keyWorks(c, "fake-clear-key"), keyWorks(c, hash))
			}
		})
	}
}

func TestTheWatcherSettlesAfterTheKeyIsHashed(t *testing.T) {
	c, path := safeCore(t, safeConfig)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Watch(ctx, 5*time.Millisecond)
	typed := `{"listen": "127.0.0.1:0", "client_keys": ["fake-client-key-1"], "management_key": "fake-typed-key"}`
	writeTestFile(t, path, typed)
	deadline := time.Now().Add(10 * time.Second)
	for !keyWorks(c, "fake-typed-key") || !server.IsKeyHash(c.Config().ManagementKey) {
		if time.Now().After(deadline) {
			t.Fatal("the watcher did not load the typed key and hash it")
		}
		time.Sleep(10 * time.Millisecond)
	}
	hashedInPlace(t, path, typed, "fake-typed-key")
	time.Sleep(100 * time.Millisecond)
	settled := c.Status().Active.Revision
	time.Sleep(300 * time.Millisecond)
	if now := c.Status().Active.Revision; now != settled {
		t.Errorf("the config kept being reloaded after the hash was written: revision %d, then %d", settled, now)
	}
	hashedInPlace(t, path, typed, "fake-typed-key")
}

func TestHashWriteKeepsAnotherProgramsWrite(t *testing.T) {
	logged := captureLog(t)
	c, path := safeCore(t, safeConfig)
	other := `{"listen": "127.0.0.1:0", "client_keys": ["fake-client-key-1"], "management_key": "fake-editor-key"}`
	typed := `{"listen": "127.0.0.1:0", "client_keys": ["fake-client-key-1"], "management_key": "fake-typed-key"}`
	paused := false
	beforeConfigRename = func() {
		if !paused {
			paused = true
			writeTestFile(t, path, other)
		}
	}
	t.Cleanup(func() { beforeConfigRename = func() {} })
	writeTestFile(t, path, typed)
	if err := c.Reload("test"); err != nil {
		t.Fatal(err)
	}
	if !paused {
		t.Fatal("the hash was not written")
	}
	if now, _ := os.ReadFile(path); string(now) != other {
		t.Fatalf("another program's write, made while the hash was being written, was lost:\n%s", now)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".config.json.*")); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
	if strings.Contains(logged.String(), "stays in clear") || strings.Contains(logged.String(), "error") {
		t.Errorf("a write that lost the race was reported:\n%s", logged.String())
	}
	if err := c.Reload("test"); err != nil {
		t.Fatal(err)
	}
	hashedInPlace(t, path, other, "fake-editor-key")
	if !keyWorks(c, "fake-editor-key") {
		t.Error("the other program's key does not work")
	}
}

func TestPutConfigLeavesOnlyAHashOfANewKey(t *testing.T) {
	logged := captureLog(t)
	c, path := safeCore(t, safeConfig)
	put := func(key, content string) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"content": content})
		if code, out := keyCall(c, key, http.MethodPut, "/config", bytes.NewReader(body)); code != http.StatusOK {
			t.Fatalf("PUT /config: %d %s", code, out)
		}
	}
	typed := `{"listen": "127.0.0.1:0", "client_keys": ["fake-client-key-1"], "management_key": "fake-put-key"}`
	put("fake-management-key", typed)
	hash := hashedInPlace(t, path, typed, "fake-put-key")
	if !keyWorks(c, "fake-put-key") || keyWorks(c, "fake-management-key") {
		t.Error("the key of the new document is not the one in use")
	}
	put("fake-put-key", typed)
	if again := hashedInPlace(t, path, typed, "fake-put-key"); again != hash {
		t.Error("the same key sent again was hashed anew")
	}
	long := strings.Repeat("k", 80)
	tooLong := strings.Replace(typed, "fake-put-key", long, 1)
	put("fake-put-key", tooLong)
	if now, _ := os.ReadFile(path); string(now) != tooLong {
		t.Errorf("a key too long to hash did not stay as written:\n%s", now)
	}
	if !keyWorks(c, long) {
		t.Error("the long key does not work")
	}
	if !strings.Contains(logged.String(), "stays in clear") {
		t.Errorf("no warning that the long key stays in clear:\n%s", logged.String())
	}
}

func TestStartKeepsHashedCPAKey(t *testing.T) {
	b, err := bcrypt.GenerateFromPassword([]byte("fake-cpa-key"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	content := "port: 0\napi-keys: [fake-client-key-1]\nremote-management:\n  secret-key: \"" + string(b) + "\"\n"
	c, path := startAt(t, "config.yaml", content)
	if !keyWorks(c, "fake-cpa-key") {
		t.Error("the key of the CPA hash does not work")
	}
	if now, _ := os.ReadFile(path); string(now) != content {
		t.Errorf("the config changed:\n%s", now)
	}
}

func TestStartKeepsAKeyTooLongToHash(t *testing.T) {
	logged := captureLog(t)
	key := strings.Repeat("k", 73)
	content := `{"listen": "127.0.0.1:0", "client_keys": ["fake-client-key-1"], "management_key": "` + key + `"}`
	c, path := startAt(t, "config.json", content)
	if now, _ := os.ReadFile(path); string(now) != content {
		t.Errorf("the config changed:\n%s", now)
	}
	if !keyWorks(c, key) {
		t.Error("the long key does not work")
	}
	if err := c.Reload("test"); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(logged.String(), "stays in clear"); n != 1 {
		t.Errorf("%d warnings that the key stays in clear, want 1:\n%s", n, logged.String())
	}
	if strings.Contains(logged.String(), key) {
		t.Error("the log shows the key")
	}
}

func TestStartRunsOnAClearKeyItCannotWrite(t *testing.T) {
	logged := captureLog(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	content := `{"listen": "127.0.0.1:0", "client_keys": ["fake-client-key-1"], "management_key": "fake-clear-key"}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{"state", "usage", "logs", "packages", "credentials"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	unlock := testenv.LockFolder(t, dir)
	c, err := Start(Options{ConfigPath: path, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	if now, _ := os.ReadFile(path); string(now) != content {
		t.Errorf("the config changed:\n%s", now)
	}
	if !keyWorks(c, "fake-clear-key") {
		t.Error("the clear key does not work")
	}
	if !strings.Contains(logged.String(), path) || !strings.Contains(logged.String(), "stays in clear") || strings.Contains(logged.String(), "fake-clear-key") {
		t.Errorf("the log does not warn naming the file, or shows the key:\n%s", logged.String())
	}

	sub := c.Events().Subscribe(nil, "")
	defer sub.Close()
	unlock()
	if err := c.Reload("test"); err != nil {
		t.Fatal(err)
	}
	hashedInPlace(t, path, content, "fake-clear-key")
	if !open(sub) {
		t.Error("hashing the same key ended the event streams, as a new key does")
	}
	writeTestFile(t, path, `{"listen": "127.0.0.1:0", "client_keys": ["fake-client-key-1"], "management_key": "fake-other-key"}`)
	if err := c.Reload("test"); err != nil {
		t.Fatal(err)
	}
	if open(sub) {
		t.Error("a new key left the event streams open")
	}
}

func open(sub *events.Subscription) bool {
	for {
		select {
		case _, ok := <-sub.Events():
			if !ok {
				return false
			}
		case <-time.After(50 * time.Millisecond):
			return true
		}
	}
}

func localKeyCall(c *Core, key, from string, forwarded bool) int {
	req := httptest.NewRequest(http.MethodGet, ManagementPrefix+"status", nil)
	req.Header.Set("Authorization", "Bearer "+key)
	req.RemoteAddr = from + ":1234"
	if forwarded {
		req.Header.Set("X-Forwarded-For", "198.51.100.9")
	}
	rec := httptest.NewRecorder()
	c.Management().ServeHTTP(rec, req)
	return rec.Code
}

func TestLocalManagementKey(t *testing.T) {
	c, path := startAt(t, "config.json", `{"listen": "127.0.0.1:0", "client_keys": ["fake-client-key-1"], "management_key": "fake-clear-key", "management_allow_remote": true}`)
	file := filepath.Join(StateDir(path), "local-management-key")
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	key := strings.TrimSpace(string(b))
	if len(key) < 20 {
		t.Fatalf("local key %q", key)
	}
	if private, err := testenv.PrivateFile(file); err != nil || !private {
		t.Errorf("local key file private: %v, %v", private, err)
	}
	if code := localKeyCall(c, key, "127.0.0.1", false); code != http.StatusOK {
		t.Errorf("the local key from this machine: %d", code)
	}
	if code := localKeyCall(c, key, "198.51.100.1", false); code != http.StatusUnauthorized {
		t.Errorf("the local key from another machine: %d, want 401", code)
	}
	if code := localKeyCall(c, key, "127.0.0.1", true); code != http.StatusUnauthorized {
		t.Errorf("the local key in a forwarded request: %d, want 401", code)
	}
	if cfg, _ := os.ReadFile(path); strings.Contains(string(cfg), key) {
		t.Error("the config file holds the local key")
	}
	value, _ := stageKey(t, c, key)
	if code, b := commitKey(c, key, value); code != http.StatusNoContent {
		t.Fatalf("commit with the local key: %d %s", code, b)
	}
	if code := localKeyCall(c, key, "127.0.0.1", false); code != http.StatusOK {
		t.Errorf("after a rotation, the local key: %d", code)
	}
	c.Stop()
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("after a stop, the local key file: %v", err)
	}

	c2, err := Start(Options{ConfigPath: path, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	b, err = os.ReadFile(file)
	if err != nil {
		c2.Stop()
		t.Fatal(err)
	}
	if again := strings.TrimSpace(string(b)); again == key || localKeyCall(c2, again, "127.0.0.1", false) != http.StatusOK || localKeyCall(c2, key, "127.0.0.1", false) != http.StatusUnauthorized {
		t.Error("a second start did not make a new local key, or the old one still works")
	}
	writeTestFile(t, file, "fake-another-runs-key\n")
	c2.Stop()
	if b, err := os.ReadFile(file); err != nil || string(b) != "fake-another-runs-key\n" {
		t.Errorf("a stop removed or changed a local key file another run wrote: %q %v", b, err)
	}
}

func TestLocalManagementKeyIsWrittenOnceItCanBe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, path, `{"listen": "127.0.0.1:0", "client_keys": ["fake-client-key-1"], "management_key": "fake-clear-key"}`)
	file := LocalKeyPath(path)
	if err := os.MkdirAll(file, 0o700); err != nil {
		t.Fatal(err)
	}
	c, err := Start(Options{ConfigPath: path, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	var b []byte
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if b, err = os.ReadFile(file); err == nil {
			break
		}
	}
	if err != nil {
		t.Fatalf("the local key core could not write at its start is still not written: %v", err)
	}
	if code := localKeyCall(c, strings.TrimSpace(string(b)), "127.0.0.1", false); code != http.StatusOK {
		t.Errorf("the local key written later: %d, want 200", code)
	}
	c.Stop()
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("after a stop, the local key file: %v", err)
	}
}

func TestRedactionKeepsLocalKeyOut(t *testing.T) {
	c, path := startAt(t, "config.json", `{"listen": "127.0.0.1:0", "client_keys": ["fake-client-key-1"], "management_key": "fake-clear-key"}`)
	b, err := os.ReadFile(filepath.Join(StateDir(path), "local-management-key"))
	if err != nil {
		t.Fatal(err)
	}
	key := strings.TrimSpace(string(b))
	if got := c.scrub("the key is " + key); strings.Contains(got, key) {
		t.Errorf("scrub left the local key: %q", got)
	}
	if got := protocol.NewRedactor(configSecrets(c.Config(), key, func(string) *protocol.CredentialShape { return nil })...).String("the key is " + key); strings.Contains(got, key) {
		t.Errorf("the request log's redactor left the local key: %q", got)
	}
	_ = server.IsKeyHash
}
