package usage

import (
	"slices"
	"testing"
	"time"
)

func TestTrafficCountsEachComputerByHourAndUse(t *testing.T) {
	now := time.Date(2026, 11, 19, 1, 30, 0, 0, time.UTC)
	for _, opts := range []Options{{}, {Dir: t.TempDir()}, {Dir: t.TempDir(), MaxEvents: 2}} {
		s, err := openStore(opts, func() time.Time { return now }, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range []Event{
			{Timestamp: now.Add(-25 * time.Hour), Device: laptopID, Provider: "p/a", Account: "one", KeyID: "k"},
			{Timestamp: now.Add(-3 * time.Hour), Device: laptopID, Provider: "p/a", Account: "one", KeyID: "k"},
			{Timestamp: now.Add(-time.Minute), Device: laptopID, Provider: "p/a", Account: "one", KeyID: "k", Failed: true},
			{Timestamp: now, Device: laptopID, Provider: "p/b", Account: "two", KeyID: "k", Label: "Claude Code"},
			{Timestamp: now, Provider: "p/a", Account: "one"},
		} {
			s.Add(e)
		}
		s.Flush()
		for range 2 {
			got := s.Traffic(4)
			want := []int64{1, 0, 0, 2}
			if !slices.Equal(got.Hours[laptopID], want) {
				t.Errorf("%+v: laptop by hour %v, want %v", opts, got.Hours[laptopID], want)
			}
			if !slices.Equal(got.Hours[""], []int64{0, 0, 0, 1}) || got.Labels["k"] != "Claude Code" {
				t.Errorf("%+v: this pluxy %v, labels %v", opts, got.Hours[""], got.Labels)
			}
			if !slices.Equal(got.Uses, []TrafficUse{
				{Provider: "p/a", Account: "one", Requests: 1},
				{Device: laptopID, Provider: "p/a", Account: "one", KeyID: "k", Requests: 2, Failed: 1},
				{Device: laptopID, Provider: "p/b", Account: "two", KeyID: "k", Requests: 1},
			}) {
				t.Errorf("%+v: uses %+v", opts, got.Uses)
			}
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
