package quotastore

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/protocol"
)

var start = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) set(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = start.Add(d)
}

func options(t *testing.T) (Options, *clock) {
	c := &clock{t: start}
	return Options{Dir: filepath.Join(t.TempDir(), "state"), Now: c.now, Gap: 5 * time.Minute, SaveEvery: time.Hour}, c
}

func open(t *testing.T, o Options) *Store {
	s := Open(o)
	t.Cleanup(s.Close)
	return s
}

func quota(used float64) *protocol.Quota {
	return &protocol.Quota{Plan: "pro", PlanTier: "t", Limits: []protocol.QuotaLimit{
		{ID: "five_hour", UsedPercent: &used, ResetsAt: 1000},
	}}
}

func reading(account string, at time.Duration, used float64) Reading {
	return Reading{Account: account, At: start.Add(at), Source: "reply", Quota: quota(used)}
}

func note(s *Store, c *clock, account string, at time.Duration, q *protocol.Quota) {
	c.set(at)
	s.Note(Reading{Account: account, At: start.Add(at), Source: "reply", Quota: q})
}

func history(t *testing.T, s *Store, account string) []Reading {
	t.Helper()
	out, err := s.History(account, time.Time{}, time.Time{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func onDisk(t *testing.T, o Options) []Reading {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(o.Dir, historyName))
	if err != nil {
		t.Fatal(err)
	}
	var out []Reading
	for line := range bytes.Lines(b) {
		var r Reading
		if err := json.Unmarshal(line, &r); err != nil {
			t.Fatalf("line %q: %v", line, err)
		}
		out = append(out, r)
	}
	return out
}

func points(rs []Reading) []string {
	var out []string
	for _, r := range rs {
		b, _ := json.Marshal(*r.Quota.Limits[0].UsedPercent)
		out = append(out, r.Account+"@"+r.At.Sub(start).String()+"="+string(b))
	}
	return out
}

func want(t *testing.T, got []Reading, expected ...string) {
	t.Helper()
	if !slices.Equal(points(got), expected) {
		t.Fatalf("points = %q, want %q", points(got), expected)
	}
}

func TestLatestSurvivesCloseAndOpen(t *testing.T) {
	o, _ := options(t)
	s := open(t, o)
	s.Note(reading("b", time.Minute, 20))
	s.Note(reading("a", time.Minute, 10))
	s.Note(reading("a", 0, 99))
	s.Close()
	s.Note(reading("c", time.Minute, 30))
	s.Forget("a")
	s.Close()

	again := open(t, o)
	want(t, again.Latest(), "a@1m0s=10", "b@1m0s=20")
	if runtime.GOOS != "windows" {
		for _, name := range []string{latestName, historyName} {
			st, err := os.Stat(filepath.Join(o.Dir, name))
			if err != nil || st.Mode().Perm() != 0o600 {
				t.Fatalf("%s: mode %v, %v", name, st.Mode(), err)
			}
		}
	}
	b, err := os.ReadFile(filepath.Join(o.Dir, latestName))
	if err != nil || !bytes.HasPrefix(b, []byte(`{"v":1,"data":[`)) {
		t.Fatalf("%s = %q, %v", latestName, b, err)
	}
}

func TestOnlyValuesAreKept(t *testing.T) {
	o, _ := options(t)
	s := open(t, o)
	q := quota(10)
	q.Raw = json.RawMessage(`{"email":"secret-payload"}`)
	q.Limits[0].Models = []string{"one"}
	nan := math.NaN()
	q.Limits[0].Remaining = &nan
	s.Note(Reading{Account: "a", At: start, Source: "check", Quota: q})
	*q.Limits[0].UsedPercent = 77
	q.Limits[0].Models[0] = "changed"
	q.Limits[0].ID = "changed"
	q.Plan = "changed"

	check := func(rs []Reading) {
		t.Helper()
		got := rs[0].Quota
		if got.Raw != nil || got.Plan != "pro" || got.Limits[0].ID != "five_hour" || *got.Limits[0].UsedPercent != 10 ||
			got.Limits[0].Models[0] != "one" || got.Limits[0].Remaining != nil {
			t.Fatalf("kept %+v", got)
		}
	}
	for _, read := range []func() []Reading{s.Latest, func() []Reading { return history(t, s, "a") }} {
		rs := read()
		check(rs)
		*rs[0].Quota.Limits[0].UsedPercent = 55
		rs[0].Quota.Limits[0].Models[0] = "changed"
		check(read())
	}
	s.Close()
	for _, name := range []string{latestName, historyName} {
		b, err := os.ReadFile(filepath.Join(o.Dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(b, []byte("secret-payload")) || bytes.Contains(b, []byte(`"raw"`)) {
			t.Fatalf("%s holds the payload: %s", name, b)
		}
	}
}

func TestCoalescing(t *testing.T) {
	o, c := options(t)
	s := open(t, o)
	note(s, c, "a", 0, quota(10))
	note(s, c, "a", time.Minute, quota(10))
	want(t, history(t, s, "a"), "a@0s=10")
	note(s, c, "a", 2*time.Minute, quota(11))
	note(s, c, "a", 3*time.Minute, quota(12))
	s.flush()
	want(t, onDisk(t, o), "a@0s=10")
	want(t, history(t, s, "a"), "a@0s=10", "a@3m0s=12")
	c.set(5 * time.Minute)
	s.flush()
	want(t, onDisk(t, o), "a@0s=10", "a@3m0s=12")

	note(s, c, "a", 6*time.Minute, quota(12))
	s.flush()
	want(t, onDisk(t, o), "a@0s=10", "a@3m0s=12")
	note(s, c, "a", 10*time.Minute, quota(12))
	s.flush()
	want(t, onDisk(t, o), "a@0s=10", "a@3m0s=12", "a@10m0s=12")

	note(s, c, "a", 11*time.Minute, quota(50))
	note(s, c, "a", 12*time.Minute, quota(12))
	c.set(20 * time.Minute)
	s.flush()
	want(t, history(t, s, "a"), "a@0s=10", "a@3m0s=12", "a@10m0s=12")

	note(s, c, "a", 21*time.Minute, quota(13))
	note(s, c, "a", 22*time.Minute, quota(14))
	note(s, c, "a", 21*time.Minute+30*time.Second, quota(90))
	note(s, c, "a", 15*time.Minute, quota(91))
	s.Close()
	want(t, onDisk(t, o), "a@0s=10", "a@3m0s=12", "a@10m0s=12", "a@21m0s=13", "a@22m0s=14")
}

func TestBoundariesAreWrittenAtOnce(t *testing.T) {
	cases := map[string]func(q *protocol.Quota){
		"plan":       func(q *protocol.Quota) { q.Plan = "max" },
		"plan tier":  func(q *protocol.Quota) { q.PlanTier = "other" },
		"new limit":  func(q *protocol.Quota) { q.Limits = append(q.Limits, protocol.QuotaLimit{ID: "week"}) },
		"limit id":   func(q *protocol.Quota) { q.Limits[0].ID = "week" },
		"resets at":  func(q *protocol.Quota) { q.Limits[0].ResetsAt += 5 * 3600 },
		"reset read": func(q *protocol.Quota) { q.Limits[0].ResetsAt = 0 },
		"used up":    func(q *protocol.Quota) { *q.Limits[0].UsedPercent = 100 },
		"none left":  func(q *protocol.Quota) { q.Limits[0].Remaining = new(float64) },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			o, c := options(t)
			s := open(t, o)
			note(s, c, "a", 0, quota(10))
			note(s, c, "a", time.Second, quota(11))
			q := quota(10)
			change(q)
			note(s, c, "a", 2*time.Second, q)
			s.flush()
			got := onDisk(t, o)
			if len(got) != 2 || !got[1].At.Equal(start.Add(2*time.Second)) {
				t.Fatalf("points = %q", points(got))
			}
			if name == "used up" || name == "none left" {
				note(s, c, "a", 3*time.Second, quota(10))
				s.flush()
				if got := onDisk(t, o); len(got) != 3 {
					t.Fatalf("leaving used up: points = %q", points(got))
				}
			}
		})
	}
}

func TestResetDriftIsNotABoundary(t *testing.T) {
	o, c := options(t)
	s := open(t, o)
	note(s, c, "a", 0, quota(10))
	q := quota(10)
	q.Limits[0].ResetsAt += 2
	note(s, c, "a", time.Second, q)
	s.flush()
	if got := onDisk(t, o); len(got) != 1 {
		t.Fatalf("points = %q", points(got))
	}
}

func TestLimitOrderIsNotABoundary(t *testing.T) {
	o, c := options(t)
	s := open(t, o)
	one, two := protocol.QuotaLimit{ID: "one"}, protocol.QuotaLimit{ID: "two"}
	note(s, c, "a", 0, &protocol.Quota{Limits: []protocol.QuotaLimit{one, two}})
	note(s, c, "a", time.Second, &protocol.Quota{Limits: []protocol.QuotaLimit{two, one}})
	if got := history(t, s, "a"); len(got) != 1 {
		t.Fatalf("%d points", len(got))
	}
}

func TestTimerWritesHeldPoint(t *testing.T) {
	o, c := options(t)
	o.SaveEvery = time.Millisecond
	s := open(t, o)
	note(s, c, "a", 0, quota(10))
	note(s, c, "a", time.Minute, quota(11))
	c.set(5 * time.Minute)
	deadline := time.Now().Add(10 * time.Second)
	for {
		b, _ := os.ReadFile(filepath.Join(o.Dir, historyName))
		if bytes.Count(b, []byte("\n")) == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("held point not written: %s", b)
		}
		time.Sleep(time.Millisecond)
	}
	want(t, history(t, s, "a"), "a@0s=10", "a@1m0s=11")
}

func write(t *testing.T, o Options, name string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(o.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(o.Dir, name), []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
}

func line(t *testing.T, r Reading) string {
	t.Helper()
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPruningByAge(t *testing.T) {
	o, c := options(t)
	o.Keep = 24 * time.Hour
	write(t, o, historyName,
		line(t, reading("a", -25*time.Hour, 1)),
		line(t, reading("a", -23*time.Hour, 2)),
		line(t, reading("a", 0, 3))+"\n")
	s := open(t, o)
	want(t, onDisk(t, o), "a@-23h0m0s=2", "a@0s=3")

	c.set(2 * time.Hour)
	s.Note(reading("a", 2*time.Hour, 4))
	s.flush()
	want(t, onDisk(t, o), "a@-23h0m0s=2", "a@0s=3", "a@2h0m0s=4")
	note(s, c, "a", 24*time.Hour, quota(5))
	s.flush()
	want(t, onDisk(t, o), "a@0s=3", "a@2h0m0s=4", "a@24h0m0s=5")
}

func TestPruningByBytes(t *testing.T) {
	o, _ := options(t)
	one, two, three := line(t, reading("a", -3*time.Minute, 1)), line(t, reading("b", -2*time.Minute, 2)), line(t, reading("a", -time.Minute, 3))
	o.MaxBytes = int64(len(one)+len(two)+len(three)+3) - 1
	write(t, o, historyName, three, one, two+"\n")
	open(t, o)
	want(t, onDisk(t, o), "a@-1m0s=3", "b@-2m0s=2")
}

func TestAnAppendPastTheCapDropsTheOldestFirst(t *testing.T) {
	o, c := options(t)
	one, two := line(t, reading("a", -3*time.Minute, 1)), line(t, reading("b", -2*time.Minute, 2))
	o.MaxBytes = int64(len(one)+len(two)+2) + int64(len(one))/2
	write(t, o, historyName, one, two+"\n")
	s := open(t, o)
	want(t, onDisk(t, o), "a@-3m0s=1", "b@-2m0s=2")
	note(s, c, "c", 0, quota(3))
	s.flush()
	want(t, onDisk(t, o), "b@-2m0s=2", "c@0s=3")
	if st, err := os.Stat(filepath.Join(o.Dir, historyName)); err != nil || st.Size() > o.MaxBytes {
		t.Fatalf("history file: %v, %v; want at most %d bytes", st, err, o.MaxBytes)
	}
}

func TestForget(t *testing.T) {
	o, c := options(t)
	s := open(t, o)
	note(s, c, "a", 0, quota(1))
	note(s, c, "b", 0, quota(2))
	s.flush()
	note(s, c, "a", time.Second, quota(3))
	s.Forget("a")
	want(t, s.Latest(), "b@0s=2")
	want(t, history(t, s, "a"))
	want(t, onDisk(t, o), "a@0s=1", "b@0s=2")
	s.flush()
	want(t, onDisk(t, o), "b@0s=2")

	note(s, c, "b", 2*time.Second, quota(4))
	s.Forget("b")
	note(s, c, "b", 3*time.Second, quota(2))
	want(t, history(t, s, "b"), "b@3s=2")
	s.Close()
	want(t, onDisk(t, o), "b@3s=2")
	want(t, open(t, o).Latest(), "b@3s=2")
}

func TestRetain(t *testing.T) {
	o, c := options(t)
	write(t, o, historyName, line(t, reading("gone-from-history-only", 0, 1))+"\n")
	s := open(t, o)
	note(s, c, "keep", 0, quota(2))
	note(s, c, "drop", 0, quota(3))
	s.Retain(map[string]string{"keep": ""})
	want(t, s.Latest(), "keep@0s=2")
	want(t, history(t, s, "drop"))
	want(t, history(t, s, "gone-from-history-only"))
	s.flush()
	want(t, onDisk(t, o), "keep@0s=2")
}

func TestHistoryFiltersOrdersAndLimits(t *testing.T) {
	o, c := options(t)
	s := open(t, o)
	note(s, c, "a", 0, quota(1))
	note(s, c, "b", time.Minute, quota(9))
	note(s, c, "a", 10*time.Minute, quota(2))
	s.flush()
	note(s, c, "a", 20*time.Minute, quota(3))
	s.mu.Lock()
	flushed := s.written["a"].reading
	s.queue = append(s.queue, queued{reading: flushed}, queued{reading: reading("a", 10*time.Minute, 2)})
	s.mu.Unlock()
	want(t, history(t, s, "a"), "a@0s=1", "a@10m0s=2", "a@20m0s=3")
	for _, tc := range []struct {
		since, until time.Time
		max          int
		want         []string
	}{
		{since: start.Add(10 * time.Minute), want: []string{"a@10m0s=2", "a@20m0s=3"}},
		{until: start.Add(10 * time.Minute), want: []string{"a@0s=1", "a@10m0s=2"}},
		{since: start.Add(time.Minute), until: start.Add(11 * time.Minute), want: []string{"a@10m0s=2"}},
		{max: 2, want: []string{"a@10m0s=2", "a@20m0s=3"}},
		{until: start.Add(10 * time.Minute), max: 1, want: []string{"a@10m0s=2"}},
	} {
		got, err := s.History("a", tc.since, tc.until, tc.max)
		if err != nil {
			t.Fatal(err)
		}
		want(t, got, tc.want...)
	}
}

func TestHistoryOfOneAccountSkipsLinesOfOthers(t *testing.T) {
	o, _ := options(t)
	odd := []string{"a", "ab", "a@b.com", "a+b&c", "tab\there", "é", `quote"d`, `back\slash`}
	var lines []string
	for i, account := range odd {
		r := reading(account, time.Duration(i)*time.Minute, float64(i))
		r.Quota.Limits[0].Label = "a"
		lines = append(lines, line(t, r))
	}
	lines = append(lines, `{"account":"\u00e9","at":"`+start.Add(time.Hour).Format(time.RFC3339)+`","source":"reply","quota":{"limits":[{"id":"x","used_percent":9}]}}`)
	write(t, o, historyName, lines...)
	s := open(t, o)
	for i, account := range odd {
		got := history(t, s, account)
		if account == "é" {
			if len(got) != 2 {
				t.Errorf("history of %q has %d readings, want its plain and its escaped line", account, len(got))
			}
			continue
		}
		if len(got) != 1 || got[0].Account != account || *got[0].Quota.Limits[0].UsedPercent != float64(i) {
			t.Errorf("history of %q = %+v, want only its own reading", account, got)
		}
	}
	if got := history(t, s, "missing"); len(got) != 0 {
		t.Errorf("history of an unknown account = %+v", got)
	}
}

func TestAccountMentionIsOnlyForAccountsWrittenAsTheyAre(t *testing.T) {
	for account, want := range map[string]string{"a@b.com": `"a@b.com"`, "a+b-c_d": `"a+b-c_d"`, "a&b": "", `q"`: "", "é": "", "": "", "t\tx": ""} {
		if got := string(accountMention(account)); got != want {
			t.Errorf("accountMention(%q) = %q, want %q", account, got, want)
		}
	}
}

func TestCorruptFilesAreSurvived(t *testing.T) {
	for name, content := range map[string]string{
		"garbage":       "{not json",
		"wrong version": `{"v":2,"data":[{"account":"a","at":"2026-03-01T12:00:00Z","source":"check","quota":{"limits":[]}}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			o, _ := options(t)
			write(t, o, latestName, content)
			s := open(t, o)
			if got := s.Latest(); len(got) != 0 {
				t.Fatalf("latest = %v", got)
			}
			s.Note(reading("a", 0, 1))
			s.Close()
			want(t, open(t, o).Latest(), "a@0s=1")
		})
	}
	t.Run("history", func(t *testing.T) {
		o, c := options(t)
		s := open(t, o)
		write(t, o, historyName, line(t, reading("a", 0, 1)), "{broken", line(t, reading("a", time.Second, 2)), `{"account":"a","at":"2026`)
		want(t, history(t, s, "a"), "a@0s=1", "a@1s=2")
		note(s, c, "a", 2*time.Second, quota(3))
		s.flush()
		want(t, history(t, s, "a"), "a@0s=1", "a@1s=2", "a@2s=3")
		s.Close()
		open(t, o)
		want(t, onDisk(t, o), "a@0s=1", "a@1s=2", "a@2s=3")
	})
}

func TestFailedSaveIsRetried(t *testing.T) {
	o, c := options(t)
	write(t, Options{Dir: filepath.Dir(o.Dir)}, filepath.Base(o.Dir), "a file where the folder goes")
	s := open(t, o)
	note(s, c, "a", 0, quota(1))
	s.flush()
	want(t, s.Latest(), "a@0s=1")
	if err := os.Remove(o.Dir); err != nil {
		t.Fatal(err)
	}
	s.flush()
	want(t, onDisk(t, o), "a@0s=1")
	want(t, open(t, o).Latest(), "a@0s=1")
}

func TestReadingsWaitingOnAFailingSaveStayWithinTheCap(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only folder, so the save cannot be made to fail")
	}
	o, c := options(t)
	each := int64(len(line(t, reading("a", 0, 10))) + 1)
	o.MaxBytes = 4 * each
	if err := os.MkdirAll(o.Dir, 0o500); err != nil {
		t.Fatal(err)
	}
	s := open(t, o)
	for i := range 20 {
		note(s, c, "a", time.Duration(i)*5*time.Minute, quota(float64(10+i)))
		s.flush()
	}
	waiting := history(t, s, "a")
	if size := int64(len(waiting)) * each; size > o.MaxBytes || len(waiting) == 0 || points(waiting)[len(waiting)-1] != "a@1h35m0s=29" {
		t.Fatalf("readings waiting to be saved = %q (%d bytes), want the newest within %d bytes", points(waiting), size, o.MaxBytes)
	}
	if err := os.Chmod(o.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	s.flush()
	want(t, onDisk(t, o), points(waiting)...)
}

func TestConcurrentUse(t *testing.T) {
	o, _ := options(t)
	o.Now = nil
	o.Gap, o.SaveEvery = time.Millisecond, time.Millisecond
	s := open(t, o)
	var wg sync.WaitGroup
	for _, account := range []string{"a", "b", "c", "d"} {
		wg.Go(func() {
			for i := range 100 {
				s.Note(Reading{Account: account, At: time.Now(), Source: "reply", Quota: quota(float64(i))})
				switch {
				case i%17 == 0:
					s.Forget(account)
				case i%13 == 0:
					s.Retain(map[string]string{"a": "", "b": "", "c": "", "d": ""})
				case i%7 == 0:
					if _, err := s.History(account, time.Time{}, time.Time{}, 5); err != nil {
						t.Error(err)
					}
				default:
					s.Latest()
				}
			}
		})
	}
	wg.Wait()
	s.Close()
	if got := open(t, o).Latest(); len(got) != 4 {
		t.Fatalf("latest = %q", points(got))
	}
}

func TestHistoryKeepsNoResets(t *testing.T) {
	r := clone(Reading{Account: "a", Quota: &protocol.Quota{Resets: []protocol.QuotaReset{{ID: "r1", Usable: true}}}})
	if len(r.Quota.Resets) != 0 {
		t.Errorf("clone kept resets %+v", r.Quota.Resets)
	}
	parsed, ok := parse([]byte(`{"account":"a","quota":{"limits":[],"resets":[{"id":"r1","usable":true}]}}`))
	if !ok || len(parsed.Quota.Resets) != 0 {
		t.Errorf("parse = %+v, %v, want no resets", parsed, ok)
	}
}

func BenchmarkHistoryOfOneAccountAmongTwenty(b *testing.B) {
	o := Options{Dir: filepath.Join(b.TempDir(), "state"), Now: func() time.Time { return start }}
	var data bytes.Buffer
	enc := json.NewEncoder(&data)
	for i := 0; data.Len() < 20<<20; i++ {
		used := float64(i % 100)
		err := enc.Encode(Reading{Account: "account-" + strconv.Itoa(i%20) + "@example.com", At: start.Add(-time.Duration(i) * time.Second), Source: "reply",
			Quota: &protocol.Quota{Plan: "pro", PlanTier: "t", Limits: []protocol.QuotaLimit{
				{ID: "five_hour", Label: "5 hours", UsedPercent: &used, ResetsAt: 1000},
				{ID: "weekly", Label: "Weekly", UsedPercent: &used, ResetsAt: 2000},
				{ID: "sonnet", Label: "Sonnet weekly", UsedPercent: &used, ResetsAt: 2000},
			}}})
		if err != nil {
			b.Fatal(err)
		}
	}
	if err := os.MkdirAll(o.Dir, 0o700); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(o.Dir, historyName), data.Bytes(), 0o600); err != nil {
		b.Fatal(err)
	}
	s := Open(o)
	b.Cleanup(s.Close)
	b.SetBytes(int64(data.Len()))
	b.ResetTimer()
	for range b.N {
		got, err := s.History("account-7@example.com", time.Time{}, time.Time{}, 0)
		if err != nil || len(got) == 0 {
			b.Fatalf("%d readings, %v", len(got), err)
		}
	}
}

func TestProviderSwitchKeepsHistorySeparateUntilTheAccountIsRemoved(t *testing.T) {
	o, c := options(t)
	s := open(t, o)
	use := func(provider string) { s.Retain(map[string]string{"a": provider}) }
	add := func(provider string, at time.Duration, value float64) {
		c.set(at)
		r := reading("a", at, value)
		r.Provider = provider
		s.Note(r)
	}
	use("first")
	add("first", 0, 10)
	add("first", time.Minute, 20)
	use("second")
	want(t, s.Latest())
	want(t, history(t, s, "a"))
	add("second", 2*time.Minute, 30)
	want(t, history(t, s, "a"), "a@2m0s=30")
	s.Close()
	s = open(t, o)
	use("first")
	want(t, history(t, s, "a"), "a@0s=10", "a@1m0s=20")
	use("second")
	want(t, history(t, s, "a"), "a@2m0s=30")
	s.Retain(nil)
	s.Close()
	want(t, onDisk(t, o))
}

func TestProviderSwitchDoesNotHideQueuedHistoryFromRemoval(t *testing.T) {
	o, _ := options(t)
	s := open(t, o)
	r := reading("a", 0, 10)
	r.Provider = "first"
	s.Note(r)
	s.Retain(map[string]string{"a": "second"})
	s.Retain(nil)
	s.Close()
	want(t, history(t, open(t, o), "a"))
}
