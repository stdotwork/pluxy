package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCLIAccountLoginProxyIsSentAsGiven(t *testing.T) {
	const proxy = "socks5://127.0.0.1:1080"
	for name, c := range map[string]struct {
		flags       []string
		login, kept any
	}{
		"none":          {nil, nil, nil},
		"sign-in only":  {[]string{"--login-proxy", proxy}, proxy, nil},
		"kept":          {[]string{"--login-proxy", proxy, "--keep-proxy"}, proxy, proxy},
		"keep, first":   {[]string{"--keep-proxy", "--login-proxy=direct"}, "direct", "direct"},
		"keep is false": {[]string{"--login-proxy", proxy, "--keep-proxy=false"}, proxy, nil},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeAccountCore(t)
			shortLoginWait(t)
			args := append([]string{"account", "add", "test/ext", "--method", "browser", "--id", "work", "--no-wait"}, c.flags...)
			_, errOut, _ := f.run(args...)
			starts, _ := f.start()
			if len(starts) != 1 || starts[0]["login_proxy_url"] != c.login || starts[0]["proxy_url"] != c.kept {
				t.Fatalf("core was sent %v (%s), want login_proxy_url %v and proxy_url %v", starts, errOut, c.login, c.kept)
			}
		})
	}
}

func TestCLIAccountSignInAgainThroughAProxy(t *testing.T) {
	f := newFakeAccountCore(t)
	shortLoginWait(t)
	_, errOut, _ := f.run("account", "login", "work", "--method", "browser", "--no-wait", "--login-proxy", "http://127.0.0.1:3128")
	f.mu.Lock()
	relogins := f.relogins
	f.mu.Unlock()
	if len(relogins) != 1 || relogins[0]["login_proxy_url"] != "http://127.0.0.1:3128" {
		t.Fatalf("core was sent %v (%s), want login_proxy_url", relogins, errOut)
	}
	if _, errOut, code := f.run("account", "login", "work", "--method", "browser", "--keep-proxy"); code != 2 || !strings.Contains(errOut, "keep-proxy") {
		t.Errorf("account login --keep-proxy: code=%d err=%q, want a usage error", code, errOut)
	}
}

func TestCLIAccountKeepProxyNeedsALoginProxy(t *testing.T) {
	for _, flags := range [][]string{{"--keep-proxy"}, {"--keep-proxy", "--login-proxy", ""}, {"--keep-proxy", "--login-proxy", "  "}} {
		f := newFakeAccountCore(t)
		args := append([]string{"account", "add", "test/ext", "--method", "browser"}, flags...)
		_, errOut, code := f.run(args...)
		if code != 2 || !strings.Contains(errOut, "--login-proxy") {
			t.Errorf("%q: code=%d err=%q, want 2 and the flag it needs", flags, code, errOut)
		}
		if starts, _ := f.start(); len(starts) != 0 {
			t.Errorf("%q started a sign-in: %v", flags, starts)
		}
	}
}

func TestCLIAccountAddRefusedProxyExitsWithCoresMessage(t *testing.T) {
	const message = `login_proxy_url "(not a valid proxy URL)" must use http://, https://, socks5:// or socks5h://`
	quoted, err := json.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	f := newFakeAccountCore(t)
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/accounts") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"code":"invalid_request","message":`+string(quoted)+`}}`)
			return
		}
		f.serve(w, r)
	}))
	t.Cleanup(f.srv.Close)
	_, errOut, code := f.run("account", "add", "test/ext", "--method", "browser", "--login-proxy", "ftp://user:Secret-pass-9@host")
	if code != 2 || !strings.Contains(errOut, message) || strings.Contains(errOut, "Secret-pass-9") {
		t.Fatalf("code=%d err=%q, want 2 and core's message without the password", code, errOut)
	}
}
