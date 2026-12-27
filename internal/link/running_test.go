package link

import (
	"context"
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
