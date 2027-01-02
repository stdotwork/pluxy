package usage

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

var transferNow = time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)

func transferPrice() Price {
	return Price{Model: "m", Source: SourceModelsDev, Rates: Rates{Input: 2, Output: 8}}
}

func transferEvent(ts time.Time, model, kind string, ttft *int64, in, out int64) Event {
	e := Event{Timestamp: ts, Endpoint: "/v1/chat/completions", Model: model, Account: "acc", AccountName: "jane@example.test",
		AccountKind: kind, TTFTMS: ttft, LatencyMS: 100, Tokens: Tokens{Input: i64(in), Output: i64(out), Total: i64(in + out)}}
	e.Priced(transferPrice(), true)
	return e
}

func transferUnpriced(ts time.Time, model string) Event {
	e := Event{Timestamp: ts, Endpoint: "/v1/chat/completions", Model: model, Account: "acc", LatencyMS: 50,
		Tokens: Tokens{Input: i64(10), Output: i64(10), Total: i64(20)}}
	e.Priced(Price{}, false)
	return e
}

func transferDay(offset int, hour int) time.Time {
	d := transferNow.AddDate(0, 0, offset)
	return time.Date(d.Year(), d.Month(), d.Day(), hour, 7, 0, 0, time.UTC)
}

func transferRecords() []Event {
	return []Event{
		transferEvent(transferDay(-2, 10), "m1", KindSubscription, i64(120), 1_000_000, 500_000),
		transferEvent(transferDay(-2, 11), "m2", "api", i64(80), 200_000, 100_000),
		transferUnpriced(transferDay(-1, 9), "m1"),
		transferEvent(transferDay(-1, 9), "m2", "api", i64(40), 300_000, 50_000),
		transferEvent(transferDay(0, 8), "m1", KindSubscription, i64(60), 400_000, 400_000),
		transferEvent(transferDay(0, 9), "m2", "api", nil, 100_000, 100_000),
	}
}

func openTransferStore(t *testing.T, dir string, keepDays *int) *Store {
	t.Helper()
	c := &clock{t: transferNow}
	s, err := openStore(Options{Dir: dir, KeepDays: keepDays}, c.now, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func seedDayFiles(t *testing.T, dir string, events []Event) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for i, e := range events {
		e.Seq = uint64(i + 1)
		appendEvents(t, filepath.Join(dir, e.Timestamp.UTC().Format(dayLayout)+daySuffix), e)
	}
}

func exportLines(t *testing.T, s *Store, f Filter) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := s.Export(f, &buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func decodeLines(t *testing.T, b []byte) []Event {
	t.Helper()
	var out []Event
	for _, line := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
		if line == "" {
			continue
		}
		var e Event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("line %q: %v", line, err)
		}
		out = append(out, e)
	}
	return out
}

func withoutSeq(events []Event) []Event {
	out := make([]Event, len(events))
	for i, e := range events {
		e.Seq = 0
		out[i] = e
	}
	return out
}

func dayFilter(offset int) Filter {
	start := transferDay(offset, 0)
	start = time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC)
	return Filter{Since: start, Until: start.AddDate(0, 0, 1)}
}

func transferTotals(s *Store, f Filter) Totals {
	sum := s.Summarize(f, 0, 0)
	return sum.Totals
}

func assertTransferTotals(t *testing.T, label string, got, want Totals) {
	t.Helper()
	if !near(got.CostUSD, want.CostUSD) || !near(got.SubscriptionCostUSD, want.SubscriptionCostUSD) ||
		got.AverageTTFTMS != want.AverageTTFTMS || got.Unpriced != want.Unpriced || got.Tokens != want.Tokens || got.Requests != want.Requests {
		t.Errorf("%s: totals %+v, want %+v", label, got, want)
	}
}

func TestExportThenImportKeepsEveryRecordItsCostAndTimeToFirstToken(t *testing.T) {
	srcDir := t.TempDir()
	seedDayFiles(t, srcDir, transferRecords())
	src := openTransferStore(t, srcDir, nil)
	exported := exportLines(t, src, Filter{})

	dst := openTransferStore(t, t.TempDir(), nil)
	res, err := dst.Import(decodeLines(t, exported))
	if err != nil {
		t.Fatal(err)
	}
	if res != (ImportResult{Imported: 6}) {
		t.Fatalf("import result %+v, want 6 imported", res)
	}

	want := decodeLines(t, exported)
	got := decodeLines(t, exportLines(t, dst, Filter{}))
	if !reflect.DeepEqual(withoutSeq(got), withoutSeq(want)) {
		t.Fatalf("imported records differ\n got %+v\nwant %+v", got, want)
	}
	for i, e := range got {
		if e.Seq != 0 {
			t.Errorf("record %d has seq %d: an imported record keeps seq 0", i, e.Seq)
		}
	}
	if got[0].CostUSD == nil || got[0].TTFTMS == nil || *got[0].TTFTMS != 120 || got[0].AccountKind != KindSubscription || got[0].Price == nil {
		t.Errorf("first record lost cost, price, time to first token or account kind: %+v", got[0])
	}
	if got[2].CostMissing != MissingPrice || got[2].CostUSD != nil {
		t.Errorf("unpriced record changed: %+v", got[2])
	}

	for _, offset := range []int{-2, -1, 0} {
		f := dayFilter(offset)
		assertTransferTotals(t, f.Since.Format(dayLayout), transferTotals(dst, f), transferTotals(src, f))
	}
	whole := Filter{Since: dayFilter(-2).Since}
	assertTransferTotals(t, "all days", transferTotals(dst, whole), transferTotals(src, whole))
	if tot := transferTotals(dst, whole); tot.CostUSD == 0 || tot.SubscriptionCostUSD == 0 || tot.AverageTTFTMS == 0 || tot.Unpriced != 1 {
		t.Errorf("imported totals lost cost or time to first token: %+v", tot)
	}
}

func TestImportingTheSameLinesAgainImportsNothingAndCountsDuplicates(t *testing.T) {
	events := transferRecords()
	dst := openTransferStore(t, t.TempDir(), nil)
	if _, err := dst.Import(events); err != nil {
		t.Fatal(err)
	}
	before := exportLines(t, dst, Filter{})
	res, err := dst.Import(events)
	if err != nil {
		t.Fatal(err)
	}
	if res != (ImportResult{Duplicates: len(events)}) {
		t.Errorf("second import %+v, want 0 imported and %d duplicates", res, len(events))
	}
	if after := exportLines(t, dst, Filter{}); !bytes.Equal(before, after) {
		t.Errorf("second import changed the records\nbefore %s\n after %s", before, after)
	}
}

func TestReimportAfterUpgradeIgnoresNewRequestAnnotations(t *testing.T) {
	e := transferEvent(transferDay(-1, 9), "daily", "api", i64(5), 10, 10)
	e.ChainStep = 2
	dst := openTransferStore(t, t.TempDir(), nil)
	if res, err := dst.Import([]Event{e}); err != nil || res.Imported != 1 {
		t.Fatalf("initial import: %+v, %v", res, err)
	}
	e.ChainModel, e.ReplyNote = "reserve", ReplyEmpty
	if res, err := dst.Import([]Event{e}); err != nil || res != (ImportResult{Duplicates: 1}) {
		t.Fatalf("reimport: %+v, %v", res, err)
	}
}

func TestImportSkipsARecordRepeatedInTheSameImportAndIgnoresAccountNameAndSeq(t *testing.T) {
	e := transferEvent(transferDay(-1, 9), "m1", "api", i64(5), 10, 10)
	same := e
	same.Seq = 99
	same.PinnedAccount = "acc_12345678"
	same.AccountName = "someone-else@example.test"
	dst := openTransferStore(t, t.TempDir(), nil)
	res, err := dst.Import([]Event{e, same})
	if err != nil {
		t.Fatal(err)
	}
	if res != (ImportResult{Imported: 1, Duplicates: 1}) {
		t.Errorf("import %+v, want 1 imported and 1 duplicate", res)
	}
}

func TestImportCountsRecordsOlderThanKeepDaysAndDoesNotWriteThem(t *testing.T) {
	dir := t.TempDir()
	dst := openTransferStore(t, dir, intPtr(3))
	old := transferEvent(transferDay(-10, 9), "m1", "api", i64(5), 10, 10)
	edge := transferEvent(transferDay(-2, 0), "m1", "api", i64(5), 10, 10)
	dayBeforeEdge := transferEvent(transferDay(-3, 23), "m1", "api", i64(5), 10, 10)
	res, err := dst.Import([]Event{old, edge, dayBeforeEdge, transferRecords()[5]})
	if err != nil {
		t.Fatal(err)
	}
	if res != (ImportResult{Imported: 2, TooOld: 2}) {
		t.Errorf("import %+v, want 2 imported and 2 too old", res)
	}
	for _, day := range []int{-10, -3} {
		name := transferDay(day, 0).Format(dayLayout) + daySuffix
		if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s was written (stat error %v)", name, err)
		}
	}
	if got := decodeLines(t, exportLines(t, dst, Filter{})); len(got) != 2 {
		t.Errorf("export has %d records, want 2", len(got))
	}
}

func TestImportRefusesAnInvalidRecordAndWritesNothing(t *testing.T) {
	good := transferEvent(transferDay(-1, 9), "m1", "api", i64(5), 10, 10)
	for name, bad := range map[string]Event{
		"no timestamp":               {Model: "m1"},
		"ahead of the clock":         {Timestamp: transferNow.Add(6 * time.Minute), Model: "m1"},
		"negative latency":           {Timestamp: transferDay(-1, 8), Model: "m1", LatencyMS: -1},
		"negative time to first":     {Timestamp: transferDay(-1, 8), Model: "m1", TTFTMS: i64(-1)},
		"negative tokens":            {Timestamp: transferDay(-1, 8), Model: "m1", Tokens: Tokens{Output: i64(-3)}},
		"negative one-hour writes":   {Timestamp: transferDay(-1, 8), Model: "m1", Tokens: Tokens{CacheWrite: i64(10), CacheWrite1h: i64(-3)}},
		"negative cost":              {Timestamp: transferDay(-1, 8), Model: "m1", CostUSD: f64(-0.5)},
		"unknown cost source":        {Timestamp: transferDay(-1, 8), Model: "m1", CostUSD: f64(0.5), CostSource: "guess"},
		"neither model nor endpoint": {Timestamp: transferDay(-1, 8), Model: " ", Endpoint: ""},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			dst := openTransferStore(t, dir, nil)
			res, err := dst.Import([]Event{good, bad})
			if !errors.Is(err, ErrInvalidRecord) {
				t.Fatalf("error %v, want ErrInvalidRecord", err)
			}
			if res != (ImportResult{}) {
				t.Errorf("result %+v, want nothing counted", res)
			}
			files, _ := filepath.Glob(filepath.Join(dir, "*"+daySuffix))
			if len(files) != 0 {
				t.Errorf("wrote %v", files)
			}
			if got := exportLines(t, dst, Filter{}); len(got) != 0 {
				t.Errorf("export after refused import: %s", got)
			}
		})
	}
}

func TestImportKeepsTheSourceOfAReportedCost(t *testing.T) {
	dst := openTransferStore(t, t.TempDir(), nil)
	e := transferEvent(transferDay(-1, 9), "m1", "api", i64(5), 10, 10)
	e.CostUSD, e.CostSource, e.Price = f64(0.25), SourceUpstream, nil
	if res, err := dst.Import([]Event{e}); err != nil || res.Imported != 1 {
		t.Fatalf("import %+v, %v", res, err)
	}
	got := decodeLines(t, exportLines(t, dst, Filter{}))
	if len(got) != 1 || got[0].CostSource != SourceUpstream || got[0].CostUSD == nil || *got[0].CostUSD != 0.25 {
		t.Errorf("exported %+v", got)
	}
}

func TestImportKeepsALinkedEstimateAndRecognisesTheOlderRecord(t *testing.T) {
	dst := openTransferStore(t, t.TempDir(), nil)
	e := transferEvent(transferDay(-1, 9), "m1", "api", i64(5), 10, 10)
	e.Device, e.CostEstimated, e.Price = "laptop", true, nil
	if res, err := dst.Import([]Event{e}); err != nil || res.Imported != 1 {
		t.Fatalf("import %+v, %v", res, err)
	}
	e.CostEstimated = false
	if res, err := dst.Import([]Event{e}); err != nil || res.Duplicates != 1 {
		t.Fatalf("import older record %+v, %v", res, err)
	}
	got := decodeLines(t, exportLines(t, dst, Filter{}))
	if len(got) != 1 || !got[0].CostEstimated || got[0].CostSource != "" || got[0].Price != nil {
		t.Errorf("exported %+v", got)
	}
}

func TestImportAcceptsARecordWithOnlyAnEndpointOrOnlyAModelAndOneAFewMinutesAhead(t *testing.T) {
	dst := openTransferStore(t, t.TempDir(), nil)
	res, err := dst.Import([]Event{
		{Timestamp: transferDay(-1, 8), Endpoint: "/v1/models"},
		{Timestamp: transferDay(-1, 9), Model: "m1"},
		{Timestamp: transferNow.Add(4 * time.Minute), Model: "m1"},
	})
	if err != nil || res.Imported != 3 {
		t.Errorf("import %+v, %v, want 3 imported", res, err)
	}
}

func TestImportIntoAClosedDayRebuildsItsCachedSummary(t *testing.T) {
	dir := t.TempDir()
	yesterday := transferEvent(transferDay(-1, 9), "m1", "api", i64(100), 1_000_000, 0)
	seedDayFiles(t, dir, []Event{yesterday})
	dst := openTransferStore(t, dir, nil)
	f := dayFilter(-1)
	if tot := transferTotals(dst, f); tot.Requests != 1 {
		t.Fatalf("before import %+v", tot)
	}
	summaryFile := filepath.Join(dir, summarySubdir, yesterday.Timestamp.Format(dayLayout)+summarySuffix)
	if _, err := os.Stat(summaryFile); err != nil {
		t.Fatalf("closed day summary was not cached: %v", err)
	}

	added := transferEvent(transferDay(-1, 10), "m2", KindSubscription, i64(300), 2_000_000, 0)
	if res, err := dst.Import([]Event{added}); err != nil || res.Imported != 1 {
		t.Fatalf("import %+v, %v", res, err)
	}
	if _, err := os.Stat(summaryFile); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stale summary file was kept (stat error %v)", err)
	}
	tot := transferTotals(dst, f)
	wantCost := *yesterday.CostUSD + *added.CostUSD
	if tot.Requests != 2 || !near(tot.CostUSD+tot.SubscriptionCostUSD, wantCost) || tot.SubscriptionCostUSD == 0 || tot.AverageTTFTMS != 200 || tot.Tokens.Input != 3_000_000 {
		t.Errorf("after import %+v, want 2 requests, cost %v, first token 200 and 3000000 input tokens", tot, wantCost)
	}

	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}
	again := openTransferStore(t, dir, nil)
	if after := transferTotals(again, f); after.Requests != 2 || after.AverageTTFTMS != 200 {
		t.Errorf("after reopening %+v", after)
	}
}

func TestImportIntoTodayIsCountedBySummarizeRightAway(t *testing.T) {
	dir := t.TempDir()
	seedDayFiles(t, dir, []Event{transferEvent(transferDay(0, 7), "m1", "api", i64(10), 1_000_000, 0)})
	dst := openTransferStore(t, dir, nil)
	f := dayFilter(0)
	if tot := transferTotals(dst, f); tot.Requests != 1 {
		t.Fatalf("before import %+v", tot)
	}
	added := transferEvent(transferDay(0, 8), "m2", KindSubscription, i64(30), 2_000_000, 0)
	if res, err := dst.Import([]Event{added}); err != nil || res.Imported != 1 {
		t.Fatalf("import %+v, %v", res, err)
	}
	tot := transferTotals(dst, f)
	if tot.Requests != 2 || tot.AverageTTFTMS != 20 || tot.Tokens.Input != 3_000_000 || tot.SubscriptionCostUSD == 0 {
		t.Errorf("today after import %+v, want 2 requests, first token 20, 3000000 input tokens and a subscription cost", tot)
	}
}

func TestExportKeepsOldestDayFirstAndTimeOrderInsideADayAndAppliesTheFilter(t *testing.T) {
	dir := t.TempDir()
	late := transferEvent(transferDay(-1, 15), "m1", "api", i64(1), 1, 1)
	early := transferEvent(transferDay(-1, 6), "m2", "api", i64(2), 1, 1)
	older := transferEvent(transferDay(-3, 12), "m1", "api", i64(3), 1, 1)
	today := transferEvent(transferDay(0, 5), "m1", "api", i64(4), 1, 1)
	seedDayFiles(t, dir, []Event{today, late, early, older})
	s := openTransferStore(t, dir, nil)

	models := func(events []Event) []string {
		var out []string
		for _, e := range events {
			out = append(out, e.Timestamp.Format("01-02T15")+e.Model)
		}
		return out
	}
	all := decodeLines(t, exportLines(t, s, Filter{}))
	want := []string{"11-16T12m1", "11-18T06m2", "11-18T15m1", "11-19T05m1"}
	if got := models(all); !reflect.DeepEqual(got, want) {
		t.Errorf("order %v, want %v", got, want)
	}

	cases := map[string]struct {
		f    Filter
		want []string
	}{
		"model":        {Filter{Model: "m1"}, []string{"11-16T12m1", "11-18T15m1", "11-19T05m1"}},
		"since":        {Filter{Since: transferDay(-1, 6)}, []string{"11-18T06m2", "11-18T15m1", "11-19T05m1"}},
		"until":        {Filter{Until: transferDay(-1, 15)}, []string{"11-16T12m1", "11-18T06m2"}},
		"since, until": {Filter{Since: transferDay(-1, 7), Until: transferDay(0, 0)}, []string{"11-18T15m1"}},
		"since+model":  {Filter{Since: transferDay(-1, 0), Model: "m2"}, []string{"11-18T06m2"}},
		"nothing":      {Filter{Model: "nope"}, nil},
	}
	for name, tc := range cases {
		if got := models(decodeLines(t, exportLines(t, s, tc.f))); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

func TestExportWritesOneJSONObjectPerLineEndingInANewline(t *testing.T) {
	dir := t.TempDir()
	seedDayFiles(t, dir, transferRecords())
	out := exportLines(t, openTransferStore(t, dir, nil), Filter{})
	if !bytes.HasSuffix(out, []byte("\n")) {
		t.Fatalf("export does not end in a newline: %q", out)
	}
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) != 6 {
		t.Fatalf("%d lines, want 6", len(lines))
	}
	for _, l := range lines {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Errorf("line %q: %v", l, err)
		}
		if _, ok := m["v"]; ok {
			t.Errorf("line carries the on-disk version field: %q", l)
		}
	}
}

func TestMemoryOnlyStoreRefusesImportAndExportsItsRing(t *testing.T) {
	c := &clock{t: transferNow}
	s, err := openStore(Options{MaxEvents: 100, MaxAge: 48 * time.Hour}, c.now, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	res, err := s.Import(transferRecords())
	if !errors.Is(err, ErrMemoryOnly) || res != (ImportResult{}) {
		t.Errorf("import %+v, %v, want ErrMemoryOnly", res, err)
	}
	s.Add(transferEvent(transferDay(0, 8), "m1", "api", i64(1), 1, 1))
	s.Add(transferEvent(transferDay(0, 9), "m2", "api", i64(2), 1, 1))
	got := decodeLines(t, exportLines(t, s, Filter{}))
	if len(got) != 2 || got[0].Model != "m1" || got[1].Model != "m2" || got[0].TTFTMS == nil || got[0].CostUSD == nil {
		t.Errorf("ring export %+v", got)
	}
	if got := decodeLines(t, exportLines(t, s, Filter{Model: "m2"})); len(got) != 1 || got[0].Model != "m2" {
		t.Errorf("filtered ring export %+v", got)
	}
}

func TestImportedRecordsSurviveCloseAndReopenAndKeepSeqsUnique(t *testing.T) {
	dir := t.TempDir()
	c := &clock{t: transferNow}
	s, err := openStore(Options{Dir: dir}, c.now, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Add(transferEvent(transferDay(0, 6), "m0", "api", i64(1), 1, 1))
	events := transferRecords()
	for i := range events {
		events[i].Seq = 1
	}
	if res, err := s.Import(events); err != nil || res.Imported != 6 {
		t.Fatalf("import %+v, %v", res, err)
	}
	want := withoutSeq(decodeLines(t, exportLines(t, s, Filter{})))
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s = openTransferStore(t, dir, nil)
	got := decodeLines(t, exportLines(t, s, Filter{}))
	if !reflect.DeepEqual(withoutSeq(got), want) || len(got) != 7 {
		t.Fatalf("after reopening %d records\n got %+v\nwant %+v", len(got), withoutSeq(got), want)
	}
	seen := map[uint64]bool{}
	var highest uint64
	for _, e := range got {
		if e.Seq == 0 {
			continue
		}
		if seen[e.Seq] {
			t.Errorf("seq %d is repeated", e.Seq)
		}
		seen[e.Seq] = true
		highest = max(highest, e.Seq)
	}
	if next := s.Add(transferEvent(transferDay(0, 10), "m3", "api", nil, 1, 1)); next <= highest {
		t.Errorf("next seq %d is not above the imported %d", next, highest)
	}
}

func TestImportedRecordsAreNotListedAndLoseNothing(t *testing.T) {
	s := openTransferStore(t, t.TempDir(), nil)
	if res, err := s.Import(transferRecords()); err != nil || res.Imported != 6 {
		t.Fatalf("import %+v, %v", res, err)
	}
	page := s.Events(Filter{}, 0, 100)
	if page.Lost || len(page.Events) != 0 {
		t.Errorf("a store that only imported records lists %d of them, lost %v; want none listed and nothing lost", len(page.Events), page.Lost)
	}
	if tot := transferTotals(s, Filter{}); tot.Requests != 6 {
		t.Errorf("totals count %d requests, want the 6 imported", tot.Requests)
	}
}

func TestTwoImportsAtOnceWriteEachRecordOnce(t *testing.T) {
	dir := t.TempDir()
	s := openTransferStore(t, dir, nil)
	var wg sync.WaitGroup
	results := make([]ImportResult, 4)
	for i := range results {
		wg.Go(func() {
			res, err := s.Import(transferRecords())
			if err != nil {
				t.Error(err)
			}
			results[i] = res
		})
	}
	wg.Wait()
	imported := 0
	for _, r := range results {
		imported += r.Imported
	}
	if imported != 6 {
		t.Errorf("imported %d records over 4 concurrent imports of the same 6, want 6: %+v", imported, results)
	}
	if got := decodeLines(t, exportLines(t, s, Filter{})); len(got) != 6 {
		t.Errorf("the files hold %d records, want 6", len(got))
	}
}

func TestARestartKeepsLiveSeqsAfterAnImportIntoTheirDays(t *testing.T) {
	dir := t.TempDir()
	c := &clock{t: transferNow}
	s, err := openStore(Options{Dir: dir}, c.now, nil)
	if err != nil {
		t.Fatal(err)
	}
	var live []uint64
	for h := range 3 {
		live = append(live, s.Add(transferEvent(transferNow.Add(-time.Duration(h+1)*time.Hour), "live", "api", nil, 1, 1)))
	}
	if _, err := s.Import([]Event{
		transferEvent(transferDay(-1, 14), "old", "api", nil, 1, 1),
		transferEvent(transferDay(-1, 2), "old", "api", nil, 1, 1),
		transferEvent(transferDay(0, 1), "old", "api", nil, 1, 1),
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = openStore(Options{Dir: dir}, c.now, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	var seqs []uint64
	for _, e := range s.Events(Filter{}, 0, 100).Events {
		if e.Model != "live" {
			t.Errorf("an imported record is listed after a restart: %+v", e)
		}
		seqs = append(seqs, e.Seq)
	}
	slices.Sort(live)
	if !slices.Equal(seqs, live) {
		t.Errorf("live seqs after a restart %v, want %v", seqs, live)
	}
	if tot := transferTotals(s, Filter{}); tot.Requests != 6 {
		t.Errorf("totals count %d requests after a restart, want 6", tot.Requests)
	}
}

func TestUsageExportReportsUnreadableDayDirectory(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "usage")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	s := openTransferStore(t, dir, nil)
	s.Flush()
	for _, tc := range []struct {
		name   string
		export func(Filter, io.Writer) error
	}{{"jsonl", s.Export}, {"json", s.ExportJSON}} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.export(Filter{}, io.Discard); err != nil {
				t.Fatalf("export from an empty directory: %v", err)
			}
		})
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(root, "moved")
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Remove(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Error(err)
		}
		if err := os.Rename(moved, dir); err != nil {
			t.Error(err)
		}
	})
	if err := os.WriteFile(dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		export func(Filter, io.Writer) error
	}{{"jsonl", s.Export}, {"json", s.ExportJSON}} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			var pathErr *os.PathError
			if err := tc.export(Filter{}, &out); !errors.As(err, &pathErr) || pathErr.Path != dir {
				t.Fatalf("export error = %v, want directory error for %s (output %q)", err, dir, out.String())
			}
		})
	}
}

func TestUsageExportDistinguishesMissingDirectoryBeforeAndAfterRecording(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "usage")
	s := openTransferStore(t, dir, nil)
	if err := s.Export(Filter{}, io.Discard); err != nil {
		t.Fatalf("export before any recorded usage: %v", err)
	}

	s.Add(transferEvent(transferDay(0, 8), "m1", "api", nil, 1, 1))
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	moved := dir + "-moved"
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Rename(moved, dir); err != nil {
			t.Error(err)
		}
	})
	if err := s.Export(Filter{}, io.Discard); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("export after directory vanished: %v, want not-exist error", err)
	}
}

func TestUsageExportRejectsDirectoryEntryThatPointsNowhere(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "usage")
	s := openTransferStore(t, dir, nil)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "missing-target"), dir); err != nil {
		t.Skipf("local symlink unavailable: %v", err)
	}
	for _, export := range []func(Filter, io.Writer) error{s.Export, s.ExportJSON} {
		if err := export(Filter{}, io.Discard); err == nil {
			t.Error("export hid the invalid usage directory")
		}
	}
}

func TestImportJustAheadOfMidnightCountsOnTheNextDay(t *testing.T) {
	for _, restart := range []bool{false, true} {
		name := "running"
		if restart {
			name = "reopened before midnight"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			c := &clock{t: time.Date(2026, 11, 19, 23, 59, 0, 0, time.UTC)}
			open := func() *Store {
				s, err := openStore(Options{Dir: dir}, c.now, nil)
				if err != nil {
					t.Fatal(err)
				}
				return s
			}
			s := open()
			defer func() { s.Close() }()
			events := []Event{transferUnpriced(c.now(), "today"), transferUnpriced(c.now().Add(2*time.Minute), "tomorrow")}
			if res, err := s.Import(events); err != nil || res.Imported != 2 {
				t.Fatalf("import %+v, %v", res, err)
			}
			if got := transferTotals(s, dayFilter(0)); got.Requests != 1 {
				t.Fatalf("before midnight got %d requests, want one", got.Requests)
			}
			if restart {
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
				s = open()
			}
			c.add(3 * time.Minute)
			f := dayFilter(1)
			if got := decodeLines(t, exportLines(t, s, f)); len(got) != 1 || got[0].Seq != 0 {
				t.Fatalf("export %+v, want one unnumbered record", got)
			}
			for _, bucket := range []time.Duration{time.Minute, time.Hour} {
				if got := s.Summarize(f, bucket, 0); got.Requests != 1 || got.Tokens.Total != 20 {
					t.Errorf("after midnight (%v) got %d requests, %d tokens, want one request and 20 tokens", bucket, got.Requests, got.Tokens.Total)
				}
			}
			if p := s.EventsBefore(f, 0, 10); len(p.Events) != 0 {
				t.Errorf("import appeared in history: %+v", p.Events)
			}
		})
	}
}

func TestImportSkipsDaysPrunedWhileWaitingForTheWriter(t *testing.T) {
	for name, keep := range map[string]int{"shorter retention": 1, "extended again": 3} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			old := transferEvent(transferDay(-2, 8), "original", "api", nil, 1_000_000, 0)
			seedDayFiles(t, dir, []Event{old})
			synctest.Test(t, func(t *testing.T) {
				dst := openTransferStore(t, dir, intPtr(3))
				release := make(chan struct{})
				dst.syncFile = func(f *os.File) error { <-release; return f.Sync() }
				dst.Add(Event{Timestamp: transferNow, Model: "current"})
				go dst.Sync()
				synctest.Wait()

				var res ImportResult
				var err error
				go func() { res, err = dst.Import(transferRecords()) }()
				time.Sleep(dst.flushTimeout + time.Second)
				synctest.Wait()
				dst.SetKeepDays(1)
				dst.prune()
				dst.SetKeepDays(keep)
				close(release)
				synctest.Wait()
				want := ImportResult{Imported: 4, TooOld: 2}
				if keep == 1 {
					want = ImportResult{Imported: 2, TooOld: 4}
				}
				if err != nil || res != want {
					t.Errorf("import %+v, %v, want %+v", res, err, want)
				}
				if got := transferTotals(dst, dayFilter(-2)); got.Requests != 1 || got.CostUSD != *old.CostUSD {
					t.Errorf("retained day: %d requests, cost %v, want one at %v", got.Requests, got.CostUSD, *old.CostUSD)
				}
				if got := exportLines(t, dst, dayFilter(-2)); len(got) != 0 {
					t.Error("import recreated expired records")
				}
			})
		})
	}
}
