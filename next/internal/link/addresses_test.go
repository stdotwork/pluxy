package link

import (
	"net"
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/management"
)

func ifaces(cidrs ...string) func() ([]net.Addr, error) {
	return func() ([]net.Addr, error) {
		var out []net.Addr
		for _, c := range cidrs {
			ip, n, err := net.ParseCIDR(c)
			if err != nil {
				return nil, err
			}
			n.IP = ip
			out = append(out, n)
		}
		return out, nil
	}
}

var machine = ifaces("127.0.0.1/8", "::1/128", "203.0.113.9/24", "192.168.1.20/24", "100.100.7.7/32",
	"fd7a:115c:a1e0::7/128", "fe80::1/64", "fd00::5/64", "169.254.3.3/16", "224.0.0.1/32")

func tailnetPeer(a netip.Addr) bool {
	return a == netip.MustParseAddr("100.100.7.7")
}

func addr(url, kind string) management.HomeAddress {
	return management.HomeAddress{URL: url, Kind: kind}
}

func TestHomeAddresses(t *testing.T) {
	tests := []struct {
		name   string
		listen string
		tls    bool
		want   management.HomeAddresses
	}{
		{"loopback only", "127.0.0.1:7589", false, management.HomeAddresses{Why: management.WhyLoopback}},
		{"localhost", "localhost:7589", false, management.HomeAddresses{Why: management.WhyLoopback}},
		{"ipv6 loopback", "[::1]:7589", false, management.HomeAddresses{Why: management.WhyLoopback}},
		{"one tailnet address", "100.100.7.7:7589", false, management.HomeAddresses{Reachable: true,
			Addresses: []management.HomeAddress{addr("http://100.100.7.7:7589", "tailnet")}}},
		{"one public address over plain http is left out", "203.0.113.9:7589", false, management.HomeAddresses{Why: management.WhyNeedsHTTPS}},
		{"one public address over https", "203.0.113.9:7589", true, management.HomeAddresses{Reachable: true,
			Addresses: []management.HomeAddress{addr("https://203.0.113.9:7589", "other")}}},
		{"every IPv4 address on 0.0.0.0, best first", "0.0.0.0:7589", false, management.HomeAddresses{Reachable: true,
			Addresses: []management.HomeAddress{
				addr("http://100.100.7.7:7589", "tailnet"),
				addr("http://169.254.3.3:7589", "home"),
				addr("http://192.168.1.20:7589", "home"),
			}}},
		{"every address on a wildcard with no host, https keeps the public one", ":7589", true, management.HomeAddresses{Reachable: true,
			Addresses: []management.HomeAddress{
				addr("https://100.100.7.7:7589", "tailnet"),
				addr("https://[fd7a:115c:a1e0::7]:7589", "tailnet"),
				addr("https://169.254.3.3:7589", "home"),
				addr("https://192.168.1.20:7589", "home"),
				addr("https://[fd00::5]:7589", "home"),
				addr("https://203.0.113.9:7589", "other"),
			}}},
		{"every address on [::] over plain http leaves the public one and the tailnet IPv6 one no method encrypts out", "[::]:9000", false, management.HomeAddresses{Reachable: true,
			Addresses: []management.HomeAddress{
				addr("http://100.100.7.7:9000", "tailnet"),
				addr("http://169.254.3.3:9000", "home"),
				addr("http://192.168.1.20:9000", "home"),
				addr("http://[fd00::5]:9000", "home"),
			}}},
		{"a port still to be picked", "0.0.0.0:0", false, management.HomeAddresses{Why: management.WhyNoAddress}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.want.Addresses == nil {
				tt.want.Addresses = []management.HomeAddress{}
			}
			if got := HomeAddresses(tt.listen, tt.tls, machine, true, tailnetPeer); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("HomeAddresses(%q, %v) = %+v, want %+v", tt.listen, tt.tls, got, tt.want)
			}
		})
	}
}

func TestHomeAddressesOnAWildcardOfOneFamily(t *testing.T) {
	v6only := HomeAddresses("[::]:7589", true, machine, false, tailnetPeer)
	for _, a := range v6only.Addresses {
		if !strings.Contains(a.URL, "[") {
			t.Errorf("an IPv6 wildcard that is not dual-stack lists %s, want IPv6 addresses only", a.URL)
		}
	}
	if len(v6only.Addresses) != 2 {
		t.Errorf("an IPv6-only wildcard lists %+v, want the 2 IPv6 addresses", v6only.Addresses)
	}
	both := HomeAddresses("[::]:7589", true, machine, true, tailnetPeer)
	if len(both.Addresses) != 6 {
		t.Errorf("a dual-stack wildcard lists %+v, want all 6", both.Addresses)
	}
}

func TestHomeAddressesOnAComputerWithNoNetwork(t *testing.T) {
	got := HomeAddresses("0.0.0.0:7589", false, ifaces("127.0.0.1/8", "::1/128"), true, tailnetPeer)
	if got.Reachable || got.Why != management.WhyNoAddress || len(got.Addresses) != 0 {
		t.Errorf("a wildcard listen on a computer with only loopback = %+v, want none, why no_address", got)
	}
}

func TestHomeAddressesGiveACarrierGradeNATAddressOverPlainHTTPOnlyWhileANetworkMethodEncryptsIt(t *testing.T) {
	none := func(netip.Addr) bool { return false }
	got := HomeAddresses("0.0.0.0:7589", false, machine, true, none)
	want := []management.HomeAddress{addr("http://169.254.3.3:7589", "home"), addr("http://192.168.1.20:7589", "home")}
	if !reflect.DeepEqual(got.Addresses, want) || !got.Reachable {
		t.Errorf("with no method encrypting 100.100.7.7: %+v; want the home network addresses only", got)
	}
	if got := HomeAddresses("100.100.7.7:7589", false, machine, true, nil); got.Reachable || got.Why != management.WhyNeedsHTTPS {
		t.Errorf("listening on 100.100.7.7 only, with no method that encrypts: %+v; want none, why needs_https", got)
	}
	if got := HomeAddresses("100.100.7.7:7589", true, machine, true, none); !reflect.DeepEqual(got.Addresses, []management.HomeAddress{addr("https://100.100.7.7:7589", "tailnet")}) {
		t.Errorf("over https: %+v; want the address, which a device reaches with certificate checks", got)
	}
}

func TestHomeAddressesGiveATailnetIPv6AddressOverPlainHTTPOnlyWhileANetworkMethodEncryptsIt(t *testing.T) {
	v6 := netip.MustParseAddr("fd7a:115c:a1e0::7")
	none := func(netip.Addr) bool { return false }
	if got := HomeAddresses("[fd7a:115c:a1e0::7]:7589", false, machine, true, none); got.Reachable || got.Why != management.WhyNeedsHTTPS {
		t.Errorf("listening on a tailnet IPv6 address with no method that encrypts: %+v; want none, why needs_https", got)
	}
	if got := HomeAddresses("[fd7a:115c:a1e0::7]:7589", false, machine, true, nil); got.Reachable || got.Why != management.WhyNeedsHTTPS {
		t.Errorf("listening on a tailnet IPv6 address with no network methods: %+v; want none, why needs_https", got)
	}
	encrypted := func(a netip.Addr) bool { return a == v6 }
	if got := HomeAddresses("[fd7a:115c:a1e0::7]:7589", false, machine, true, encrypted); !reflect.DeepEqual(got.Addresses, []management.HomeAddress{addr("http://[fd7a:115c:a1e0::7]:7589", "tailnet")}) {
		t.Errorf("with a method encrypting it: %+v; want the address", got)
	}
	got := HomeAddresses("[::]:9000", false, machine, true, none)
	want := []management.HomeAddress{addr("http://169.254.3.3:9000", "home"), addr("http://192.168.1.20:9000", "home"), addr("http://[fd00::5]:9000", "home")}
	if !reflect.DeepEqual(got.Addresses, want) {
		t.Errorf("a wildcard with no method encrypting: %+v; want the home network addresses only", got.Addresses)
	}
}
