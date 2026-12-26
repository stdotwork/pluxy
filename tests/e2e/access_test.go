package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func accessConfig(u *upstream) map[string]any {
	return map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id":         "upstream-1",
				"models":     []string{"gpt-test"},
				"settings":   map[string]any{"base_url": u.URL + "/v1"},
				"credential": map[string]any{"kind": "api_key", "api_key": upstreamKey},
			}},
		},
	}
}

func postFrom(t *testing.T, base, forwardedFor string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, base+"/v1/chat/completions",
		strings.NewReader(`{"model":"gpt-test","messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+clientKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-For", forwardedFor)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp.StatusCode
}

func TestTrustedProxies(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":{"message":"bad input","type":"invalid_request_error"}}`)
	}
	cfg := accessConfig(u)
	cfg["trusted_proxies"] = []string{"127.0.0.1"}
	base, path, logs := runCoreArgs(t, cfg, noWatch...)

	if code := postFrom(t, base, "203.0.113.50, 198.51.100.7, 127.0.0.1"); code != http.StatusBadRequest {
		t.Fatalf("request answered %d, want the upstream's 400", code)
	}
	logs.waitFor(t, "POST /v1/chat/completions from 198.51.100.7 [trace")

	delete(cfg, "trusted_proxies")
	writeConfig(t, path, cfg)
	if code, s := reload(t, base); code != http.StatusOK {
		t.Fatalf("reload: %d %+v", code, s)
	}
	postFrom(t, base, "198.51.100.8")
	all := logs.waitFor(t, "POST /v1/chat/completions from 127.0.0.1 [trace")
	if strings.Contains(all, "198.51.100.8") {
		t.Errorf("a header from a peer that is not a trusted proxy was used:\n%s", all)
	}

	cfg["trusted_proxies"] = []string{"not-an-address"}
	writeConfig(t, path, cfg)
	if code, s := reload(t, base); code != http.StatusUnprocessableEntity || !strings.Contains(s.Desired.Error, "trusted_proxies[0]") {
		t.Errorf("reload with a bad trusted proxy: %d, error %q; want 422 naming trusted_proxies[0]", code, s.Desired.Error)
	}
}

func managementFrom(t *testing.T, base, forwardedFor, key string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, base+"/v0/management/status", nil)
	if err != nil {
		t.Fatal(err)
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if forwardedFor != "" {
		req.Header.Set("X-Forwarded-For", forwardedFor)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp
}

func TestManagementLockout(t *testing.T) {
	t.Parallel()
	cfg := accessConfig(newUpstream(t))
	cfg["trusted_proxies"] = []string{"127.0.0.1"}
	cfg["management_allow_remote"] = true
	base, _, logs := runCoreArgs(t, cfg, noWatch...)

	const attacker, owner = "198.51.100.66", "198.51.100.1"
	for i := range 5 {
		if resp := managementFrom(t, base, attacker, fmt.Sprintf("wrong-key-%d", i)); resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("wrong key %d answered %d, want 401", i+1, resp.StatusCode)
		}
	}
	logs.waitFor(t, "management: 5 failed management keys in a row from "+attacker)
	resp := managementFrom(t, base, attacker, managementKey)
	if resp.StatusCode != http.StatusForbidden || resp.Header.Get("Retry-After") == "" {
		t.Errorf("blocked client with the right key answered %d (Retry-After %q), want 403 with Retry-After", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	if resp := managementFrom(t, base, owner, managementKey); resp.StatusCode != http.StatusOK {
		t.Errorf("another client answered %d, want 200", resp.StatusCode)
	}
	if resp := managementFrom(t, base, "", managementKey); resp.StatusCode != http.StatusOK {
		t.Errorf("the proxy's own address answered %d, want 200", resp.StatusCode)
	}
}

func TestManagementRemoteGate(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) { okReply(w) }
	cfg := accessConfig(u)
	base, path, _ := runCoreArgs(t, cfg, noWatch...)

	if resp := managementFrom(t, base, "", managementKey); resp.StatusCode != http.StatusOK {
		t.Fatalf("from this machine: %d, want 200", resp.StatusCode)
	}
	if resp := managementFrom(t, base, "198.51.100.9", managementKey); resp.StatusCode != http.StatusForbidden {
		t.Errorf("forwarded by a proxy core does not trust: %d, want 403", resp.StatusCode)
	}

	cfg["trusted_proxies"] = []string{"127.0.0.1"}
	writeConfig(t, path, cfg)
	if code, s := reload(t, base); code != http.StatusOK {
		t.Fatalf("reload: %d %+v", code, s)
	}
	if resp := managementFrom(t, base, "198.51.100.9", managementKey); resp.StatusCode != http.StatusForbidden {
		t.Errorf("another machine behind a trusted proxy: %d, want 403", resp.StatusCode)
	}
	if resp := managementFrom(t, base, "::1", managementKey); resp.StatusCode != http.StatusOK {
		t.Errorf("this machine behind a trusted proxy: %d, want 200", resp.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodGet, base+"/v0/management/status", nil)
	req.Header.Set("Authorization", "Bearer "+managementKey)
	req.Header.Set("Forwarded", "for=198.51.100.9")
	if resp, err := http.DefaultClient.Do(req); err != nil {
		t.Fatal(err)
	} else {
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("Forwarded through a trusted proxy: %d, want 403", resp.StatusCode)
		}
	}
	if code := postFrom(t, base, "198.51.100.9"); code != http.StatusOK {
		t.Errorf("client API from another machine answered %d, want 200", code)
	}

	for i := range 6 {
		managementFrom(t, base, "198.51.100.10", fmt.Sprintf("wrong-key-%d", i))
	}
	cfg["management_allow_remote"] = true
	writeConfig(t, path, cfg)
	if code, s := reload(t, base); code != http.StatusOK {
		t.Fatalf("reload: %d %+v", code, s)
	}
	if resp := managementFrom(t, base, "198.51.100.10", managementKey); resp.StatusCode != http.StatusOK {
		t.Errorf("with management_allow_remote, another machine: %d, want 200", resp.StatusCode)
	}
	if resp := managementFrom(t, base, "198.51.100.11", "wrong-key"); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("with management_allow_remote, a wrong key: %d, want 401", resp.StatusCode)
	}
}

func TestCLIAtCoreNetworkAddress(t *testing.T) {
	t.Parallel()
	skipListenBeyondLoopbackOnADesktop(t)
	host := networkAddress(t)
	if host == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no IPv4 address on this machine that is not loopback")
		}
		t.Skip("no IPv4 address on this machine that is not loopback")
	}
	cfg := accessConfig(newUpstream(t))
	path := filepath.Join(t.TempDir(), "config.json")
	base, _, _ := startOnFreePort(t, filepath.Join(binDir, "pluxy"), path, func(port int) []byte {
		cfg["listen"] = net.JoinHostPort(host, strconv.Itoa(port))
		b, _ := json.Marshal(cfg)
		return b
	}, noWatch...)
	if !strings.Contains(base, "//"+host+":") {
		t.Fatalf("core listens on %s, want %s", base, host)
	}

	if r := runCLI(t, nil, "status", "--config", path); r.code != 0 || !strings.Contains(r.stdout, "pluxy/openai-compatible") {
		t.Errorf("pluxy status on core's machine, core at %s: %s; want exit 0 and the status", base, r)
	}
	if resp := managementFrom(t, base, "198.51.100.9", managementKey); resp.StatusCode != http.StatusForbidden {
		t.Errorf("a call at %s forwarded by a proxy core does not trust: %d, want 403", base, resp.StatusCode)
	}
}

func skipListenBeyondLoopbackOnADesktop(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" && os.Getenv("CI") == "" {
		t.Skip("listening beyond loopback raises a Windows Firewall prompt on a desktop; this runs in CI")
	}
}

func networkAddress(t *testing.T) string {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok {
			if ip4 := ipn.IP.To4(); ip4 != nil && !ip4.IsLoopback() && !ip4.IsLinkLocalUnicast() {
				return ip4.String()
			}
		}
	}
	return ""
}
