package link

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/management"
)

func BenchmarkBusyDeviceReport(b *testing.B) {
	accounts := make([]management.DeviceAccount, 200)
	for i := range accounts {
		accounts[i] = management.DeviceAccount{ID: fmt.Sprint(i), Name: strings.Repeat("é", 128), Extension: "pluxy/codex", State: "cooling", Reason: strings.Repeat("x", 300)}
	}
	b.ReportAllocs()
	for b.Loop() {
		boundStatus(accounts, nil, nil, management.RoutingApplied, "0123456789abcdef")
	}
}

func BenchmarkSharedMap(b *testing.B) {
	var list management.HomeComputers
	list.Hours = 24
	for i := range 100 {
		c := everyComputer().Computers[2]
		c.ID = fmt.Sprintf("%032x", i+1)
		c.Traffic.Hourly = make([]int64, 24)
		list.Computers = append(list.Computers, c)
	}
	h := &Home{}
	h.OnComputersAsk(func() management.HomeComputers { return list })
	b.ReportAllocs()
	for b.Loop() {
		h.mapFor(nodeID)
	}
}

func TestSharedMapOmitsEachViewerAndRefreshes(t *testing.T) {
	t.Parallel()
	h := &Home{}
	calls := 0
	h.OnComputersAsk(func() management.HomeComputers { calls++; return everyComputer() })
	for _, id := range []string{nodeID, otherID, nodeID} {
		view := h.mapFor(id)
		if len(view.Computers) != 2 || view.Computers[1].ID == id {
			t.Fatalf("wrong computers for %s: %+v", id, view)
		}
		if id == nodeID && view.Computers[1].Traffic.Uses[0].Account != "" {
			t.Fatal("account in shared map")
		}
	}
	if calls != 1 {
		t.Fatalf("built %d maps", calls)
	}
	h.mapAt = h.mapAt.Add(-computersEvery)
	h.mapFor(nodeID)
	if calls != 2 {
		t.Fatal("map was not refreshed")
	}
}
