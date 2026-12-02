package usage

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

var (
	ErrMemoryOnly    = errors.New("usage is kept in memory only, so there are no usage files to import into")
	ErrInvalidRecord = errors.New("not a usage record")
)

const maxFutureSkew = 24 * time.Hour

type ImportResult struct {
	Imported   int `json:"imported"`
	Duplicates int `json:"duplicates"`
	TooOld     int `json:"too_old"`
}

type importJob struct {
	events []Event
	done   chan error
}

func (s *Store) Export(f Filter, w io.Writer) error {
	write := func(e Event) error {
		b, err := json.Marshal(e)
		if err != nil {
			return err
		}
		_, err = w.Write(append(b, '\n'))
		return err
	}
	if s.dir == "" {
		s.mu.Lock()
		s.expire()
		events := s.events()
		s.mu.Unlock()
		for _, e := range events {
			if f.match(&e) {
				if err := write(e); err != nil {
					return err
				}
			}
		}
		return nil
	}
	s.flushWriter()
	for _, day := range s.dayFiles(f) {
		var events []Event
		if err := readDayFile(filepath.Join(s.dir, day+daySuffix), func(e Event) {
			if f.match(&e) {
				events = append(events, e)
			}
		}); err != nil {
			return err
		}
		slices.SortStableFunc(events, func(a, b Event) int { return a.Timestamp.Compare(b.Timestamp) })
		for _, e := range events {
			if err := write(e); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) dayFiles(f Filter) []string {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil
	}
	var days []string
	for _, e := range entries {
		stem, ok := strings.CutSuffix(e.Name(), daySuffix)
		if !ok || !e.Type().IsRegular() {
			continue
		}
		start, err := time.Parse(dayLayout, stem)
		if err != nil {
			continue
		}
		if (f.Since.IsZero() || start.AddDate(0, 0, 1).After(f.Since)) && (f.Until.IsZero() || start.Before(f.Until)) {
			days = append(days, stem)
		}
	}
	slices.Sort(days)
	return days
}

func (s *Store) Import(events []Event) (ImportResult, error) {
	var res ImportResult
	if s.dir == "" {
		return res, ErrMemoryOnly
	}
	now := s.now()
	for i, e := range events {
		switch {
		case e.Timestamp.IsZero():
			return res, fmt.Errorf("%w: record %d has no timestamp", ErrInvalidRecord, i+1)
		case e.Timestamp.After(now.Add(maxFutureSkew)):
			return res, fmt.Errorf("%w: record %d is dated %s, in the future", ErrInvalidRecord, i+1, e.Timestamp.Format(time.RFC3339))
		case strings.TrimSpace(e.Model) == "" && strings.TrimSpace(e.Endpoint) == "":
			return res, fmt.Errorf("%w: record %d has no model and no endpoint", ErrInvalidRecord, i+1)
		}
	}
	nowUTC := now.UTC()
	today := nowUTC.Format(dayLayout)
	cutoff := ""
	if keep := int(s.keepDays.Load()); keep > 0 {
		cutoff = time.Date(nowUTC.Year(), nowUTC.Month(), nowUTC.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -(keep - 1)).Format(dayLayout)
	}
	byDay := map[string][]Event{}
	for _, e := range events {
		day := e.Timestamp.UTC().Format(dayLayout)
		if cutoff != "" && day < cutoff {
			res.TooOld++
			continue
		}
		byDay[day] = append(byDay[day], e)
	}
	s.flushWriter()
	var fresh []Event
	for _, day := range slices.Sorted(func(yield func(string) bool) {
		for d := range byDay {
			if !yield(d) {
				return
			}
		}
	}) {
		seen := map[string]bool{}
		if err := readDayFile(filepath.Join(s.dir, day+daySuffix), func(e Event) { seen[recordKey(e)] = true }); err != nil {
			return res, err
		}
		for _, e := range byDay[day] {
			k := recordKey(e)
			if seen[k] {
				res.Duplicates++
				continue
			}
			seen[k] = true
			fresh = append(fresh, e)
		}
	}
	if len(fresh) == 0 {
		return res, nil
	}
	slices.SortStableFunc(fresh, func(a, b Event) int { return a.Timestamp.Compare(b.Timestamp) })

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return res, errors.New("usage: the store is closed")
	}
	s.expire()
	cutoffAge := now.Add(-s.maxAge)
	for i := range fresh {
		e := &fresh[i]
		e.recorded = e.Timestamp.Add(time.Duration(e.LatencyMS) * time.Millisecond)
		if e.recorded.Before(cutoffAge) {
			e.Seq = 0
			if e.Timestamp.UTC().Format(dayLayout) == today {
				if s.incompleteDay == nil {
					s.incompleteDay = map[string]bool{}
				}
				s.incompleteDay[today] = true
			}
			continue
		}
		s.seq++
		e.Seq = s.seq
		if s.n > 0 {
			if last := s.ring[(s.head+s.n-1)%len(s.ring)].recorded; e.recorded.Before(last) {
				e.recorded = last
			}
		}
		s.appendRing(*e, true)
	}
	s.queuedSeq.Store(s.seq)
	s.mu.Unlock()

	job := importJob{events: fresh, done: make(chan error, 1)}
	select {
	case s.importCh <- job:
	case <-s.done:
		return res, errors.New("usage: the store is closed")
	}
	select {
	case err := <-job.done:
		if err != nil {
			return res, err
		}
	case <-s.done:
		return res, errors.New("usage: the store closed during the import")
	}
	res.Imported = len(fresh)
	return res, nil
}

func (s *Store) writeImport(w *dayWriter, job importJob) {
	var first error
	for _, e := range job.events {
		if err := s.writeEvent(w, e); err != nil {
			s.countWriteError(e, err)
			first = cmp.Or(first, err)
		}
	}
	job.done <- first
}

func recordKey(e Event) string {
	e.Seq, e.AccountName = 0, ""
	b, _ := json.Marshal(e)
	return string(b)
}
