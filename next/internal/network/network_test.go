package network

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/management"
)

func machine() ([]net.Addr, error) {
	var out []net.Addr
	for _, c := range []string{"127.0.0.1/8", "192.168.1.5/24", "100.64.0.1/32", "203.0.113.9/24"} {
		ip, n, _ := net.ParseCIDR(c)
		n.IP = ip
		out = append(out, n)
	}
	return out, nil
}

func local(listen string, tls bool) Local {
	return Local{Listen: func() (string, bool) { return listen, tls }, Interfaces: machine, DualStack: true}
}

func TestLocalGivesTheAddressesOtherComputersReachCoreAt(t *testing.T) {
	s := StatusOf(context.Background(), local("0.0.0.0:7589", false))
	want := []management.NetworkAddress{
		{URL: "http://100.64.0.1:7589", Kind: management.AddressTailnet},
		{URL: "http://192.168.1.5:7589", Kind: management.AddressHome},
	}
	if s.ID != "local" || s.State != management.LocalReachable || s.Problem != nil || !slices.Equal(s.Addresses, want) {
		t.Fatalf("local %+v; want reachable at %+v", s, want)
	}
	var d management.LocalDetail
	if err := json.Unmarshal(s.Detail, &d); err != nil || d != (management.LocalDetail{Listen: "0.0.0.0:7589", Scheme: "http"}) {
		t.Fatalf("detail %s", s.Detail)
	}
	if local("0.0.0.0:7589", false).Encrypts(context.Background(), netip.MustParseAddr("192.168.1.20")) {
		t.Fatal("the local network says it encrypts")
	}
}

func TestLocalSaysWhatToFixWhenNoOtherComputerReachesCore(t *testing.T) {
	for _, tc := range []struct {
		name, listen, state string
		fix                 []string
	}{
		{"listens on loopback", "127.0.0.1:8400", management.LocalLoopback, []string{"Settings, Network", "pluxy settings set listen=0.0.0.0:8400"}},
		{"a public address over plain http", "203.0.113.9:7589", management.LocalNeedsHTTPS, []string{"Use HTTPS"}},
		{"a port still to be picked", "0.0.0.0:0", management.LocalNoAddress, []string{"network"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := StatusOf(context.Background(), local(tc.listen, false))
			if s.State != tc.state || s.Problem == nil || s.Problem.Code != tc.state || len(s.Addresses) != 0 {
				t.Fatalf("local %+v; want state and problem %q and no addresses", s, tc.state)
			}
			for _, f := range tc.fix {
				if !strings.Contains(s.Problem.Fix, f) {
					t.Fatalf("fix %q lacks %q", s.Problem.Fix, f)
				}
			}
		})
	}
}

type stub struct {
	id string
	s  management.NetworkMethod
}

func (m stub) ID() string                                      { return m.id }
func (m stub) Label() string                                   { return "Stub " + m.id }
func (m stub) Status(context.Context) management.NetworkMethod { return m.s }
func (m stub) Encrypts(context.Context, netip.Addr) bool       { return false }

func TestMethodsStatusKeepsTheOrderAndNamesEachMethod(t *testing.T) {
	ms := Methods{stub{id: "b", s: management.NetworkMethod{ID: "wrong", State: "x"}}, stub{id: "a"}}
	got := ms.Status(context.Background())
	if len(got.Methods) != 2 || got.Methods[0].ID != "b" || got.Methods[0].Label != "Stub b" || got.Methods[0].State != "x" || got.Methods[1].ID != "a" {
		t.Fatalf("methods %+v", got.Methods)
	}
	b, _ := json.Marshal(got.Methods[1])
	for _, want := range []string{`"notes":[]`, `"addresses":[]`, `"peers":[]`} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("%s lacks %s", b, want)
		}
	}
	if m, ok := ms.Find("a"); !ok || m.ID() != "a" {
		t.Fatalf("Find(a) = %v, %v", m, ok)
	}
	if _, ok := ms.Find("zerotier"); ok {
		t.Fatal("found a method that is not there")
	}
}

func TestForDevicesPutsAShareFirstThenEachKindWithTheMethodsOwnAddressesBeforeTheLocalOnes(t *testing.T) {
	tailnet := func(u string) management.NetworkAddress {
		return management.NetworkAddress{URL: u, Kind: management.AddressTailnet}
	}
	home := func(u string) management.NetworkAddress {
		return management.NetworkAddress{URL: u, Kind: management.AddressHome}
	}
	st := management.NetworkStatus{Methods: []management.NetworkMethod{
		{ID: management.NetworkLocal, Addresses: []management.NetworkAddress{tailnet("http://100.64.0.1:7589"), home("http://192.168.1.5:7589")}},
		{ID: management.NetworkTailscale, Addresses: []management.NetworkAddress{tailnet("https://home.tail.example"), tailnet("http://home.tail.example:7589"), tailnet("http://100.64.0.1:7589")}},
	}}
	got := ForDevices(st)
	var urls []string
	for _, a := range got.Addresses {
		urls = append(urls, a.URL)
	}
	want := []string{"https://home.tail.example", "http://home.tail.example:7589", "http://100.64.0.1:7589", "http://192.168.1.5:7589"}
	if !got.Reachable || got.Why != "" || !slices.Equal(urls, want) {
		t.Fatalf("addresses %v reachable %v why %q; want %v", urls, got.Reachable, got.Why, want)
	}
}

func TestForDevicesSaysWhyFromTheLocalNetwork(t *testing.T) {
	loopback := StatusOf(context.Background(), local("127.0.0.1:7589", false))
	got := ForDevices(management.NetworkStatus{Methods: []management.NetworkMethod{loopback, {ID: management.NetworkTailscale}}})
	if got.Reachable || got.Why != management.WhyLoopback || got.Addresses == nil || len(got.Addresses) != 0 {
		t.Fatalf("%+v; want no addresses and why loopback", got)
	}
	shared := ForDevices(management.NetworkStatus{Methods: []management.NetworkMethod{loopback, {ID: management.NetworkTailscale, Addresses: []management.NetworkAddress{{URL: "https://home.tail.example", Kind: management.AddressTailnet}}}}})
	if !shared.Reachable || shared.Why != "" || len(shared.Addresses) != 1 {
		t.Fatalf("%+v; want the share alone", shared)
	}
}
