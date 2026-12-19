package usage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestOpenRefillsEveryDayOfAHistoryWindowLongerThanTwoDays(t *testing.T) {
	dir := t.TempDir()
	c := &clock{t: time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)}
	writeLine := func(day string, e Event) {
		b, err := json.Marshal(diskEvent{V: 1, Event: e})
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.OpenFile(filepath.Join(dir, day+".jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.Write(append(b, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	writeLine("2026-11-16", Event{Seq: 1, Timestamp: c.now().Add(-80 * time.Hour), Model: "older-than-the-window"})
	writeLine("2026-11-16", Event{Seq: 2, Timestamp: c.now().Add(-70 * time.Hour), Model: "three-days-ago"})
	writeLine("2026-11-18", Event{Seq: 3, Timestamp: c.now().Add(-30 * time.Hour), Model: "yesterday"})
	writeLine("2026-11-19", Event{Seq: 4, Timestamp: c.now().Add(-time.Hour), Model: "today"})

	s, err := openStore(Options{Dir: dir, MaxEvents: 100, MaxAge: 72 * time.Hour}, c.now, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	var got []string
	for _, e := range s.Events(Filter{}, 0, 100).Events {
		got = append(got, e.Model)
	}
	if want := []string{"three-days-ago", "yesterday", "today"}; !slices.Equal(got, want) {
		t.Errorf("after a restart the live view holds %v, want %v", got, want)
	}
}
