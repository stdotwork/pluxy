package tailscale

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/internal/tailscale/tailscaletest"
	"github.com/stdotwork/pluxy/management"
)

func TestServeKeepsDistinctSchemesAndFunnelStatesOnceEach(t *testing.T) {
	var config tailscaletest.ServeConfig
	for _, route := range []struct{ https, funnel bool }{{true, true}, {false, false}, {true, false}, {true, true}} {
		next := web("home.tail.example", 443, route.https, map[string]tailscaletest.Handler{"/": {Proxy: coreTarget}})
		next.AllowFunnel = map[string]bool{"home.tail.example:443": route.funnel}
		next.Foreground = config.Foreground
		config.Foreground = map[string]tailscaletest.ServeConfig{"session": next}
	}
	b, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := parseServe(b)
	want := []management.TailscaleRoute{
		{Foreground: true, Port: 443, Host: "home.tail.example", Path: "/", Target: coreTarget, Scheme: "http"},
		{Foreground: true, Port: 443, Host: "home.tail.example", Path: "/", Target: coreTarget, Scheme: "https"},
		{Foreground: true, Port: 443, Host: "home.tail.example", Path: "/", Target: coreTarget, Scheme: "https", Funnel: true},
	}
	if !ok || !slices.Equal(got, want) {
		t.Fatalf("routes\n got %+v\nwant %+v", got, want)
	}
}
