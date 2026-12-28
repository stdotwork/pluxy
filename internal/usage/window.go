package usage

import (
	"sort"
	"time"
)

type seriesWindow struct {
	bucket time.Duration
	starts []time.Time
	local  bool
}

func resolveWindow(f Filter, nowUTC time.Time, oldest *time.Time, bucket time.Duration, buckets int, zone *time.Location) seriesWindow {
	if zone != nil && bucket == 24*time.Hour && buckets <= 0 && !(f.Since.IsZero() && f.Until.IsZero()) {
		start, end := f.span(nowUTC, oldest)
		return seriesWindow{bucket: bucket, starts: localDays(start, end, zone), local: true}
	}
	bucket, buckets, first := resolveSeriesWindow(f, nowUTC, oldest, bucket, buckets)
	w := seriesWindow{bucket: bucket, starts: make([]time.Time, buckets)}
	for i := range w.starts {
		w.starts[i] = first.Add(time.Duration(i) * bucket)
	}
	return w
}

func (w seriesWindow) at(t time.Time) int {
	switch {
	case t.Before(w.starts[0]):
		return -1
	case w.local:
		return sort.Search(len(w.starts), func(i int) bool { return w.starts[i].After(t) }) - 1
	default:
		return int(t.Sub(w.starts[0]) / w.bucket)
	}
}

func calendarWindow(f Filter, now time.Time, zone *time.Location) seriesWindow {
	start, end := f.span(now, nil)
	if f.Until.IsZero() {
		end = end.Add(time.Nanosecond)
	}
	y, m, d := start.In(zone).Date()
	w := seriesWindow{bucket: 24 * time.Hour, local: true}
	for i := 0; len(w.starts) < maxSeriesBuckets; i++ {
		date := time.Date(y, m, d+i, 0, 0, 0, 0, time.UTC)
		yy, mm, dd := date.Date()
		at := time.Date(yy, mm, dd, 0, 0, 0, 0, zone)
		if at.Day() != dd {
			_, at = at.ZoneBounds()
			if at.Day() != dd {
				continue
			}
		} else if previous := at.Add(-time.Nanosecond); previous.Day() == dd {
			_, offset := previous.Zone()
			at = date.Add(-time.Duration(offset) * time.Second).In(zone)
		}
		if !at.Before(end) && len(w.starts) > 0 {
			break
		}
		w.starts = append(w.starts, at)
	}
	return w
}

func localDays(start, end time.Time, zone *time.Location) []time.Time {
	y, m, d := start.In(zone).Date()
	last := end.In(zone)
	if end.After(start) {
		last = end.Add(-time.Nanosecond).In(zone)
	}
	var days []time.Time
	for {
		day := time.Date(y, m, d+len(days), 0, 0, 0, 0, zone)
		if day.After(last) && len(days) > 0 {
			break
		}
		days = append(days, day)
	}
	return days[max(0, len(days)-maxSeriesBuckets):]
}

func (f Filter) span(nowUTC time.Time, oldest *time.Time) (start, end time.Time) {
	end = f.Until.UTC()
	if end.IsZero() {
		end = nowUTC
	}
	start = f.Since.UTC()
	if start.IsZero() && oldest != nil {
		start = oldest.UTC()
	}
	if start.IsZero() || start.After(end) {
		start = end
	}
	return start, end
}

func resolveSeriesWindow(f Filter, nowUTC time.Time, oldest *time.Time, bucket time.Duration, buckets int) (time.Duration, int, time.Time) {
	if f.Since.IsZero() && f.Until.IsZero() {
		if bucket <= 0 {
			bucket = time.Minute
		}
		if buckets <= 0 {
			buckets = 60
		}
		last := nowUTC.Truncate(bucket)
		return bucket, buckets, last.Add(-time.Duration(buckets-1) * bucket)
	}
	start, end := f.span(nowUTC, oldest)
	if bucket <= 0 {
		maxHourly := 48 * time.Hour
		if f.Until.IsZero() {
			maxHourly += 500 * time.Millisecond
		}
		if end.Sub(start) <= maxHourly {
			bucket = time.Hour
		} else {
			bucket = 24 * time.Hour
		}
	}
	if buckets <= 0 {
		lastTime := end
		if !f.Until.IsZero() && end.After(start) {
			lastTime = end.Add(-time.Nanosecond)
		}
		first := start.Truncate(bucket)
		last := lastTime.Truncate(bucket)
		if last.Before(first) {
			last = first
		}
		n := int(last.Sub(first)/bucket) + 1
		if n > maxSeriesBuckets {
			n = maxSeriesBuckets
			first = last.Add(-time.Duration(n-1) * bucket)
		}
		return bucket, n, first
	}
	last := end.Truncate(bucket)
	return bucket, buckets, last.Add(-time.Duration(buckets-1) * bucket)
}
