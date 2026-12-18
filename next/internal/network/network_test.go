package network

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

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
	tailscale := func(_ context.Context, a netip.Addr, _ time.Duration) bool {
		return a == netip.MustParseAddr("100.64.0.1")
	}
	return Local{Listen: func() (string, bool) { return listen, tls }, Interfaces: machine, DualStack: true, Encrypted: tailscale}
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

func TestLocalGivesACarrierGradeNATAddressOverPlainHTTPOnlyWhileANetworkMethodEncryptsIt(t *testing.T) {
	stopped := local("0.0.0.0:7589", false)
	stopped.Encrypted = func(context.Context, netip.Addr, time.Duration) bool { return false }
	if s := StatusOf(context.Background(), stopped); !slices.Equal(s.Addresses, []management.NetworkAddress{{URL: "http://192.168.1.5:7589", Kind: management.AddressHome}}) {
		t.Fatalf("with no method encrypting 100.64.0.1, local gives %+v; want the home network address only", s.Addresses)
	}
	only := local("100.64.0.1:7589", false)
	only.Encrypted = nil
	if s := StatusOf(context.Background(), only); s.State != management.LocalNeedsHTTPS || len(s.Addresses) != 0 {
		t.Fatalf("listening on 100.64.0.1 with no method that encrypts, local %+v; want needs_https and no address", s)
	}
	if s := StatusOf(context.Background(), local("0.0.0.0:7589", true)); len(s.Addresses) != 3 {
		t.Fatalf("over https local gives %+v; want every address, 100.64.0.1 and the public one included", s.Addresses)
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
	id     string
	direct bool
	s      management.NetworkMethod
}

func (m stub) ID() string                                      { return m.id }
func (m stub) Label() string                                   { return "Stub " + m.id }
func (m stub) Direct() bool                                    { return m.direct }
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

func tailnet(u string) management.NetworkAddress {
	return management.NetworkAddress{URL: u, Kind: management.AddressTailnet}
}

func home(u string) management.NetworkAddress {
	return management.NetworkAddress{URL: u, Kind: management.AddressHome}
}

func urls(h management.HomeAddresses) []string {
	var out []string
	for _, a := range h.Addresses {
		out = append(out, a.URL)
	}
	return out
}

func TestForDevicesPutsAShareFirstThenEachKindWithTheMethodsOwnAddressesBeforeTheLocalOnes(t *testing.T) {
	shared := &management.NetworkShare{State: management.ShareOn, URL: "https://home.tail.example"}
	ms := Methods{
		stub{id: management.NetworkLocal, direct: true, s: management.NetworkMethod{Addresses: []management.NetworkAddress{tailnet("http://100.64.0.1:7589"), home("http://192.168.1.5:7589")}}},
		stub{id: management.NetworkTailscale, s: management.NetworkMethod{Share: shared, Addresses: []management.NetworkAddress{tailnet("https://home.tail.example"), tailnet("http://home.tail.example:7589"), tailnet("http://100.64.0.1:7589")}}},
	}
	got := ms.ForDevices(context.Background(), 0)
	want := []string{"https://home.tail.example", "http://home.tail.example:7589", "http://100.64.0.1:7589", "http://192.168.1.5:7589"}
	if !got.Reachable || got.Why != "" || !slices.Equal(urls(got), want) {
		t.Fatalf("addresses %v reachable %v why %q; want %v", urls(got), got.Reachable, got.Why, want)
	}
}

func TestForDevicesPutsAnyMethodsShareFirstWhateverItsKind(t *testing.T) {
	ms := Methods{
		stub{id: "lan", direct: true, s: management.NetworkMethod{Addresses: []management.NetworkAddress{home("http://192.168.1.5:7589")}}},
		stub{id: "mesh", s: management.NetworkMethod{Addresses: []management.NetworkAddress{tailnet("http://100.64.0.1:7589")}}},
		stub{id: "tunnel", s: management.NetworkMethod{
			Share:     &management.NetworkShare{State: management.ShareOn, URL: "https://home.tunnel.example"},
			Addresses: []management.NetworkAddress{{URL: "https://home.tunnel.example", Kind: management.AddressOther}},
		}},
	}
	got := ms.ForDevices(context.Background(), 0)
	want := []string{"https://home.tunnel.example", "http://100.64.0.1:7589", "http://192.168.1.5:7589"}
	if !slices.Equal(urls(got), want) {
		t.Fatalf("addresses %v; want the tunnel's share first: %v", urls(got), want)
	}
}

func TestForDevicesKnowsTheDirectMethodByWhatItIsNotByItsID(t *testing.T) {
	why := &management.NetworkProblem{Code: management.LocalLoopback}
	ms := Methods{
		stub{id: "lan", direct: true, s: management.NetworkMethod{Addresses: []management.NetworkAddress{tailnet("http://100.64.0.1:7589")}}},
		stub{id: "mesh", s: management.NetworkMethod{Addresses: []management.NetworkAddress{tailnet("http://home.mesh:7589")}}},
	}
	got := ms.ForDevices(context.Background(), 0)
	if want := []string{"http://home.mesh:7589", "http://100.64.0.1:7589"}; !slices.Equal(urls(got), want) {
		t.Fatalf("addresses %v; want the direct method's after the other's of the same kind: %v", urls(got), want)
	}
	none := Methods{stub{id: "mesh", s: management.NetworkMethod{Problem: &management.NetworkProblem{Code: "mesh_down"}}}, stub{id: "lan", direct: true, s: management.NetworkMethod{Problem: why}}}
	if got := none.ForDevices(context.Background(), 0); got.Reachable || got.Why != management.LocalLoopback {
		t.Fatalf("%+v; want why from the direct method's problem", got)
	}
}

func TestForDevicesSaysWhyFromTheLocalNetwork(t *testing.T) {
	loopback := local("127.0.0.1:7589", false)
	got := Methods{loopback, stub{id: management.NetworkTailscale}}.ForDevices(context.Background(), 0)
	if got.Reachable || got.Why != management.WhyLoopback || got.Addresses == nil || len(got.Addresses) != 0 {
		t.Fatalf("%+v; want no addresses and why loopback", got)
	}
	shared := Methods{loopback, stub{id: management.NetworkTailscale, s: management.NetworkMethod{
		Share:     &management.NetworkShare{State: management.ShareOn, URL: "https://home.tail.example"},
		Addresses: []management.NetworkAddress{tailnet("https://home.tail.example")},
	}}}.ForDevices(context.Background(), 0)
	if !shared.Reachable || shared.Why != "" || len(shared.Addresses) != 1 {
		t.Fatalf("%+v; want the share alone", shared)
	}
}

func TestLocalShowsTheListenAddressItIsGiven(t *testing.T) {
	l := local("[::]:7589", false)
	l.Shown = func(string) string { return "0.0.0.0:7589" }
	s := StatusOf(context.Background(), l)
	var d management.LocalDetail
	if err := json.Unmarshal(s.Detail, &d); err != nil || d.Listen != "0.0.0.0:7589" {
		t.Fatalf("detail %s, want listen 0.0.0.0:7589", s.Detail)
	}
	if len(s.Addresses) == 0 || s.State != management.LocalReachable {
		t.Fatalf("local %+v; the addresses must still follow the bound address", s)
	}
}

func TestForDevicesCarriesTheUserspaceNoteOnlyWhenNoAddressNeedsHTTPS(t *testing.T) {
	userspace := management.NetworkProblem{Code: management.TailscaleProblemUserspace, Message: "Tailscale here runs in userspace networking"}
	tailscale := stub{id: management.NetworkTailscale, s: management.NetworkMethod{Notes: []management.NetworkProblem{userspace}}}
	got := Methods{local("203.0.113.9:7589", false), tailscale}.ForDevices(context.Background(), 0)
	if got.Reachable || got.Why != management.WhyNeedsHTTPS || got.Note == nil || got.Note.Code != management.TailscaleProblemUserspace {
		t.Errorf("%+v; want why needs_https with Tailscale's userspace note", got)
	}
	if got := (Methods{local("203.0.113.9:7589", false), stub{id: management.NetworkTailscale}}).ForDevices(context.Background(), 0); got.Why != management.WhyNeedsHTTPS || got.Note != nil {
		t.Errorf("%+v; want why needs_https and no note while Tailscale is not in userspace networking", got)
	}
	if got := (Methods{local("127.0.0.1:7589", false), tailscale}).ForDevices(context.Background(), 0); got.Why != management.WhyLoopback || got.Note != nil {
		t.Errorf("%+v; want why loopback and no note", got)
	}
}
