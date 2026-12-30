package link

import (
	"testing"

	"github.com/stdotwork/pluxy/management"
)

func TestSpendCancellationSurvivesAReconnect(t *testing.T) {
	p, network, at := linkedThrough(t, atHome)
	received := make(chan SpendRequest, 4)
	p.home.OnSpend(func(_ string, q SpendRequest) bool { received <- q; return true })
	origin := p.node.LinkGeneration()
	if !p.node.ReserveSpend(t.Context(), origin, SpendRequest{ID: "active", USD: .1}) {
		t.Fatal("reservation refused")
	}
	network.lose(atHome)
	eventually(t, "offline", func() bool { return p.node.Status().Connection == management.ConnectionOffline })
	network.put(atHome, at)
	p.node.Nudge()
	eventually(t, "reconnected", func() bool { return online(p.node) })
	if !p.node.ReserveSpend(t.Context(), origin, SpendRequest{ID: "active", Cancel: true}) {
		t.Fatal("cancel refused after reconnect")
	}
	if !p.node.ReserveSpend(t.Context(), origin, SpendRequest{ID: "next", USD: .1}) {
		t.Fatal("next reservation refused")
	}
	if len(received) != 3 {
		t.Fatalf("home received %d messages, want two holds and one cancellation", len(received))
	}
	<-received
	if q := <-received; !q.Cancel || q.ID != "active" {
		t.Fatal("home did not receive the cancellation")
	}
}
