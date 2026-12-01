package route

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type runningSet struct {
	on map[string]bool
}

func (s *runningSet) runs(extension string) bool { return s.on[extension] }

func extAccts(pairs ...string) []Account {
	var out []Account
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, Account{ID: pairs[i], Extension: pairs[i+1]})
	}
	return out
}

type countingCatalog struct {
	calls   atomic.Int32
	hold    atomic.Bool
	release chan struct{}
	ids     map[string]string
}

func newCountingCatalog() *countingCatalog {
	return &countingCatalog{release: make(chan struct{}), ids: map[string]string{}}
}

func (c *countingCatalog) read(_ context.Context, a Account, _ *protocol.Credential) (*protocol.ModelList, *llm.Error) {
	c.calls.Add(1)
	if c.hold.Load() {
		<-c.release
	}
	id := c.ids[a.ID]
	if id == "" {
		id = "m-" + a.ID
	}
	return &protocol.ModelList{Models: []protocol.Model{{ID: id}}}, nil
}

func (h *harness) listIDs(id string) []string {
	h.t.Helper()
	return modelIDs(h.r.AccountList(context.Background(), id))
}

func (h *harness) refreshing(id string) bool {
	h.r.lists.mu.Lock()
	defer h.r.lists.mu.Unlock()
	e := h.r.lists.entries[id]
	return e != nil && e.refreshing != nil
}

func TestRefreshDueSkipsAccountsWhoseProviderIsNotRunning(t *testing.T) {
	h := newHarness(t, Config{}, extAccts("a", "x", "b", "y")...)
	cat := newCountingCatalog()
	h.r.UseCatalog(cat.read)
	rs := &runningSet{on: map[string]bool{"x": true, "y": true}}
	h.r.UseRunning(rs.runs)
	h.listIDs("a")
	h.listIDs("b")
	if got := cat.calls.Load(); got != 2 {
		t.Fatalf("first reads = %d, want 2", got)
	}
	rs.on["y"] = false
	h.now = h.now.Add(catalogRefresh + catalogRefreshJitter)
	h.r.RefreshDue(context.Background())
	if got := cat.calls.Load(); got != 3 {
		t.Fatalf("reads after a due refresh with only x running = %d, want 3", got)
	}
	h.now = h.now.Add(catalogRefresh + catalogRefreshJitter)
	h.r.RefreshDue(context.Background())
	if got := cat.calls.Load(); got != 4 {
		t.Fatalf("reads after a second due refresh = %d, want 4: b must stay unread", got)
	}
	rs.on["y"] = true
	h.r.RefreshDue(context.Background())
	if got := cat.calls.Load(); got != 5 {
		t.Fatalf("reads once y runs = %d, want 5", got)
	}
}

func TestRefreshDueWithoutRunningFuncRefreshesEverything(t *testing.T) {
	h := newHarness(t, Config{}, extAccts("a", "x", "b", "y")...)
	cat := newCountingCatalog()
	h.r.UseCatalog(cat.read)
	h.listIDs("a")
	h.listIDs("b")
	h.now = h.now.Add(catalogRefresh + catalogRefreshJitter)
	h.r.RefreshDue(context.Background())
	if got := cat.calls.Load(); got != 4 {
		t.Fatalf("reads = %d, want 4", got)
	}
}

func TestListOfKeepsADueListWhileItsProviderIsNotRunning(t *testing.T) {
	h := newHarness(t, Config{}, extAccts("a", "x")...)
	cat := newCountingCatalog()
	h.r.UseCatalog(cat.read)
	rs := &runningSet{on: map[string]bool{"x": true}}
	h.r.UseRunning(rs.runs)
	if got := h.listIDs("a"); !slices.Equal(got, []string{"m-a"}) {
		t.Fatalf("first list = %v", got)
	}
	cat.ids["a"] = "changed"
	cat.hold.Store(true)
	rs.on["x"] = false
	h.now = h.now.Add(catalogRefresh + catalogRefreshJitter)
	if got := h.listIDs("a"); !slices.Equal(got, []string{"m-a"}) {
		t.Fatalf("list of a stopped provider = %v, want the kept list", got)
	}
	if h.refreshing("a") {
		t.Fatal("a refresh started for a provider that is not running")
	}
	if got := cat.calls.Load(); got != 1 {
		t.Fatalf("catalog reads = %d, want 1", got)
	}
	rs.on["x"] = true
	h.listIDs("a")
	if !h.refreshing("a") {
		t.Fatal("no refresh started once the provider runs")
	}
	close(cat.release)
	h.r.lists.mu.Lock()
	ch := h.r.lists.entries["a"].refreshing
	h.r.lists.mu.Unlock()
	if ch != nil {
		<-ch
	}
	if got := h.listIDs("a"); !slices.Equal(got, []string{"changed"}) {
		t.Fatalf("list after the refresh = %v, want [changed]", got)
	}
}

func TestListOfStillReadsFirstForAProviderThatIsNotRunning(t *testing.T) {
	h := newHarness(t, Config{}, extAccts("a", "x")...)
	cat := newCountingCatalog()
	h.r.UseCatalog(cat.read)
	h.r.UseRunning(func(string) bool { return false })
	if got := h.listIDs("a"); !slices.Equal(got, []string{"m-a"}) {
		t.Fatalf("first list = %v, want a first read even though nothing runs", got)
	}
	if got := cat.calls.Load(); got != 1 {
		t.Fatalf("catalog reads = %d, want 1", got)
	}
}

func TestQuotaRefreshReadsOnlyRunningProvidersAndEachAccountOnItsOwnClock(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategySoonestReset}, extAccts("a", "x", "b", "y")...)
	rd := &fakeReadings{read: func(string) (*protocol.Quota, *llm.Error) {
		return weeklyReading(h.now, day), nil
	}}
	h.r.UseReadings(rd)
	rs := &runningSet{on: map[string]bool{"x": true}}
	h.r.UseRunning(rs.runs)
	h.r.Refresh(context.Background())
	if !slices.Equal(rd.calls, []string{"a"}) {
		t.Fatalf("readings = %v, want only a's", rd.calls)
	}
	h.now = h.now.Add(time.Minute)
	rs.on["y"] = true
	h.r.Refresh(context.Background())
	if !slices.Equal(rd.calls, []string{"a", "b"}) {
		t.Fatalf("readings = %v, want b read as soon as its provider runs, a not again", rd.calls)
	}
	h.now = h.now.Add(defaultQuotaRefresh - time.Minute)
	h.r.Refresh(context.Background())
	if !slices.Equal(rd.calls, []string{"a", "b", "a"}) {
		t.Fatalf("readings = %v, want a read again after the interval, b not yet", rd.calls)
	}
	h.now = h.now.Add(time.Minute)
	h.r.Refresh(context.Background())
	if !slices.Equal(rd.calls, []string{"a", "b", "a", "b"}) {
		t.Fatalf("readings = %v, want b read again on its own clock", rd.calls)
	}
}

func blockedHarness(t *testing.T) (*harness, *fakeReadings, *runningSet) {
	t.Helper()
	h := newHarness(t, Config{}, extAccts("a", "x", "b", "x")...)
	rd := &fakeReadings{read: func(string) (*protocol.Quota, *llm.Error) {
		return windows(h.now, 0, 5*time.Hour, 0, 7*24*time.Hour), nil
	}}
	h.r.UseReadings(rd)
	rs := &runningSet{on: map[string]bool{"x": true}}
	h.r.UseRunning(rs.runs)
	h.on("a", quotaOut(5*time.Hour))
	h.runOK("m")
	return h, rd, rs
}

func TestCheckSkipsABlockWhoseProviderIsNotRunning(t *testing.T) {
	h, rd, rs := blockedHarness(t)
	rs.on["x"] = false
	h.now = h.now.Add(defaultCheckEvery)
	h.r.Check(context.Background())
	if len(rd.calls) != 0 {
		t.Fatalf("readings = %v, want none: a's provider is not running and nothing wanted a", rd.calls)
	}
	if got := h.healthOf("a"); got.State != HealthExhausted {
		t.Fatalf("a = %+v, want still exhausted", got)
	}
	rs.on["x"] = true
	h.now = h.now.Add(time.Minute)
	h.r.Check(context.Background())
	if !slices.Equal(rd.calls, []string{"a"}) {
		t.Fatalf("readings a minute after a's provider started = %v, want a's: a skipped probe must not wait a whole interval", rd.calls)
	}
	if got := h.healthOf("a"); got.State != HealthOK {
		t.Fatalf("a after its check = %+v, want ok", got)
	}
}

func TestCheckProbesAStoppedProviderWhenARequestWantedIt(t *testing.T) {
	h, rd, rs := blockedHarness(t)
	rs.on["x"] = false
	h.now = h.now.Add(defaultCheckEvery - time.Minute)
	h.runOK("m")
	h.now = h.now.Add(time.Minute)
	h.r.Check(context.Background())
	if !slices.Equal(rd.calls, []string{"a"}) {
		t.Fatalf("readings = %v, want a probed: a request met its block a minute ago", rd.calls)
	}
}

func TestCheckForgetsOldWants(t *testing.T) {
	h, rd, rs := blockedHarness(t)
	rs.on["x"] = false
	h.now = h.now.Add(defaultCheckEvery)
	h.runOK("m")
	h.now = h.now.Add(defaultCheckEvery + time.Second)
	h.r.Check(context.Background())
	if len(rd.calls) != 0 {
		t.Fatalf("readings = %v, want none: the request that wanted a was older than the check interval", rd.calls)
	}
	h.r.state.mu.Lock()
	left := len(h.r.state.wanted)
	h.r.state.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d old wants kept after a check, want none", left)
	}
}

func TestSavedListsSeedANewRouterWithoutReadingTheCatalog(t *testing.T) {
	key := func(a *Account) string { return a.ID + "/" + string(a.Settings) }
	h := newHarness(t, Config{}, accts("a", "b")...)
	cat := newCountingCatalog()
	h.r.UseCatalog(cat.read)
	h.listIDs("a")
	readAt := h.now
	h.now = h.now.Add(time.Minute)
	saved := h.r.SavedLists(key)
	if len(saved) != 1 || saved["a"].Key != "a/" || !saved["a"].At.Equal(readAt) || modelIDs(saved["a"].List)[0] != "m-a" {
		t.Fatalf("saved = %+v, want a's finished list read at %v", saved, readAt)
	}

	h2 := newHarness(t, Config{}, accts("a", "b")...)
	h2.now = h.now
	cat2 := newCountingCatalog()
	cat2.ids["a"] = "fresh"
	h2.r.UseCatalog(cat2.read)
	h2.r.SeedLists(saved, key)
	if got := h2.listIDs("a"); !slices.Equal(got, []string{"m-a"}) {
		t.Fatalf("seeded list = %v, want the saved one", got)
	}
	if got := cat2.calls.Load(); got != 0 {
		t.Fatalf("catalog reads = %d, want none for a seeded list", got)
	}
	h2.r.lists.mu.Lock()
	refreshAt := h2.r.lists.entries["a"].refreshAt
	h2.r.lists.mu.Unlock()
	if want := readAt.Add(catalogRefresh); !refreshAt.Equal(want) {
		t.Fatalf("refreshAt = %v, want %v from the time read", refreshAt, want)
	}
	if got := h2.r.SavedLists(key)["a"].At; !got.Equal(readAt) {
		t.Fatalf("saved again at %v, want the original read time %v", got, readAt)
	}
	if got := h2.listIDs("b"); !slices.Equal(got, []string{"m-b"}) {
		t.Fatalf("unsaved account list = %v, want a first read", got)
	}
	if got := cat2.calls.Load(); got != 1 {
		t.Fatalf("catalog reads = %d, want 1 for b", got)
	}
}

func TestSeedListsSkipsAChangedKeyAndKeepsExistingLists(t *testing.T) {
	list := func(id string) *protocol.ModelList { return &protocol.ModelList{Models: []protocol.Model{{ID: id}}} }
	saved := map[string]SavedList{
		"a": {Key: "old", At: time.Unix(1_700_000_000, 0), List: list("saved-a")},
		"b": {Key: "k", At: time.Unix(1_700_000_000, 0), List: list("saved-b")},
		"c": {Key: "k", At: time.Unix(1_700_000_000, 0), List: list("saved-c")},
	}
	key := func(a *Account) string {
		if a.ID == "a" {
			return "new"
		}
		return "k"
	}
	h := newHarness(t, Config{}, accts("a", "b", "c")...)
	cat := newCountingCatalog()
	h.r.UseCatalog(cat.read)
	h.listIDs("b")
	h.r.SeedLists(saved, key)
	if got := h.listIDs("a"); !slices.Equal(got, []string{"m-a"}) {
		t.Fatalf("a with a changed key = %v, want a fresh read", got)
	}
	if got := h.listIDs("b"); !slices.Equal(got, []string{"m-b"}) {
		t.Fatalf("b = %v, want its existing list kept", got)
	}
	if got := h.listIDs("c"); !slices.Equal(got, []string{"saved-c"}) {
		t.Fatalf("c = %v, want the seeded list", got)
	}
	if got := cat.calls.Load(); got != 2 {
		t.Fatalf("catalog reads = %d, want 2 (b and a)", got)
	}
}

func TestCarryListsKeepsTheTimeRead(t *testing.T) {
	key := func(a *Account) string { return a.ID }
	h := newHarness(t, Config{}, accts("a")...)
	cat := newCountingCatalog()
	h.r.UseCatalog(cat.read)
	h.listIDs("a")
	readAt := h.now
	h.now = h.now.Add(time.Minute)

	h2 := newHarness(t, Config{}, accts("a")...)
	h2.r.CarryLists(h.r, nil)
	if got := h2.r.SavedLists(key)["a"].At; !got.Equal(readAt) {
		t.Fatalf("carried list read at %v, want %v", got, readAt)
	}
}

func TestAFreshWantWakesTheBlockCheckOnce(t *testing.T) {
	s := NewState()
	now := time.Now()
	woke := func() bool {
		select {
		case <-s.Wakes():
			return true
		default:
			return false
		}
	}
	s.want("a", now)
	if !woke() {
		t.Fatal("a first want did not wake the block check")
	}
	s.want("a", now.Add(time.Minute))
	if woke() {
		t.Fatal("a second want within the check interval woke the block check again")
	}
	s.want("a", now.Add(time.Minute+defaultCheckEvery+time.Second))
	if !woke() {
		t.Fatal("a want after the interval did not wake the block check")
	}
}

func TestARequestForAModelMissingFromAStoppedProvidersDueListReadsItAgain(t *testing.T) {
	h := newHarness(t, Config{}, extAccts("a", "x")...)
	cat := newCountingCatalog()
	h.r.UseCatalog(cat.read)
	rs := &runningSet{on: map[string]bool{"x": true}}
	h.r.UseRunning(rs.runs)
	if got := h.listIDs("a"); !slices.Equal(got, []string{"m-a"}) {
		t.Fatalf("first list = %v", got)
	}
	cat.ids["a"] = "added-upstream"
	rs.on["x"] = false
	if evs := h.run(h.req("added-upstream")); evs[len(evs)-1].Type != llm.EventError {
		t.Fatalf("a request for a model missing from a fresh list = %+v, want refused", evs[len(evs)-1])
	}
	if got := cat.calls.Load(); got != 1 {
		t.Fatalf("catalog reads after a request for a model missing from a fresh list = %d, want 1", got)
	}
	h.now = h.now.Add(catalogRefresh + catalogRefreshJitter)
	h.runOK("added-upstream")
	if got := cat.calls.Load(); got != 2 {
		t.Fatalf("catalog reads = %d, want 2: the due list read once more for the request", got)
	}
}
