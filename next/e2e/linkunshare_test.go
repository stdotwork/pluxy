package e2e

import (
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/tailscale/tailscaletest"
	mgmt "github.com/stdotwork/pluxy/next/management"
)

func tailscaleServeFront(t *testing.T, target string) (string, func()) {
	t.Helper()
	to, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	proxy := &httputil.ReverseProxy{Rewrite: func(pr *httputil.ProxyRequest) {
		pr.SetURL(to)
		pr.Out.Host = pr.In.Host
		pr.Out.Header.Set("X-Forwarded-Host", pr.In.Host)
		pr.Out.Header.Set("X-Forwarded-For", "100.64.0.7")
	}}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: proxy, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { srv.Close() })
	return "http://" + ln.Addr().String(), func() { srv.Close() }
}

func onlineOf(t *testing.T, home linkCore) map[string]bool {
	t.Helper()
	online := map[string]bool{}
	for _, d := range home.devices(t).Devices {
		online[d.ID] = d.Online
	}
	return online
}

func TestUnshareEndsTheDeviceConnectionsThatCameThroughTheShare(t *testing.T) {
	t.Parallel()
	home := startNetworkCore(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)}, "")
	if r := home.cli(t, "network", "share", "tailscale"); r.code != 0 {
		t.Fatalf("pluxy network share tailscale: %+v", r)
	}
	front, removeRoute := tailscaleServeFront(t, home.base)
	shared, direct := startLinkCore(t), startLinkCore(t)
	sharedID, directID := coreIDOf(t, shared.base), coreIDOf(t, direct.base)
	for _, d := range []struct {
		dev     linkCore
		address string
	}{{shared, front}, {direct, home.base}} {
		if r := home.cli(t, "device", "add"); r.code != 0 {
			t.Fatalf("pluxy device add: %+v", r)
		}
		linkDeviceAt(t, home.linkCore, d.dev, d.address)
	}
	within(t, 10*time.Second, "the home shows both devices online", func() bool {
		o := onlineOf(t, home.linkCore)
		return o[sharedID] && o[directID]
	})

	removeRoute()
	if r := home.cli(t, "network", "unshare", "tailscale"); r.code != 0 {
		t.Fatalf("pluxy network unshare tailscale: %+v", r)
	}
	ended := time.Now()
	within(t, 3*time.Second, "the home shows the device that came through the share offline", func() bool {
		return !onlineOf(t, home.linkCore)[sharedID]
	})
	t.Logf("the home showed it offline %s after unshare", time.Since(ended).Round(10*time.Millisecond))
	within(t, 5*time.Second, "the device that came through the share says it is offline", func() bool {
		return shared.linkStatus(t).Connection != mgmt.ConnectionOnline
	})
	if o := onlineOf(t, home.linkCore); !o[directID] || o[sharedID] {
		t.Fatalf("the home shows %v; want only the device that links directly online", o)
	}
	if s := direct.linkStatus(t); s.Connection != mgmt.ConnectionOnline {
		t.Fatalf("the device that links directly: %+v", s)
	}
}
