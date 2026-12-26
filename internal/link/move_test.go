package link

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
)

type fakeNetwork struct {
	home    string
	peers   []string
	answers map[string][][]string

	mu       sync.Mutex
	resolved map[string]int
	dialed   []string
}

func (f *fakeNetwork) resolve(_ context.Context, host string) ([]netip.Addr, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	answers := f.answers[host]
	if len(answers) == 0 {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	if f.resolved == nil {
		f.resolved = map[string]int{}
	}
	answer := answers[min(f.resolved[host], len(answers)-1)]
	f.resolved[host]++
	var out []netip.Addr
	for _, a := range answer {
		out = append(out, netip.MustParseAddr(a))
	}
	return out, nil
}

func (f *fakeNetwork) dial(ctx context.Context, network, address string) (net.Conn, error) {
	f.mu.Lock()
	f.dialed = append(f.dialed, address)
	f.mu.Unlock()
	var d net.Dialer
	return d.DialContext(ctx, network, f.home)
}

func (f *fakeNetwork) encrypts(_ context.Context, a netip.Addr) bool {
	return slices.Contains(f.peers, a.String())
}

func (f *fakeNetwork) dials() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.dialed)
}

func linkedAt(t *testing.T, host string, f *fakeNetwork, encrypts bool) (*Node, *atomic.Int32) {
	t.Helper()
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	var moves atomic.Int32
	p.home.OnMove(func(_, _ string, _ json.RawMessage) (string, error) {
		moves.Add(1)
		return "acct", nil
	})
	f.home = p.srv.Listener.Addr().String()
	_, port, _ := net.SplitHostPort(f.home)
	n := p.node
	n.resolve, n.dialIP = f.resolve, f.dial
	if encrypts {
		n.SetEncrypts(f.encrypts)
	}
	n.mu.Lock()
	moved := *n.link
	moved.Address, moved.Addresses = "http://"+net.JoinHostPort(host, port), nil
	n.link = &moved
	n.mu.Unlock()
	return n, &moves
}

func homeOf(n *Node) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.link.HomeID
}

func TestAMoveIsSentOnlyToTheHomeItWasStartedFor(t *testing.T) {
	n, moves := linkedAt(t, "", &fakeNetwork{}, false)
	if _, err := n.MoveAccount(context.Background(), "the-home-before", "m1", json.RawMessage(`{}`)); !errors.Is(err, ErrNotLinked) || !MoveRefused(err) || HomeDeclinedMove(err) {
		t.Fatalf("a move started for another home: %v, want it not sent", err)
	}
	if n := moves.Load(); n != 0 {
		t.Fatalf("the home linked now took %d accounts meant for the one before", n)
	}
}

func TestAMoveGoesOverPlainHTTPOnlyToThisComputerOrAnAddressANetworkEncrypts(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		host     string
		peers    []string
		answers  [][]string
		noMethod bool
		dialed   string
	}{
		"a name that resolves to a tailnet peer":                          {host: "home.tail.test", peers: []string{"100.100.5.5"}, answers: [][]string{{"100.100.5.5"}}, dialed: "100.100.5.5"},
		"a name that resolves to a tailnet peer's IPv6 address":           {host: "home.tail.test", peers: []string{"fd7a:115c:a1e0::5"}, answers: [][]string{{"fd7a:115c:a1e0::5"}}, dialed: "fd7a:115c:a1e0::5"},
		"a name that resolves to this computer":                           {host: "home.tail.test", answers: [][]string{{"127.0.0.1"}}, dialed: "127.0.0.1"},
		"a tailnet peer's address":                                        {host: "100.100.5.5", peers: []string{"100.100.5.5"}, dialed: "100.100.5.5"},
		"no host, which means this computer":                              {host: "", dialed: "127.0.0.1"},
		"a name that resolves to a tailnet peer's IPv4-mapped address":    {host: "home.tail.test", peers: []string{"100.100.5.5"}, answers: [][]string{{"::ffff:100.100.5.5"}}, dialed: "100.100.5.5"},
		"a name with a home network address and a tailnet peer's":         {host: "home.tail.test", peers: []string{"100.100.5.5"}, answers: [][]string{{"192.168.1.20", "100.100.5.5"}}, dialed: "100.100.5.5"},
		"a name that resolves to the home network":                        {host: "home.tail.test", peers: []string{"100.100.5.5"}, answers: [][]string{{"192.168.1.20"}}},
		"a home network address":                                          {host: "192.168.1.20", peers: []string{"100.100.5.5"}},
		"a carrier-grade NAT address that is no tailnet peer":             {host: "100.64.9.9", peers: []string{"100.100.5.5"}},
		"a tailnet peer's address with no network method":                 {host: "100.100.5.5", peers: []string{"100.100.5.5"}, noMethod: true},
		"a name whose answer turns to the home network before it is sent": {host: "home.tail.test", peers: []string{"100.100.5.5"}, answers: [][]string{{"100.100.5.5"}, {"192.168.1.20"}}},
	} {
		t.Run(name, func(t *testing.T) {
			f := &fakeNetwork{peers: c.peers, answers: map[string][][]string{"home.tail.test": c.answers}}
			n, moves := linkedAt(t, c.host, f, !c.noMethod)
			id, err := n.MoveAccount(context.Background(), homeOf(n), "m1", json.RawMessage(`{}`))
			dialed := f.dials()
			if c.dialed == "" {
				if !errors.Is(err, ErrMoveUnsafe) || len(dialed) != 0 || moves.Load() != 0 {
					t.Fatalf("move: %q, %v; dialed %v, the home took %d; want it refused before any connection", id, err, dialed, moves.Load())
				}
				return
			}
			_, port, _ := net.SplitHostPort(f.home)
			if err != nil || id != "acct" || moves.Load() != 1 || !slices.Equal(dialed, []string{net.JoinHostPort(c.dialed, port)}) {
				t.Fatalf("move: %q, %v; dialed %v, the home took %d; want it sent to %s only", id, err, dialed, moves.Load(), c.dialed)
			}
		})
	}
}

func TestEachMoveChecksTheAddressAgainOnANewConnection(t *testing.T) {
	f := &fakeNetwork{peers: []string{"100.100.5.5"}, answers: map[string][][]string{"home.tail.test": {{"100.100.5.5"}}}}
	n, moves := linkedAt(t, "home.tail.test", f, true)
	for _, move := range []string{"m1", "m2"} {
		if _, err := n.MoveAccount(context.Background(), homeOf(n), move, json.RawMessage(`{}`)); err != nil {
			t.Fatalf("move %s: %v", move, err)
		}
	}
	if d := f.dials(); len(d) != 2 || moves.Load() != 2 {
		t.Fatalf("two moves dialed %v and the home took %d; want a new, checked connection for each", d, moves.Load())
	}
}

func TestAMoveIsRefusedBeforeItStartsWhereItWouldBeRefusedAtTheDial(t *testing.T) {
	f := &fakeNetwork{peers: []string{"100.100.5.5"}, answers: map[string][][]string{
		"home.tail.test": {{"100.100.5.5"}},
		"localhost":      {{"127.0.0.1", "::1"}},
		"lan.test":       {{"192.168.1.20"}},
	}}
	n, _ := linkedAt(t, "home.tail.test", f, true)
	ctx := context.Background()
	for address, want := range map[string]error{
		"http://home.tail.test:7589":    nil,
		"http://100.100.5.5:7589":       nil,
		"http://127.0.0.1:7589":         nil,
		"http://[::1]:7589":             nil,
		"http://localhost:7589":         nil,
		"https://192.168.1.20:7589":     nil,
		"https://home.example.net":      nil,
		"http://192.168.1.20:7589":      ErrMoveUnsafe,
		"http://lan.test:7589":          ErrMoveUnsafe,
		"http://10.0.0.5:7589":          ErrMoveUnsafe,
		"http://100.64.9.9:7589":        ErrMoveUnsafe,
		"http://[fd7a:115c:a1e0::9]:80": ErrMoveUnsafe,
		"http://8.8.8.8:7589":           ErrMoveUnsafe,
		"ftp://100.100.5.5":             ErrMoveUnsafe,
		"not a url":                     ErrMoveUnsafe,
	} {
		if err := n.MoveSafe(ctx, address); !errors.Is(err, want) || (want == nil) != (err == nil) {
			t.Errorf("MoveSafe(%q) = %v, want %v", address, err, want)
		}
	}
	if err := n.MoveSafe(ctx, "http://nowhere.test:7589"); err == nil || errors.Is(err, ErrMoveUnsafe) || !errors.Is(err, ErrUnreachable) {
		t.Errorf("MoveSafe for a name that does not resolve = %v, want the home unreachable", err)
	}
	if d := f.dials(); len(d) != 0 {
		t.Errorf("checking a move dialed %v", d)
	}
}

func TestOnlyAnAnswerFromTheHomesPluxyThatKeptNothingEndsAMove(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		want bool
	}{
		"not linked":            {ErrNotLinked, true},
		"unsafe address":        {ErrMoveUnsafe, true},
		"conflict":              {&HomeError{Code: "conflict", Status: 409, Shaped: true}, true},
		"invalid request":       {&HomeError{Code: "invalid_request", Status: 400, Shaped: true}, true},
		"unknown device":        {&HomeError{Code: "unauthorized", Status: 401, Shaped: true}, true},
		"forbidden, plain":      {&HomeError{Code: "unexpected", Status: 403}, true},
		"no such route, plain":  {&HomeError{Code: "unexpected", Status: 404}, true},
		"too large, plain":      {&HomeError{Code: "unexpected", Status: 413}, true},
		"rate limited, shaped":  {&HomeError{Code: "rate_limited", Status: 429, Shaped: true}, true},
		"bad request, plain":    {&HomeError{Code: "unexpected", Status: 400}, false},
		"internal":              {&HomeError{Code: "internal", Status: 500, Shaped: true}, false},
		"bad gateway, plain":    {&HomeError{Code: "unexpected", Status: 502}, false},
		"empty reply":           {&HomeError{Code: "unexpected", Status: 200}, false},
		"no answer":             {homeUnreachable(errors.New("connection reset by peer")), false},
		"not reached":           {markNotSent(homeUnreachable(errors.New("connection refused"))), true},
		"an answer cut too big": {&HomeError{Code: "unexpected"}, false},
	} {
		if got := MoveRefused(c.err); got != c.want {
			t.Errorf("%s: MoveRefused = %v, want %v", name, got, c.want)
		}
	}
}

func TestOnlyTheHomesOwnRefusalEndsAMoveSentAgain(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		want bool
	}{
		"conflict":                {&HomeError{Code: "conflict", Status: 409, Shaped: true}, true},
		"invalid request":         {&HomeError{Code: "invalid_request", Status: 400, Shaped: true}, true},
		"not linked":              {ErrNotLinked, false},
		"unsafe address":          {ErrMoveUnsafe, false},
		"unknown device":          {&HomeError{Code: "unauthorized", Status: 401, Shaped: true}, false},
		"blocked":                 {&HomeError{Code: "blocked", Status: 403, Shaped: true}, false},
		"no such route, plain":    {&HomeError{Code: "unexpected", Status: 404}, false},
		"too large":               {&HomeError{Code: "too_large", Status: 413, Shaped: true}, false},
		"rate limited":            {&HomeError{Code: "rate_limited", Status: 429, Shaped: true}, false},
		"conflict, plain":         {&HomeError{Code: "unexpected", Status: 409}, false},
		"bad request, plain":      {&HomeError{Code: "unexpected", Status: 400}, false},
		"409 with another code":   {&HomeError{Code: "busy", Status: 409, Shaped: true}, false},
		"internal":                {&HomeError{Code: "internal", Status: 500, Shaped: true}, false},
		"no answer":               {homeUnreachable(errors.New("connection reset by peer")), false},
		"not reached":             {markNotSent(homeUnreachable(errors.New("connection refused"))), false},
		"an answer naming no one": {&HomeError{Code: "unexpected", Status: 200}, false},
	} {
		if got := HomeDeclinedMove(c.err); got != c.want {
			t.Errorf("%s: HomeDeclinedMove = %v, want %v", name, got, c.want)
		}
	}
}

func answersOnlyWhoItIs(ctx context.Context, network, _ string) (net.Conn, error) {
	client, home := net.Pipe()
	go func() {
		defer home.Close()
		from := bufio.NewReader(home)
		if r, err := http.ReadRequest(from); err != nil || r.URL.Path != WellKnown {
			return
		}
		w := httptest.NewRecorder()
		describeHome(w, nil)
		reply := w.Result()
		reply.ContentLength = int64(w.Body.Len())
		_ = reply.Write(home)
		_, _ = http.ReadRequest(from)
	}()
	return client, nil
}

func TestAMoveThatSentNothingIsRefusedAndOneThatReachedTheHomeIsNot(t *testing.T) {
	t.Parallel()
	refused := errors.New("connect: connection refused")
	for name, c := range map[string]struct {
		host    string
		answers [][]string
		resolve func(ctx context.Context, host string) ([]netip.Addr, error)
		dial    func(ctx context.Context, network, address string) (net.Conn, error)
		notSent bool
	}{
		"a name that does not resolve":                {host: "nowhere.test", notSent: true},
		"a name that stops resolving after the check": {host: "home.tail.test", answers: [][]string{{"127.0.0.1"}}, resolve: stopsResolving(), notSent: true},
		"a dial that never connects":                  {host: "home.tail.test", answers: [][]string{{"127.0.0.1"}}, dial: func(context.Context, string, string) (net.Conn, error) { return nil, refused }, notSent: true},
		"a connection that is lost before the reply":  {host: "home.tail.test", answers: [][]string{{"127.0.0.1"}}, dial: answersOnlyWhoItIs},
	} {
		t.Run(name, func(t *testing.T) {
			f := &fakeNetwork{answers: map[string][][]string{"home.tail.test": c.answers}}
			n, moves := linkedAt(t, c.host, f, false)
			if c.resolve != nil {
				n.resolve = c.resolve
			}
			if c.dial != nil {
				n.dialIP = c.dial
			}
			_, err := n.MoveAccount(context.Background(), homeOf(n), "m1", json.RawMessage(`{}`))
			if err == nil || moves.Load() != 0 {
				t.Fatalf("move: %v, the home took %d; want a failure and nothing taken", err, moves.Load())
			}
			if got := MoveRefused(err); got != c.notSent {
				t.Errorf("MoveRefused(%v) = %v, want %v", err, got, c.notSent)
			}
			if got := NotSent(err); got != c.notSent {
				t.Errorf("NotSent(%v) = %v, want %v", err, got, c.notSent)
			}
			if !errors.Is(err, ErrUnreachable) {
				t.Errorf("move error %v does not say the home cannot be reached", err)
			}
			if HomeDeclinedMove(err) {
				t.Errorf("HomeDeclinedMove(%v) = true: a move sent again stays pending", err)
			}
		})
	}
}

func stopsResolving() func(ctx context.Context, host string) ([]netip.Addr, error) {
	var calls atomic.Int32
	return func(_ context.Context, host string) ([]netip.Addr, error) {
		if calls.Add(1) == 1 {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		}
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
}

func TestAMoveToAnHTTPSHomeThatNeverConnectsSentNothing(t *testing.T) {
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	closed := httptest.NewUnstartedServer(http.NotFoundHandler())
	closed.Start()
	address := closed.Listener.Addr().String()
	closed.Close()
	n := p.node
	n.mu.Lock()
	moved := *n.link
	moved.Address, moved.Addresses = "https://"+address, nil
	n.link = &moved
	n.mu.Unlock()
	_, err := n.MoveAccount(context.Background(), homeOf(n), "m1", json.RawMessage(`{}`))
	if err == nil || !NotSent(err) || !MoveRefused(err) || HomeDeclinedMove(err) || !errors.Is(err, ErrUnreachable) {
		t.Fatalf("move to an https home nothing listens at: %v; want it refused as not sent", err)
	}
}
