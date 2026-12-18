package server

import (
	"cmp"
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
)

func TestTrustedProxiesConfig(t *testing.T) {
	got, err := parseTrustedProxies([]string{"10.0.0.0/8", " 127.0.0.1 ", "::1", "fd00::/8", "::ffff:192.168.0.0/112"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"10.0.0.0/8", "127.0.0.1/32", "::1/128", "fd00::/8", "192.168.0.0/16"}
	for i, p := range got {
		if p.String() != want[i] {
			t.Errorf("entry %d = %s, want %s", i, p, want[i])
		}
	}
	for _, bad := range []string{"not-an-ip", "10.0.0.0/33", "fe80::1%eth0", ""} {
		if _, err := parseTrustedProxies([]string{bad}); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if _, err := ParseConfig([]byte(`{"listen":"127.0.0.1:0","client_keys":["k"],"management_key":"m","trusted_proxies":["nope"]}`), "config.json"); err == nil || !strings.Contains(err.Error(), "trusted_proxies[0]") {
		t.Errorf("ParseConfig with a bad trusted proxy = %v", err)
	}
}

func TestClientIP(t *testing.T) {
	trusted, err := parseTrustedProxies([]string{"10.0.0.0/8", "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, peer string
		headers    map[string][]string
		want       string
	}{
		{"no proxy", "203.0.113.5:4000", nil, "203.0.113.5"},
		{"untrusted peer's header is ignored", "203.0.113.5:4000", map[string][]string{"X-Forwarded-For": {"198.51.100.1"}}, "203.0.113.5"},
		{"trusted peer without a header", "10.1.2.3:4000", nil, "10.1.2.3"},
		{"trusted peer names the client", "10.1.2.3:4000", map[string][]string{"X-Forwarded-For": {"198.51.100.1"}}, "198.51.100.1"},
		{"a spoofed entry left of the real client is skipped", "10.1.2.3:4000", map[string][]string{"X-Forwarded-For": {"1.1.1.1, 198.51.100.1, 10.9.9.9"}}, "198.51.100.1"},
		{"every line of the header counts", "127.0.0.1:4000", map[string][]string{"X-Forwarded-For": {"1.1.1.1", "198.51.100.1"}}, "198.51.100.1"},
		{"all trusted: the first", "10.1.2.3:4000", map[string][]string{"X-Forwarded-For": {"10.0.0.7, 10.0.0.8"}}, "10.0.0.7"},
		{"an entry that is not an address spoils the header", "10.1.2.3:4000", map[string][]string{"X-Forwarded-For": {"198.51.100.1, unknown"}}, "10.1.2.3"},
		{"X-Real-IP after a spoiled X-Forwarded-For", "10.1.2.3:4000", map[string][]string{"X-Forwarded-For": {"bad"}, "X-Real-IP": {"198.51.100.2"}}, "198.51.100.2"},
		{"X-Real-IP alone", "10.1.2.3:4000", map[string][]string{"X-Real-IP": {"198.51.100.2"}}, "198.51.100.2"},
		{"only the first X-Real-IP line counts", "10.1.2.3:4000", map[string][]string{"X-Real-IP": {"10.0.0.2", "198.51.100.7"}}, "10.0.0.2"},
		{"a list in X-Real-IP is not an address", "10.1.2.3:4000", map[string][]string{"X-Real-IP": {"198.51.100.2, 198.51.100.3"}}, "10.1.2.3"},
		{"IPv4 in IPv6 peer", "[::ffff:10.1.2.3]:4000", map[string][]string{"X-Forwarded-For": {"::ffff:198.51.100.1"}}, "198.51.100.1"},
		{"IPv6 client", "10.1.2.3:4000", map[string][]string{"X-Forwarded-For": {"2001:db8::1"}}, "2001:db8::1"},
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = c.peer
		for k, vs := range c.headers {
			for _, v := range vs {
				r.Header.Add(k, v)
			}
		}
		if got := clientOf(trusted, r).addr; got != netip.MustParseAddr(c.want) {
			t.Errorf("%s: client %s, want %s", c.name, got, c.want)
		}
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "127.0.0.1:1"
	r.Header.Set("X-Forwarded-For", "198.51.100.1")
	if got := clientOf(nil, r).addr; got != netip.MustParseAddr("127.0.0.1") {
		t.Errorf("no trusted proxies: client %s", got)
	}
}

func TestWithClientIPFollowsTheActiveConfig(t *testing.T) {
	cfg := &Config{}
	var seen netip.Addr
	h := WithClientIP(func() *Config { return cfg }, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = ClientIP(r) }))
	req := func() {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = "10.0.0.1:1"
		r.Header.Set("X-Forwarded-For", "198.51.100.1")
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
	req()
	if seen.String() != "10.0.0.1" {
		t.Errorf("before: client %s, want the peer", seen)
	}
	trusted, _ := parseTrustedProxies([]string{"10.0.0.0/8"})
	cfg = &Config{trusted: trusted}
	req()
	if seen.String() != "198.51.100.1" {
		t.Errorf("after: client %s, want the forwarded client", seen)
	}
}

func TestRootProxied(t *testing.T) {
	trusted, err := parseTrustedProxies([]string{"10.0.0.0/8", "127.0.0.2"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, peer string
		root       bool
		xff        []string
		want       string
	}{
		{"tailscaled names the tailnet device", "127.0.0.1:40000", true, []string{"100.64.0.2"}, "100.64.0.2"},
		{"over IPv6 loopback", "[::1]:40000", true, []string{"fd7a:115c:a1e0::a01:203"}, "fd7a:115c:a1e0::a01:203"},
		{"IPv4 in IPv6 loopback", "[::ffff:127.0.0.1]:40000", true, []string{"100.64.0.2"}, "100.64.0.2"},
		{"a proxy that appends: its own entry", "127.0.0.1:40000", true, []string{"203.0.113.9, 100.64.0.2"}, "100.64.0.2"},
		{"several lines: the last entry of the last", "127.0.0.1:40000", true, []string{"203.0.113.9", "100.64.0.2"}, "100.64.0.2"},
		{"a program of another user", "127.0.0.1:40000", false, []string{"100.64.0.2"}, ""},
		{"another machine", "203.0.113.5:40000", true, []string{"100.64.0.2"}, ""},
		{"a trusted proxy from the config", "127.0.0.2:40000", true, []string{"100.64.0.2"}, ""},
		{"no X-Forwarded-For", "127.0.0.1:40000", true, nil, ""},
		{"an entry that is not an address", "127.0.0.1:40000", true, []string{"100.64.0.2, unknown"}, ""},
	} {
		asked := fakeSocketOwner(t, c.root)
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = c.peer
		local := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 8318}
		r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, net.Addr(local)))
		for _, v := range c.xff {
			r.Header.Add("X-Forwarded-For", v)
		}
		if c.xff == nil {
			r.Header.Set("X-Real-IP", "100.64.0.2")
		}
		r = r.WithContext(context.WithValue(r.Context(), clientKey{}, clientOf(trusted, r)))
		shown := ClientIPBehindRootProxy(r)
		if want := cmp.Or(c.want, ClientIP(r).String()); shown.String() != want {
			t.Errorf("%s: ClientIPBehindRootProxy %s, want %s", c.name, shown, want)
		}
		*asked = (*asked)[:0]
		got, ok := rootProxied(r)
		if c.want == "" {
			if ok {
				t.Errorf("%s: client %s, want none", c.name, got)
			}
			continue
		}
		if !ok || got != netip.MustParseAddr(c.want) {
			t.Errorf("%s: client %s (%v), want %s", c.name, got, ok, c.want)
		}
		peer := netip.MustParseAddrPort(c.peer)
		if want := []netip.AddrPort{netip.AddrPortFrom(peer.Addr().Unmap(), peer.Port()), netip.MustParseAddrPort("127.0.0.1:8318")}; !slices.Equal(*asked, want) {
			t.Errorf("%s: asked the owner of %v, want %v", c.name, *asked, want)
		}
	}
}

func TestThroughLocalProxy(t *testing.T) {
	trusted, err := parseTrustedProxies([]string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, peer, local string
		headers           map[string]string
		want              bool
	}{
		{"tailscale serve, with loopback a trusted proxy", "127.0.0.1:40000", "127.0.0.1:8318", map[string]string{"X-Forwarded-For": "100.64.0.2", "X-Forwarded-Host": "home.tail.example"}, true},
		{"tailscale serve to localhost", "[::1]:40000", "[::1]:8318", map[string]string{"X-Forwarded-Host": "home.tail.example"}, true},
		{"IPv4 in IPv6 loopback", "[::ffff:127.0.0.1]:40000", "127.0.0.1:8318", map[string]string{"X-Forwarded-For": "100.64.0.2"}, true},
		{"a proxy at this computer's own address", "192.168.1.5:40000", "192.168.1.5:8318", map[string]string{"Forwarded": "for=192.168.1.9"}, true},
		{"a program on this computer", "127.0.0.1:40000", "127.0.0.1:8318", nil, false},
		{"another machine through its proxy", "192.168.1.9:40000", "192.168.1.5:8318", map[string]string{"X-Forwarded-For": "100.64.0.2"}, false},
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = c.peer
		local := net.TCPAddrFromAddrPort(netip.MustParseAddrPort(c.local))
		r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, net.Addr(local)))
		for k, v := range c.headers {
			r.Header.Set(k, v)
		}
		r = r.WithContext(context.WithValue(r.Context(), clientKey{}, clientOf(trusted, r)))
		if got := ThroughLocalProxy(r); got != c.want {
			t.Errorf("%s: through a local proxy %v, want %v", c.name, got, c.want)
		}
	}
}

func TestReachedURLScheme(t *testing.T) {
	trusted, err := parseTrustedProxies([]string{"10.0.0.0/8"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, peer string
		root       bool
		proto      string
		tls        bool
		want       string
	}{
		{"Tailscale Serve", "127.0.0.1:40000", true, "https", false, "https://box.tail1234.ts.net"},
		{"Tailscale Serve over plain HTTP", "127.0.0.1:40000", true, "", false, "http://box.tail1234.ts.net"},
		{"a local program of another user", "127.0.0.1:40000", false, "https", false, "https://box.tail1234.ts.net"},
		{"a trusted proxy from the config", "10.1.2.3:40000", false, "HTTPS, http", false, "https://box.tail1234.ts.net"},
		{"another machine", "203.0.113.5:40000", true, "https", false, "https://box.tail1234.ts.net"},
		{"TLS to core itself", "203.0.113.5:40000", true, "http", true, "https://box.tail1234.ts.net"},
		{"a scheme core does not know", "127.0.0.1:40000", true, "ftp", false, "http://box.tail1234.ts.net"},
	} {
		fakeSocketOwner(t, c.root)
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Host = "box.tail1234.ts.net"
		r.RemoteAddr = c.peer
		r.Header.Set("X-Forwarded-For", "100.64.0.2")
		if c.proto != "" {
			r.Header.Set("X-Forwarded-Proto", c.proto)
		}
		if c.tls {
			r.TLS = &tls.ConnectionState{}
		}
		r = r.WithContext(context.WithValue(r.Context(), clientKey{}, clientOf(trusted, r)))
		got, err := ReachedURL(r)
		if err != nil || got != c.want {
			t.Errorf("%s: %q, %v; want %q", c.name, got, err, c.want)
		}
	}
}
