package usage

import (
	"slices"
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
