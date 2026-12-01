package daycount

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/next/internal/private"
)

const (
	KeepDays    = 8
	SaveEvery   = 10 * time.Second
	fileVersion = 1
	dayLayout   = "2006-01-02"
)

type Options struct {
	Path      string
	Now       func() time.Time
	SaveEvery time.Duration
	Changed   func(pkg string)
}

type Store struct {
	path    string
	now     func() time.Time
	every   time.Duration
	changed func(pkg string)

	saving  sync.Mutex
	mu      sync.Mutex
	counts  map[key]int64
	changes uint64
	saved   uint64
	pending bool
	failing bool
	timer   *time.Timer
	closed  bool
}

type key struct {
	pkg, counter string
	day          int32
}

type Day struct {
	Start time.Time
	Count int64
}

type fileDoc struct {
	V        int                                    `json:"v"`
	Packages map[string]map[string]map[string]int64 `json:"packages"`
}

func Open(o Options) *Store {
	s := &Store{path: o.Path, now: o.Now, every: o.SaveEvery, changed: o.Changed, counts: map[key]int64{}}
	if s.now == nil {
		s.now = time.Now
	}
	if s.every <= 0 {
		s.every = SaveEvery
	}
	if err := s.load(); err != nil {
		log.Printf("daily counters: %s cannot be read, so core starts counting again: %v", s.path, err)
		s.counts = map[key]int64{}
	}
	return s
}

func dayOf(t time.Time) int32 {
	y, m, d := t.Date()
	return int32(y*10000 + int(m)*100 + d)
}

func (s *Store) oldestKept(now time.Time) int32 {
	y, m, d := now.Date()
	return dayOf(time.Date(y, m, d-(KeepDays-1), 12, 0, 0, 0, now.Location()))
}

func (s *Store) Add(pkg, counter string, n int64) {
	if n <= 0 {
		return
	}
	now := s.now()
	k := key{pkg, counter, dayOf(now)}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.counts[k] += n
	s.changedLocked()
	s.mu.Unlock()
	if s.changed != nil {
		s.changed(pkg)
	}
}

func (s *Store) changedLocked() {
	s.changes++
	s.scheduleLocked()
}

func (s *Store) scheduleLocked() {
	if s.pending || s.closed {
		return
	}
	s.pending = true
	s.timer = time.AfterFunc(s.every, s.flush)
}

func (s *Store) Today(pkg, counter string) int64 {
	k := key{pkg, counter, dayOf(s.now())}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.counts[k]
}

func (s *Store) Days(pkg, counter string, n int) []Day {
	now := s.now()
	y, m, d := now.Date()
	out := make([]Day, n)
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range n {
		start := time.Date(y, m, d-(n-1-i), 0, 0, 0, 0, now.Location())
		out[i] = Day{Start: start, Count: s.counts[key{pkg, counter, dayOf(start)}]}
	}
	return out
}

func (s *Store) Remove(pkg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	removed := false
	for k := range s.counts {
		if k.pkg == pkg {
			delete(s.counts, k)
			removed = true
		}
	}
	if removed {
		s.changedLocked()
	}
}

func (s *Store) Retain(keep func(pkg string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	removed := false
	for k := range s.counts {
		if !keep(k.pkg) {
			delete(s.counts, k)
			removed = true
		}
	}
	if removed {
		s.changedLocked()
	}
}

func (s *Store) Close() {
	s.mu.Lock()
	s.closed = true
	if s.timer != nil {
		s.timer.Stop()
	}
	s.mu.Unlock()
	s.save()
}

func (s *Store) flush() {
	s.mu.Lock()
	s.pending = false
	closed := s.closed
	s.mu.Unlock()
	if !closed {
		s.save()
	}
}

func (s *Store) save() {
	s.saving.Lock()
	defer s.saving.Unlock()
	s.mu.Lock()
	if s.saved == s.changes {
		s.mu.Unlock()
		return
	}
	upTo := s.changes
	oldest := s.oldestKept(s.now())
	doc := fileDoc{V: fileVersion, Packages: map[string]map[string]map[string]int64{}}
	for k, n := range s.counts {
		if k.day < oldest {
			delete(s.counts, k)
			continue
		}
		counters := doc.Packages[k.pkg]
		if counters == nil {
			counters = map[string]map[string]int64{}
			doc.Packages[k.pkg] = counters
		}
		days := counters[k.counter]
		if days == nil {
			days = map[string]int64{}
			counters[k.counter] = days
		}
		days[fmt.Sprintf("%04d-%02d-%02d", k.day/10000, k.day/100%100, k.day%100)] = n
	}
	s.mu.Unlock()
	b, err := json.MarshalIndent(doc, "", "  ")
	if err == nil {
		err = private.WritePath(s.path, append(b, '\n'), private.WriteOptions{Mode: 0o600})
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		if !s.failing {
			log.Printf("error: daily counters: saving %s: %v; core tries again every %s", s.path, err, s.every)
		}
		s.failing = true
		s.scheduleLocked()
		return
	}
	s.failing = false
	s.saved = max(s.saved, upTo)
}

func (s *Store) load() error {
	b, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var doc fileDoc
	if err := json.Unmarshal(b, &doc); err != nil {
		return err
	}
	if doc.V != fileVersion {
		return fmt.Errorf("it is version %d of the file, and this core reads version %d", doc.V, fileVersion)
	}
	oldest := s.oldestKept(s.now())
	for _, pkg := range slices.Sorted(maps.Keys(doc.Packages)) {
		for counter, days := range doc.Packages[pkg] {
			for day, n := range days {
				t, err := time.Parse(dayLayout, day)
				if err != nil {
					return fmt.Errorf("%s %s: %q is not a day", pkg, counter, day)
				}
				if n < 0 {
					return fmt.Errorf("%s %s %s: a count below 0", pkg, counter, day)
				}
				if k := (key{pkg, counter, dayOf(t)}); k.day >= oldest && n > 0 {
					s.counts[k] = n
				}
			}
		}
	}
	return nil
}
