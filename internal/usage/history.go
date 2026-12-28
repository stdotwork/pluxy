package usage

import (
	"bufio"
	"bytes"
	"cmp"
	"log"
	"path/filepath"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/internal/private"
)

func (s *Store) EventsBefore(f Filter, before uint64, limit int) Page {
	p, kept, today := s.keptBefore(f, before, limit)
	if s.dir != "" && !p.More && before != 1 {
		s.addOlder(&p, f, before, kept, limit, today)
	}
	if n := len(p.Events); n > 0 {
		p.Next = p.Events[n-1].Seq
	}
	return p
}

func (s *Store) keptBefore(f Filter, before uint64, limit int) (p Page, oldest uint64, today string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
	p, today = Page{Events: []Event{}, Next: before}, s.now().UTC().Format(dayLayout)
	oldest = s.seq + 1
	if s.n > 0 {
		oldest = s.ring[s.head].Seq
	}
	for i := s.n - 1; i >= 0; i-- {
		e := &s.ring[(s.head+i)%len(s.ring)]
		if (before > 0 && e.Seq >= before) || !f.match(e) {
			continue
		}
		if len(p.Events) == limit {
			p.More = true
			break
		}
		p.Events = append(p.Events, *e)
	}
	return p, oldest, today
}

func (s *Store) addOlder(p *Page, f Filter, before, kept uint64, limit int, today string) {
	if s.writtenSeq.Load() < s.queuedSeq.Load() {
		s.Flush()
	}
	days, err := s.dayFiles(f)
	if err != nil {
		log.Printf("usage: reading older requests: %v", err)
		return
	}
	below := kept
	if before > 0 {
		below = min(below, before)
	}
	want := limit + 1 - len(p.Events)
	codes := codeMarks(f.ErrorCodes)
	var older []Event
	for enough := false; len(days) > 0; days = days[:len(days)-1] {
		day := days[len(days)-1]
		path := filepath.Join(s.dir, day+daySuffix)
		if firstSeq(path) >= below || day < today && !s.mayHold(day, f) {
			continue
		}
		if err := readDayFileLines(path, codes.mayHold, func(e Event) {
			if e.Seq > 0 && e.Seq < below && f.match(&e) {
				older = append(older, e)
			}
		}); err != nil {
			log.Printf("usage: reading %s: %v", day, err)
		}
		if enough {
			break
		}
		enough = len(older) >= want
	}
	slices.SortFunc(older, func(a, b Event) int { return cmp.Compare(b.Seq, a.Seq) })
	if len(older) >= want {
		p.More, older = true, older[:want-1]
	}
	p.Events = append(p.Events, older...)
}

func (s *Store) KeptSince() *time.Time {
	s.mu.Lock()
	today := s.now().UTC().Format(dayLayout)
	var first time.Time
	for i := range s.n {
		if at := s.ring[(s.head+i)%len(s.ring)].Timestamp; first.IsZero() || at.Before(first) {
			first = at
		}
	}
	s.mu.Unlock()
	if s.dir != "" {
		if days := s.listClosedDays(Filter{}, today); len(days) > 0 {
			if day, err := time.Parse(dayLayout, days[0]); err == nil && (first.IsZero() || day.Before(first)) {
				first = day
			}
		}
	}
	if first.IsZero() {
		return nil
	}
	return &first
}

type codeMarks []string

func (codes codeMarks) mayHold(line []byte) bool {
	return len(codes) == 0 || bytes.Contains(line, []byte(`"error_code"`)) &&
		slices.ContainsFunc(codes, func(code string) bool { return bytes.Contains(line, []byte(code)) })
}

func firstSeq(path string) (seq uint64) {
	f, err := private.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	for r := bufio.NewReaderSize(f, 4<<10); seq == 0 && err == nil; {
		var line []byte
		line, err = r.ReadBytes('\n')
		if e, ok := decodeRecord(line); ok {
			seq = e.Seq
		}
	}
	return seq
}

func (s *Store) mayHold(day string, f Filter) bool {
	start, err := time.Parse(dayLayout, day)
	if err != nil {
		return true
	}
	byCode := len(f.ErrorCodes) > 0
	weekHour := f.WeekHour
	f.ErrorCodes, f.WeekHour = nil, nil
	for _, ds := range s.loadDaySummaries([]string{day}) {
		return slices.ContainsFunc(ds.Rows, func(r summaryRow) bool {
			at := start.Add(time.Duration(r.Hour) * time.Hour)
			end := at.Add(time.Hour)
			return (r.Failed || !byCode) && f.matchSummaryRow(&r, at, end) && weekHour.overlaps(at, end)
		})
	}
	return true
}

func (w *WeekHour) overlaps(start, end time.Time) bool {
	if w != nil && w.UTCHourStart {
		return w.holds(start)
	}
	if w.holds(start) || w.holds(end.Add(-time.Nanosecond)) {
		return true
	}
	_, change := start.In(w.Zone).ZoneBounds()
	return !change.IsZero() && change.Before(end)
}
