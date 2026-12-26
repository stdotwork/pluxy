package server

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
)

func fakeTailscaleHandOver(t *testing.T, handedOver bool) *[]netip.AddrPort {
	var asked []netip.AddrPort
	prev := tailscaleHandedOver
	tailscaleHandedOver = func(peer, local netip.AddrPort) handOver {
		asked = append(asked, peer, local)
		return handOver{passedOn: handedOver}
	}
	t.Cleanup(func() { tailscaleHandedOver = prev })
	return &asked
}

func TestACallTailscaleHandsOverIsPassedOn(t *testing.T) {
	cfg := &Config{ManagementKey: "right-key"}
	m := NewManagement(func() *Config { return cfg }, nil, nil)
	var here, behindProxy bool
	var shown netip.Addr
	m.Handle("GET /ping", func(w http.ResponseWriter, r *http.Request) {
		here, behindProxy, shown = FromThisMachine(r), throughUnknownLocalProxy(r), ClientIP(r)
		w.WriteHeader(http.StatusNoContent)
	})
	h := WithClientIP(func() *Config { return cfg }, m)
	local := netip.MustParseAddrPort("127.0.0.1:8318")
	call := func(ctx context.Context, peer string, headers map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(ctx, http.MethodGet, ManagementPrefix+"/ping", nil)
		r.RemoteAddr = peer
		r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, net.Addr(net.TCPAddrFromAddrPort(local))))
		r.Header.Set("Authorization", "Bearer right-key")
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	asked := fakeTailscaleHandOver(t, true)
	for _, peer := range []string{"127.0.0.1:40000", "[::ffff:127.0.0.1]:40000"} {
		*asked = (*asked)[:0]
		if w := call(context.Background(), peer, nil); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "remote_disabled") {
			t.Errorf("a call from %s that Tailscale handed over: %d %s, want 403 remote_disabled", peer, w.Code, w.Body)
		}
		if want := []netip.AddrPort{netip.MustParseAddrPort("127.0.0.1:40000"), local}; !slices.Equal(*asked, want) {
			t.Errorf("a call from %s: asked about %v, want %v", peer, *asked, want)
		}
	}

	cfg = &Config{ManagementKey: "right-key", ManagementAllowRemote: true}
	if w := call(context.Background(), "127.0.0.1:40000", nil); w.Code != http.StatusNoContent || here || !behindProxy || shown != netip.MustParseAddr("127.0.0.1") {
		t.Errorf("with remote management on: %d, from this machine %v, behind a local proxy %v, shown at %s; want 204, false, true, 127.0.0.1", w.Code, here, behindProxy, shown)
	}

	cfg = &Config{ManagementKey: "right-key"}
	*asked = (*asked)[:0]
	call(context.Background(), "192.0.2.10:40000", nil)
	call(context.Background(), "127.0.0.1:40000", map[string]string{"X-Forwarded-For": "100.64.0.2"})
	if len(*asked) != 0 {
		t.Errorf("asked about a call from another machine or one with a forwarding header: %v", *asked)
	}

	conn := ConnContext(context.Background(), nil)
	*asked = (*asked)[:0]
	for range 3 {
		call(conn, "127.0.0.1:40000", nil)
	}
	if len(*asked) != 2 {
		t.Errorf("three calls on one connection asked %d times, want once", len(*asked)/2)
	}

	fakeTailscaleHandOver(t, false)
	if w := call(context.Background(), "127.0.0.1:40000", nil); w.Code != http.StatusNoContent || !here || behindProxy {
		t.Errorf("a call Tailscale did not hand over: %d, from this machine %v, behind a local proxy %v; want 204, true, false", w.Code, here, behindProxy)
	}
}

func TestManagementKeysTailscaleHandsOverGoOnOneCountOfFiftyThatARightKeyKeeps(t *testing.T) {
	fakeSocketOwner(t, false)
	fakeTailscaleHandOver(t, true)
	m := lockoutManagement()
	for i := range lockoutProxyFailures - 1 {
		var w *httptest.ResponseRecorder
		if i%2 == 0 {
			w = lockoutCall(m, "127.0.0.1", anotherWrongKey())
		} else {
			w = proxiedCall(m, fmt.Sprintf("198.51.100.%d", i), anotherWrongKey())
		}
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("wrong management key %d Tailscale handed over answered %d %s, want 401", i+1, w.Code, w.Body)
		}
	}
	if w := lockoutCall(m, "127.0.0.1", "right-key"); w.Code != http.StatusNoContent {
		t.Fatalf("the right key after %d wrong ones Tailscale handed over: %d %s, want 204", lockoutProxyFailures-1, w.Code, w.Body)
	}
	lockoutCall(m, "127.0.0.1", anotherWrongKey())
	if w := lockoutCall(m, "127.0.0.1", "right-key"); w.Code != http.StatusForbidden || w.Header().Get("Retry-After") != "1800" {
		t.Errorf("the right key after %d wrong ones Tailscale handed over, a right one between: %d %s, Retry-After %q; want 403 and 1800", lockoutProxyFailures, w.Code, w.Body, w.Header().Get("Retry-After"))
	}
}
