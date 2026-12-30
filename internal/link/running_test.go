package link

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/stdotwork/pluxy/management"
)

func TestRunningRequestsBelongToTheCurrentConnection(t *testing.T) {
	p := newPair(t)
	token := approvedToken(t, p)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	updates := make(chan []management.ComputerRequest, 4)
	p.home.OnRunning(func(_ string, requests []management.ComputerRequest) { updates <- requests })
	report := func(ws *websocket.Conn, id string) {
		t.Helper()
		m := runningMessage{Type: msgRunning, Requests: []management.ComputerRequest{{ID: id, StartedAt: time.Now()}}}
		if err := wsjson.Write(ctx, ws, m); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-updates:
			if len(got) != 1 || got[0].ID != id {
				t.Fatalf("running update = %+v, want %s", got, id)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	first := connectWith(t, ctx, p, token)
	readHelloAck(t, ctx, first)
	old := p.home.connOf(nodeID)
	report(first, "old")

	rejected := dialWith(t, ctx, p, token)
	if err := wsjson.Write(ctx, rejected, message{Type: msgHello, CoreID: homeID}); err != nil {
		t.Fatal(err)
	}
	var reply message
	if err := wsjson.Read(ctx, rejected, &reply); err != nil || reply.Type != msgUnlinked {
		t.Fatalf("wrong ID got %+v, %v, want refusal", reply, err)
	}
	_ = rejected.CloseNow()
	if got := p.home.Running()[nodeID]; len(got) != 1 || got[0].ID != "old" {
		t.Fatalf("after a refused connection running = %+v, want old", got)
	}

	second := connectWith(t, ctx, p, token)
	readHelloAck(t, ctx, second)
	if got := p.home.Running()[nodeID]; len(got) != 0 {
		t.Errorf("the idle replacement inherited running requests %+v", got)
	}
	report(second, "new")
	p.home.takeRunning(old, nodeID, runningMessage{Type: msgRunning, Requests: []management.ComputerRequest{{ID: "late"}}})
	select {
	case got := <-updates:
		t.Errorf("the replaced connection sent a running update %+v", got)
	default:
	}
	_ = first.CloseNow()
	p.home.disconnected(nodeID, old)
	if got := p.home.Running()[nodeID]; len(got) != 1 || got[0].ID != "new" {
		t.Errorf("after the old connection closed running = %+v, want new", got)
	}
}

func TestSwitchDiscardsCachedAndLateRunningReports(t *testing.T) {
	p, network, _ := linkedThrough(t, atHome)
	n := p.node
	network.lose(atHome)
	eventually(t, "offline", func() bool { return n.Status().Connection == management.ConnectionOffline })
	old := n.LinkGeneration()
	n.SetRunning(old, []management.ComputerRequest{{ID: "cached"}})
	other := newPairWithHome(t, otherID, func(next http.Handler) http.Handler { return next })
	network.put(movedTo, other.srv.Listener.Addr().String())
	code := madeCode(t, other, 1, movedTo)
	if _, err := n.Switch(t.Context(), n.Status().SwitchRevision, code.Join, ""); err != nil {
		t.Fatal(err)
	}
	n.mu.Lock()
	if len(n.running) != 0 {
		t.Error("the new link inherited the previous running report")
	}
	n.mu.Unlock()
	n.SetRunning(n.LinkGeneration(), []management.ComputerRequest{{ID: "current"}})
	n.SetRunning(old, []management.ComputerRequest{{ID: "late"}})
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.running) != 1 || n.running[0].ID != "current" {
		t.Errorf("late report changed current requests to %+v", n.running)
	}
}
