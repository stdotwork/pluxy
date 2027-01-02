package usage

import (
	"bufio"
	"bytes"
	"cmp"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/internal/private"
)

func (s *Store) EventsBefore(f Filter, before uint64, limit int) Page {
	p, below, today := s.keptBefore(f, before, limit)
	if before != 0 {
		below = min(before, below)
	}
	full := p.More && (len(p.Events) == 0 || p.Events[len(p.Events)-1].Seq >= below)
	if s.dir != "" && below > 1 && !full {
		s.addOlder(&p, f, below, limit, today)
	}
	if n := len(p.Events); n > 0 {
		p.Next = p.Events[n-1].Seq
	}
	return p
}

func (s *Store) keptBefore(f Filter, before uint64, limit int) (p Page, contiguous uint64, today string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
	p, today = Page{Events: []Event{}, Next: before}, s.now().UTC().Format(dayLayout)
	contiguous = s.seq + 1
	for i := s.n - 1; i >= 0; i-- {
		e := &s.ring[(s.head+i)%len(s.ring)]
		if e.Seq+1 == contiguous {
			contiguous = e.Seq
		}
		if (before > 0 && e.Seq >= before) || !f.match(e) {
			continue
		}
		if len(p.Events) == limit {
			p.More = true
			break
		}
		p.Events = append(p.Events, *e)
	}
	return p, contiguous, today
}

type historyDay struct {
	day  string
	last uint64
}

func (s *Store) historyDays(f Filter) []historyDay {
	if s.writtenSeq.Load() < s.queuedSeq.Load() {
		s.Flush()
	}
	days, err := s.dayFiles(f)
	if err != nil {
		log.Printf("usage: reading older requests: %v", err)
	}
	ordered := make([]historyDay, 0, len(days))
	s.mu.Lock()
	for _, day := range days {
		last, known := s.daySeq[day]
		if !known {
			last = s.seq
		}
		ordered = append(ordered, historyDay{day, last})
	}
	s.mu.Unlock()
	slices.SortFunc(ordered, func(a, b historyDay) int { return cmp.Compare(b.last, a.last) })
	return ordered
}

func (s *Store) addOlder(p *Page, f Filter, below uint64, limit int, today string) {
	var keep func([]byte) bool
	if f.Trace != "" {
		id := []byte(f.Trace)
		keep = func(line []byte) bool { return bytes.Contains(line, id) }
	} else if len(f.ErrorCodes) > 0 {
		keep = codeMarks(f.ErrorCodes).mayHold
	}
	var after uint64
	if keep == nil && p.More && len(p.Events) > 0 {
		after = p.Events[len(p.Events)-1].Seq
		for i := len(p.Events) - 2; i >= 0 && p.Events[i].Seq == after+1; i-- {
			after++
		}
		if after+1 >= below {
			return
		}
	}
	seen := map[uint64]bool{}
	for i := range p.Events {
		if seq := p.Events[i].Seq; seq < below {
			seen[seq] = true
		}
	}
	trim := func() {
		slices.SortFunc(p.Events, func(a, b Event) int { return cmp.Compare(b.Seq, a.Seq) })
		if len(p.Events) > limit {
			p.More, p.Events = true, p.Events[:limit]
		}
	}
	for _, d := range s.historyDays(f) {
		if p.More && len(p.Events) > 0 && d.last <= max(after, p.Events[len(p.Events)-1].Seq) {
			break
		}
		path := filepath.Join(s.dir, d.day+daySuffix)
		if after == 0 && f.Trace == "" && (firstSeq(path) >= below || d.day < today && !s.mayHold(d.day, f)) {
			continue
		}
		if err := readDayFileLines(path, after, keep, func(e Event) {
			if e.Seq > after && e.Seq < below && !seen[e.Seq] && f.match(&e) {
				p.Events = append(p.Events, e)
				if len(p.Events) >= 2*limit {
					trim()
				}
			}
		}); err != nil {
			log.Printf("usage: reading %s: %v", d.day, err)
		}
		trim()
	}
}

func readDayTail(file *os.File, after uint64, fn func(Event)) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	end := info.Size()
	buf := make([]byte, min(end, 64<<10))
	for end > 0 {
		start := max(0, end-int64(len(buf)))
		block := buf[:end-start]
		if _, err := file.ReadAt(block, start); err != nil {
			return err
		}
		lines := bytes.Split(block, []byte{'\n'})
		if start > 0 {
			if len(lines) == 1 {
				return readDayRecords(io.LimitReader(file, end), nil, fn)
			}
			start += int64(len(lines[0]))
			lines = lines[1:]
		}
		for i := len(lines) - 1; i >= 0; i-- {
			if bytes.HasPrefix(lines[i], []byte(`{"v":1,"seq":0,`)) {
				continue
			}
			if e, ok := decodeRecord(lines[i]); ok && e.Seq != 0 {
				if e.Seq <= after {
					return nil
				}
				fn(e)
			}
		}
		end = start
	}
	return nil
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
		if days := s.listClosedDays(Filter{}, today, false); len(days) > 0 {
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
