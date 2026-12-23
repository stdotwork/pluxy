package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/stdotwork/pluxy/internal/core"
)

func hashedConfig(t *testing.T, listen, key string) string {
	t.Helper()
	b, err := bcrypt.GenerateFromPassword([]byte(key), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := fmt.Sprintf(`{"listen": %q, "client_keys": ["fake-client-key-1"], "management_key": %q}`, listen, b)
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeLocalKey(t *testing.T, config, key string) {
	t.Helper()
	path := core.LocalKeyPath(config)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestFindCoreUsesTheLocalKey(t *testing.T) {
	path := hashedConfig(t, "127.0.0.1:8499", "fake-management-key")
	writeLocalKey(t, path, "fake-local-key")
	got, err := findCore(where{configFlag: path, getenv: noEnv})
	if err != nil || got.key != "fake-local-key" || got.keyFrom != fromLocal || got.url != "http://127.0.0.1:8499" {
		t.Errorf("a hashed config with core's local key: %+v %v", got, err)
	}
	if got, err := findCore(where{configFlag: path, urlFlag: "http://198.51.100.1:8317", getenv: noEnv}); err != nil || got.key != "" {
		t.Errorf("--url to another computer was given core's local key: %+v %v", got, err)
	}
	if got, err := findCore(where{configFlag: path, keyFlag: "fake-given", getenv: noEnv}); err != nil || got.key != "fake-given" || got.keyFrom != "--key" {
		t.Errorf("--key: %+v %v", got, err)
	}

	clear := filepath.Join(t.TempDir(), "config.json")
	writeConfig(t, clear, 8498, "fake-clear-key")
	writeLocalKey(t, clear, "fake-local-key")
	if got, err := findCore(where{configFlag: clear, getenv: noEnv}); err != nil || got.key != "fake-clear-key" || got.keyFrom != fromConfig {
		t.Errorf("a config whose key is still clear: %+v %v", got, err)
	}
}

func TestNoLocalKeySaysWhy(t *testing.T) {
	path := hashedConfig(t, "127.0.0.1:8499", "fake-management-key")
	for _, args := range [][]string{{"status", "--config", path}, {"key", "management", "--config", path}} {
		var out, errOut bytes.Buffer
		code := runCLI(args, &out, &errOut, noEnv)
		if code != exitNotFound || out.Len() != 0 {
			t.Errorf("%v: %d %q %q", args, code, out.String(), errOut.String())
		}
		mustContain(t, strings.Join(args, " "), errOut.String(), "only a hash", core.LocalKeyPath(path), "not running", "--key", "PLUXY_MANAGEMENT_KEY")
	}
}

func TestLocalKeyIsReadAgainAfterARestart(t *testing.T) {
	var calls atomic.Int32
	var restarting atomic.Bool
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer fake-local-key-2" {
			if restarting.Load() {
				os.WriteFile(core.LocalKeyPath(path), []byte("fake-local-key-2\n"), 0o600)
			}
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error": {"code": "unauthorized", "message": "invalid management key"}}`))
			return
		}
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	path = hashedConfig(t, srv.Listener.Addr().String(), "fake-management-key")
	run := func() (int, string) {
		var out, errOut bytes.Buffer
		code := runCLI([]string{"status", "--json", "--config", path}, &out, &errOut, noEnv)
		return code, errOut.String()
	}
	writeLocalKey(t, path, "fake-local-key-1")
	if code, errOut := run(); code != exitRefused || calls.Load() != 1 {
		t.Errorf("an old local key, and none newer: %d %q after %d calls, want %d after 1", code, errOut, calls.Load(), exitRefused)
	}
	calls.Store(0)
	restarting.Store(true)
	if code, errOut := run(); code != exitOK || calls.Load() != 2 {
		t.Errorf("core restarted with a new local key: %d %q after %d calls, want 0 after 2", code, errOut, calls.Load())
	}
}

func TestKeyManagementWithTheLocalKey(t *testing.T) {
	path := hashedConfig(t, "127.0.0.1:8499", "fake-management-key")
	writeLocalKey(t, path, "fake-local-key")
	b, _ := os.ReadFile(path)
	var cfg struct {
		Key string `json:"management_key"`
	}
	json.Unmarshal(b, &cfg)
	run := func(args ...string) (string, string, int) {
		var out, errOut bytes.Buffer
		code := runCLI(append(args, "--config", path), &out, &errOut, noEnv)
		return out.String(), errOut.String(), code
	}
	secret := func(name, s string) {
		t.Helper()
		if strings.Contains(s, "fake-local-key") || strings.Contains(s, cfg.Key) || strings.Contains(s, "fake-management-key") {
			t.Errorf("%s shows a key or the hash: %q", name, s)
		}
	}
	out, errOut, code := run("key", "management")
	if code != exitOK {
		t.Errorf("key management: %d %q %q", code, out, errOut)
	}
	secret("key management", out+errOut)
	mustContain(t, "key management", out, "core's local key", core.LocalKeyPath(path))
	mustContain(t, "key management", errOut, "only a hash", "cannot be shown", "pluxy key rotate-management --show-key")

	out, errOut, code = run("key", "management", "--show-key")
	if code == exitOK || out != "" {
		t.Errorf("key management --show-key with the local key: %d %q %q", code, out, errOut)
	}
	secret("key management --show-key", out+errOut)
	mustContain(t, "key management --show-key", errOut, "only a hash", "pluxy key rotate-management --show-key")

	out, errOut, code = run("key", "management", "--json")
	var where map[string]string
	if code != exitOK || json.Unmarshal([]byte(out), &where) != nil || where["from"] != "local" || where["config"] != path {
		t.Errorf("key management --json: %d %q %q", code, out, errOut)
	}
	secret("key management --json", out+errOut)
	if _, ok := where["key"]; ok {
		t.Error("--json holds a key")
	}
}

func TestNoLocalKeyForACoreOnAnotherComputer(t *testing.T) {
	for _, listen := range []string{"attacker.example:8317", "198.51.100.1:8317", "[2001:db8::1]:8317"} {
		path := hashedConfig(t, listen, "fake-management-key")
		writeLocalKey(t, path, "fake-local-key")
		for _, local := range []bool{false, true} {
			got, err := findCore(where{configFlag: path, getenv: noEnv, local: local})
			if err != nil || got.key != "" || got.keyFrom == fromLocal {
				t.Errorf("listen %s (local %v): core's local key was taken for it: %+v %v", listen, local, got, err)
				continue
			}
			miss := got.missingKey()
			if miss == nil {
				t.Errorf("listen %s (local %v): no key and nothing said", listen, local)
				continue
			}
			mustContain(t, listen, miss.Error(), "only to a core on this computer", "--key", "PLUXY_MANAGEMENT_KEY")
			if strings.Contains(miss.Error(), "fake-local-key") {
				t.Errorf("listen %s: the message holds the local key: %q", listen, miss)
			}
		}
		var out, errOut bytes.Buffer
		if code := runCLI([]string{"status", "--config", path}, &out, &errOut, noEnv); code != exitNotFound || out.Len() != 0 {
			t.Errorf("status with listen %s: %d %q %q", listen, code, out.String(), errOut.String())
		}
	}
	for listen, url := range map[string]string{"localhost:8499": "http://localhost:8499", "0.0.0.0:8499": "http://127.0.0.1:8499", "[::1]:8499": "http://[::1]:8499", "[::]:8499": "http://127.0.0.1:8499"} {
		path := hashedConfig(t, listen, "fake-management-key")
		writeLocalKey(t, path, "fake-local-key")
		if got, err := findCore(where{configFlag: path, getenv: noEnv}); err != nil || got.key != "fake-local-key" || got.url != url {
			t.Errorf("listen %s: %+v %v, want core's local key for %s", listen, got, err, url)
		}
	}
}

func TestLocalKeyForThisComputersOwnAddress(t *testing.T) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	var own string
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() {
			own = n.IP.String()
			break
		}
	}
	if own == "" {
		t.Skip("this computer has no IPv4 address that is not loopback")
	}
	path := hashedConfig(t, own+":8499", "fake-management-key")
	writeLocalKey(t, path, "fake-local-key")
	if got, err := findCore(where{configFlag: path, getenv: noEnv}); err != nil || got.key != "fake-local-key" {
		t.Errorf("listen on this computer's own address %s: %+v %v", own, got, err)
	}
}

func TestOversizedLocalKeyIsRefused(t *testing.T) {
	path := hashedConfig(t, "127.0.0.1:8499", "fake-management-key")
	writeLocalKey(t, path, strings.Repeat("k", 300))
	got, err := findCore(where{configFlag: path, getenv: noEnv})
	if err != nil || got.key != "" {
		t.Fatalf("a 300-byte local key was used: %+v %v", got, err)
	}
	mustContain(t, "an oversized local key", got.missingKey().Error(), core.LocalKeyPath(path), "larger than 256 bytes", "--key")
}

func TestAConfigKeyNeverGoesThroughAProxy(t *testing.T) {
	var atCore, atProxy atomic.Int32
	coreSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atCore.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(coreSrv.Close)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atProxy.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(proxy.Close)
	proxyURL, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	listen := strings.TrimPrefix(coreSrv.URL, "http://")
	hashed := hashedConfig(t, listen, "fake-management-key")
	writeLocalKey(t, hashed, "fake-local-key")
	for name, c := range map[string]struct{ config, stored, from string }{
		"core's local key":     {hashed, readStoredKey(t, hashed), fromLocal},
		"a key still in clear": {clearConfig(t, listen, "fake-clear-management-key"), "fake-clear-management-key", fromConfig},
	} {
		atCore.Store(0)
		atProxy.Store(0)
		tgt := target{http: &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}}
		tgt.useConfigKey(c.config, c.stored, coreSrv.URL)
		if tgt.keyFrom != c.from {
			t.Errorf("%s was not taken: %+v", name, tgt)
			continue
		}
		req, err := http.NewRequest(http.MethodGet, coreSrv.URL+"/v0/management/status", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+tgt.key)
		resp, err := tgt.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if atProxy.Load() != 0 || atCore.Load() != 1 {
			t.Errorf("the request with %s reached the proxy %d times and core %d times, want 0 and 1", name, atProxy.Load(), atCore.Load())
		}
	}
}

func readStoredKey(t *testing.T, config string) string {
	t.Helper()
	b, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Key string `json:"management_key"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg.Key
}

func clearConfig(t *testing.T, listen, key string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := fmt.Sprintf(`{"listen": %q, "client_keys": ["fake-client-key-1"], "management_key": %q}`, listen, key)
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAClearConfigKeyGoesOnlyToACoreOnThisComputer(t *testing.T) {
	const key = "fake-clear-management-key"
	local := clearConfig(t, "127.0.0.1:8499", key)
	remote := "http://198.51.100.1:8317"
	for _, c := range []struct {
		name, named string
		w           where
	}{
		{"--url", "", where{configFlag: local, urlFlag: remote, getenv: noEnv}},
		{"PLUXY_URL", "", where{configFlag: local, getenv: func(k string) string { return map[string]string{"PLUXY_URL": remote}[k] }}},
		{"listen", "", where{configFlag: clearConfig(t, "198.51.100.1:8317", key), getenv: noEnv}},
		{"listen, local", "", where{configFlag: clearConfig(t, "[2001:db8::1]:8317", key), getenv: noEnv, local: true}},
		{"a name in listen", "this-computers-name", where{configFlag: clearConfig(t, "this-computers-name:8499", key), getenv: noEnv}},
		{"a name in --url, local", "this-computers-name.lan", where{configFlag: local, urlFlag: "http://this-computers-name.lan:8499", getenv: noEnv, local: true}},
		{"a name in --url with a password", "this-computers-name", where{configFlag: local, urlFlag: "http://someone:fake-url-password@this-computers-name:8499", getenv: noEnv}},
	} {
		got, err := findCore(c.w)
		if err != nil || got.key != "" || got.keyFrom == fromConfig {
			t.Errorf("%s: the config's key was taken for a core pluxy cannot tell is on this computer: %+v %v", c.name, got, err)
			continue
		}
		miss := got.missingKey()
		if miss == nil {
			t.Errorf("%s: no key and nothing said", c.name)
			continue
		}
		mustContain(t, c.name, miss.Error(), "only to a core on this computer", "--key", "PLUXY_MANAGEMENT_KEY", "pluxy key rotate-management --show-key")
		if strings.Contains(miss.Error(), key) {
			t.Errorf("%s: the message holds the key: %q", c.name, miss)
		}
		switch {
		case c.named != "":
			mustContain(t, c.name, miss.Error(), c.named+" is a name, which pluxy does not look up", "pass --url with its IP address, such as http://127.0.0.1:8499.")
		case strings.Contains(miss.Error(), "is a name"):
			t.Errorf("%s: an IP address is called a name: %q", c.name, miss)
		}
	}
	for name, w := range map[string]where{
		"no --url":               {configFlag: local, getenv: noEnv},
		"--url on this computer": {configFlag: local, urlFlag: "http://localhost:8499", getenv: noEnv},
	} {
		if got, err := findCore(w); err != nil || got.key != key || got.keyFrom != fromConfig {
			t.Errorf("%s: %+v %v, want the config's key", name, got, err)
		}
	}
	if got, err := findCore(where{configFlag: local, urlFlag: remote, keyFlag: "fake-given", getenv: noEnv}); err != nil || got.key != "fake-given" {
		t.Errorf("--url to another computer with --key: %+v %v", got, err)
	}

	var out, errOut bytes.Buffer
	if code := runCLI([]string{"status", "--config", local, "--url", remote}, &out, &errOut, noEnv); code != exitNotFound || out.Len() != 0 || strings.Contains(errOut.String(), key) {
		t.Errorf("status --url to another computer: %d %q %q", code, out.String(), errOut.String())
	}
	mustContain(t, "status --url to another computer", errOut.String(), remote, "--key", "pluxy key rotate-management --show-key")
}

type schemeAnswer func(*http.Request) (*http.Response, error)

func (f schemeAnswer) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func schemeRecorder(status int, err error) (*http.Client, *int) {
	asked := new(int)
	return &http.Client{Transport: schemeAnswer(func(r *http.Request) (*http.Response, error) {
		*asked++
		if r.Header.Get("Authorization") != "" {
			return nil, errors.New("the question which scheme core answers carried a key")
		}
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: status, Body: http.NoBody, Request: r}, nil
	})}, asked
}

func TestServedURLFollowsTheSchemeCoreStillAnswers(t *testing.T) {
	running := hashedConfig(t, "127.0.0.1:8499", "fake-management-key")
	writeLocalKey(t, running, "fake-local-key")
	stopped := hashedConfig(t, "127.0.0.1:8499", "fake-management-key")
	for _, tc := range []struct {
		name, config, url string
		status            int
		err               error
		want              string
		asked             int
	}{
		{"https is saved, core still answers http", running, "https://127.0.0.1:8499", 0, http.ErrSchemeMismatch, "http://127.0.0.1:8499", 1},
		{"http is saved, core still answers https", running, "http://127.0.0.1:8499", http.StatusBadRequest, nil, "https://127.0.0.1:8499", 1},
		{"nothing waits, https", running, "https://127.0.0.1:8499", http.StatusOK, nil, "https://127.0.0.1:8499", 1},
		{"nothing waits, http", running, "http://127.0.0.1:8499", http.StatusOK, nil, "http://127.0.0.1:8499", 1},
		{"nothing listens", running, "https://127.0.0.1:8499", 0, errors.New("connection refused"), "https://127.0.0.1:8499", 1},
		{"core has stopped and another program answers http there", stopped, "https://127.0.0.1:8499", 0, http.ErrSchemeMismatch, "https://127.0.0.1:8499", 1},
		{"another computer", running, "https://198.51.100.1:8499", 0, http.ErrSchemeMismatch, "https://198.51.100.1:8499", 0},
	} {
		client, asked := schemeRecorder(tc.status, tc.err)
		if got := (target{url: tc.url, http: client, config: tc.config}).servedURL(); got != tc.want || *asked != tc.asked {
			t.Errorf("%s: %s after %d questions, want %s after %d", tc.name, got, *asked, tc.want, tc.asked)
		}
	}
}
