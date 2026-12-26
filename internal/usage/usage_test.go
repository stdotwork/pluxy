package usage

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func i64(n int64) *int64 { return &n }

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newTestStore(t *testing.T, maxEvents int, maxAge time.Duration) (*Store, *clock) {
	t.Helper()
	c := &clock{t: time.Date(2026, 11, 9, 12, 0, 30, 0, time.UTC)}
	s, err := Open(Options{})
	if err != nil {
		t.Fatal(err)
	}
	s.now = c.now
	s.SetLimits(maxEvents, maxAge)
	return s, c
}

func seqs(p Page) []uint64 {
	var out []uint64
	for _, e := range p.Events {
		out = append(out, e.Seq)
	}
	return out
}

func TestTokensOf(t *testing.T) {
	got := TokensOf(&llm.Usage{InputTokens: i64(10), OutputTokens: i64(5), ReasoningTokens: i64(2), CachedInputTokens: i64(4)})
	if *got.Input != 10 || *got.Output != 5 || *got.Reasoning != 2 || *got.Cached != 4 || got.CacheWrite != nil || *got.Total != 15 {
		t.Fatalf("got %+v", got)
	}
	if got := TokensOf(&llm.Usage{OutputTokens: i64(3)}); got.Input != nil || *got.Total != 3 {
		t.Fatalf("output only: %+v", got)
	}
	if got := TokensOf(nil); got != (Tokens{}) {
		t.Fatalf("nil: %+v", got)
	}
	if got := TokensOf(&llm.Usage{CachedInputTokens: i64(1)}); got.Total != nil {
		t.Fatalf("no input or output reported, yet a total: %+v", got)
	}
}

func TestStoreKeepsWhatItIsAskedAndDropsTheOldest(t *testing.T) {
	s, c := newTestStore(t, 3, time.Hour)
	for i := range 5 {
		s.Add(Event{Timestamp: c.now(), Model: fmt.Sprint("m", i)})
	}
	p := s.Events(Filter{}, 0, 100)
	if got := fmt.Sprint(seqs(p)); got != "[3 4 5]" || !p.Lost || p.Next != 5 || p.More {
		t.Fatalf("events %s, lost %v, next %d, more %v", got, p.Lost, p.Next, p.More)
	}
	if again := s.Events(Filter{}, 0, 100); fmt.Sprint(seqs(again)) != "[3 4 5]" {
		t.Fatalf("a second read sees %v: reading removed events", seqs(again))
	}
	p = s.Events(Filter{}, 3, 1)
	if fmt.Sprint(seqs(p)) != "[4]" || !p.More || p.Lost || p.Next != 4 {
		t.Fatalf("page after 3: %+v", p)
	}
	p = s.Events(Filter{}, 5, 10)
	if len(p.Events) != 0 || p.Next != 5 || p.Lost || p.More {
		t.Fatalf("nothing newer: %+v", p)
	}
	if sum := s.Summarize(Filter{}, time.Minute, 1); sum.Evicted != 2 || sum.Requests != 3 {
		t.Fatalf("evicted %d, requests %d", sum.Evicted, sum.Requests)
	}
}

func TestStoreDropsEventsOlderThanItsAgeLimit(t *testing.T) {
	s, c := newTestStore(t, 100, time.Minute)
	s.Add(Event{Timestamp: c.now()})
	c.add(40 * time.Second)
	s.Add(Event{Timestamp: c.now()})
	c.add(30 * time.Second)
	if got := fmt.Sprint(seqs(s.Events(Filter{}, 0, 10))); got != "[2]" {
		t.Fatalf("events %s", got)
	}
	c.add(time.Hour)
	p := s.Events(Filter{}, 0, 10)
	if len(p.Events) != 0 || !p.Lost {
		t.Fatalf("all expired: %+v", p)
	}
}

func TestStoreLimitsChange(t *testing.T) {
	s, c := newTestStore(t, 10, time.Hour)
	for range 10 {
		s.Add(Event{Timestamp: c.now()})
	}
	s.SetLimits(4, time.Hour)
	if got := fmt.Sprint(seqs(s.Events(Filter{}, 0, 100))); got != "[7 8 9 10]" {
		t.Fatalf("after lowering: %s", got)
	}
	s.SetLimits(6, time.Hour)
	for range 3 {
		s.Add(Event{Timestamp: c.now()})
	}
	if got := fmt.Sprint(seqs(s.Events(Filter{}, 0, 100))); got != "[8 9 10 11 12 13]" {
		t.Fatalf("after raising: %s", got)
	}
	s.SetLimits(MaxMaxEvents*2, 0)
	if s.maxEvents != MaxMaxEvents || s.maxAge != DefaultMaxAge {
		t.Fatalf("limits %d %v", s.maxEvents, s.maxAge)
	}
}

func TestSummarize(t *testing.T) {
	s, c := newTestStore(t, 100, time.Hour)
	add := func(ago time.Duration, model, provider, account, key string, failed bool, latency int64, in, out int64) {
		e := Event{Timestamp: c.now().Add(-ago), Model: model, Provider: provider, Account: account, KeyID: key,
			Failed: failed, LatencyMS: latency}
		if in >= 0 {
			e.Tokens = TokensOf(&llm.Usage{InputTokens: i64(in), OutputTokens: i64(out), ReasoningTokens: i64(1)})
		}
		s.Add(e)
	}
	add(5*time.Minute, "gpt", "p/openai", "a1", "k1", false, 100, 10, 5)
	add(90*time.Second, "gpt", "p/openai", "a2", "k1", true, 300, -1, 0)
	add(10*time.Second, "claude", "p/claude", "a3", "k2", false, 200, 20, 10)
	add(0, "gpt", "p/openai", "a1", "", false, 400, 1, 1)

	sum := s.Summarize(Filter{}, time.Minute, 3)
	if sum.Requests != 4 || sum.Success != 3 || sum.Failure != 1 || sum.SuccessRate != 0.75 || sum.AverageLatencyMS != 250 {
		t.Fatalf("totals %+v", sum.Totals)
	}
	if tk := sum.Tokens; tk.Input != 31 || tk.Output != 16 || tk.Total != 47 || tk.Reasoning != 3 {
		t.Fatalf("tokens %+v", tk)
	}
	if len(sum.Models) != 2 || sum.Models[0].Name != "gpt" || sum.Models[0].Requests != 3 || sum.Models[0].Failure != 1 {
		t.Fatalf("models %+v", sum.Models)
	}
	if len(sum.Accounts) != 3 || sum.Accounts[0].Name != "a1" || sum.Accounts[0].Provider != "p/openai" || sum.Accounts[0].Requests != 2 {
		t.Fatalf("accounts %+v", sum.Accounts)
	}
	if len(sum.Keys) != 2 || sum.Keys[0].Name != "k1" || sum.Keys[0].Requests != 2 {
		t.Fatalf("keys %+v (an event with no key is in no key's group)", sum.Keys)
	}
	if len(sum.Providers) != 2 || sum.Providers[0].Name != "p/openai" {
		t.Fatalf("providers %+v", sum.Providers)
	}
	want := []Bucket{
		{Start: time.Date(2026, 11, 9, 11, 58, 0, 0, time.UTC)},
		{Start: time.Date(2026, 11, 9, 11, 59, 0, 0, time.UTC), Requests: 1, Failure: 1},
		{Start: time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC), Requests: 2, Tokens: 32},
	}
	if fmt.Sprint(sum.Series) != fmt.Sprint(want) || sum.BucketSeconds != 60 {
		t.Fatalf("series %v, want %v", sum.Series, want)
	}
	if sum.Oldest == nil || !sum.Oldest.Equal(c.now().Add(-5*time.Minute)) {
		t.Fatalf("oldest %v", sum.Oldest)
	}

	failed := false
	f := s.Summarize(Filter{Model: "gpt", Failed: &failed, Since: c.now().Add(-time.Minute)}, time.Minute, 1)
	if f.Requests != 1 || f.Tokens.Total != 2 {
		t.Fatalf("filtered %+v", f.Totals)
	}
	if empty := s.Summarize(Filter{Account: "none"}, time.Minute, 2); empty.Requests != 0 || empty.SuccessRate != 0 ||
		len(empty.Models) != 0 || empty.Models == nil || len(empty.Series) != 2 {
		t.Fatalf("no match %+v", empty)
	}
}

func TestStoreConcurrentUse(t *testing.T) {
	s, c := newTestStore(t, 50, time.Hour)
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 200 {
				s.Add(Event{Timestamp: c.now(), Model: fmt.Sprint(g)})
				if i%10 == 0 {
					s.Events(Filter{}, 0, 10)
					s.Summarize(Filter{}, time.Second, 5)
				}
			}
		}()
	}
	wg.Wait()
	p := s.Events(Filter{}, 0, 1000)
	if len(p.Events) != 50 || p.Events[49].Seq != 1600 {
		t.Fatalf("%d events, last %d", len(p.Events), p.Events[len(p.Events)-1].Seq)
	}
}

func TestStoreAgesByRecordingOrder(t *testing.T) {
	s, c := newTestStore(t, 100, time.Minute)
	s.Add(Event{Timestamp: c.now()})
	c.add(30 * time.Second)
	s.Add(Event{Timestamp: c.now().Add(-2 * time.Hour)})
	c.add(40 * time.Second)
	if got := fmt.Sprint(seqs(s.Events(Filter{}, 0, 10))); got != "[2]" {
		t.Fatalf("events %s", got)
	}
	c.add(time.Minute)
	if got := seqs(s.Events(Filter{}, 0, 10)); len(got) != 0 {
		t.Fatalf("events %v after both aged out", got)
	}
}

func TestEventsAfterTheLargestSeq(t *testing.T) {
	s, c := newTestStore(t, 10, time.Hour)
	s.Add(Event{Timestamp: c.now()})
	if p := s.Events(Filter{}, ^uint64(0), 10); p.Lost || len(p.Events) != 0 {
		t.Fatalf("after the largest seq: %+v", p)
	}
}

func TestEventsBefore(t *testing.T) {
	s, c := newTestStore(t, 10, time.Hour)
	for i := range 5 {
		m := "m1"
		if i%2 == 1 {
			m = "m2"
		}
		s.Add(Event{Timestamp: c.now().Add(time.Duration(i) * time.Second), Model: m})
	}

	p := s.EventsBefore(Filter{}, 0, 2)
	if got := fmt.Sprint(seqs(p)); got != "[5 4]" || p.Next != 4 || !p.More || p.Lost {
		t.Fatalf("before=0 limit=2: seqs=%s next=%d more=%v lost=%v", got, p.Next, p.More, p.Lost)
	}
	p2 := s.EventsBefore(Filter{}, p.Next, 2)
	if got := fmt.Sprint(seqs(p2)); got != "[3 2]" || p2.Next != 2 || !p2.More || p2.Lost {
		t.Fatalf("before=%d limit=2: seqs=%s next=%d more=%v", p.Next, got, p2.Next, p2.More)
	}
	p3 := s.EventsBefore(Filter{}, p2.Next, 2)
	if got := fmt.Sprint(seqs(p3)); got != "[1]" || p3.Next != 1 || p3.More || p3.Lost {
		t.Fatalf("before=%d limit=2: seqs=%s next=%d more=%v", p2.Next, got, p3.Next, p3.More)
	}
	p4 := s.EventsBefore(Filter{}, 1, 2)
	if len(p4.Events) != 0 || p4.Next != 1 || p4.More {
		t.Fatalf("before=1 limit=2: %+v", p4)
	}

	mf := s.EventsBefore(Filter{Model: "m1"}, 0, 2)
	if got := fmt.Sprint(seqs(mf)); got != "[5 3]" || mf.Next != 3 || !mf.More {
		t.Fatalf("filtered before=0 limit=2: seqs=%s next=%d more=%v", got, mf.Next, mf.More)
	}
	mf2 := s.EventsBefore(Filter{Model: "m1"}, mf.Next, 2)
	if got := fmt.Sprint(seqs(mf2)); got != "[1]" || mf2.Next != 1 || mf2.More {
		t.Fatalf("filtered before=3 limit=2: seqs=%s next=%d more=%v", got, mf2.Next, mf2.More)
	}
}

func TestAverageTimeLeavesOutRequestsThatReachedNoAccount(t *testing.T) {
	s, c := newTestStore(t, 100, time.Hour)
	add := func(account string, failed bool, latency int64) {
		s.Add(Event{Timestamp: c.now(), Model: "m", Account: account, Failed: failed, LatencyMS: latency})
	}
	add("a1", false, 300)
	add("", true, 0)
	add("", true, 0)
	if got := s.Summarize(Filter{}, time.Minute, 3).AverageLatencyMS; got != 300 {
		t.Fatalf("average = %d ms, want 300: the two refused requests reached no account", got)
	}
	add("a1", true, 900)
	if got := s.Summarize(Filter{}, time.Minute, 3).AverageLatencyMS; got != 600 {
		t.Fatalf("average = %d ms, want 600: a failure on an account counts", got)
	}
	only, oc := newTestStore(t, 100, time.Hour)
	only.Add(Event{Timestamp: oc.now(), Model: "m", Failed: true})
	if got := only.Summarize(Filter{}, time.Minute, 3).AverageLatencyMS; got != 0 {
		t.Fatalf("average = %d ms, want 0 when no request reached an account", got)
	}
}

func costEvents(at time.Time) []Event {
	return []Event{
		{Model: "m1", Account: "a1", AccountKind: "api_key", Timestamp: at, TTFTMS: i64(100), CostUSD: f64(0.5)},
		{Model: "m2", Account: "a2", AccountKind: "oauth", Timestamp: at, TTFTMS: i64(300), CostUSD: f64(0.25)},
		{Model: "m1", Account: "a1", AccountKind: "api_key", Timestamp: at, CostMissing: MissingPrice},
		{Model: "m1", Failed: true, Timestamp: at},
		{Model: "m1", Account: "a1", AccountKind: "api_key", Timestamp: at, CostMissing: MissingTokens},
		{Model: "m1", Account: "a1", Timestamp: at, CostUSD: f64(0.125)},
	}
}

func assertCostSummary(t *testing.T, sum Summary) {
	t.Helper()
	if sum.Requests != 6 || !near(sum.CostUSD, 0.625) || !near(sum.SubscriptionCostUSD, 0.25) || sum.Unpriced != 1 || sum.AverageTTFTMS != 200 {
		t.Errorf("totals %+v, want 6 requests, cost 0.625, subscription cost 0.25, 1 unpriced and a 200 ms average time to first token", sum.Totals)
	}
	var cost, subscription float64
	for _, b := range sum.Series {
		cost += b.CostUSD
		subscription += b.SubscriptionCostUSD
	}
	if !near(cost, 0.625) || !near(subscription, 0.25) {
		t.Errorf("series cost %v and subscription cost %v, want 0.625 and 0.25", cost, subscription)
	}
	byModel := map[string]Group{}
	for _, g := range sum.Models {
		byModel[g.Name] = g
	}
	if m2 := byModel["m2"]; !near(m2.SubscriptionCostUSD, 0.25) || m2.CostUSD != 0 || m2.AverageTTFTMS != 300 {
		t.Errorf("m2 group %+v", m2.Totals)
	}
	if m1 := byModel["m1"]; !near(m1.CostUSD, 0.625) || m1.SubscriptionCostUSD != 0 || m1.Unpriced != 1 || m1.AverageTTFTMS != 100 {
		t.Errorf("m1 group %+v", m1.Totals)
	}
}

func TestSummarizeSplitsCostBySubscriptionAndCountsUnpricedAndAveragesTimeToFirstToken(t *testing.T) {
	s, c := newTestStore(t, 100, time.Hour)
	for _, e := range costEvents(c.now().Add(-time.Minute)) {
		s.Add(e)
	}
	assertCostSummary(t, s.Summarize(Filter{}, time.Minute, 2))
}

func TestSummarizeTotalsWithoutAnyTimeToFirstTokenAverageZero(t *testing.T) {
	s, c := newTestStore(t, 100, time.Hour)
	s.Add(Event{Timestamp: c.now(), Model: "m", Account: "a", CostUSD: f64(1)})
	if sum := s.Summarize(Filter{}, time.Minute, 1); sum.AverageTTFTMS != 0 || sum.CostUSD != 1 {
		t.Fatalf("totals %+v", sum.Totals)
	}
}

func TestSummarizeRoundsSummedCostToANanoDollar(t *testing.T) {
	s, c := newTestStore(t, 100, time.Hour)
	for range 3 {
		s.Add(Event{Timestamp: c.now(), Model: "m", Account: "a", CostUSD: f64(0.1)})
	}
	sum := s.Summarize(Filter{}, time.Minute, 1)
	if sum.CostUSD != 0.3 || sum.Series[0].CostUSD != 0.3 {
		t.Fatalf("cost %v, series %v, want 0.3", sum.CostUSD, sum.Series[0].CostUSD)
	}
}

func TestEventJSONLeavesOutWhatWasNotMeasured(t *testing.T) {
	b, err := json.Marshal(Event{Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"ttft_ms", "account_kind", "cost_usd", "cost_missing", "price"} {
		if strings.Contains(string(b), key) {
			t.Errorf("%s has %s", b, key)
		}
	}
	b, _ = json.Marshal(Event{TTFTMS: i64(0), CostUSD: f64(0)})
	if !strings.Contains(string(b), `"ttft_ms":0`) || !strings.Contains(string(b), `"cost_usd":0`) {
		t.Errorf("%s: a measured zero must be kept", b)
	}
}

func TestFilterMinWaitCountsTheFirstWordAndOtherwiseTheWholeReply(t *testing.T) {
	s, c := newTestStore(t, 100, time.Hour)
	ms := func(n int64) *int64 { return &n }
	s.Add(Event{Timestamp: c.now(), LatencyMS: 90_000, TTFTMS: ms(1_000)})
	s.Add(Event{Timestamp: c.now(), LatencyMS: 90_000, TTFTMS: ms(20_000)})
	s.Add(Event{Timestamp: c.now(), LatencyMS: 25_000})
	s.Add(Event{Timestamp: c.now(), LatencyMS: 19_999})
	if got := fmt.Sprint(seqs(s.Events(Filter{MinWait: 20 * time.Second}, 0, 10))); got != "[2 3]" {
		t.Fatalf("got %s, want [2 3]", got)
	}
}

func TestFilterErrorCodes(t *testing.T) {
	s, c := newTestStore(t, 100, time.Hour)
	s.Add(Event{Timestamp: c.now(), Model: "m1"})
	s.Add(Event{Timestamp: c.now(), Model: "m2", Failed: true, ErrorCode: "auth"})
	s.Add(Event{Timestamp: c.now(), Model: "m3", Failed: true, ErrorCode: "permission"})
	s.Add(Event{Timestamp: c.now(), Model: "m4", Failed: true, ErrorCode: "rate_limit"})
	s.Add(Event{Timestamp: c.now(), Model: "m5", Failed: true})

	if got := fmt.Sprint(seqs(s.Events(Filter{ErrorCodes: []string{"auth"}}, 0, 10))); got != "[2]" {
		t.Fatalf("single error code: got %s, want [2]", got)
	}
	if got := fmt.Sprint(seqs(s.Events(Filter{ErrorCodes: []string{"auth", "permission"}}, 0, 10))); got != "[2 3]" {
		t.Fatalf("multiple error codes: got %s, want [2 3]", got)
	}
	if got := seqs(s.Events(Filter{ErrorCodes: []string{"AUTH"}}, 0, 10)); len(got) != 0 {
		t.Fatalf("case mismatch: got %v, want empty", got)
	}
	if got := seqs(s.Events(Filter{ErrorCodes: []string{"quota"}}, 0, 10)); len(got) != 0 {
		t.Fatalf("no match: got %v, want empty", got)
	}
	if got := fmt.Sprint(seqs(s.Events(Filter{}, 0, 10))); got != "[1 2 3 4 5]" {
		t.Fatalf("empty filter: got %s, want [1 2 3 4 5]", got)
	}

	hour := c.now().Truncate(time.Hour)
	row := summaryRow{summaryKey: summaryKey{Hour: hour.Hour(), Model: "m2", Failed: true}, Requests: 1}
	if (Filter{ErrorCodes: []string{"auth"}}).matchSummaryRow(&row, hour, hour.Add(time.Hour)) {
		t.Fatal("matchSummaryRow matched a filter with ErrorCodes")
	}
}
