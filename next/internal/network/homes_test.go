package network

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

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
	answers, skipped := probeAll(context.Background(), []candidate{at(0, home), at(1, slow)}, p)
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
