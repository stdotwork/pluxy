package link

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/testenv/halfopen"
	"github.com/stdotwork/pluxy/management"
)

func countConnects(connects *atomic.Int32) func(http.Handler) http.Handler {
	return func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == connectPath {
				connects.Add(1)
			}
			h.ServeHTTP(w, r)
		})
	}
}

func restartNode(t *testing.T, p *pair, tune func(*Node)) {
	t.Helper()
	p.node.Stop()
	eventually(t, "the home sees the device leave", func() bool { return !list(t, p.home).Devices[0].Online })
	p.node = newNodeIn(p.nodeDir, Self{CoreID: nodeID, Name: "laptop", Version: "1.0.1", OS: "darwin"})
	tune(p.node)
	p.node.Start()
	t.Cleanup(p.node.Stop)
}

func online(n *Node) bool { return n.Status().Connection == management.ConnectionOnline }

func quickCheck(n *Node) { n.pong, n.settle, n.nudges = time.Second, 0, 300*time.Millisecond }

func TestANudgeReplacesAConnectionWhosePathDiedSilently(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	relay := halfopen.Listen(t, p.srv.Listener.Addr().String())
	p.srv.URL = "http://" + relay.Addr()
	p.approve(t, p.link(t).Match)
	var leases leaseLog
	restartNode(t, p, func(n *Node) { quickCheck(n); n.OnLeases(leases.record) })
	eventually(t, "the device is online", func() bool { return online(p.node) })

	relay.Freeze()
	p.home.Lend([]json.RawMessage{json.RawMessage(`{"id":"fresh"}`)}, nil, nil)
	time.Sleep(500 * time.Millisecond)
	if _, n := leases.last(); n != 0 || !online(p.node) {
		t.Fatalf("over a dead path the device has %d lease sets and is online %v, want none and still online", n, online(p.node))
	}
	start := time.Now()
	p.node.Nudge()
	for {
		if set, _ := leases.last(); len(set) == 1 && set[0] == `{"id":"fresh"}` {
			break
		}
		if time.Since(start) > 15*time.Second {
			t.Fatalf("no fresh leases %s after a nudge; the device says %+v", time.Since(start), p.node.Status())
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Logf("fresh leases %s after the nudge", time.Since(start).Round(time.Millisecond))
}

func TestANudgeLeavesAWorkingConnectionOpen(t *testing.T) {
	t.Parallel()
	var connects atomic.Int32
	p := newPairBehind(t, countConnects(&connects))
	p.approve(t, p.link(t).Match)
	restartNode(t, p, func(n *Node) { quickCheck(n); n.nudges = 1200 * time.Millisecond })
	eventually(t, "the device is online", func() bool { return online(p.node) })
	before := connects.Load()
	for range 2 {
		p.node.Nudge()
		time.Sleep(1300 * time.Millisecond)
	}
	if got := connects.Load(); got != before || !online(p.node) {
		t.Fatalf("after nudges the device connected %d more times and is online %v, want the same connection", got-before, online(p.node))
	}
}

func TestANudgeLeavesAConnectionJustMadeAlone(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	relay := halfopen.Listen(t, p.srv.Listener.Addr().String())
	p.srv.URL = "http://" + relay.Addr()
	p.approve(t, p.link(t).Match)
	restartNode(t, p, func(n *Node) { quickCheck(n); n.settle = time.Hour })
	eventually(t, "the device is online", func() bool { return online(p.node) })
	relay.Freeze()
	p.node.Nudge()
	time.Sleep(1300 * time.Millisecond)
	if !online(p.node) {
		t.Fatal("a nudge closed a connection that may still be receiving its first leases")
	}
}

type refusingHome struct {
	mu    sync.Mutex
	down  bool
	dials []time.Time
}

func (r *refusingHome) dial(ctx context.Context, network, address string) (net.Conn, error) {
	r.mu.Lock()
	r.dials = append(r.dials, time.Now())
	down := r.down
	r.mu.Unlock()
	if down {
		return nil, errors.New("the network is unreachable")
	}
	return new(net.Dialer).DialContext(ctx, network, address)
}

func (r *refusingHome) setDown(down bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.down = down
}

func (r *refusingHome) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.dials)
}

func waitingOutABackoff(t *testing.T, nudges time.Duration) (*pair, *refusingHome) {
	t.Helper()
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	home := &refusingHome{down: true}
	restartNode(t, p, func(n *Node) {
		quickCheck(n)
		n.nudges = nudges
		n.dialIP = home.dial
		n.resolve = func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		}
	})
	eventually(t, "the device waits 4 seconds for its next try", func() bool { return home.count() == 3 })
	time.Sleep(50 * time.Millisecond)
	return p, home
}

func TestANudgeEndsTheWaitBeforeTheNextTry(t *testing.T) {
	t.Parallel()
	p, home := waitingOutABackoff(t, 300*time.Millisecond)
	home.setDown(false)
	start := time.Now()
	p.node.Nudge()
	eventually(t, "the device is online", func() bool { return online(p.node) })
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("online %s after the nudge, want at once: the wait it was in lasts 4s", took)
	}
}

func TestABurstOfNudgesIsOneTry(t *testing.T) {
	t.Parallel()
	p, home := waitingOutABackoff(t, time.Hour)
	before := home.count()
	var wg sync.WaitGroup
	for range 200 {
		wg.Go(p.node.Nudge)
	}
	wg.Wait()
	time.Sleep(500 * time.Millisecond)
	if got := home.count() - before; got != 1 {
		t.Fatalf("200 requests at once made the device try its home %d times, want once", got)
	}
}

func TestABusyClientDoesNotHammerAnUnreachableHome(t *testing.T) {
	t.Parallel()
	const every, busy = 400 * time.Millisecond, 2 * time.Second
	p, home := waitingOutABackoff(t, every)
	before := home.count()
	calls := 0
	for end := time.Now().Add(busy); time.Now().Before(end); calls++ {
		p.node.Nudge()
		time.Sleep(time.Millisecond)
	}
	got := home.count() - before
	if most := int(busy/every) + 1; got < 2 || got > most {
		t.Fatalf("%d requests in %s made the device try its home %d times, want between 2 and %d", calls, busy, got, most)
	}
}
