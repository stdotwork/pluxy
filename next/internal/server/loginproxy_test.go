package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/cred"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type proxyRecorder struct {
	mu      sync.Mutex
	proxies []string
}

func (p *proxyRecorder) Provider(string) cred.Provider { return p }
func (p *proxyRecorder) Running() []string             { return []string{"test/ext"} }

func (p *proxyRecorder) Info() protocol.Info {
	return protocol.Info{ID: "test/ext", Operations: []string{protocol.OpLogin}, LoginMethods: []protocol.LoginMethod{{Method: "device"}}}
}

func (p *proxyRecorder) Login(_ context.Context, a protocol.Account, _ protocol.Login) cred.LoginCall {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.proxies = append(p.proxies, a.ProxyURL)
	return &grantedLogin{token: "access-" + a.ID}
}

func (p *proxyRecorder) Refresh(context.Context, protocol.Account, string) (*protocol.Credential, *llm.Error) {
	return nil, &llm.Error{Code: llm.CodeUnsupported}
}

func (p *proxyRecorder) last() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.proxies) == 0 {
		return "(no login call)"
	}
	return p.proxies[len(p.proxies)-1]
}

type grantedLogin struct{ token string }

func (l grantedLogin) Next() protocol.Reply {
	return protocol.Reply{Event: llm.Event{Type: protocol.TypeLoginDone},
		Grant: &protocol.Grant{Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: l.token}}}
}
func (grantedLogin) Send(map[string]string) error { return nil }
func (grantedLogin) Close()                       {}

func loginProxyManagement(t *testing.T) (*proxyRecorder, *cred.Store, func(path, id, body string) (int, string)) {
	t.Helper()
	store, err := cred.Open(cred.FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")})
	if err != nil {
		t.Fatal(err)
	}
	p := &proxyRecorder{}
	creds := cred.NewManager(store, p, cred.Options{})
	t.Cleanup(creds.Close)
	cfg := &Config{}
	m := NewManagement(func() *Config { return cfg }, creds, nil)
	call := func(path, id, body string) (int, string) {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		if id == "" {
			m.add(w, r)
		} else {
			r.SetPathValue("id", id)
			m.reauth(w, r)
		}
		return w.Code, w.Body.String()
	}
	return p, store, call
}

func storedProxy(t *testing.T, store *cred.Store, id string) string {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if rec, ok := store.Get(id); ok {
			return rec.Account.ProxyURL
		}
	}
	t.Fatalf("account %s was not added", id)
	return ""
}

func TestLoginProxyIsForTheSignInOnly(t *testing.T) {
	p, store, call := loginProxyManagement(t)
	for _, c := range []struct{ id, body, sent, stored string }{
		{"plain", `"proxy_url":"http://own:3128"`, "http://own:3128", "http://own:3128"},
		{"login", `"login_proxy_url":" socks5://once:1080 "`, "socks5://once:1080", ""},
		{"both", `"proxy_url":"http://own:3128","login_proxy_url":"socks5h://once:1080"`, "socks5h://once:1080", "http://own:3128"},
		{"direct", `"proxy_url":"http://own:3128","login_proxy_url":"direct"`, "direct", "http://own:3128"},
		{"blank", `"proxy_url":"http://own:3128","login_proxy_url":"  "`, "http://own:3128", "http://own:3128"},
	} {
		status, body := call("/accounts", "", `{"id":"`+c.id+`","extension":"test/ext","method":"device",`+c.body+`}`)
		if status != http.StatusAccepted {
			t.Fatalf("%s: status %d: %s", c.id, status, body)
		}
		if got := p.last(); got != c.sent {
			t.Errorf("%s: the login call carried proxy %q, want %q", c.id, got, c.sent)
		}
		if got := storedProxy(t, store, c.id); got != c.stored {
			t.Errorf("%s: stored proxy_url %q, want %q", c.id, got, c.stored)
		}
	}

	for _, c := range []struct{ id, body, sent, stored string }{
		{"both", `{"method":"device","login_proxy_url":"https://again:8443"}`, "https://again:8443", "http://own:3128"},
		{"both", `{"method":"device","login_proxy_url":"none"}`, "none", "http://own:3128"},
		{"both", `{"method":"device"}`, "http://own:3128", "http://own:3128"},
		{"login", `{"method":"device","login_proxy_url":"socks5://again:1080"}`, "socks5://again:1080", ""},
	} {
		before, _ := store.Get(c.id)
		status, body := call("/accounts/"+c.id+"/login", c.id, c.body)
		if status != http.StatusAccepted {
			t.Fatalf("sign in again %s %s: status %d: %s", c.id, c.body, status, body)
		}
		if got := p.last(); got != c.sent {
			t.Errorf("sign in again %s %s: the login call carried proxy %q, want %q", c.id, c.body, got, c.sent)
		}
		deadline := time.Now().Add(5 * time.Second)
		rec, _ := store.Get(c.id)
		for rec.Version == before.Version && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
			rec, _ = store.Get(c.id)
		}
		if rec.Version == before.Version || rec.Account.ProxyURL != c.stored {
			t.Errorf("sign in again %s %s: version %d -> %d, stored proxy_url %q, want %q", c.id, c.body, before.Version, rec.Version, rec.Account.ProxyURL, c.stored)
		}
	}
}

func TestLoginProxyIsChecked(t *testing.T) {
	p, _, call := loginProxyManagement(t)
	const secret = "pr0xy-Secret-9f3k"
	for _, bad := range []string{
		"ftp://user:" + secret + "@host:21",
		"user:" + secret + "@host:1080",
		"http://user:" + secret + "@host:99999",
		"http://user:" + secret + "@host:80/path",
		"http://user:" + secret + "@",
		"127.0.0.1:1080",
	} {
		for _, id := range []string{"", "someone"} {
			status, body := call("/accounts", id, `{"extension":"test/ext","method":"device","login_proxy_url":"`+bad+`"}`)
			if status != http.StatusBadRequest || !strings.Contains(body, "invalid_request") || !strings.Contains(body, "login_proxy_url") {
				t.Errorf("%q (account %q): status %d: %s", bad, id, status, body)
			}
			if strings.Contains(body, secret) {
				t.Errorf("%q (account %q): the error holds the password: %s", bad, id, body)
			}
		}
	}
	if got := p.last(); got != "(no login call)" {
		t.Errorf("a refused request reached the extension with proxy %q", got)
	}
}
