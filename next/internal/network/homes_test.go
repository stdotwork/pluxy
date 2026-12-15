package network

import (
	"net/netip"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/management"
)

func urlsOf(cs []candidate) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.url)
	}
	return out
}

func TestHomeProbesSendPlainHTTPOnlyWhereTheLinkWouldAllowIt(t *testing.T) {
	p := StandardProbing()
	never := func(netip.Addr) bool { return false }
	always := func(netip.Addr) bool { return true }
	for _, tc := range []struct {
		name     string
		addrs    []string
		encrypts func(netip.Addr) bool
		pin      string
		want     []string
	}{
		{"a tailnet machine", []string{"server.tail.example", "fd7a:115c:a1e0::2", "100.64.0.2"}, never, "100.64.0.2",
			[]string{"https://server.tail.example", "https://server.tail.example:8443", "http://server.tail.example", "http://server.tail.example:8080", "http://100.64.0.2:7589"}},
		{"a public address the method does not encrypt to", []string{"server.example.net", "203.0.113.9"}, never, "203.0.113.9",
			[]string{"https://server.example.net", "https://server.example.net:8443"}},
		{"a public address the method encrypts to", []string{"server.example.net", "203.0.113.9"}, always, "203.0.113.9",
			[]string{"https://server.example.net", "https://server.example.net:8443", "http://server.example.net", "http://server.example.net:8080", "http://203.0.113.9:7589"}},
		{"no name", []string{"100.64.0.2"}, never, "100.64.0.2", []string{"http://100.64.0.2:7589"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := candidates(0, peerAt{peer: management.NetworkPeer{Name: "server", Addresses: tc.addrs, Online: true}}, p, tc.encrypts)
			if !slices.Equal(urlsOf(got), tc.want) {
				t.Fatalf("probes %v\nwant %v", urlsOf(got), tc.want)
			}
			for _, c := range got {
				if c.pin.Addr().String() != tc.pin {
					t.Errorf("%s goes to %s, not the address the method gave", c.url, c.pin)
				}
			}
		})
	}
}
