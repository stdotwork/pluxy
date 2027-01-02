package usage

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

var (
	ErrMemoryOnly    = errors.New("usage is kept in memory only, so there are no usage files to import into")
	ErrInvalidRecord = errors.New("not a usage record")
	ErrStoreClosed   = errors.New("usage: the store is closed")
)

const maxFutureSkew = 5 * time.Minute

type ImportResult struct {
	Imported   int `json:"imported"`
	Duplicates int `json:"duplicates"`
	TooOld     int `json:"too_old"`
}

type importJob struct {
	events []Event
	done   chan importWriteResult
}

type importWriteResult struct {
	tooOld int
	err    error
}

func (s *Store) Export(f Filter, w io.Writer) error {
	return s.export(f, func(e Event) error {
		b, err := json.Marshal(e)
		if err != nil {
			return err
		}
		_, err = w.Write(append(b, '\n'))
		return err
	})
}

func (s *Store) ExportJSON(f Filter, w io.Writer) error {
	if _, err := io.WriteString(w, `{"events":[`); err != nil {
		return err
	}
	first := true
	if err := s.export(f, func(e Event) error {
		b, err := json.Marshal(e)
		if err != nil {
			return err
		}
		if !first {
			if _, err := w.Write([]byte{','}); err != nil {
				return err
			}
		}
		first = false
		_, err = w.Write(b)
		return err
	}); err != nil {
		return err
	}
	_, err := io.WriteString(w, "]}\n")
	return err
}

func (s *Store) export(f Filter, write func(Event) error) error {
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
	s.Flush()
	days, err := s.dayFiles(f)
	if err != nil {
		return err
	}
	for _, day := range days {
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

func (s *Store) dayFiles(f Filter) ([]string, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.mu.Lock()
			empty := s.seq == 0
			s.mu.Unlock()
			if empty {
				if _, statErr := os.Lstat(s.dir); errors.Is(statErr, os.ErrNotExist) {
					return nil, nil
				}
			}
		}
		return nil, err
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
	return days, nil
}

func (s *Store) Import(events []Event) (ImportResult, error) {
	var res ImportResult
	if s.dir == "" {
		return res, ErrMemoryOnly
	}
	now := s.now()
	for i, e := range events {
		if err := checkImported(e, now); err != nil {
			return res, fmt.Errorf("%w: record %d %s", ErrInvalidRecord, i+1, err)
		}
	}
	today := now.UTC().Format(dayLayout)
	cutoff := s.rawCutoff(now)
	byDay := map[string][]Event{}
	for _, e := range events {
		day := e.Timestamp.UTC().Format(dayLayout)
		if cutoff != "" && day < cutoff {
			res.TooOld++
			continue
		}
		e.Seq, e.Error = 0, ErrorText(e.Error)
		byDay[day] = append(byDay[day], e)
	}

	s.importMu.Lock()
	defer s.importMu.Unlock()
	s.Flush()
	var fresh []Event
	for _, day := range slices.Sorted(maps.Keys(byDay)) {
		if s.onlySummary(day) {
			res.TooOld += len(byDay[day])
			continue
		}
		seen := map[[sha256.Size]byte]bool{}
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
		return res, ErrStoreClosed
	}
	for day := range byDay {
		if day >= today {
			s.markIncompleteDay(day)
		}
	}
	s.mu.Unlock()

	job := importJob{events: fresh, done: make(chan importWriteResult, 1)}
	select {
	case s.importCh <- job:
	case <-s.done:
		return res, ErrStoreClosed
	}
	written := <-job.done
	if written.err != nil {
		return res, written.err
	}
	res.TooOld += written.tooOld
	res.Imported = len(fresh) - written.tooOld
	return res, nil
}

func checkImported(e Event, now time.Time) error {
	switch {
	case e.Timestamp.IsZero():
		return errors.New("has no timestamp")
	case e.Timestamp.After(now.Add(maxFutureSkew)):
		return fmt.Errorf("is dated %s, more than %s ahead of this core's clock (%s)", e.Timestamp.Format(time.RFC3339), maxFutureSkew, now.UTC().Format(time.RFC3339))
	case strings.TrimSpace(e.Model) == "" && strings.TrimSpace(e.Endpoint) == "":
		return errors.New("has no model and no endpoint")
	case e.LatencyMS < 0 || (e.TTFTMS != nil && *e.TTFTMS < 0):
		return errors.New("has a negative time")
	case e.CostUSD != nil && (*e.CostUSD < 0 || math.IsNaN(*e.CostUSD) || math.IsInf(*e.CostUSD, 0)):
		return errors.New("has a negative or unreadable cost")
	case e.CostSource != "" && e.CostSource != SourceUpstream && e.CostSource != SourceEstimated:
		return errors.New("has an unknown cost source")
	}
	for _, n := range []*int64{e.Tokens.Input, e.Tokens.Output, e.Tokens.Reasoning, e.Tokens.Cached, e.Tokens.CacheWrite, e.Tokens.CacheWrite1h, e.Tokens.Total} {
		if n != nil && *n < 0 {
			return errors.New("has a negative token count")
		}
	}
	return nil
}

func (s *Store) writeImport(w *dayWriter, job importJob) {
	prune := w.prune
	w.prune = nil
	defer func() { w.prune = prune }()
	var result importWriteResult
	var previous string
	var tooOld bool
	for _, e := range job.events {
		day := e.Timestamp.UTC().Format(dayLayout)
		if day != previous {
			previous = day
			tooOld = day < s.rawCutoff(s.now()) || s.onlySummary(day)
		}
		if tooOld {
			result.tooOld++
			continue
		}
		if err := s.writeEvent(w, e); err != nil {
			s.countWriteError(e, err)
			result.err = cmp.Or(result.err, err)
		}
	}
	job.done <- result
}

func recordKey(e Event) [sha256.Size]byte {
	e.Seq, e.AccountName = 0, ""
	e.ChainModel, e.ReplyNote, e.PinnedAccount = "", "", ""
	if e.CostSource == SourceEstimated {
		e.CostSource = ""
	}
	b, _ := json.Marshal(e)
	return sha256.Sum256(b)
}
