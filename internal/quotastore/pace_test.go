package quotastore

import (
	"testing"
	"time"
)

func TestQuotaPace(t *testing.T) {
	for _, tc := range []struct {
		name string
		used []float64
		want time.Duration
	}{
		{"short", []float64{40, 50, 60, 70, 80}, 90 * time.Minute},
		{"enough", []float64{20, 25, 30, 35, 40}, 4 * time.Hour},
		{"too few", []float64{50, 60}, 0},
		{"one burst", []float64{40, 40, 40, 40, 80}, 0},
		{"changed pace", []float64{40, 42, 44, 62, 80}, 0},
		{"near the boundary", []float64{40, 45, 50, 55, 60}, 0},
		{"refill", []float64{70, 80, 30, 40, 50}, 0},
		{"small change", []float64{50, 50.5, 51, 51.5, 52}, 0},
		{"used up", []float64{60, 70, 80, 90, 100}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o, c := options(t)
			s := open(t, o)
			for i, v := range tc.used {
				q := quota(v)
				q.Limits[0].ResetsAt = start.Add(3 * time.Hour).Unix()
				q.Limits[0].WindowSeconds = 5 * 3600
				note(s, c, "a", time.Duration(i)*15*time.Minute, q)
			}
			check := func(s *Store, expected time.Duration) {
				t.Helper()
				got := s.Pace("a", c.now())["five_hour"]
				if expected == 0 && got != 0 || expected > 0 && got != start.Add(expected).Unix() {
					t.Fatalf("predicted %d, want %v from start", got, expected)
				}
			}
			check(s, tc.want)
			s.Close()
			s = open(t, o)
			check(s, tc.want)
			c.set(2 * time.Hour)
			check(s, 0)
			c.set(time.Hour)
			s.Forget("a")
			check(s, 0)
		})
	}
}
