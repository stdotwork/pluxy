package link

import (
	"bytes"
	"context"
	"io"
	"log"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
)

const otherID = "33333333333333333333333333333333"

func everyComputer() management.HomeComputers {
	traffic := management.ComputerTraffic{Requests: 3, Hourly: []int64{1, 2},
		Uses: []management.ComputerUse{
			{Provider: "pluxy/claude", Account: "work", KeyID: "k1", Label: "Codex", Requests: 2},
			{Provider: "pluxy/claude", Account: "play", KeyID: "k2", Label: "Codex", Requests: 1}},
		Running: []management.ComputerRequest{{ID: "r1", Model: "secret-model", Provider: "pluxy/claude", Account: "work", KeyID: "k1", Label: "Codex"}}}
	return management.HomeComputers{Hours: 2, Computers: []management.HomeComputer{
		{ID: homeID, Name: "server-x", Home: true, Online: true},
		{ID: nodeID, Name: "laptop", Online: true},
		{ID: otherID, Name: "attic", Traffic: traffic},
	}}
}

func siblings(t *testing.T, n *Node) management.HomeComputers {
	t.Helper()
	got, err := n.Computers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return got
}

type slowLog struct{ io.Writer }

func (l slowLog) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("link: connected to")) {
		time.Sleep(100 * time.Millisecond)
	}
	return l.Writer.Write(p)
}

func TestADeviceThatSaysItIsOnlineCanAskItsHome(t *testing.T) {
	old := log.Writer()
	log.SetOutput(slowLog{old})
	defer log.SetOutput(old)
	p := newPair(t)
	p.home.OnComputersAsk(everyComputer)
	p.approve(t, p.link(t).Match)
	if got := siblings(t, p.node); got.Why != "" || len(got.Computers) != 2 {
		t.Errorf("a device that is online sees %+v, want the home and attic", got)
	}
}

func TestADeviceSeesItsSiblingsWithoutTheirAccountsKeysOrModels(t *testing.T) {
	p := newPair(t)
	p.home.OnComputersAsk(everyComputer)
	p.approve(t, p.link(t).Match)

	got := siblings(t, p.node)
	if got.Why != "" || got.At.IsZero() || len(got.Computers) != 2 || !got.Computers[0].Home || got.Computers[1].Name != "attic" {
		t.Fatalf("the device sees %+v, want the home and attic, not itself", got)
	}
	traffic := got.Computers[1].Traffic
	if len(traffic.Uses) != 1 || traffic.Uses[0] != (management.ComputerUse{Provider: "pluxy/claude", Label: "Codex", Requests: 3}) {
		t.Errorf("attic's uses are %+v, want one of Codex with 3 requests and no account or key", traffic.Uses)
	}
	if len(traffic.Running) != 1 || traffic.Running[0] != (management.ComputerRequest{ID: "r1", Provider: "pluxy/claude", Label: "Codex"}) {
		t.Errorf("attic runs %+v, want no account, key or model", traffic.Running)
	}

	p.home.Stop()
	eventually(t, "the device notices its home is away", func() bool {
		return p.node.Status().Connection != management.ConnectionOnline
	})
	if got := siblings(t, p.node); got.Why != management.HomeComputersAway || len(got.Computers) != 2 {
		t.Errorf("with the home away the device sees %+v, want the last list, marked away", got)
	}
}

func TestADeviceWithChosenAccountsSeesNoSiblings(t *testing.T) {
	p := newPair(t)
	p.home.OnComputersAsk(everyComputer)
	p.approve(t, p.link(t).Match)
	if _, err := p.home.Limit(nodeID, &[]string{"work"}); err != nil {
		t.Fatal(err)
	}
	if got := siblings(t, p.node); got.Why != management.HomeComputersLimited || len(got.Computers) != 0 {
		t.Errorf("a limited device sees %+v, want nothing and why", got)
	}
}

func TestADeviceNeverAsksAHomeThatDoesNotSayItAnswers(t *testing.T) {
	p := newPair(t)
	p.home.OnComputersAsk(func() management.HomeComputers {
		t.Error("the device asked")
		return everyComputer()
	})
	p.approve(t, p.link(t).Match)
	p.node.mu.Lock()
	p.node.online.tellsComputers = false
	p.node.mu.Unlock()
	if got := siblings(t, p.node); got.Why != management.HomeComputersOlder || len(got.Computers) != 0 {
		t.Errorf("under an older home the device sees %+v, want nothing and why", got)
	}
}

func TestAnUnlinkedPluxyHasNoSiblings(t *testing.T) {
	if _, err := newPair(t).node.Computers(context.Background()); err != ErrNotLinked {
		t.Errorf("got %v, want ErrNotLinked", err)
	}
}

func slowComputers(t *testing.T) (*Node, <-chan struct{}, func()) {
	t.Helper()
	p := newPair(t)
	asked, answer := make(chan struct{}, 1), make(chan struct{})
	reply := sync.OnceFunc(func() { close(answer) })
	t.Cleanup(reply)
	p.home.OnComputersAsk(func() management.HomeComputers {
		asked <- struct{}{}
		<-answer
		return everyComputer()
	})
	p.approve(t, p.link(t).Match)
	return p.node, asked, reply
}

func askComputers(t *testing.T, n *Node, ctx context.Context) <-chan management.HomeComputers {
	t.Helper()
	result := make(chan management.HomeComputers, 1)
	go func() {
		got, err := n.Computers(ctx)
		if err != nil {
			t.Error(err)
		}
		result <- got
	}()
	return result
}

type waitingForComputers struct {
	context.Context
	waiting func()
}

func (c waitingForComputers) Done() <-chan struct{} {
	c.waiting()
	return c.Context.Done()
}

func TestComputersStillAnswersTheRemainingCaller(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		cancelSecond, timeout bool
	}{
		{name: "sender cancels"},
		{name: "second caller cancels", cancelSecond: true},
		{name: "sender times out", timeout: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			n, asked, reply := slowComputers(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			a, b := ctx, t.Context()
			if tc.cancelSecond {
				a, b = b, a
			}
			one := askComputers(t, n, a)
			select {
			case <-asked:
			case <-time.After(2 * time.Second):
				t.Fatal("home never got the request")
			}
			if tc.timeout {
				time.Sleep(time.Second)
			}
			waiting := make(chan struct{})
			two := askComputers(t, n, waitingForComputers{b, sync.OnceFunc(func() { close(waiting) })})
			select {
			case <-waiting:
			case <-time.After(2 * time.Second):
				t.Fatal("second caller never waited")
			}
			if !tc.timeout {
				cancel()
			}
			if tc.cancelSecond {
				one, two = two, one
			}
			if got := <-one; got.Why != management.HomeComputersAway {
				t.Errorf("caller that stopped waiting saw %q, want away", got.Why)
			}
			reply()
			if got := <-two; got.Why != "" || len(got.Computers) != 2 {
				t.Errorf("the home replied but the other caller saw %q and %d computers", got.Why, len(got.Computers))
			}
		})
	}
}

func TestComputersKeepsALateReplyAfterTimeout(t *testing.T) {
	n, asked, reply := slowComputers(t)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	got, err := n.Computers(ctx)
	if err != nil || ctx.Err() != context.DeadlineExceeded || got.Why != management.HomeComputersAway {
		t.Fatalf("waiting for a slow home: %q, %v, context %v", got.Why, err, ctx.Err())
	}
	select {
	case <-asked:
	case <-time.After(2 * time.Second):
		t.Fatal("home did not get the request")
	}
	n.mu.Lock()
	pending := n.computersAsk != nil
	n.mu.Unlock()
	if pending {
		t.Error("the last caller timed out but the request is still pending")
	}
	reply()
	eventually(t, "the late reply reaches the device", func() bool {
		n.mu.Lock()
		defer n.mu.Unlock()
		return !n.computers.got.IsZero()
	})
	if got := siblings(t, n); got.Why != "" || len(got.Computers) != 2 {
		t.Errorf("after the late reply the device saw %q and %d computers", got.Why, len(got.Computers))
	}
}

func TestComputersStopsWaitingWhenTheConnectionCloses(t *testing.T) {
	n, asked, _ := slowComputers(t)
	result := askComputers(t, n, t.Context())
	select {
	case <-asked:
	case <-time.After(2 * time.Second):
		t.Fatal("home never got the request")
	}
	n.Stop()
	select {
	case got := <-result:
		if got.Why != management.HomeComputersAway {
			t.Errorf("after disconnect the device saw %q, want away", got.Why)
		}
	case <-time.After(time.Second):
		t.Fatal("still waiting for a reply on a closed connection")
	}
}

func TestComputersCanStopWaitingBehindABusyWriter(t *testing.T) {
	for name, second := range map[string]bool{"sender cancels": true, "only caller times out": false} {
		t.Run(name, func(t *testing.T) {
			n, asked, reply := slowComputers(t)
			n.mu.Lock()
			p := n.online
			n.mu.Unlock()
			p.writeMu.Lock()
			unlock := sync.OnceFunc(p.writeMu.Unlock)
			defer unlock()

			var ctx context.Context
			var cancel context.CancelFunc
			if second {
				ctx, cancel = context.WithCancel(t.Context())
			} else {
				ctx, cancel = context.WithTimeout(t.Context(), 200*time.Millisecond)
			}
			defer cancel()
			pending := func(want int) {
				eventually(t, "callers share the request", func() bool {
					n.mu.Lock()
					defer n.mu.Unlock()
					return n.computersAsk != nil && n.computersAsk.waiters == want
				})
			}
			first := askComputers(t, n, ctx)
			pending(1)
			var other <-chan management.HomeComputers
			if second {
				other = askComputers(t, n, t.Context())
				pending(2)
				cancel()
			}
			<-ctx.Done()
			select {
			case got := <-first:
				if got.Why != management.HomeComputersAway {
					t.Errorf("canceled caller saw %q, want away", got.Why)
				}
			case <-time.After(300 * time.Millisecond):
				t.Error("sender still waiting on the busy writer after cancellation")
				unlock()
				<-first
			}
			unlock()
			if second {
				select {
				case <-asked:
				case <-time.After(time.Second):
					t.Fatal("remaining caller lost the request")
				}
				reply()
				if got := <-other; got.Why != "" || len(got.Computers) != 2 {
					t.Errorf("remaining caller saw %q and %d computers", got.Why, len(got.Computers))
				}
			} else {
				select {
				case <-asked:
					t.Error("home got a stale request after the only caller timed out")
				case <-time.After(100 * time.Millisecond):
				}
			}
		})
	}
}
