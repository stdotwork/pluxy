package link

import (
	"bytes"
	"context"
	"io"
	"log"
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
