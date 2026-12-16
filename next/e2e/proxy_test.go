package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/codex/codextest"
)

type proxyUpstream struct {
	*httptest.Server
	mu   sync.Mutex
	seen []proxyUpstreamRequest
}

type proxyUpstreamRequest struct {
	method, path, from string
}

func newProxyUpstream(t *testing.T) *proxyUpstream {
	u := &proxyUpstream{}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		u.mu.Lock()
		u.seen = append(u.seen, proxyUpstreamRequest{r.Method, r.URL.Path, r.RemoteAddr})
		u.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"message":"fake upstream","type":"invalid_request_error","code":"fake"}}`)
	}))
	t.Cleanup(u.Close)
	return u
}

func (u *proxyUpstream) under(prefix string) []proxyUpstreamRequest {
	u.mu.Lock()
	defer u.mu.Unlock()
	var out []proxyUpstreamRequest
	for _, r := range u.seen {
		if strings.HasPrefix(r.path, prefix+"/") {
			out = append(out, r)
		}
	}
	return out
}

func port(t *testing.T, rawURL string) string {
	t.Helper()
	_, p, err := net.SplitHostPort(strings.TrimPrefix(rawURL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

var proxyExtensions = []struct {
	id, manifest string
	credential   map[string]any
}{
	{"pluxy/openai-compatible", "pluxy-extension.json", map[string]any{"kind": "api_key", "api_key": upstreamKey}},
	{"pluxy/claude", filepath.Join("claude", "pluxy-extension.json"), map[string]any{"kind": "api_key", "api_key": upstreamKey}},
	{"pluxy/codex", filepath.Join("codex", "pluxy-extension.json"), map[string]any{"kind": "api_key", "api_key": upstreamKey}},
	{"pluxy/gemini", filepath.Join("gemini", "pluxy-extension.json"), map[string]any{"kind": "api_key", "api_key": upstreamKey}},
	{"pluxy/kimi", filepath.Join("kimi", "pluxy-extension.json"), map[string]any{"kind": "api_key", "api_key": upstreamKey}},
	{"pluxy/xai", filepath.Join("xai", "pluxy-extension.json"), map[string]any{"kind": "api_key", "api_key": upstreamKey}},
	{"pluxy/devin", filepath.Join("devin", "pluxy-extension.json"), map[string]any{"kind": "api_key", "api_key": upstreamKey}},
	{"pluxy/meta", filepath.Join("meta", "pluxy-extension.json"), map[string]any{"kind": "api_key", "api_key": upstreamKey}},
	{"pluxy/antigravity", filepath.Join("antigravity", "pluxy-extension.json"),
		map[string]any{"kind": "oauth", "access_token": "ya29.e2e-access", "data": map[string]any{"project_id": "e2e-project"}}},
}

func TestOutboundProxyEveryExtension(t *testing.T) {
	t.Parallel()
	for i, ext := range proxyExtensions {
		t.Run(strings.TrimPrefix(ext.id, "pluxy/"), func(t *testing.T) {
			t.Parallel()
			up := newProxyUpstream(t)
			httpProxy := newHTTPProxy(t, true)
			socksScheme, socksAuth := "socks5", true
			if i%2 == 1 {
				socksScheme, socksAuth = "socks5h", false
			}
			socks := newSOCKS5Proxy(t, socksAuth)
			via := "http://" + net.JoinHostPort(proxiedHost, port(t, up.URL))
			account := func(id, base, proxy string) map[string]any {
				a := map[string]any{"id": id, "models": []string{"m-proxy"}, "settings": map[string]any{"base_url": base},
					"credential": ext.credential}
				if proxy != "" {
					a["proxy_url"] = proxy
				}
				return a
			}
			base := runCore(t, map[string]any{
				"listen":         "127.0.0.1:0",
				"client_keys":    []string{clientKey},
				"management_key": managementKeyHash,
				"proxy_url":      httpProxy.URL("http"),
				"extension": map[string]any{
					"manifest": filepath.Join(binDir, ext.manifest),
					"accounts": []any{
						account("inherits", via+"/inherits", ""),
						account("own", via+"/own", socks.URL(socksScheme)),
						account("direct", up.URL+"/direct", "direct"),
					},
				},
			})
			for _, id := range []string{"inherits", "own", "direct"} {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				req, _ := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/chat/completions",
					strings.NewReader(`{"model":"m-proxy","messages":[{"role":"user","content":"hi"}]}`))
				req.Header.Set("Authorization", "Bearer "+clientKey)
				req.Header.Set("X-Pluxy-Account", id)
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				_, _ = io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				cancel()
			}

			for _, c := range []struct {
				account string
				through *fakeProxy
				target  string
			}{
				{"inherits", httpProxy, "POST " + via + "/inherits/"},
				{"own", socks, "SOCKS " + net.JoinHostPort(proxiedHost, port(t, up.URL))},
				{"direct", nil, ""},
			} {
				reqs := up.under("/" + c.account)
				if !hasPost(reqs) {
					t.Errorf("account %s: no request reached the upstream; it saw %v", c.account, reqs)
					continue
				}
				for _, r := range reqs {
					switch {
					case c.through != nil && !c.through.opened(r.from):
						t.Errorf("account %s: %s %s reached the upstream from %s, a connection its proxy did not open", c.account, r.method, r.path, r.from)
					case c.through == nil && (httpProxy.opened(r.from) || socks.opened(r.from)):
						t.Errorf("account %s: %s %s went through a proxy, though the account is direct", c.account, r.method, r.path)
					}
				}
				if c.through == nil {
					continue
				}
				seen, creds := c.through.seen()
				found := false
				for i, s := range seen {
					if strings.HasPrefix(s, c.target) {
						found = true
						if c.through.auth && creds[i] != proxyUser+":"+proxyPassword {
							t.Errorf("account %s: the proxy got %q with credentials %q", c.account, s, creds[i])
						}
					}
				}
				if !found {
					t.Errorf("account %s: the proxy saw no %q; it saw %v", c.account, c.target, seen)
				}
			}
			if seen, _ := httpProxy.seen(); hasAny(seen, "/direct/") {
				t.Errorf("the direct account's traffic reached the HTTP proxy: %v", seen)
			}
		})
	}
}

func hasPost(reqs []proxyUpstreamRequest) bool {
	for _, r := range reqs {
		if r.method == http.MethodPost {
			return true
		}
	}
	return false
}

func hasAny(list []string, sub string) bool {
	for _, s := range list {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func TestOutboundProxyTunnelsHTTPS(t *testing.T) {
	t.Parallel()
	tlsUp := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	t.Cleanup(tlsUp.Close)
	p := newHTTPProxy(t, true)
	target := net.JoinHostPort(proxiedHost, port(t, strings.Replace(tlsUp.URL, "https://", "http://", 1)))
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"proxy_url":      p.URL("http"),
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": []any{map[string]any{"id": "tls", "settings": map[string]any{"base_url": "https://" + target + "/v1"},
				"credential": map[string]any{"kind": "api_key", "api_key": upstreamKey}}},
		},
	})
	resp := post(t, context.Background(), base, clientKey, `{"model":"m-proxy","messages":[{"role":"user","content":"hi"}]}`)
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	seen, creds := p.seen()
	tunnelled := false
	for i, s := range seen {
		if s == "CONNECT "+target && creds[i] == proxyUser+":"+proxyPassword {
			tunnelled = true
		}
	}
	if !tunnelled {
		t.Fatalf("the proxy saw no CONNECT %s with the proxy's credentials: %v", target, seen)
	}
	sawServerCertificate := "x509: certificate is valid for example.com, *.example.com, not " + proxiedHost
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		sawServerCertificate = "x509: certificate signed by unknown authority"
	}
	if resp.StatusCode != http.StatusServiceUnavailable || errorCode(t, raw) != "unavailable" || !strings.Contains(string(raw), sawServerCertificate) {
		t.Fatalf("through the tunnel: %d %s, want 503 unavailable with %q (the handshake reached the TLS server)", resp.StatusCode, raw, sawServerCertificate)
	}
}

func TestOutboundProxyWebSocket(t *testing.T) {
	t.Parallel()
	for _, scheme := range []string{"http", "socks5h"} {
		t.Run(scheme, func(t *testing.T) {
			u := newWSUpstream(t)
			p := newHTTPProxy(t, true)
			if scheme != "http" {
				p = newSOCKS5Proxy(t, true)
			}
			via := "http://" + net.JoinHostPort(proxiedHost, port(t, u.URL))
			base := runCore(t, map[string]any{
				"listen":         "127.0.0.1:0",
				"client_keys":    []string{clientKey},
				"management_key": managementKeyHash,
				"proxy_url":      p.URL(scheme),
				"extension": map[string]any{
					"manifest": filepath.Join(binDir, "codex", "pluxy-extension.json"),
					"accounts": []any{map[string]any{"id": "ws", "models": []string{"gpt-test"},
						"settings":   map[string]any{"base_url": via + "/v1", "websockets": true},
						"credential": map[string]any{"kind": "api_key", "api_key": "sk-ws"}}},
				},
			})
			c := dialResponses(t, base)
			if m := wsTurn(t, c, wsCreate("hello", "")); m["type"] != "response.completed" {
				t.Fatalf("turn ended with %v", m)
			}
			if n := len(u.connections()); n != 1 {
				t.Fatalf("%d upstream sockets, want 1", n)
			}
			want := "GET " + via + "/v1/responses"
			if scheme != "http" {
				want = "SOCKS " + strings.TrimPrefix(via, "http://")
			}
			if seen, _ := p.seen(); !hasAny(seen, want) {
				t.Fatalf("the proxy saw no %q: %v", want, seen)
			}
		})
	}
}

func TestOutboundProxyLoginAndRefresh(t *testing.T) {
	t.Parallel()
	srv := codextest.New(t)
	p := newSOCKS5Proxy(t, true)
	via := "http://" + net.JoinHostPort(proxiedHost, port(t, srv.URL))
	base := runCore(t, map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
		"proxy_url":       p.URL("socks5"),
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "codex", "pluxy-extension.json"),
			"accounts": []any{},
		},
	})
	var l loginReply
	settings := map[string]any{"base_url": via + "/backend-api/codex", "auth_base_url": via}
	if code := manage(t, base, "POST", "/accounts", map[string]any{"id": "chatgpt", "method": "device", "settings": settings}, &l); code != http.StatusAccepted ||
		l.Login.Prompt == nil || l.Login.Prompt.UserCode == "" {
		t.Fatalf("starting the login: status %d, %+v", code, l.Login)
	}
	srv.ApproveDevice(l.Login.Prompt.UserCode)
	deadline := time.Now().Add(15 * time.Second)
	for l.Login.State == "pending" {
		if time.Now().After(deadline) {
			t.Fatal("the login did not finish")
		}
		time.Sleep(100 * time.Millisecond)
		manage(t, base, "GET", "/logins/"+l.Login.ID, nil, &l)
	}
	if l.Login.State != "done" {
		t.Fatalf("login ended %s: %+v", l.Login.State, l.Login.Error)
	}
	if code := manage(t, base, "POST", "/accounts/chatgpt/refresh", nil, nil); code != http.StatusOK {
		t.Fatalf("refresh: status %d", code)
	}
	if n := srv.RefreshCalls(); n != 1 {
		t.Fatalf("refresh calls at the login server = %d, want 1", n)
	}
	seen, creds := p.seen()
	if len(seen) == 0 {
		t.Fatal("the proxy saw nothing")
	}
	for i, s := range seen {
		if creds[i] != proxyUser+":"+proxyPassword {
			t.Errorf("the proxy got %q with credentials %q", s, creds[i])
		}
	}
}

func TestOutboundProxyPasswordStaysSecret(t *testing.T) {
	t.Parallel()
	up := newProxyUpstream(t)
	httpProxy := newHTTPProxy(t, true)
	socks := newSOCKS5Proxy(t, true)
	dead := "socks5://" + proxyUser + ":" + proxyPassword + "@" + strings.TrimPrefix(closedPort(t), "http://")
	via := "http://" + net.JoinHostPort(proxiedHost, port(t, up.URL))
	key := func(id, path, proxy string) map[string]any {
		return map[string]any{"id": id, "proxy_url": proxy, "settings": map[string]any{"base_url": via + path},
			"credential": map[string]any{"kind": "api_key", "api_key": upstreamKey}}
	}
	base, path, logs := runCoreArgs(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"proxy_url":      httpProxy.URL("http"),
		"logs":           map[string]any{"request_log": true},
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": []any{key("own", "/own", socks.URL("socks5")), key("dead", "/dead", dead), key("inherits", "/inherits", "")},
		},
	})
	ask := func(id string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, base+"/v1/chat/completions",
			strings.NewReader(`{"model":"m-proxy","messages":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("Authorization", "Bearer "+clientKey)
		req.Header.Set("X-Pluxy-Account", id)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp.StatusCode, string(b)
	}
	var bodies []string
	for _, id := range []string{"own", "dead", "inherits"} {
		status, body := ask(id)
		bodies = append(bodies, body)
		if id == "dead" && status < 400 {
			t.Errorf("a request through a dead proxy: status %d", status)
		}
	}
	if len(up.under("/dead")) != 0 || len(up.under("/own")) == 0 || len(up.under("/inherits")) == 0 {
		t.Errorf("upstream requests: dead %d (want 0), own %d, inherits %d",
			len(up.under("/dead")), len(up.under("/own")), len(up.under("/inherits")))
	}

	read := func(path string) string {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, base+"/v0/management"+path, nil)
		req.Header.Set("Authorization", "Bearer "+managementKey)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: status %d: %s", path, resp.StatusCode, b)
		}
		return string(b)
	}
	accounts, settings := read("/accounts"), read("/settings")
	shown := map[string]string{"GET /config": read("/config"), "GET /accounts": accounts, "GET /settings": settings}
	if !strings.Contains(accounts, `"proxy_url":"socks5://redacted@`+socks.addr+`"`) {
		t.Errorf("GET /accounts does not show the account's proxy redacted: %s", accounts)
	}
	if !strings.Contains(settings, `"proxy_url":"http://redacted@`+httpProxy.addr+`"`) {
		t.Errorf("GET /settings does not show the proxy redacted: %s", settings)
	}

	var patched json.RawMessage
	if code := manage(t, base, "PATCH", "/settings", map[string]any{"proxy_url": "http://redacted@" + httpProxy.addr}, &patched); code != http.StatusOK {
		t.Fatalf("PATCH /settings: status %d", code)
	}
	shown["PATCH /settings"] = string(patched)
	if b, err := os.ReadFile(path); err != nil || !strings.Contains(string(b), httpProxy.URL("http")) {
		t.Errorf("the config file lost the proxy's password: %s", b)
	}
	before, _ := httpProxy.seen()
	status, body := ask("inherits")
	bodies = append(bodies, body)
	requests, creds := httpProxy.seen()
	if !strings.Contains(body, "fake upstream") || len(requests) <= len(before) || len(creds) == 0 || creds[len(creds)-1] != proxyUser+":"+proxyPassword {
		t.Errorf("after the same-address PATCH a request got status %d, %q; the proxy saw %d new requests, with credentials %q",
			status, body, len(requests)-len(before), creds)
	}

	other := newHTTPProxy(t, false)
	patched = nil
	if code := manage(t, base, "PATCH", "/settings", map[string]any{"proxy_url": "http://redacted@" + other.addr}, &patched); code != http.StatusUnprocessableEntity ||
		!strings.Contains(string(patched), "inherits") || !strings.Contains(string(patched), "plain http://") {
		t.Fatalf("PATCH /settings to another proxy: status %d %s, want 422 naming the account with a key that would pass through it in clear text", code, patched)
	}
	shown["PATCH /settings to another proxy"] = string(patched)
	settings = read("/settings")
	shown["GET /settings after"] = settings
	if !strings.Contains(settings, `"proxy_url":"http://redacted@`+httpProxy.addr+`"`) {
		t.Errorf("GET /settings after the refused PATCH does not show the first proxy: %s", settings)
	}
	if b, err := os.ReadFile(path); err != nil || !strings.Contains(string(b), httpProxy.URL("http")) || strings.Contains(string(b), other.addr) {
		t.Errorf("the refused PATCH changed the config file: %s (%v)", b, err)
	}
	first, _ := httpProxy.seen()
	status, body = ask("inherits")
	bodies = append(bodies, body)
	if again, creds := httpProxy.seen(); !strings.Contains(body, "fake upstream") || len(again) <= len(first) || creds[len(creds)-1] != proxyUser+":"+proxyPassword {
		t.Errorf("after the refused PATCH a request got status %d, %q; the first proxy saw %d new requests", status, body, len(again)-len(first))
	}
	if requests, _ := other.seen(); len(requests) != 0 {
		t.Errorf("the proxy the refused PATCH named got %d requests: %v", len(requests), requests)
	}

	shown["GET /config after"] = read("/config")
	for i, b := range bodies {
		shown["reply "+itoa(i)] = b
	}
	logs.mu.Lock()
	shown["core's log"] = strings.Join(logs.lines, "\n")
	logs.mu.Unlock()
	files := 0
	_ = filepath.WalkDir(filepath.Join(filepath.Dir(path), "logs"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := os.ReadFile(p)
			shown[filepath.Base(p)] = string(b)
			files++
		}
		return nil
	})
	if files == 0 {
		t.Error("the logs folder holds no request log to check")
	}
	for where, s := range shown {
		for _, secret := range []string{proxyUser, proxyPassword} {
			if strings.Contains(s, secret) {
				t.Errorf("%s holds the proxy's user name or password %q:\n%s", where, secret, s)
			}
		}
	}
	if !strings.Contains(strings.Join(bodies, "\n"), "fake upstream") {
		t.Errorf("no reply came from the upstream: %v", bodies)
	}
}

func TestOutboundProxyRefusesOtherSchemes(t *testing.T) {
	t.Parallel()
	cfg := map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"proxy_url":      "ftp://" + proxyUser + ":" + proxyPassword + "@127.0.0.1:21",
	}
	b, _ := json.Marshal(cfg)
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, filepath.Join(binDir, "pluxy"), "-config", path).CombinedOutput()
	out := string(raw)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || strings.Contains(out, "listening on") {
		t.Fatalf("core did not refuse an ftp proxy (%v):\n%s", err, out)
	}
	if !strings.Contains(out, "proxy_url") || !strings.Contains(out, "(not a valid proxy URL)") || !strings.Contains(out, "must use http://") || strings.Contains(out, proxyPassword) || strings.Contains(out, proxyUser) {
		t.Fatalf("core's refusal does not name the setting, or holds the password:\n%s", out)
	}
}
