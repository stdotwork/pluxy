package usage

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

const laptopID = "22222222222222222222222222222222"

func TestDeviceRecordsAreFilteredAndBrokenDownByDevice(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	c := &clock{t: now}
	s, err := openStore(Options{Dir: dir}, c.now, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	yesterday := now.Add(-20 * time.Hour)
	s.Add(Event{Timestamp: yesterday, Model: "m", Device: laptopID, DeviceName: "laptop"})
	s.Add(Event{Timestamp: now.Add(-time.Minute), Model: "m", Device: laptopID, DeviceName: "laptop"})
	s.Add(Event{Timestamp: now.Add(-time.Minute), Model: "m", Device: "33333333333333333333333333333333", DeviceName: "desk"})
	s.Add(Event{Timestamp: now.Add(-time.Minute), Model: "m"})
	s.Flush()

	week := now.Add(-7 * 24 * time.Hour)
	for _, c := range []struct {
		name string
		f    Filter
		want int64
	}{
		{"every record", Filter{Since: week}, 4},
		{"by the device's id", Filter{Since: week, Device: laptopID}, 2},
		{"by the device's name", Filter{Since: week, Device: "laptop"}, 2},
		{"this pluxy's own", Filter{Since: week, ThisPluxy: true}, 1},
		{"no such device", Filter{Since: week, Device: "phone"}, 0},
	} {
		if got := s.Summarize(c.f, 0, 0).Requests; got != c.want {
			t.Errorf("%s: %d requests, want %d", c.name, got, c.want)
		}
		if page := s.Events(c.f, 0, 100); int64(len(page.Events)) != c.want {
			t.Errorf("%s: %d events, want %d", c.name, len(page.Events), c.want)
		}
	}

	sum := s.Summarize(Filter{Since: week}, 0, 0)
	got := map[string]string{}
	counts := map[string]int64{}
	for _, g := range sum.Devices {
		got[g.Name], counts[g.Name] = g.Label, g.Requests
	}
	if len(sum.Devices) != 2 || got[laptopID] != "laptop" || counts[laptopID] != 2 || counts["33333333333333333333333333333333"] != 1 {
		t.Fatalf("devices breakdown %+v, want laptop with 2 (one from a closed day) and desk with 1, and none for this pluxy's own", sum.Devices)
	}
	page := s.Events(Filter{Device: "laptop"}, 0, 100)
	if !slices.ContainsFunc(page.Events, func(e Event) bool { return e.Device == laptopID && e.DeviceName == "laptop" }) {
		t.Errorf("events %+v do not say which device made them", page.Events)
	}
}

func TestAddTellsTheObserverWithTheSeq(t *testing.T) {
	s, err := openStore(Options{}, (&clock{t: time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)}).now, nil)
	if err != nil {
		t.Fatal(err)
	}
	var seen []Event
	s.OnAdd(func(e Event) { seen = append(seen, e) })
	seq := s.Add(Event{Model: "m"})
	if len(seen) != 1 || seen[0].Seq != seq || seen[0].Model != "m" {
		t.Fatalf("the observer saw %+v, want the added event with seq %d", seen, seq)
	}
}

func TestDeviceRequestsReadOneDayOnce(t *testing.T) {
	now := time.Date(2026, 11, 19, 11, 0, 0, 0, time.UTC)
	s, err := openStore(Options{Dir: t.TempDir(), MaxEvents: 2}, func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, e := range []Event{
		{Timestamp: now.Add(-2 * time.Hour), Device: laptopID},
		{Timestamp: now.Add(-time.Hour), Device: laptopID, Failed: true},
		{Timestamp: now.Add(-time.Minute)},
		{Timestamp: now, Device: laptopID},
	} {
		s.Add(e)
	}
	s.Flush()
	reads := 0
	s.onReadRaw = func(day string) { reads++ }
	s.DeviceRequests(now, nil)
	if reads != 0 {
		t.Errorf("empty device list read today's file %d times, want none", reads)
	}
	reads = 0
	got := s.DeviceRequests(now, []string{laptopID})
	if v := got[laptopID]; v.LastHour != 2 || v.Today != 3 {
		t.Errorf("counts %+v, want 2 in last hour and 3 today", v)
	}
	if reads != 1 {
		t.Errorf("device list read today's file %d times, want one", reads)
	}
}

func TestDeviceRequestWindows(t *testing.T) {
	now := time.Date(2026, 11, 19, 0, 30, 0, 0, time.UTC)
	for _, limit := range []int{2, 20} {
		s, err := openStore(Options{Dir: t.TempDir(), MaxEvents: limit}, func() time.Time { return now }, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, ago := range []time.Duration{10 * time.Minute, 30 * time.Minute, 40 * time.Minute, 80 * time.Minute, 2 * time.Hour, 8 * time.Hour, 12 * time.Hour} {
			s.Add(Event{Timestamp: now.Add(-ago), Device: laptopID})
		}
		s.Add(Event{Timestamp: now, Device: "other"})
		s.Add(Event{Timestamp: now, Device: "unlinked"})
		s.Add(Event{Timestamp: now})
		s.Flush()
		for _, tc := range []struct {
			offset int
			today  int64
		}{{0, 2}, {11 * 60, 6}, {330, 5}, {-5 * 60, 7}} {
			at := now.In(time.FixedZone("home", tc.offset*60))
			counts := s.DeviceRequests(at, []string{laptopID, "other", "idle"})
			if got := counts[laptopID]; got.LastHour != 4 || got.Today != tc.today {
				t.Errorf("ring %d, offset %d: %+v, want 4 last hour including overlapping closed hours and %d today", limit, tc.offset, got, tc.today)
			}
			if len(counts) != 3 || counts["other"] != (DeviceRequests{LastHour: 1, Today: 1}) || counts["idle"] != (DeviceRequests{}) {
				t.Errorf("counts: %+v", counts)
			}
		}
		s.Close()
	}
}

func TestDeviceRequestsRetainPendingAndFallbackRecords(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	path := filepath.Join(dir, "2026-11-19.jsonl")
	appendEvents(t, path, Event{Seq: 1, Timestamp: now, Device: laptopID}, Event{Seq: 2, Timestamp: now, Device: laptopID})
	release := make(chan struct{})
	w := dayWriter{dir: dir}
	defer w.close()
	s, err := openStore(Options{Dir: dir, MaxEvents: 1}, func() time.Time { return now }, func(day string, line []byte) error {
		<-release
		return w.append(day, line)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	s.flushTimeout = 25 * time.Millisecond
	check := func(want int64) {
		t.Helper()
		v := s.DeviceRequests(now, []string{laptopID})[laptopID]
		if v.LastHour != want || v.Today != want {
			t.Fatalf("got %+v, want %d in both windows", v, want)
		}
	}
	check(2)
	s.Add(Event{Timestamp: now, Device: laptopID})
	check(3)
	unblock()
	s.Flush()
	check(3)
	w.close()
	if err := os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}
	check(1)
	if err := os.Rename(path+".saved", path); err != nil {
		t.Fatal(err)
	}
	check(3)
}

func TestDeviceRequestsWithoutDiskUseExactTimesAcrossMidnight(t *testing.T) {
	now := time.Date(2026, 11, 19, 0, 30, 0, 0, time.UTC)
	s, err := openStore(Options{}, func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, ago := range []time.Duration{time.Hour + time.Second, time.Hour, 30 * time.Minute} {
		s.Add(Event{Timestamp: now.Add(-ago), Device: laptopID})
	}
	if got := s.DeviceRequests(now, []string{laptopID})[laptopID]; got.LastHour != 2 || got.Today != 1 {
		t.Fatalf("got %+v, want 2 in last hour and 1 today", got)
	}
}

func TestDeviceRequestsFollowTheClockAndChangesToTodaysFile(t *testing.T) {
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	path := filepath.Join(dir, "2026-11-19.jsonl")
	appendEvents(t, path, Event{Seq: 1, Timestamp: now.Add(-time.Hour), Device: "desk"}, Event{Seq: 2, Timestamp: now, Device: "work"})
	s, err := openStore(Options{Dir: dir, MaxEvents: 1}, func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	check := func(id string, lastHour, today int64) {
		t.Helper()
		got := s.DeviceRequests(now, []string{id})[id]
		if got != (DeviceRequests{LastHour: lastHour, Today: today}) {
			t.Fatalf("%s at %v: got %+v, want %d last hour and %d today", id, now, got, lastHour, today)
		}
	}
	check("desk", 1, 1)
	now = now.Add(time.Nanosecond)
	check("desk", 0, 1)
	check("work", 1, 1)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	write := func(data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	b = bytes.Replace(b, []byte("desk"), []byte("work"), 1)
	write(b)
	appendEvents(t, path, Event{Seq: 3, Timestamp: now, Device: "desk"})
	check("work", 1, 2)
	check("desk", 1, 1)
	write(b[:len(b)-1])
	check("work", 1, 2)
	write(append(b[:len(b)-1:len(b)-1], 'x', '\n'))
	check("work", 0, 1)
	write(b)
	check("work", 1, 2)
}

func TestDeviceRequestsKeepOnlyLinkedTimesForTheCurrentUTCDay(t *testing.T) {
	c := &clock{t: time.Date(2026, 11, 19, 23, 45, 0, 0, time.UTC)}
	s, err := openStore(Options{Dir: t.TempDir(), MaxEvents: 1}, c.now, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Add(Event{Timestamp: c.now()})
	if got := s.DeviceRequests(c.now(), []string{""})[""]; got != (DeviceRequests{1, 1}) {
		t.Errorf("local request in memory: got %+v, want 1 in both windows", got)
	}

	s.Add(Event{Timestamp: c.now(), Device: laptopID})
	s.Flush()
	if got := s.DeviceRequests(c.now(), []string{laptopID})[laptopID]; got != (DeviceRequests{1, 1}) {
		t.Fatalf("linked request: got %+v, want 1 in both windows", got)
	}
	if len(s.deviceLog.times[laptopID]) != 1 || len(s.deviceLog.times[""]) != 0 {
		t.Errorf("cached times %v, want only the laptop", s.deviceLog.times)
	}
	for range 2 {
		got := s.DeviceRequests(c.now(), []string{laptopID, ""})
		if got[laptopID] != (DeviceRequests{1, 1}) || got[""] != (DeviceRequests{1, 1}) {
			t.Errorf("local and linked requests on disk: got %+v, want 1 each in both windows", got)
		}
	}
	s.DeviceRequests(c.now(), []string{laptopID})
	c.add(30 * time.Minute)
	if got := s.DeviceRequests(c.now(), []string{laptopID})[laptopID]; got != (DeviceRequests{1, 0}) {
		t.Errorf("after midnight: got %+v, want 1 last hour and none today", got)
	}
	if len(s.deviceLog.times) != 0 {
		t.Errorf("still caching %v after midnight", s.deviceLog.times)
	}
}
