package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/quotastore"
)

func readSeededHistory(t *testing.T, now time.Time) map[string][]quotastore.Reading {
	t.Helper()
	dir := t.TempDir()
	if err := appendPoolQuotaHistory(dir, &demoSetup{now: now, pool: true}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "state", "quota-history.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]quotastore.Reading{}
	for line := range bytes.Lines(b) {
		var r quotastore.Reading
		if err := json.Unmarshal(line, &r); err != nil {
			t.Fatalf("line %q: %v", line, err)
		}
		out[r.Account] = append(out[r.Account], r)
	}
	return out
}

func limitOf(r quotastore.Reading, id string) (used float64, resetsAt int64) {
	for _, l := range r.Quota.Limits {
		if l.ID == id {
			return *l.UsedPercent, l.ResetsAt
		}
	}
	return -1, 0
}

func TestPoolQuotaHistoryCoversAccountsWithQuotaForThirtyDays(t *testing.T) {
	now := time.Date(2026, 12, 3, 14, 30, 7, 0, time.UTC)
	seeded := readSeededHistory(t, now)
	var accounts []string
	for id := range seeded {
		accounts = append(accounts, id)
	}
	slices.Sort(accounts)
	if want := []string{"codex-plus", "codex-pro", "gemini-free", "home-max", "side-pro", "work-max"}; !slices.Equal(accounts, want) {
		t.Fatalf("readings for %v, want the accounts that have quota: %v", accounts, want)
	}
	current := map[string][2]float64{"work-max": {38, 22}, "home-max": {81, 64}, "side-pro": {100, 7}, "codex-pro": {12, 40}, "codex-plus": {55, 70}, "gemini-free": {70, 30}}
	for id, rs := range seeded {
		first, last := rs[0], rs[len(rs)-1]
		if span := last.At.Sub(first.At); span < 29*24*time.Hour || span > 30*24*time.Hour || !last.At.Equal(now) {
			t.Errorf("%s: readings from %s to %s, want 30 days ending now", id, first.At, last.At)
		}
		if five, _ := limitOf(last, "five_hour"); five != current[id][0] {
			t.Errorf("%s: newest 5-hour reading is %v, want the account's current %v", id, five, current[id][0])
		}
		if weekly, _ := limitOf(last, "weekly"); weekly != current[id][1] {
			t.Errorf("%s: newest weekly reading is %v, want the account's current %v", id, weekly, current[id][1])
		}
		if !slices.IsSortedFunc(rs, func(a, b quotastore.Reading) int { return a.At.Compare(b.At) }) {
			t.Errorf("%s: readings are not in time order", id)
		}
	}
}

func TestPoolQuotaHistoryShowsResetsClimbsAndGaps(t *testing.T) {
	now := time.Date(2026, 12, 3, 14, 30, 7, 0, time.UTC)
	rs := readSeededHistory(t, now)["work-max"]
	var fiveResets, weeklyResets, steps, falls int
	var longest time.Duration
	for i := 1; i < len(rs); i++ {
		prevFive, prevFiveReset := limitOf(rs[i-1], "five_hour")
		five, fiveReset := limitOf(rs[i], "five_hour")
		_, prevWeeklyReset := limitOf(rs[i-1], "weekly")
		_, weeklyReset := limitOf(rs[i], "weekly")
		afterGap := rs[i].At.Sub(rs[i-1].At) > poolHistoryStep
		if fiveReset != prevFiveReset {
			fiveResets++
			if !afterGap && (fiveReset-prevFiveReset != 5*3600 || five >= prevFive) {
				t.Errorf("5-hour reset at %s: used %v after %v and resets_at %d after %d, want a fall and 5 hours later", rs[i].At, five, prevFive, fiveReset, prevFiveReset)
			}
		} else if five < prevFive && !afterGap {
			falls++
		}
		if weeklyReset != prevWeeklyReset {
			weeklyResets++
		}
		longest = max(longest, rs[i].At.Sub(rs[i-1].At))
		steps++
		if five < 0 || five > 100 {
			t.Fatalf("5-hour used %v at %s", five, rs[i].At)
		}
	}
	if falls != 0 {
		t.Errorf("%d falls inside a 5-hour window", falls)
	}
	if fiveResets < 29*24/5 || fiveResets > 31*24/5 {
		t.Errorf("%d 5-hour resets in 30 days, want one every 5 hours", fiveResets)
	}
	if weeklyResets < 3 || weeklyResets > 5 {
		t.Errorf("%d weekly resets in 30 days, want about 4", weeklyResets)
	}
	if longest != 10*time.Hour {
		t.Errorf("longest gap between readings is %s, want 10h: the gap nine days ago", longest)
	}
	var gaps int
	for i := 1; i < len(rs); i++ {
		if rs[i].At.Sub(rs[i-1].At) > time.Hour {
			gaps++
		}
	}
	if gaps != 2 {
		t.Errorf("%d gaps over an hour, want 2", gaps)
	}
}

func TestPoolQuotaHistoryIsTheSameEveryTime(t *testing.T) {
	now := time.Date(2026, 12, 3, 14, 30, 7, 0, time.UTC)
	a, b := readSeededHistory(t, now), readSeededHistory(t, now)
	for id := range a {
		if !slices.EqualFunc(a[id], b[id], func(x, y quotastore.Reading) bool {
			xs, _ := json.Marshal(x)
			ys, _ := json.Marshal(y)
			return bytes.Equal(xs, ys)
		}) {
			t.Errorf("%s: two seedings differ", id)
		}
	}
}
