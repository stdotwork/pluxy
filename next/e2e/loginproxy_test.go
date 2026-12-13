package e2e

import (
	"encoding/base64"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/codex/codextest"
)

func TestSignInThroughALoginProxy(t *testing.T) {
	t.Setenv("PLUXY_TEST_LOGIN_HOSTS", "1")
	srv := codextest.New(t)
	global := newHTTPProxy(t, false)
	base, _, logs := runCoreArgs(t, map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
		"proxy_url":       global.URL("http"),
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "codex", "pluxy-extension.json"),
			"accounts": []any{},
		},
	})
	behindProxy := "http://" + net.JoinHostPort(proxiedHost, port(t, srv.URL))
	settings := func(via string) map[string]any {
		return map[string]any{"base_url": via + "/backend-api/codex", "auth_base_url": via}
	}
	finish := func(path string, body map[string]any) loginReply {
		t.Helper()
		var l loginReply
		if code := manage(t, base, "POST", path, body, &l); code != http.StatusAccepted {
			t.Fatalf("POST %s: status %d, %+v", path, code, l.Login)
		}
		approved := false
		for deadline := time.Now().Add(15 * time.Second); l.Login.State == "pending"; time.Sleep(50 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("POST %s: the login did not finish: %+v", path, l.Login)
			}
			if !approved && l.Login.Prompt != nil && l.Login.Prompt.UserCode != "" {
				srv.ApproveDevice(l.Login.Prompt.UserCode)
				approved = true
			}
			manage(t, base, "GET", "/logins/"+l.Login.ID, nil, &l)
		}
		return l
	}
	done := func(path string, body map[string]any) {
		t.Helper()
		if l := finish(path, body); l.Login.State != "done" {
			t.Fatalf("POST %s: the login ended %s: %+v", path, l.Login.State, l.Login.Error)
		}
	}
	tokenExchanges := func(p *fakeProxy, via string) int {
		seen, creds := p.seen()
		n := 0
		for i, s := range seen {
			if s == "POST "+via+"/oauth/token" {
				n++
				if p.auth && creds[i] != proxyUser+":"+proxyPassword {
					t.Errorf("the proxy got the token exchange with credentials %q", creds[i])
				}
			}
		}
		return n
	}
	storedProxy := func(id string) string {
		t.Helper()
		var list struct {
			Accounts []struct {
				ID       string `json:"id"`
				ProxyURL string `json:"proxy_url"`
			} `json:"accounts"`
		}
		manage(t, base, "GET", "/accounts", nil, &list)
		for _, a := range list.Accounts {
			if a.ID == id {
				return a.ProxyURL
			}
		}
		t.Fatalf("account %s is not listed: %+v", id, list.Accounts)
		return ""
	}

	once := newHTTPProxy(t, true)
	done("/accounts", map[string]any{"id": "once", "method": "device", "settings": settings(behindProxy), "login_proxy_url": once.URL("http")})
	if tokenExchanges(once, behindProxy) != 1 || tokenExchanges(global, behindProxy) != 0 {
		seen, _ := once.seen()
		t.Errorf("the token exchange did not go through the login proxy alone; it saw %v, the global proxy %d exchanges", seen, tokenExchanges(global, behindProxy))
	}
	if got := storedProxy("once"); got != "" {
		t.Errorf("a proxy given for the sign-in was stored: %q", got)
	}

	again := newSOCKS5Proxy(t, true)
	done("/accounts/once/login", map[string]any{"method": "device", "login_proxy_url": again.URL("socks5h")})
	if seen, creds := again.seen(); len(seen) == 0 || seen[0] != "SOCKS "+strings.TrimPrefix(behindProxy, "http://") || creds[0] != proxyUser+":"+proxyPassword {
		t.Errorf("signing in again did not go through the login proxy: it saw %v", seen)
	}
	if n := tokenExchanges(global, behindProxy); n != 0 || storedProxy("once") != "" {
		t.Errorf("after signing in again: %d exchanges at the global proxy, stored proxy_url %q", n, storedProxy("once"))
	}
	removeAccount := func(id string) {
		t.Helper()
		if code := manage(t, base, "DELETE", "/accounts/"+id, nil, nil); code != http.StatusNoContent {
			t.Fatalf("removing account %s: status %d", id, code)
		}
	}
	removeAccount("once")

	kept := newHTTPProxy(t, true)
	done("/accounts", map[string]any{"id": "kept", "method": "device", "settings": settings(behindProxy),
		"login_proxy_url": kept.URL("http"), "proxy_url": kept.URL("http")})
	if tokenExchanges(kept, behindProxy) != 1 {
		t.Error("the kept proxy did not see its account's token exchange")
	}
	if got, want := storedProxy("kept"), "http://redacted@"+kept.addr; got != want {
		t.Errorf("the kept account's proxy_url is %q, want %q", got, want)
	}
	removeAccount("kept")

	done("/accounts", map[string]any{"id": "inherits", "method": "device", "settings": settings(srv.URL)})
	before := tokenExchanges(global, srv.URL)
	if before != 1 {
		t.Fatalf("a sign-in with no login proxy made %d token exchanges at the global proxy, want 1", before)
	}
	removeAccount("inherits")
	done("/accounts", map[string]any{"id": "direct", "method": "device", "settings": settings(srv.URL), "login_proxy_url": "direct"})
	if n := tokenExchanges(global, srv.URL); n != before {
		t.Errorf("a sign-in told to use no proxy went through the global one (%d exchanges, %d before)", n, before)
	}

	var echoed atomic.Value
	echoing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent, _ := strings.CutPrefix(r.Header.Get("Proxy-Authorization"), "Basic ")
		decoded, _ := base64.StdEncoding.DecodeString(sent)
		echoed.Store(string(decoded))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"` + string(decoded) + `"}`))
	}))
	t.Cleanup(echoing.Close)
	refusing := "http://" + proxyUser + ":" + proxyPassword + "@" + strings.TrimPrefix(echoing.URL, "http://")
	l := finish("/accounts", map[string]any{"id": "refused", "method": "device", "settings": settings(behindProxy), "login_proxy_url": refusing})
	if l.Login.State != "failed" || l.Login.Error == nil || !strings.Contains(l.Login.Error.Message, "the login server answered 400") {
		t.Fatalf("a sign-in through a refusing proxy: %s, %+v", l.Login.State, l.Login.Error)
	}
	if got := echoed.Load(); got != proxyUser+":"+proxyPassword {
		t.Fatalf("the refusing proxy was sent %q to echo, want the login proxy's credentials", got)
	}
	logs.mu.Lock()
	logged := strings.Join(logs.lines, "\n")
	logs.mu.Unlock()
	encoded := base64.StdEncoding.EncodeToString([]byte(proxyUser + ":" + proxyPassword))
	for where, s := range map[string]string{"the login's error": l.Login.Error.Message, "core's log": logged} {
		for _, secret := range []string{proxyUser, proxyPassword, encoded} {
			if strings.Contains(s, secret) {
				t.Errorf("%s holds the login proxy's %q:\n%s", where, secret, s)
			}
		}
	}
}
