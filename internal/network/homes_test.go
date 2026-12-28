package network

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/management"
)

func urlsOf(cs []candidate) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.url)
	}
	return out
}

func encryptsOnly(addrs ...string) func(context.Context, netip.Addr) bool {
	return func(_ context.Context, a netip.Addr) bool { return slices.Contains(addrs, a.String()) }
}

func TestHomeProbesSendPlainHTTPOnlyWhereTheLinkWouldAllowIt(t *testing.T) {
	p := StandardProbing()
	tailscale := encryptsOnly("100.64.0.2", "fd7a:115c:a1e0::2")
	for _, tc := range []struct {
		name     string
		addrs    []string
		encrypts func(context.Context, netip.Addr) bool
		pin      string
		want     []string
	}{
		{"a tailnet machine Tailscale encrypts", []string{"server.tail.example", "fd7a:115c:a1e0::2", "100.64.0.2"}, tailscale, "100.64.0.2",
			[]string{"https://server.tail.example", "https://server.tail.example:8443", "http://server.tail.example:80", "http://server.tail.example:8080", "http://100.64.0.2:7589"}},
		{"a tailnet machine while no method encrypts, as with Tailscale stopped or in userspace networking", []string{"server.tail.example", "fd7a:115c:a1e0::2", "100.64.0.2"}, encryptsOnly(), "100.64.0.2",
			[]string{"https://server.tail.example", "https://server.tail.example:8443"}},
		{"a carrier-grade NAT address that is no tailnet machine", []string{"server.example.net", "100.80.0.9"}, tailscale, "100.80.0.9",
			[]string{"https://server.example.net", "https://server.example.net:8443"}},
		{"a local network machine on a computer without any method that encrypts", []string{"server.lan", "192.168.1.20"}, nil, "192.168.1.20",
			[]string{"https://server.lan", "https://server.lan:8443", "http://server.lan:80", "http://server.lan:8080", "http://192.168.1.20:7589"}},
		{"a public address no method encrypts", []string{"server.example.net", "203.0.113.9"}, tailscale, "203.0.113.9",
			[]string{"https://server.example.net", "https://server.example.net:8443"}},
		{"a public IPv6 address", []string{"server.example.net", "2001:db8::9"}, tailscale, "2001:db8::9",
			[]string{"https://server.example.net", "https://server.example.net:8443"}},
		{"no name", []string{"100.64.0.2"}, tailscale, "100.64.0.2", []string{"http://100.64.0.2:7589"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := candidates(context.Background(), 0, peerAt{peer: management.NetworkPeer{Name: "server", Addresses: tc.addrs, Online: true}}, tc.encrypts, p)
			if !slices.Equal(urlsOf(got), tc.want) {
				t.Fatalf("probes %v\nwant %v", urlsOf(got), tc.want)
			}
			for _, c := range got {
				if c.pin.Addr().String() != tc.pin {
					t.Errorf("%s goes to %s, not the address the method gave", c.url, c.pin)
				}
				if strings.HasPrefix(c.url, "http://") && !link.PlainAllowed(context.Background(), c.pin.Addr(), tc.encrypts) {
					t.Errorf("%s sends plain http to %s, where the link refuses plain http", c.url, c.pin)
				}
			}
		})
	}
}

func TestEveryAddressAHomeIsFoundAtLinksToThePortThatAnswered(t *testing.T) {
	p := StandardProbing()
	p.HTTPSPorts = append(p.HTTPSPorts, 80, 8080)
	p.HTTPPorts = append(p.HTTPPorts, 443, 8443)
	peer := management.NetworkPeer{Name: "server", Addresses: []string{"server.tail.example", "100.64.0.2"}, Online: true}
	got, _ := candidates(context.Background(), 0, peerAt{peer: peer}, encryptsOnly("100.64.0.2"), p)
	if len(got) != 9 {
		t.Fatalf("probes %v; want each port for the name, and the direct one", urlsOf(got))
	}
	for _, c := range got {
		normal, err := link.NormalizeAddress(c.url)
		if err != nil {
			t.Fatalf("%s: %v", c.url, err)
		}
		u, err := url.Parse(normal)
		if err != nil {
			t.Fatal(err)
		}
		port := u.Port()
		if port == "" && u.Scheme == "https" {
			port = "443"
		}
		if port != strconv.Itoa(int(c.pin.Port())) || u.Hostname() != "server.tail.example" && c.reach != reachDirect {
			t.Errorf("a home answering at %s gets the address %s, which the link sends to %s", c.pin, c.url, normal)
		}
	}
}

func TestADescriptorPastFourKiBIsNotAHome(t *testing.T) {
	const fourKiB = 4096
	descriptor := fmt.Sprintf(`{"core_id":"%s","name":"home","link":"open"}`, strings.Repeat("ab", 16))
	for _, tc := range []struct {
		name   string
		header int
		body   int
		home   bool
	}{
		{"small", 0, 0, true},
		{"a body just under the limit", 0, fourKiB - len(descriptor) - 8, true},
		{"a body past the limit", 0, fourKiB, false},
		{"a header past the limit", fourKiB, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.header > 0 {
					w.Header().Set("X-Padding", strings.Repeat("h", tc.header))
				}
				io.WriteString(w, descriptor[:len(descriptor)-1]+strings.Repeat(" ", tc.body)+"}")
			}))
			defer srv.Close()
			c := candidate{url: srv.URL, pin: netip.MustParseAddrPort(strings.TrimPrefix(srv.URL, "http://")), reach: reachDirect}
			if got, _ := probe(context.Background(), c, 5*time.Second); (got != nil) != tc.home {
				t.Errorf("found %+v; want a home: %v", got, tc.home)
			}
		})
	}
}

func TestTheSearchLooksAtOneHundredMachinesAtMost(t *testing.T) {
	m := management.NetworkMethod{ID: management.NetworkTailscale, Label: "Tailscale"}
	for i := range 150 {
		m.Peers = append(m.Peers, management.NetworkPeer{Name: fmt.Sprintf("m%d", i), Addresses: []string{fmt.Sprintf("127.77.%d.%d", i/200, 1+i%200)}, Online: true})
	}
	p := StandardProbing()
	p.Limit = 500 * time.Millisecond
	got := FindHomes(context.Background(), management.NetworkStatus{Methods: []management.NetworkMethod{m}}, nil, "", p)
	if got.Online != 150 || got.Checked != 100 || got.Complete {
		t.Errorf("online %d, checked %d, complete %v; want 100 of the 150 machines online looked at, and the search not complete", got.Online, got.Checked, got.Complete)
	}
}

func TestHomeSearchStopsAtItsOverallLimitAndSaysWhichMachinesItDidNotFinish(t *testing.T) {
	stalled := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-stalled:
		}
	}))
	defer slow.Close()
	defer close(stalled)
	home := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"core_id":"%s","name":"home","link":"open"}`, strings.Repeat("ab", 16))
	}))
	defer home.Close()
	at := func(peer int, s *httptest.Server) candidate {
		ap := netip.MustParseAddrPort(strings.TrimPrefix(s.URL, "http://"))
		return candidate{peer: peer, url: s.URL, pin: ap, reach: reachDirect}
	}
	p := StandardProbing()
	p.Overall = 300 * time.Millisecond
	began := time.Now()
	answers, skipped, _ := probeAll(context.Background(), []candidate{at(0, home), at(1, slow)}, p)
	if took := time.Since(began); took > time.Second {
		t.Errorf("the search took %s although its overall limit is %s and each probe's %s", took, p.Overall, p.Limit)
	}
	if len(answers) != 1 || answers[0].d.Name != "home" {
		t.Errorf("answers %+v; want the home that answered at once", answers)
	}
	if skipped[0] || !skipped[1] {
		t.Errorf("not finished %v; want only the machine still answering when time ran out", skipped)
	}
}

func TestHomesWithOneNameAreListedByTheirMachine(t *testing.T) {
	first, err := net.Listen("tcp", "127.88.0.1:0")
	if err != nil {
		t.Skipf("no second loopback address here: %v", err)
	}
	port := first.Addr().(*net.TCPAddr).Port
	second, err := net.Listen("tcp", net.JoinHostPort("127.88.0.2", strconv.Itoa(port)))
	if err != nil {
		first.Close()
		t.Skipf("no second loopback address on port %d here: %v", port, err)
	}
	serve := func(l net.Listener, coreID string) {
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprintf(w, `{"core_id":"%s","name":"home","link":"open"}`, coreID)
		})}
		go srv.Serve(l)
		t.Cleanup(func() { srv.Close() })
	}
	serve(first, strings.Repeat("0", 32))
	serve(second, strings.Repeat("f", 32))
	m := management.NetworkMethod{ID: management.NetworkTailscale, Label: "Tailscale", Peers: []management.NetworkPeer{
		{Name: "beta", Addresses: []string{"127.88.0.1"}, Online: true},
		{Name: "alpha", Addresses: []string{"127.88.0.2"}, Online: true},
	}}
	p := StandardProbing()
	p.HTTPSPorts, p.HTTPPorts, p.DirectPort = nil, nil, port
	got := FindHomes(context.Background(), management.NetworkStatus{Methods: []management.NetworkMethod{m}}, nil, "", p)
	var machines []string
	for _, h := range got.Homes {
		machines = append(machines, h.Machine)
	}
	if !slices.Equal(machines, []string{"alpha", "beta"}) {
		t.Errorf("homes named alike listed on %v; want them by machine, alpha then beta", machines)
	}
}

func TestAMachineThatAnswersNoProbeInTimeIsCountedAsNotAnswering(t *testing.T) {
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	refusing := closed.Addr().(*net.TCPAddr).Port
	closed.Close()
	notAHome := httptest.NewServer(http.NotFoundHandler())
	defer notAHome.Close()
	portOf := func(addr net.Addr) int { return addr.(*net.TCPAddr).Port }
	for _, tc := range []struct {
		name       string
		ports      []int
		unanswered int
	}{
		{"accepts the connection and never answers", []int{portOf(silent.Addr())}, 1},
		{"refuses the connection", []int{refusing}, 0},
		{"answers as no home", []int{portOf(notAHome.Listener.Addr())}, 0},
		{"refuses on one port and never answers on another", []int{refusing, portOf(silent.Addr())}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := management.NetworkMethod{ID: management.NetworkTailscale, Label: "Tailscale", Peers: []management.NetworkPeer{
				{Name: "server", Addresses: []string{"server.tail.example", "127.0.0.1"}, Online: true},
			}}
			p := StandardProbing()
			p.HTTPSPorts, p.HTTPPorts, p.DirectPort = nil, tc.ports[1:], tc.ports[0]
			p.Limit = 200 * time.Millisecond
			got := FindHomes(context.Background(), management.NetworkStatus{Methods: []management.NetworkMethod{m}}, nil, "", p)
			if len(got.Homes) != 0 || got.Checked != 1 || got.Unanswered != tc.unanswered || got.Complete != (tc.unanswered == 0) {
				t.Errorf("%+v; want the one machine online looked at, unanswered %d, and the search complete only when it answered", got, tc.unanswered)
			}
		})
	}
}

func TestAFindWithNoHomeSaysWhyPlainHTTPWasLeftOut(t *testing.T) {
	tailnet := func(state string, problem *management.NetworkProblem, notes ...management.NetworkProblem) management.NetworkMethod {
		return management.NetworkMethod{ID: management.NetworkTailscale, Label: "Tailscale", State: state, Problem: problem, Notes: notes, Peers: []management.NetworkPeer{
			{Name: "server", Addresses: []string{"100.64.0.2"}, Online: true},
			{Name: "laptop", Addresses: []string{"100.64.0.3"}, Online: true},
		}}
	}
	userspace := management.NetworkProblem{Code: management.TailscaleProblemUserspace, Message: "Tailscale here runs in userspace networking"}
	p := StandardProbing()
	p.HTTPSPorts, p.HTTPPorts, p.Limit = nil, nil, 100*time.Millisecond
	for _, tc := range []struct {
		name     string
		method   management.NetworkMethod
		encrypts func(context.Context, netip.Addr) bool
		says     []string
	}{
		{"Tailscale in userspace networking", tailnet(management.TailscaleRunning, nil, userspace), encryptsOnly(),
			[]string{"no https address to try for 2 machines", "skipped plain http", "userspace networking", "do not go through it", "never reach the tailnet from here", "a home on it is not found"}},
		{"Tailscale still starting", tailnet(management.TailscaleStarting, &management.NetworkProblem{Code: management.TailscaleProblemStarting, Message: "Tailscale is starting."}), encryptsOnly(),
			[]string{"no https address to try for 2 machines", "Tailscale does not encrypt yet (Tailscale is starting)"}},
		{"Tailscale running with its own interface that did not say it encrypts them", tailnet(management.TailscaleRunning, nil), encryptsOnly(),
			[]string{"no https address to try for 2 machines", "did not say it encrypts plain http to them"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := FindHomes(context.Background(), management.NetworkStatus{Methods: []management.NetworkMethod{tc.method}}, tc.encrypts, "", p)
			if got.Note == nil || got.Note.Code != management.HomesHTTPSOnly || !strings.Contains(got.Note.Fix, "https://") {
				t.Fatalf("note %+v; want an https_only note with a fix that names an https:// address", got.Note)
			}
			for _, s := range tc.says {
				if !strings.Contains(got.Note.Message, s) {
					t.Errorf("note %q lacks %q", got.Note.Message, s)
				}
			}
		})
	}
	t.Run("Tailscale encrypts them", func(t *testing.T) {
		got := FindHomes(context.Background(), management.NetworkStatus{Methods: []management.NetworkMethod{tailnet(management.TailscaleRunning, nil)}}, encryptsOnly("100.64.0.2", "100.64.0.3"), "", p)
		if got.Note != nil {
			t.Errorf("note %+v; want none while plain http was tried at every machine", got.Note)
		}
	})
}

func TestAFindThatFoundAHomeSaysNothingAboutPlainHTTPLeftOut(t *testing.T) {
	home := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"core_id":"%s","name":"home","link":"open"}`, strings.Repeat("ab", 16))
	}))
	defer home.Close()
	ap := netip.MustParseAddrPort(strings.TrimPrefix(home.URL, "http://"))
	m := management.NetworkMethod{ID: management.NetworkTailscale, Label: "Tailscale", State: management.TailscaleRunning,
		Notes: []management.NetworkProblem{{Code: management.TailscaleProblemUserspace, Message: "Tailscale here runs in userspace networking"}},
		Peers: []management.NetworkPeer{
			{Name: "server", Addresses: []string{"100.64.0.2"}, Online: true},
			{Name: "near", Addresses: []string{ap.Addr().String()}, Online: true},
		}}
	p := StandardProbing()
	p.HTTPSPorts, p.HTTPPorts, p.DirectPort = nil, nil, int(ap.Port())
	got := FindHomes(context.Background(), management.NetworkStatus{Methods: []management.NetworkMethod{m}}, encryptsOnly(), "", p)
	if len(got.Homes) != 1 || got.Note != nil {
		t.Errorf("homes %d, note %+v; want the home found and no note", len(got.Homes), got.Note)
	}
}

func TestFindHomesCountsOnlyMachinesWithAnAddressToTry(t *testing.T) {
	m := management.NetworkMethod{ID: management.NetworkTailscale, Label: "Tailscale", State: management.TailscaleRunning,
		Peers: []management.NetworkPeer{
			{Name: "server", Addresses: []string{"100.64.0.2"}, Online: true},
			{Name: "laptop", Addresses: []string{"bad name", "100.64.0.3"}, Online: true},
		}}
	p := StandardProbing()
	find := func() management.HomesNearby {
		return FindHomes(t.Context(), management.NetworkStatus{Methods: []management.NetworkMethod{m}}, encryptsOnly(), "", p)
	}
	got := find()
	if got.Online != 2 || got.Checked != 0 || got.Unanswered != 0 || got.Complete {
		t.Errorf("no usable address: %+v", got)
	}
	if got.Note == nil || got.Note.Code != management.HomesHTTPSOnly || strings.Contains(got.Note.Message, "tried only https") || !strings.Contains(got.Note.Message, "no https address") {
		t.Errorf("note for machines without names: %+v", got.Note)
	}

	other := httptest.NewServer(http.NotFoundHandler())
	defer other.Close()
	p.DirectPort = other.Listener.Addr().(*net.TCPAddr).Port
	m.Peers = append(m.Peers, management.NetworkPeer{Name: "other", Addresses: []string{"127.0.0.1"}, Online: true})
	if got := find(); len(got.Homes) != 0 || got.Online != 3 || got.Checked != 1 || got.Unanswered != 0 || got.Complete {
		t.Errorf("only the loopback server answered: %+v", got)
	}
}
