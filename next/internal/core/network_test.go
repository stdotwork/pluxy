package core

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/tailscale/tailscaletest"
)

func TestTheAddressesTheHomeGivesReuseTheTailscaleReadingTheyAlreadyHave(t *testing.T) {
	f := tailscaletest.New(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)})
	getenv := func(string) string { return f.Program }
	ms := networkMethods(filepath.Join(t.TempDir(), "config.json"), getenv, func() (string, bool) { return "100.64.0.1:7589", false }, nil, t.Logf, nil)
	statusReads := func() int {
		n := 0
		for _, c := range f.Calls() {
			if slices.Equal(c, []string{"status", "--json"}) {
				n++
			}
		}
		return n
	}
	first := ms.ForDevices(context.Background(), addressesReused)
	if !first.Reachable {
		t.Fatalf("the home gives %+v; want its tailnet address", first)
	}
	read := statusReads()
	time.Sleep(1200 * time.Millisecond)
	second := ms.ForDevices(context.Background(), addressesReused)
	if !second.Reachable {
		t.Fatalf("the home gives %+v; want its tailnet address", second)
	}
	if got := statusReads(); got != read {
		t.Fatalf("a listing 1.2 s after the last one ran tailscale status %d more times; want none, as the reading is under %s old", got-read, addressesReused)
	}
}
