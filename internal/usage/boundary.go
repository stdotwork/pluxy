package usage

import (
	"cmp"
	"os"
	"slices"
	"sort"
	"time"
)

const (
	maxBoundaryDays  = 4
	maxBoundaryBytes = 2 << 20
)

type boundaryDay struct {
	day          string
	first, last  int
	since, until time.Time
	info         os.FileInfo
	records      boundaryRecords
	bytes        int
	clipped      hourRows
}

type boundaryRecords struct {
	at   []time.Time
	rows []summaryRow
}

func (r boundaryRecords) Len() int           { return len(r.at) }
func (r boundaryRecords) Less(i, j int) bool { return r.at[i].Before(r.at[j]) }
func (r boundaryRecords) Swap(i, j int) {
	r.at[i], r.at[j] = r.at[j], r.at[i]
	r.rows[i], r.rows[j] = r.rows[j], r.rows[i]
}

func (r boundaryRecords) between(since, until time.Time) []summaryRow {
	lo, _ := slices.BinarySearchFunc(r.at, since, time.Time.Compare)
	hi := len(r.rows)
	if !until.IsZero() {
		hi, _ = slices.BinarySearchFunc(r.at, until, time.Time.Compare)
	}
	return r.rows[lo:max(lo, hi)]
}

func (f Filter) boundaries() map[string]*boundaryDay {
	var days map[string]*boundaryDay
	for i, at := range []time.Time{f.Since, f.Until} {
		if at.Equal(at.Truncate(time.Hour)) {
			continue
		}
		if days == nil {
			days = make(map[string]*boundaryDay)
		}
		at = at.UTC()
		day := at.Format(dayLayout)
		b := days[day]
		if b == nil {
			b = &boundaryDay{day: day, first: -1, last: 24}
			days[day] = b
		}
		if i == 0 {
			b.first, b.since = at.Hour(), at
		} else {
			b.last, b.until = at.Hour(), at
		}
	}
	return days
}

func (b *boundaryDay) contains(at time.Time) bool {
	return !at.Before(b.since) && (b.until.IsZero() || at.Before(b.until))
}

func (b *boundaryDay) add(e *Event, hour int) {
	if hour != b.first && hour != b.last {
		return
	}
	if b.contains(e.Timestamp) {
		b.clipped.add(e, hour)
	}
	if b.bytes > maxBoundaryBytes {
		return
	}
	key := e.summaryKey(hour)
	b.bytes += key.bytes()
	if b.bytes > maxBoundaryBytes {
		b.records = boundaryRecords{}
		return
	}
	row := summaryRow{summaryKey: key}
	row.add(e)
	b.records.at = append(b.records.at, e.Timestamp)
	b.records.rows = append(b.records.rows, row)
}

func (b *boundaryDay) finish(info os.FileInfo) {
	b.info = info
	if b.bytes <= maxBoundaryBytes {
		sort.Stable(b.records)
		b.clipped = hourRows{}
	} else {
		b.clipped.index, b.clipped.lastEvent = nil, nil
		slices.SortFunc(b.clipped.rows, compareRows)
	}
}

func sameDayFile(a, b os.FileInfo) bool {
	return a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && os.SameFile(a, b)
}

func (b *boundaryDay) reuse(cache []*boundaryDay, path string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return true
	}
	for _, c := range cache {
		if c.day != b.day || c.first != b.first || c.last != b.last || !sameDayFile(c.info, info) {
			continue
		}
		if c.bytes <= maxBoundaryBytes || c.since.Equal(b.since) && c.until.Equal(b.until) {
			b.info, b.records, b.bytes, b.clipped = c.info, c.records, c.bytes, c.clipped
			return true
		}
	}
	return false
}

func (s *Store) forgetBoundaries(day string) {
	s.boundaries = slices.DeleteFunc(s.boundaries, func(c *boundaryDay) bool { return c.day == day })
}

func (s *Store) appendDay(out []*daySummaryFile, ds *daySummaryFile, b *boundaryDay) []*daySummaryFile {
	if b == nil || b.info == nil {
		return append(out, ds)
	}
	if b.bytes <= maxBoundaryBytes || b.clipped.bytes <= maxBoundaryBytes {
		s.boundaries = slices.DeleteFunc(s.boundaries, func(c *boundaryDay) bool {
			return c.day == b.day && c.first == b.first && c.last == b.last
		})
		if len(s.boundaries) == maxBoundaryDays {
			s.boundaries = slices.Delete(s.boundaries, 0, 1)
		}
		s.boundaries = append(s.boundaries, b)
	}
	byHour := func(r summaryRow, hour int) int { return cmp.Compare(r.Hour, hour) }
	from, _ := slices.BinarySearchFunc(ds.Rows, b.first+1, byHour)
	to, _ := slices.BinarySearchFunc(ds.Rows, b.last, byHour)
	view := *ds
	view.Rows = ds.Rows[from:max(from, to)]
	rows := b.clipped.rows
	if b.bytes <= maxBoundaryBytes {
		rows = b.records.between(b.since, b.until)
	}
	split, _ := slices.BinarySearchFunc(rows, b.first+1, byHour)
	if split > 0 {
		out = append(out, &daySummaryFile{Day: ds.Day, Rows: rows[:split]})
	}
	out = append(out, &view)
	if split < len(rows) {
		out = append(out, &daySummaryFile{Day: ds.Day, Rows: rows[split:]})
	}
	return out
}
