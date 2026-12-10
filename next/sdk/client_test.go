package sdk

import (
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk/sdktest"
)

func TestSameOrigin(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"https://api.example.test/a", "https://api.example.test/b?x=1", true},
		{"https://api.example.test/a", "https://API.Example.TEST/b", true},
		{"HTTPS://api.example.test/a", "https://api.example.test/b", true},
		{"https://api.example.test/a", "https://api.example.test:443/b", true},
		{"https://api.example.test:443/a", "https://api.example.test/b", true},
		{"http://api.example.test/a", "http://api.example.test:80/b", true},
		{"https://api.example.test:8443/a", "https://api.example.test:8443/b", true},
		{"https://user:pass@api.example.test/a", "https://api.example.test/b", true},
		{"http://[::1]:8080/a", "http://[::1]:8080/b", true},
		{"https://api.example.test/a", "http://api.example.test/b", false},
		{"https://api.example.test:8443/a", "http://api.example.test:8443/b", false},
		{"http://127.0.0.1:8080/a", "http://127.0.0.2:8080/b", false},
		{"http://api.example.test/a", "http://api.example.test:443/b", false},
		{"https://api.example.test/a", "https://api.example.test:80/b", false},
		{"https://api.example.test/a", "https://api.example.test:8443/b", false},
		{"https://api.example.test/a", "https://other.example.test/b", false},
		{"https://api.example.test/a", "https://example.test/b", false},
		{"https://api.example.test/a", "https://api.example.test.evil.test/b", false},
		{"http://[::1]:8080/a", "http://[::1]:8081/b", false},
	} {
		a, err := url.Parse(c.a)
		if err != nil {
			t.Fatal(err)
		}
		b, err := url.Parse(c.b)
		if err != nil {
			t.Fatal(err)
		}
		if got := sameOrigin(a, b); got != c.same {
			t.Errorf("sameOrigin(%s, %s) = %v, want %v", c.a, c.b, got, c.same)
		}
	}
}

func TestNewClientRedirects(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		elsewhere.Add(1)
	}))
	defer other.Close()
	var hops atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/along":
			http.Redirect(w, r, "/landed", http.StatusTemporaryRedirect)
		case "/landed":
			body, _ := io.ReadAll(r.Body)
			_, _ = io.WriteString(w, "landed with "+string(body))
		case "/away":
			http.Redirect(w, r, other.URL+"/landed", http.StatusTemporaryRedirect)
		case "/loop":
			hops.Add(1)
			http.Redirect(w, r, "/loop", http.StatusFound)
		}
	}))
	defer origin.Close()
	post := func(client *http.Client, path string) (*http.Response, error) {
		return client.Post(origin.URL+path, "text/plain", strings.NewReader("payload"))
	}

	t.Run("a redirect to the same origin is followed with its body", func(t *testing.T) {
		resp, err := post(NewClient(), "/along")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		got, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK || string(got) != "landed with payload" {
			t.Errorf("got %d %q, want 200 \"landed with payload\"", resp.StatusCode, got)
		}
	})
	t.Run("a redirect to another origin is returned as the reply", func(t *testing.T) {
		resp, err := post(NewClient(), "/away")
		if err != nil {
			t.Fatalf("the refused redirect is an error: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusTemporaryRedirect || resp.Header.Get("Location") != other.URL+"/landed" {
			t.Errorf("got %d to %q, want the 307 to %s", resp.StatusCode, resp.Header.Get("Location"), other.URL+"/landed")
		}
		if elsewhere.Load() != 0 {
			t.Errorf("the other origin got %d requests", elsewhere.Load())
		}
		e := StatusError(resp.StatusCode, resp.Header, nil, StatusOptions{})
		if e.Code != llm.CodeUpstream || e.Status != http.StatusBadGateway {
			t.Errorf("StatusError of the refused redirect: code %s status %d, want upstream 502", e.Code, e.Status)
		}
	})
	t.Run("a redirect outside the key's address is returned as the reply", func(t *testing.T) {
		ctx := WithKeyAddress(context.Background(), origin.URL+"/along")
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, origin.URL+"/along", strings.NewReader("payload"))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := NewClient().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusTemporaryRedirect || resp.Header.Get("Location") != "/landed" {
			t.Errorf("got %d to %q, want the 307 to /landed", resp.StatusCode, resp.Header.Get("Location"))
		}
	})
	t.Run("NoRedirects returns a redirect to the same origin too", func(t *testing.T) {
		resp, err := post(NewClient(NoRedirects()), "/along")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusTemporaryRedirect {
			t.Errorf("got %d, want the 307", resp.StatusCode)
		}
	})
	t.Run("a credentialed request keeps its credential from another host, port and scheme", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			client := NewClient(TuneTransport(func(t *http.Transport) { t.TLSClientConfig = &tls.Config{RootCAs: p.RootCAs} }))
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.URL+"/v1", strings.NewReader(p.Secret))
			if err != nil {
				return err
			}
			req.Header.Set("Authorization", "Bearer "+p.Secret)
			req.Header.Set("X-Api-Key", p.Secret)
			req.Header.Set("Cookie", "session="+p.Secret)
			resp, err := client.Do(req)
			if err != nil {
				return err
			}
			return resp.Body.Close()
		})
	})
	t.Run("a loop stops after 5 redirects", func(t *testing.T) {
		_, err := post(NewClient(), "/loop")
		if err == nil || !strings.Contains(err.Error(), "stopped after 5 redirects") {
			t.Fatalf("got %v, want an error that the redirects stopped after 5", err)
		}
		if n := hops.Load(); n != 6 {
			t.Errorf("the origin saw %d requests, want 6 (the first and 5 redirects)", n)
		}
	})
}

func TestNewClientGoesThroughUpstream(t *testing.T) {
	var got atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.Store(r.Header.Get("X-Gateway-Key"))
	}))
	defer srv.Close()
	call := protocol.Call{Op: protocol.OpGenerate, Account: &protocol.Account{ID: "a", Headers: map[string]string{"X-Gateway-Key": "fake-gw"}}}
	ctx, _ := withUpstreamInfo(context.Background(), call)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := NewClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got.Load() != "fake-gw" {
		t.Errorf("the server got X-Gateway-Key %v, want the account's header", got.Load())
	}
}

func TestNewClientTransport(t *testing.T) {
	base := func(c *http.Client) *http.Transport { return c.Transport.(upstreamTransport).base }
	std := NewClient()
	if std.Timeout != 0 {
		t.Errorf("Timeout = %v, want none", std.Timeout)
	}
	b := base(std)
	if !b.ForceAttemptHTTP2 || b.MaxIdleConns != 100 || b.MaxIdleConnsPerHost != 100 || b.IdleConnTimeout != 90*time.Second ||
		b.TLSHandshakeTimeout != 30*time.Second || b.DialContext == nil || b.Proxy != nil || b.DisableCompression {
		t.Errorf("standard transport = %+v", b)
	}
	tuned := NewClient(WithTimeout(30*time.Second), TuneTransport(func(t *http.Transport) { t.DisableCompression = true }))
	if tuned.Timeout != 30*time.Second || !base(tuned).DisableCompression || base(tuned).MaxIdleConns != 100 {
		t.Errorf("tuned client: timeout %v, transport %+v", tuned.Timeout, base(tuned))
	}
	if base(std) == base(tuned) || base(std) == base(NewClient()) {
		t.Error("two clients share a transport")
	}
}
