package link

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/management"
)

const (
	atHome    = "http://192.168.1.20:7589"
	movedTo   = "http://192.168.1.30:7589"
	onTailnet = "http://100.100.5.5:7589"
)

type machines struct {
	mu     sync.Mutex
	at     map[string]string
	open   map[string][]net.Conn
	dialed []string
	sealed bool
}

func (m *machines) dial(ctx context.Context, network, address string) (net.Conn, error) {
	m.mu.Lock()
	m.dialed = append(m.dialed, "http://"+address)
	to := m.at["http://"+address]
	m.mu.Unlock()
	if to == "" {
		return nil, &net.OpError{Op: "dial", Net: network, Err: syscall.ECONNREFUSED}
	}
	var d net.Dialer
	c, err := d.DialContext(ctx, network, to)
	if err == nil {
		m.mu.Lock()
		m.open["http://"+address] = append(m.open["http://"+address], c)
		m.mu.Unlock()
	}
	return c, err
}

func (m *machines) encrypts(_ context.Context, a netip.Addr) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sealed && a == netip.MustParseAddr("100.100.5.5")
}

func (m *machines) put(address, listener string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.at[address] = listener
}

func (m *machines) lose(address string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.at, address)
	for _, c := range m.open[address] {
		c.Close()
	}
	m.open[address] = nil
}

func (m *machines) triedAt(address string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Contains(m.dialed, address)
}

func linkedThrough(t *testing.T, given string, home ...string) (*pair, *machines, string) {
	t.Helper()
	p := newPair(t)
	at := p.srv.Listener.Addr().String()
	m := &machines{at: map[string]string{given: at}, open: map[string][]net.Conn{}, sealed: true}
	for _, a := range home {
		m.at[a] = at
	}
	p.approve(t, p.link(t).Match)
	p.home.ShareAddresses(listed(append(home, given)...))
	restartNode(t, p, func(n *Node) {
		m.tune(n)
		n.link.Address, n.link.Addresses = given, nil
	})
	eventually(t, "the device is online and knows its home's addresses", func() bool {
		return online(p.node) && len(p.node.Status().Addresses) == len(home)+1
	})
	return p, m, at
}

func (m *machines) tune(n *Node) {
	n.dialIP = m.dial
	n.SetEncrypts(m.encrypts)
}

func listed(urls ...string) []management.HomeAddress {
	var out []management.HomeAddress
	for _, u := range urls {
		host := strings.TrimSuffix(strings.TrimPrefix(u, "http://"), ":7589")
		out = append(out, management.HomeAddress{URL: u, Kind: addressKind(netip.MustParseAddr(host))})
	}
	return out
}

func inUse(n *Node) string {
	for _, a := range n.Status().Addresses {
		if a.InUse {
			return a.URL
		}
	}
	return ""
}

func troubleAt(n *Node, address string) string {
	for _, a := range n.Status().Addresses {
		if a.URL == address {
			return a.Error
		}
	}
	return ""
}

func TestADeviceMovesOnWhenItsHomesAddressStopsWorking(t *testing.T) {
	t.Parallel()
	for name, other := range map[string]string{"to the tailnet": onTailnet, "to another local network address": movedTo} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, m, _ := linkedThrough(t, atHome, other)
			if used := inUse(p.node); used != atHome {
				t.Fatalf("the device uses %s, want the address it linked at, %s", used, atHome)
			}
			m.lose(atHome)
			eventually(t, "the device is online at the other address", func() bool { return inUse(p.node) == other })
			if s := p.node.Status(); s.Home.Address != other || troubleAt(p.node, atHome) == "" {
				t.Errorf("the status is %+v, want the home at %s and why %s did not work", s, other, atHome)
			}
			restartNode(t, p, m.tune)
			eventually(t, "the restarted device is online at the other address", func() bool { return inUse(p.node) == other })
		})
	}
}

func TestADeviceLearnsWhereItsHomeWillBe(t *testing.T) {
	t.Parallel()
	p, m, at := linkedThrough(t, atHome)
	p.home.ShareAddresses(listed(atHome, movedTo))
	eventually(t, "the device hears of the new address", func() bool { return len(p.node.Status().Addresses) == 2 })
	m.put(movedTo, at)
	m.lose(atHome)
	eventually(t, "the device is online at the new address", func() bool { return inUse(p.node) == movedTo })
}

func TestADevicePrefersItsHomeNetwork(t *testing.T) {
	t.Parallel()
	p, m, at := linkedThrough(t, atHome, onTailnet)
	m.lose(atHome)
	eventually(t, "the device is online over the tailnet", func() bool { return inUse(p.node) == onTailnet })
	m.put(atHome, at)
	restartNode(t, p, m.tune)
	eventually(t, "the device is online", func() bool { return online(p.node) })
	if used := inUse(p.node); used != atHome {
		t.Errorf("with both working the device uses %s, want the home network's %s", used, atHome)
	}
}

func TestALearnedAddressNeverLowersTheProtection(t *testing.T) {
	t.Parallel()
	p, m, _ := linkedThrough(t, onTailnet, atHome)
	m.lose(onTailnet)
	eventually(t, "the device says why it does not use the home network's address", func() bool {
		return strings.Contains(troubleAt(p.node, atHome), "plain http")
	})
	if m.triedAt(atHome) || online(p.node) {
		t.Errorf("a device that linked over the tailnet went to its home over plain http on the home network by itself")
	}
}

func TestAnotherPluxyAtOneAddressDoesNotKeepADeviceFromItsHome(t *testing.T) {
	t.Parallel()
	p, m, _ := linkedThrough(t, atHome, onTailnet)
	var seen tokensSeen
	other := httptest.NewServer(seen.watch(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		respond.JSON(w, http.StatusOK, management.Descriptor{CoreID: strings.Repeat("9", 32), Name: "someone-else"})
	})))
	defer other.Close()
	m.lose(atHome)
	m.put(atHome, other.Listener.Addr().String())
	eventually(t, "the device is online over the tailnet", func() bool { return inUse(p.node) == onTailnet })
	asks, tokens := seen.read()
	if asks == 0 || len(tokens) > 0 {
		t.Errorf("the other pluxy was asked %d times and got a token at %v, want it asked and given none", asks, tokens)
	}
	if e := troubleAt(p.node, atHome); !strings.Contains(e, "someone-else") {
		t.Errorf("%s says %q, want which pluxy answers there", atHome, e)
	}
}

func TestAPersonGivesADeviceItsHomesNewAddress(t *testing.T) {
	t.Parallel()
	p, m, at := linkedThrough(t, atHome)
	before := list(t, p.home).Devices[0]
	m.lose(atHome)
	eventually(t, "the device is offline", func() bool { return p.node.Status().Connection == management.ConnectionOffline })
	var seen tokensSeen
	other := httptest.NewServer(seen.watch(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		respond.JSON(w, http.StatusOK, management.Descriptor{CoreID: strings.Repeat("9", 32), Name: "someone-else", Link: management.LinkOpen})
	})))
	defer other.Close()
	m.put("http://192.168.1.99:7589", other.Listener.Addr().String())
	for address, want := range map[string]string{
		"http://192.168.1.99:7589": "is another pluxy (someone-else). To switch from a disconnected home, run pluxy link switch -",
		movedTo:                    "cannot be reached",
		"http://8.8.8.8:7589":      "plain http",
	} {
		if _, err := p.node.Link(t.Context(), address, ""); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Link(%s) = %v, want it refused: %s", address, err, want)
		}
	}
	if _, tokens := seen.read(); len(tokens) > 0 {
		t.Errorf("the other pluxy got the token at %v", tokens)
	}
	if s := p.node.Status(); s.Home.Address != atHome || len(s.Addresses) != 1 {
		t.Errorf("addresses that are not the home's left %+v, want the link as it was", s)
	}
	m.put(movedTo, at)
	s, err := p.node.Link(t.Context(), "192.168.1.30", "")
	if err != nil || s.State != management.LinkLinked || s.Home.Address != movedTo {
		t.Fatalf("Link at the home's new address: %+v, %v; want it linked there", s, err)
	}
	eventually(t, "the device is online at the new address", func() bool { return inUse(p.node) == movedTo })
	if d := list(t, p.home).Devices; len(d) != 1 || !d[0].LinkedAt.Equal(before.LinkedAt) || d[0].Match != before.Match {
		t.Errorf("the home lists %+v, want the same device as before: %+v", d, before)
	}
	restartNode(t, p, m.tune)
	eventually(t, "the restarted device is online at the new address", func() bool { return inUse(p.node) == movedTo })
}

func TestANewHomeAddressInterruptsAStalledConnection(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ stall, want string }{
		"checking the home":                   {WellKnown, movedTo},
		"opening the connection":              {connectPath, movedTo},
		"the new address refuses the upgrade": {connectPath, atHome},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			waiting, canceled := make(chan struct{}), make(chan struct{})
			var tried atomic.Bool
			var first, stopped sync.Once
			old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.stall {
					describeHome(w, r)
					return
				}
				first.Do(func() { close(waiting) })
				<-r.Context().Done()
				stopped.Do(func() { close(canceled) })
			}))
			t.Cleanup(old.Close)
			p, m, at := linkedThrough(t, atHome)
			newHome := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == WellKnown {
					time.Sleep(2 * graceFor)
				}
				if r.URL.Path == connectPath {
					tried.Store(true)
					if tc.want == atHome {
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					}
				}
				p.serving.Load().ServeHTTP(w, r)
			}))
			t.Cleanup(newHome.Close)
			m.lose(atHome)
			m.put(atHome, old.Listener.Addr().String())
			m.put(movedTo, newHome.Listener.Addr().String())
			select {
			case <-waiting:
			case <-time.After(5 * time.Second):
				t.Fatal("the device did not try the old address")
			}
			if tc.want == atHome {
				m.put(atHome, at)
			}
			if _, err := p.node.Link(t.Context(), movedTo, ""); err != nil {
				t.Fatal(err)
			}
			eventually(t, "the device is online at "+tc.want, func() bool { return inUse(p.node) == tc.want })
			if !tried.Load() {
				t.Fatal("the device skipped the new address")
			}
			select {
			case <-canceled:
			case <-time.After(2 * time.Second):
				t.Fatal("the request at the old address is still running")
			}
			if d := list(t, p.home).Devices; len(d) != 1 || !d[0].Online {
				t.Errorf("the home lists %+v, want one device online", d)
			}
		})
	}
}

func TestAnAddressGivenToADeviceOnlineIsForItsNextConnection(t *testing.T) {
	t.Parallel()
	p, m, at := linkedThrough(t, atHome)
	m.put(movedTo, at)
	if s, err := p.node.Link(t.Context(), movedTo, ""); err != nil || !online(p.node) || inUse(p.node) != atHome {
		t.Fatalf("Link while online: %+v, %v; want the connection kept", s, err)
	}
	m.lose(atHome)
	eventually(t, "the device is online at the address given", func() bool { return inUse(p.node) == movedTo })
}

func TestADeviceKeepsTheAddressesItMayNeed(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	l := &homeLink{Address: atHome}
	l.knowsItsAddress()
	junk := []management.HomeAddress{{URL: "http://127.0.0.1:7589"}, {URL: "http://0.0.0.0:7589"}, {URL: "http://:7589"}, {URL: "ftp://192.168.1.4"}, {URL: "http://user:pass@192.168.1.4"}, {URL: "http://[ff02::1]:7589"}, {URL: ""}}
	if l.learn(append(junk, listed(movedTo, movedTo)...)); len(l.Addresses) != 2 {
		t.Fatalf("it keeps %+v, want the listed address once and the one a person gave", l.Addresses)
	}
	names := &homeLink{Address: atHome}
	names.learn([]management.HomeAddress{{URL: "http://server.example.ts.net:80", Kind: management.AddressTailnet}, {URL: "https://server.example.ts.net", Kind: management.AddressTailnet}, {URL: "https://server.example.ts.net:8443", Kind: "new"}})
	if len(names.Addresses) != 3 {
		t.Errorf("it keeps %+v, want the three names", names.Addresses)
	}
	if l.learn(listed(movedTo)) {
		t.Error("the same list again counts as a change")
	}
	var once []string
	for i := range 6 {
		u := "http://192.168.7." + string(rune('1'+i)) + ":7589"
		once = append(once, u)
		l.learn(listed(u))
		l.used(u, management.AddressHome, at.Add(time.Duration(i)*time.Hour), true)
	}
	l.learn(nil)
	var kept []string
	for _, a := range l.Addresses {
		kept = append(kept, a.URL)
	}
	want := []string{once[5], once[4], once[3], once[2], once[1], atHome}
	if !slices.Equal(kept, want) {
		t.Errorf("a home that lists nothing leaves %v, want the address in use, the last four that worked and the one a person gave: %v", kept, want)
	}
	var many []string
	for i := range 40 {
		many = append(many, "http://192.168.8."+string(rune('1'+i/10))+string(rune('0'+i%10))+":7589")
	}
	l.learn(listed(many...))
	if n := len(l.Addresses); n > maxListed+maxRemembered+2 {
		t.Errorf("a home that lists 40 addresses leaves %d", n)
	}
}

func TestALinkMadeByAnOlderPluxyKeepsItsAddress(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	p.node.Stop()
	old := `{"home_id":"` + homeID + `","home_name":"server-x","name":"laptop","address":"` + p.srv.URL + `","token":"` + p.node.link.Token + `","core_id":"` + nodeID + `","match":"a-b-c","linked_at":"2026-01-01T00:00:00Z"}`
	if err := os.WriteFile(filepath.Join(p.nodeDir, "home-link.json"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	p.node = p.newNode(t)
	eventually(t, "the device is online", func() bool { return online(p.node) })
	if a := p.node.Status().Addresses; len(a) != 1 || a[0].URL != p.srv.URL || !a[0].Given || !a[0].InUse {
		t.Errorf("the device knows %+v, want the one address of its link", a)
	}
}
