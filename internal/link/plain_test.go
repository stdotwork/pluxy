package link

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
)

func TestLinkCallsGoOverPlainHTTPOnlyToTheHomeNetworkOrAnAddressANetworkEncrypts(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		host     string
		peers    []string
		answers  []string
		noMethod bool
		dialed   string
	}{
		"a tailnet peer's address":                                       {host: "100.100.5.5", peers: []string{"100.100.5.5"}, dialed: "100.100.5.5"},
		"a name that resolves to a tailnet peer":                         {host: "home.tail.test", peers: []string{"100.100.5.5"}, answers: []string{"100.100.5.5"}, dialed: "100.100.5.5"},
		"a name with a public address and a tailnet peer's":              {host: "home.tail.test", peers: []string{"100.100.5.5"}, answers: []string{"203.0.113.9", "100.100.5.5"}, dialed: "100.100.5.5"},
		"a home network address with no network method":                  {host: "192.168.1.20", noMethod: true, dialed: "192.168.1.20"},
		"a name that resolves to the home network":                       {host: "home.lan.test", answers: []string{"192.168.1.20"}, dialed: "192.168.1.20"},
		"a carrier-grade NAT address that is no tailnet peer":            {host: "100.64.9.9", peers: []string{"100.100.5.5"}},
		"a tailnet peer's address with no network method":                {host: "100.100.5.5", peers: []string{"100.100.5.5"}, noMethod: true},
		"a name that resolves to a carrier-grade NAT address":            {host: "home.tail.test", peers: []string{"100.100.5.5"}, answers: []string{"100.64.9.9"}},
		"a tailnet IPv6 peer's address":                                  {host: "fd7a:115c:a1e0::5", peers: []string{"fd7a:115c:a1e0::5"}, dialed: "fd7a:115c:a1e0::5"},
		"a tailnet IPv6 address that is no peer":                         {host: "fd7a:115c:a1e0::9", peers: []string{"fd7a:115c:a1e0::5"}},
		"a tailnet IPv6 peer's address with no network method":           {host: "fd7a:115c:a1e0::5", peers: []string{"fd7a:115c:a1e0::5"}, noMethod: true},
		"a name that resolves to a tailnet IPv6 address that is no peer": {host: "home.tail.test", peers: []string{"100.100.5.5"}, answers: []string{"fd7a:115c:a1e0::9"}},
		"a unique local address outside Tailscale's range":               {host: "fd00::5", noMethod: true, dialed: "fd00::5"},
		"a public address":                                               {host: "203.0.113.9", peers: []string{"100.100.5.5"}},
		"no host, which means this computer":                             {host: "", noMethod: true, dialed: "127.0.0.1"},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPair(t)
			f := &fakeNetwork{home: p.srv.Listener.Addr().String(), peers: c.peers, answers: map[string][][]string{c.host: {c.answers}}}
			n := p.node
			n.resolve, n.dialIP = f.resolve, f.dial
			if !c.noMethod {
				n.SetEncrypts(f.encrypts)
			}
			if _, err := p.home.Open(0); err != nil {
				t.Fatal(err)
			}
			_, port, _ := net.SplitHostPort(f.home)
			s, err := n.Link(context.Background(), "http://"+net.JoinHostPort(c.host, port), "laptop")
			dialed := f.dials()
			if c.dialed == "" {
				var he *HomeError
				if !errors.As(err, &he) || he.Code != "invalid_request" || he.Message != errPlainRefused.Error() || len(dialed) != 0 || len(list(t, p.home).Requests) != 0 {
					t.Fatalf("link: %+v, %v; dialed %v; want it refused before any connection, saying what to do", s, err, dialed)
				}
				return
			}
			if err != nil || s.State != management.LinkWaiting || len(dialed) == 0 {
				t.Fatalf("link: %+v, %v; dialed %v; want it waiting for the home", s, err, dialed)
			}
			for _, d := range dialed {
				if d != net.JoinHostPort(c.dialed, port) {
					t.Fatalf("dialed %v; want only %s", dialed, c.dialed)
				}
			}
		})
	}
}

func TestADeviceReconnectsWithItsTokenOnlyWhileANetworkMethodEncryptsTheHomesAddress(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	f := &fakeNetwork{home: p.srv.Listener.Addr().String(), peers: []string{"100.100.5.5"}}
	var running atomic.Bool
	running.Store(true)
	var mu sync.Mutex
	var conns []net.Conn
	n := p.node
	n.resolve = f.resolve
	n.dialIP = func(ctx context.Context, network, address string) (net.Conn, error) {
		c, err := f.dial(ctx, network, address)
		if err == nil {
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
		}
		return c, err
	}
	n.SetEncrypts(func(ctx context.Context, a netip.Addr) bool { return running.Load() && f.encrypts(ctx, a) })
	if _, err := p.home.Open(0); err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(f.home)
	s, err := n.Link(context.Background(), "http://"+net.JoinHostPort("100.100.5.5", port), "laptop")
	if err != nil {
		t.Fatal(err)
	}
	p.approve(t, s.Match)

	running.Store(false)
	before := len(f.dials())
	mu.Lock()
	for _, c := range conns {
		c.Close()
	}
	mu.Unlock()
	eventually(t, "the device says why it does not reconnect", func() bool {
		s := n.Status()
		return s.Connection != management.ConnectionOnline && s.LastError == errPlainRefused.Error()
	})
	if d := f.dials(); len(d) != before {
		t.Fatalf("dialed %v while no method encrypted the home's address", d[before:])
	}

	running.Store(true)
	deadline := time.Now().Add(15 * time.Second)
	for n.Status().Connection != management.ConnectionOnline {
		if time.Now().After(deadline) {
			t.Fatalf("not online again within 15s of Tailscale encrypting the address again: %+v", n.Status())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestALinkRequestWaitingForApprovalOutlivesATimeTheHomesAddressIsNotEncrypted(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	f := &fakeNetwork{home: p.srv.Listener.Addr().String(), peers: []string{"100.100.5.5"}}
	var encrypting atomic.Bool
	encrypting.Store(true)
	var refused atomic.Int32
	var mu sync.Mutex
	var conns []net.Conn
	var down bool
	n := p.node
	n.resolve = f.resolve
	n.dialIP = func(ctx context.Context, network, address string) (net.Conn, error) {
		c, err := f.dial(ctx, network, address)
		if err == nil {
			mu.Lock()
			if down {
				c.Close()
			} else {
				conns = append(conns, c)
			}
			mu.Unlock()
		}
		return c, err
	}
	n.SetEncrypts(func(ctx context.Context, a netip.Addr) bool {
		if !encrypting.Load() {
			refused.Add(1)
			return false
		}
		return f.encrypts(ctx, a)
	})
	if _, err := p.home.Open(0); err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(f.home)
	s, err := n.Link(context.Background(), "http://"+net.JoinHostPort("100.100.5.5", port), "laptop")
	if err != nil || s.State != management.LinkWaiting {
		t.Fatalf("link: %+v, %v", s, err)
	}

	encrypting.Store(false)
	mu.Lock()
	down = true
	for _, c := range conns {
		c.Close()
	}
	mu.Unlock()
	eventually(t, "the device asks the home again and is refused", func() bool { return refused.Load() > 0 })
	time.Sleep(300 * time.Millisecond)
	if s := n.Status(); s.State != management.LinkWaiting || s.Ended != nil {
		t.Fatalf("after a refused dial the request is %+v; want it still waiting for the home", s)
	}

	mu.Lock()
	down = false
	mu.Unlock()
	encrypting.Store(true)
	p.approve(t, s.Match)
}

func TestAnOpenLinkConnectionClosesAtItsNextPingOnceNoNetworkMethodEncryptsItsAddress(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	f := &fakeNetwork{home: p.srv.Listener.Addr().String(), peers: []string{"100.100.5.5"}}
	var encrypting atomic.Bool
	encrypting.Store(true)
	n := p.node
	n.ping = 100 * time.Millisecond
	n.resolve, n.dialIP = f.resolve, f.dial
	n.SetEncrypts(func(ctx context.Context, a netip.Addr) bool { return encrypting.Load() && f.encrypts(ctx, a) })
	if _, err := p.home.Open(0); err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(f.home)
	s, err := n.Link(context.Background(), "http://"+net.JoinHostPort("100.100.5.5", port), "laptop")
	if err != nil {
		t.Fatal(err)
	}
	p.approve(t, s.Match)
	eventually(t, "the device is online", func() bool {
		l := list(t, p.home)
		return n.Status().Connection == management.ConnectionOnline && len(l.Devices) == 1 && l.Devices[0].Online
	})

	encrypting.Store(false)
	before := len(f.dials())
	eventually(t, "the device closes its connection and says why", func() bool {
		s, l := n.Status(), list(t, p.home)
		return s.Connection != management.ConnectionOnline && s.LastError == errPlainRefused.Error() && !l.Devices[0].Online
	})
	time.Sleep(5 * n.ping)
	if s := n.Status(); s.Connection == management.ConnectionOnline || list(t, p.home).Devices[0].Online {
		t.Fatalf("online again while no method encrypts the home's address: %+v", s)
	}
	if d := f.dials(); len(d) != before {
		t.Fatalf("dialed %v while no method encrypted the home's address", d[before:])
	}

	encrypting.Store(true)
	deadline := time.Now().Add(15 * time.Second)
	for n.Status().Connection != management.ConnectionOnline {
		if time.Now().After(deadline) {
			t.Fatalf("not online again within 15s of Tailscale encrypting the address again: %+v", n.Status())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestAnOpenLinkConnectionOnTheHomeNetworkStaysOpenWithNoNetworkMethod(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	f := &fakeNetwork{home: p.srv.Listener.Addr().String()}
	n := p.node
	n.ping = 50 * time.Millisecond
	n.resolve, n.dialIP = f.resolve, f.dial
	n.SetEncrypts(func(context.Context, netip.Addr) bool { return false })
	if _, err := p.home.Open(0); err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(f.home)
	s, err := n.Link(context.Background(), "http://"+net.JoinHostPort("192.168.1.20", port), "laptop")
	if err != nil {
		t.Fatal(err)
	}
	p.approve(t, s.Match)
	eventually(t, "the device is online", func() bool { return n.Status().Connection == management.ConnectionOnline })
	since, dialed := n.Status().Since, len(f.dials())
	time.Sleep(10 * n.ping)
	if s := n.Status(); s.Connection != management.ConnectionOnline || !s.Since.Equal(*since) || len(f.dials()) != dialed {
		t.Fatalf("after ten pings: %+v, dialed %v; want the first connection still open", s, f.dials())
	}
}
