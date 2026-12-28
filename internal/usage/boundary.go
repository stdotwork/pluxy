package usage

import (
	"bytes"
	"cmp"
	"os"
	"slices"
	"sort"
	"time"
)

const (
	maxCachedCalendarDays = 192
	maxCalendarDayBytes   = 128 << 10
	maxBoundaryDays       = 4
	maxBoundaryBytes      = 2 << 20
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

func (f Filter) boundaries(midnights []time.Time) map[string]*boundaryDay {
	var days map[string]*boundaryDay
	for i, at := range append([]time.Time{f.Since, f.Until}, midnights...) {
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
		switch i {
		case 0:
			b.first, b.since = at.Hour(), at
		case 1:
			b.last, b.until = at.Hour(), at
		default:
			b.clipped.midnights = append(b.clipped.midnights, at)
		}
	}
	return days
}

func (b *boundaryDay) includes(hour int) bool {
	return hour == b.first || hour == b.last || !b.clipped.midnight(hour).IsZero()
}

func byHour(r summaryRow, hour int) int { return cmp.Compare(r.Hour, hour) }

func (b *boundaryDay) populated(rows []summaryRow) bool {
	for hour := range 24 {
		if b.includes(hour) {
			if _, ok := slices.BinarySearchFunc(rows, hour, byHour); ok {
				return true
			}
		}
	}
	return false
}

func (b *boundaryDay) keepsRecords() bool {
	return len(b.clipped.midnights) == 0 && b.bytes <= maxBoundaryBytes
}

func (b *boundaryDay) mayHold(line []byte) bool {
	_, val, ok := bytes.Cut(line, []byte(`"timestamp":"`))
	if !ok {
		return true
	}
	stamp, rest, ok := bytes.Cut(val, []byte{'"'})
	if !ok || bytes.Contains(rest, []byte(`"timestamp"`)) {
		return true
	}
	at, err := time.Parse(time.RFC3339Nano, string(stamp))
	return err != nil || b.includes(at.UTC().Hour())
}

func (b *boundaryDay) contains(at time.Time) bool {
	return !at.Before(b.since) && (b.until.IsZero() || at.Before(b.until))
}

func (b *boundaryDay) add(e *Event, hour int) {
	if !b.includes(hour) {
		return
	}
	if b.contains(e.Timestamp) {
		b.clipped.add(e, hour)
	}
	if !b.keepsRecords() {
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
	if b.keepsRecords() {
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

func (b *boundaryDay) reuse(s *Store, path string) bool {
	cache := s.boundaries
	if len(b.clipped.midnights) > 0 {
		cache = s.calendars
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return true
	}
	for _, c := range cache {
		if c.day != b.day || c.first != b.first || c.last != b.last || !sameDayFile(c.info, info) {
			continue
		}
		if c.keepsRecords() || c.since.Equal(b.since) && c.until.Equal(b.until) &&
			slices.Equal(c.clipped.midnights, b.clipped.midnights) {
			b.info, b.records, b.bytes, b.clipped = c.info, c.records, c.bytes, c.clipped
			return true
		}
	}
	return false
}

func (s *Store) forgetBoundaries(day string) {
	s.boundaries = slices.DeleteFunc(s.boundaries, func(c *boundaryDay) bool { return c.day == day })
	s.calendars = slices.DeleteFunc(s.calendars, func(c *boundaryDay) bool { return c.day == day })
}

func (s *Store) rememberBoundary(b *boundaryDay) {
	cache, limit, budget := &s.boundaries, maxBoundaryDays, maxBoundaryBytes
	calendar := len(b.clipped.midnights) > 0
	if calendar {
		cache, limit, budget = &s.calendars, maxCachedCalendarDays, maxCalendarDayBytes
	}
	if !b.keepsRecords() && b.clipped.bytes > budget {
		return
	}
	*cache = slices.DeleteFunc(*cache, func(c *boundaryDay) bool {
		return c.day == b.day && (calendar || c.first == b.first && c.last == b.last)
	})
	if len(*cache) == limit {
		*cache = slices.Delete(*cache, 0, 1)
	}
	*cache = append(*cache, b)
}

func (s *Store) appendDay(out []*daySummaryFile, ds *daySummaryFile, b *boundaryDay) []*daySummaryFile {
	if b == nil || b.info == nil {
		return append(out, ds)
	}
	s.rememberBoundary(b)
	from, _ := slices.BinarySearchFunc(ds.Rows, b.first+1, byHour)
	to, _ := slices.BinarySearchFunc(ds.Rows, b.last, byHour)
	view := *ds
	view.Rows = ds.Rows[from:max(from, to)]
	rows := b.clipped.rows
	if b.keepsRecords() {
		rows = b.records.between(b.since, b.until)
	}
	split, _ := slices.BinarySearchFunc(rows, b.first+1, byHour)
	if split > 0 {
		out = append(out, &daySummaryFile{Day: ds.Day, Rows: rows[:split]})
	}
	for _, at := range b.clipped.midnights {
		if at.Hour() <= b.first || at.Hour() >= b.last {
			continue
		}
		first, _ := slices.BinarySearchFunc(view.Rows, at.Hour(), byHour)
		next, _ := slices.BinarySearchFunc(view.Rows, at.Hour()+1, byHour)
		if first > 0 {
			out = append(out, &daySummaryFile{Day: ds.Day, Rows: view.Rows[:first]})
		}
		end, _ := slices.BinarySearchFunc(rows, at.Hour()+1, byHour)
		if end > split {
			out = append(out, &daySummaryFile{Day: ds.Day, Rows: rows[split:end]})
		}
		view.Rows = view.Rows[next:]
		split = end
	}
	out = append(out, &view)
	if split < len(rows) {
		out = append(out, &daySummaryFile{Day: ds.Day, Rows: rows[split:]})
	}
	return out
}
