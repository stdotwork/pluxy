package link

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/stdotwork/pluxy/internal/manage/respond"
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

func describeHome(w http.ResponseWriter, _ *http.Request) {
	respond.JSON(w, http.StatusOK, management.Descriptor{CoreID: homeID, Name: "server-x", Link: management.LinkClosed})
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

func homeThatAnswersPingsWhenTold(connects *atomic.Int32, pings chan<- struct{}, answer <-chan struct{}) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+WellKnown, describeHome)
	mux.HandleFunc("GET "+connectPath, func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		connects.Add(1)
		var hello message
		if wsjson.Read(r.Context(), ws, &hello) != nil || wsjson.Write(r.Context(), ws, message{Type: msgHello, CoreID: homeID}) != nil {
			return
		}
		go func() {
			<-answer
			_ = wsjson.Write(r.Context(), ws, message{Type: msgPong})
		}()
		for {
			var m message
			if wsjson.Read(r.Context(), ws, &m) != nil {
				return
			}
			if m.Type == msgPing {
				pings <- struct{}{}
			}
		}
	})
	return mux
}

func TestAnAnsweredCheckKeepsTheConnectionWhenTheClockMoves(t *testing.T) {
	t.Parallel()
	for name, moved := range map[string]time.Duration{"back": -time.Hour, "ahead": time.Hour} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := newPair(t)
			p.approve(t, p.link(t).Match)
			var connects atomic.Int32
			var clock atomic.Int64
			pings, answer := make(chan struct{}, 8), make(chan struct{})
			restartNode(t, p, func(n *Node) {
				quickCheck(n)
				n.pong = 2 * time.Second
				n.now = func() time.Time { return time.Now().Add(time.Duration(clock.Load())) }
				p.serving.Store(homeThatAnswersPingsWhenTold(&connects, pings, answer))
			})
			eventually(t, "the device is online", func() bool { return online(p.node) })
			p.node.Nudge()
			<-pings
			clock.Store(int64(moved))
			p.node.Nudge()
			select {
			case <-pings:
			case <-time.After(300 * time.Millisecond):
			}
			close(answer)
			time.Sleep(p.node.pong + 500*time.Millisecond)
			if got := connects.Load(); got != 1 || !online(p.node) {
				t.Fatalf("the home answered, yet the device connected %d times and is online %v, want its one connection kept", got, online(p.node))
			}
		})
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
	revision := p.node.Status().SwitchRevision
	var wg sync.WaitGroup
	for range 100 {
		wg.Go(p.node.Nudge)
		wg.Go(func() {
			if !p.node.Reconnect(revision) {
				t.Error("could not retry the current disconnected link")
			}
		})
	}
	wg.Wait()
	eventually(t, "the device tries its home", func() bool { return home.count() > before })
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
	start := time.Now()
	for ; time.Since(start) < busy; calls++ {
		p.node.Nudge()
		time.Sleep(time.Millisecond)
	}
	got := home.count() - before
	if most := int(time.Since(start)/every) + 1; got < 2 || got > most {
		t.Fatalf("%d requests in %s made the device try its home %d times, want between 2 and %d", calls, busy, got, most)
	}
}

func TestNudgesAreSpacedByTheTimeAwakeOrAsleep(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		awake, wall time.Duration
		want        int
	}{
		{"soon after", time.Second, time.Second, 0},
		{"long after", nudgeEvery, nudgeEvery, 1},
		{"soon after, the clock set back", time.Second, -time.Hour, 0},
		{"long after, the clock set back", nudgeEvery, -time.Hour, 1},
		{"after a sleep that stopped the monotonic clock", time.Second, time.Hour, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := newNodeIn(t.TempDir(), Self{CoreID: nodeID})
			t.Cleanup(n.Stop)
			awake, wall := time.Minute, time.Now()
			n.awake, n.now = func() time.Duration { return awake }, func() time.Time { return wall }
			n.Nudge()
			<-n.nudge
			awake, wall = awake+tc.awake, wall.Add(tc.wall)
			n.Nudge()
			if got := len(n.nudge); got != tc.want {
				t.Fatalf("%d nudges got through, want %d", got, tc.want)
			}
		})
	}
}

func TestAPingWithoutAnAnswerEndsTheConnection(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	relay := halfopen.Listen(t, p.srv.Listener.Addr().String())
	p.srv.URL = "http://" + relay.Addr()
	p.approve(t, p.link(t).Match)
	restartNode(t, p, func(n *Node) { quickCheck(n); n.ping, n.answered = 200*time.Millisecond, time.Second })
	eventually(t, "the device is online", func() bool { return online(p.node) })
	first := *p.node.Status().Since
	time.Sleep(1500 * time.Millisecond)
	if since := *p.node.Status().Since; !since.Equal(first) {
		t.Fatalf("a home that answers its pings was left: online since %s, before %s", since, first)
	}
	relay.Freeze()
	eventually(t, "the device connects anew", func() bool { return online(p.node) && !p.node.Status().Since.Equal(first) })
}

func TestWakingUpStartsTheWaitsBetweenTriesAnew(t *testing.T) {
	t.Parallel()
	p, home := waitingOutABackoff(t, time.Millisecond)
	before := home.count()
	p.node.Woke()
	start := time.Now()
	eventually(t, "the device tries twice more", func() bool { return home.count() >= before+2 })
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("the second try came %s after waking, want about a second: a network takes a moment to come up", took)
	}
}

func TestADeviceKnowsHowFarItsClockIsFromItsHomes(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	for _, tc := range []struct{ ahead, want time.Duration }{{11 * time.Hour, 11 * time.Hour}, {-time.Hour, -time.Hour}, {20 * time.Second, 0}} {
		var got []time.Duration
		var mu sync.Mutex
		restartNode(t, p, func(n *Node) {
			n.now = func() time.Time { return time.Now().Add(tc.ahead) }
			n.OnLeases(func(string, []json.RawMessage, []string) {
				mu.Lock()
				defer mu.Unlock()
				got = append(got, n.ClockAheadOfHome())
				if off := time.Until(n.AtHome(n.now())).Abs(); off > time.Minute {
					t.Errorf("a time on a clock %s ahead is %s off once told in the home's time", tc.ahead, off)
				}
			})
		})
		p.home.Lend([]json.RawMessage{json.RawMessage(`{"id":"a"}`)}, nil, nil)
		eventually(t, "the leases arrive", func() bool { mu.Lock(); defer mu.Unlock(); return len(got) > 0 })
		mu.Lock()
		if got[0] != tc.want {
			t.Errorf("a clock %s ahead read as %s ahead, want %s", tc.ahead, got[0], tc.want)
		}
		mu.Unlock()
	}
}

func deviceAnHourAhead(t *testing.T) *pair {
	t.Helper()
	p := newPair(t)
	n := p.node
	n.now = func() time.Time { return time.Now().Add(time.Hour) }
	p.approve(t, p.link(t).Match)
	p.home.Lend(nil, nil, nil)
	eventually(t, "the device learns its home's clock", func() bool {
		return n.ClockAheadOfHome() == time.Hour
	})
	return p
}

func TestUnlinkForgetsTheHomesClock(t *testing.T) {
	p := deviceAnHourAhead(t)
	n := p.node
	check := func(when string, want time.Duration) {
		t.Helper()
		now := n.now()
		if got, shift := n.ClockAheadOfHome(), n.AtHome(now).Sub(now); got != want || shift != -want {
			t.Errorf("%s: ahead by %s, timestamps shift by %s, want %s and %s", when, got, shift, want, -want)
		}
	}

	restartHome(p)
	eventually(t, "the device reconnects to the same home", func() bool {
		return online(n) && list(t, p.home).Devices[0].Online
	})
	check("reconnected before fresh leases", time.Hour)
	n.mu.Lock()
	old := n.fromHome(n.online, n.link)[msgLeases]
	n.mu.Unlock()
	if _, err := n.Unlink(t.Context()); err != nil {
		t.Fatal(err)
	}
	check("unlinked", 0)

	p.home.Stop()
	p.home = NewHome(filepath.Join(t.TempDir(), "devices.json"), Self{CoreID: otherID, Name: "new home"})
	p.home.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	p.serveHome()
	if _, err := p.home.Open(0); err != nil {
		t.Fatal(err)
	}
	s, err := n.Link(t.Context(), p.srv.URL, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	p.approve(t, s.Match)
	check("linked to another home before its first leases", 0)
	late, err := json.Marshal(leasesMessage{Type: msgLeases, Now: time.Now().Add(-time.Hour).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	if err := old(t.Context(), late); err != nil {
		t.Fatal(err)
	}
	check("late leases from the previous home", 0)
	p.home.Lend(nil, nil, nil)
	eventually(t, "the device learns its new home's clock", func() bool {
		return n.ClockAheadOfHome() == -time.Hour
	})
	check("after the new home's leases", -time.Hour)
}

func TestFailedUnlinkKeepsTheHomesClock(t *testing.T) {
	p := deviceAnHourAhead(t)
	n := p.node
	n.mu.Lock()
	n.file = newLinkFile(filepath.Join(p.nodeDir, "home-link.json", "blocked"))
	n.mu.Unlock()
	if _, err := n.Unlink(t.Context()); err == nil {
		t.Fatal("unlink succeeded despite an invalid link path")
	}
	now := n.now()
	if n.Status().State != management.LinkLinked || n.ClockAheadOfHome() != time.Hour || !n.AtHome(now).Equal(now.Add(-time.Hour)) {
		t.Error("failed unlink lost the link or the home's clock")
	}
}
