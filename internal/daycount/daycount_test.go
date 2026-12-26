package daycount

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/testenv"
)

var zone = time.FixedZone("UTC+11", 11*60*60)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

func open(t *testing.T, path string, clk *clock) *Store {
	t.Helper()
	s := Open(Options{Path: path, Now: clk.now, SaveEvery: time.Hour})
	t.Cleanup(s.Close)
	return s
}

func local(day, hour, minute int) time.Time {
	return time.Date(2026, 12, day, hour, minute, 0, 0, zone)
}

func TestCountsRollOverAtLocalMidnight(t *testing.T) {
	clk := &clock{t: local(2, 23, 59)}
	s := open(t, filepath.Join(t.TempDir(), "counters.json"), clk)
	s.Add("acme/guard", "rule_matches", 2)
	s.Add("acme/guard", "rule_matches", 1)
	s.Add("acme/other", "rule_matches", 5)
	if got := s.Today("acme/guard", "rule_matches"); got != 3 {
		t.Fatalf("today at 23:59 = %d, want 3", got)
	}
	clk.set(local(3, 0, 1))
	if got := s.Today("acme/guard", "rule_matches"); got != 0 {
		t.Fatalf("today just after midnight = %d, want 0", got)
	}
	s.Add("acme/guard", "rule_matches", 4)
	days := s.Days("acme/guard", "rule_matches", 3)
	want := []Day{{local(1, 0, 0), 0}, {local(2, 0, 0), 3}, {local(3, 0, 0), 4}}
	if len(days) != len(want) {
		t.Fatalf("days = %v", days)
	}
	for i := range want {
		if !days[i].Start.Equal(want[i].Start) || days[i].Count != want[i].Count {
			t.Errorf("day %d = %v %d, want %v %d", i, days[i].Start, days[i].Count, want[i].Start, want[i].Count)
		}
	}
}

func TestOnlyTheLastEightDaysAreKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "counters.json")
	clk := &clock{t: local(1, 12, 0)}
	s := open(t, path, clk)
	s.Add("acme/guard", "rule_matches", 1)
	clk.set(local(2, 12, 0))
	s.Add("acme/guard", "rule_matches", 2)
	clk.set(local(9, 12, 0))
	s.Add("acme/guard", "rule_matches", 3)
	s.Close()
	var doc struct {
		Packages map[string]map[string]map[string]int64 `json:"packages"`
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	want := map[string]int64{"2026-12-02": 2, "2026-12-09": 3}
	if got := doc.Packages["acme/guard"]["rule_matches"]; !reflect.DeepEqual(got, want) {
		t.Errorf("the file keeps %v on the 9th, want the 8 days from the 2nd: %v", got, want)
	}
}

func TestCountsSurviveARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "counters.json")
	clk := &clock{t: local(2, 10, 0)}
	s := open(t, path, clk)
	s.Add("acme/guard", "rule_matches", 3)
	s.Add("acme/hooks", "hook_timeouts", 1)
	s.Close()
	if private, err := testenv.PrivateFile(path); err != nil || !private {
		t.Errorf("the file is private: %v, %v", private, err)
	}
	s = open(t, path, clk)
	if got := s.Today("acme/guard", "rule_matches"); got != 3 {
		t.Errorf("after a restart rule_matches = %d, want 3", got)
	}
	if got := s.Today("acme/hooks", "hook_timeouts"); got != 1 {
		t.Errorf("after a restart hook_timeouts = %d, want 1", got)
	}
}

func TestACorruptFileIsIgnoredAndWrittenAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "counters.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	clk := &clock{t: local(2, 10, 0)}
	s := open(t, path, clk)
	if got := s.Today("acme/guard", "rule_matches"); got != 0 {
		t.Fatalf("today = %d from a corrupt file", got)
	}
	s.Add("acme/guard", "rule_matches", 1)
	s.Close()
	s = open(t, path, clk)
	if got := s.Today("acme/guard", "rule_matches"); got != 1 {
		t.Errorf("after the corrupt file was written again, today = %d, want 1", got)
	}
}

type syncLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *syncLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *syncLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func blockedPath(t *testing.T) (path string, unblock func()) {
	t.Helper()
	folder := filepath.Join(t.TempDir(), "state")
	if err := os.WriteFile(folder, []byte("a file where the folder should be"), 0o600); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(folder, "counters.json"), func() {
		if err := os.Remove(folder); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

func savedCount(path string) (int64, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	var doc fileDoc
	if json.Unmarshal(b, &doc) != nil {
		return 0, false
	}
	return doc.Packages["acme/guard"]["rule_matches"]["2026-12-02"], true
}

func TestAFailedSaveIsTriedAgain(t *testing.T) {
	logged := &syncLog{}
	log.SetOutput(logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	path, unblock := blockedPath(t)
	clk := &clock{t: local(2, 10, 0)}
	s := Open(Options{Path: path, Now: clk.now, SaveEvery: 50 * time.Millisecond})
	t.Cleanup(s.Close)
	s.Add("acme/guard", "rule_matches", 3)
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(logged.String(), "tries again"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the save into a missing folder did not fail")
		}
	}
	unblock()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if n, ok := savedCount(path); ok && n == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the counts were not saved again after the failed save")
		}
	}
	if n := strings.Count(logged.String(), "tries again"); n != 1 {
		t.Errorf("the failure was logged %d times, want once:\n%s", n, logged.String())
	}
}

func TestCloseSavesWhatAFailedSaveLeft(t *testing.T) {
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	path, unblock := blockedPath(t)
	clk := &clock{t: local(2, 10, 0)}
	s := Open(Options{Path: path, Now: clk.now, SaveEvery: time.Hour})
	s.Add("acme/guard", "rule_matches", 3)
	s.flush()
	if _, ok := savedCount(path); ok {
		t.Fatal("the save into a missing folder did not fail")
	}
	unblock()
	s.Close()
	if n, ok := savedCount(path); !ok || n != 3 {
		t.Errorf("after Close the file holds %d (%v), want the count the failed save left", n, ok)
	}
}

func TestSavesWaitForTheIntervalAfterAChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "counters.json")
	clk := &clock{t: local(2, 10, 0)}
	s := Open(Options{Path: path, Now: clk.now, SaveEvery: 300 * time.Millisecond})
	t.Cleanup(s.Close)
	s.Add("acme/guard", "rule_matches", 1)
	s.Add("acme/guard", "rule_matches", 1)
	time.Sleep(100 * time.Millisecond)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the file was written before the interval passed: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if b, err := os.ReadFile(path); err == nil {
			var doc fileDoc
			if err := json.Unmarshal(b, &doc); err != nil || doc.Packages["acme/guard"]["rule_matches"]["2026-12-02"] != 2 {
				t.Fatalf("the saved file holds %s (%v), want both counts", b, err)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the file was not written after the interval")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRemoveDeletesOnlyThatPackage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "counters.json")
	clk := &clock{t: local(2, 10, 0)}
	s := open(t, path, clk)
	s.Add("acme/guard", "rule_matches", 2)
	s.Add("acme/other", "rule_matches", 5)
	s.Remove("acme/guard")
	s.Close()
	s = open(t, path, clk)
	if a, b := s.Today("acme/guard", "rule_matches"), s.Today("acme/other", "rule_matches"); a != 0 || b != 5 {
		t.Errorf("after removing acme/guard the counts are %d and %d, want 0 and 5", a, b)
	}
}

func TestChangedNamesThePackage(t *testing.T) {
	var got []string
	s := Open(Options{Path: filepath.Join(t.TempDir(), "counters.json"), Changed: func(pkg string) { got = append(got, pkg) }})
	t.Cleanup(s.Close)
	s.Add("acme/guard", "rule_matches", 1)
	s.Add("acme/guard", "rule_matches", 0)
	if !reflect.DeepEqual(got, []string{"acme/guard"}) {
		t.Errorf("changed was told %v, want acme/guard once", got)
	}
}
