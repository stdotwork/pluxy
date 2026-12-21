package usage

import (
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/internal/private"
)

type todaySummary struct {
	day              string
	file             os.FileInfo
	appended         uint64
	maxSeq           uint64
	oldest           time.Time
	closed, combined summaryState
}

func (f Filter) coversToday(start time.Time) bool {
	return !f.Since.IsZero() && !f.Since.After(start) && f.Until.IsZero() &&
		f.Model == "" && f.Provider == "" && f.Account == "" && f.KeyID == "" &&
		f.Device == "" && !f.ThisPluxy && f.Failed == nil && len(f.ErrorCodes) == 0
}

func (state summaryState) cacheable() bool {
	groups, bytes := 0, 0
	for _, byName := range state.groups {
		groups += len(byName)
		if groups > 1024 {
			return false
		}
		for _, g := range byName {
			bytes += len(g.Name) + len(g.Label) + len(g.Provider)
			if bytes > 256<<10 {
				return false
			}
		}
	}
	return true
}

func (state summaryState) clone() summaryState {
	state.Series = slices.Clone(state.Series)
	for i, byName := range state.groups {
		state.groups[i] = make(map[string]*Group, len(byName))
		for name, g := range byName {
			group := *g
			state.groups[i][name] = &group
		}
	}
	return state
}

func (state summaryState) equal(other summaryState) bool {
	if state.Totals != other.Totals || !slices.Equal(state.Series, other.Series) {
		return false
	}
	for i, byName := range state.groups {
		if !maps.EqualFunc(byName, other.groups[i], func(a, b *Group) bool { return *a == *b }) {
			return false
		}
	}
	return true
}

func (c *todaySummary) matches(day string, info os.FileInfo, appended uint64, closed summaryState) bool {
	if c == nil || c.day != day || !os.SameFile(c.file, info) || !c.closed.equal(closed) {
		return false
	}
	growth := info.Size() - c.file.Size()
	if growth == 0 {
		return info.ModTime().Equal(c.file.ModTime())
	}
	return growth > 0 && uint64(growth) == appended-c.appended
}

func (s *Store) summarizeToday(day string, start time.Time, closed summaryState, openSeq uint64, ring []Event, updateOldest func(time.Time)) (summaryState, []Event) {
	if !closed.cacheable() {
		return closed, s.collectTodayEvents(day, start, true, openSeq, ring)
	}

	s.todayMu.Lock()
	defer s.todayMu.Unlock()
	c := s.todayCache
	s.todayCache = nil
	path := filepath.Join(s.dir, day+daySuffix)
	at, err := os.Lstat(path)
	if err != nil || !at.Mode().IsRegular() {
		return closed, ring
	}
	file, err := private.Open(path)
	if err != nil {
		return closed, ring
	}
	defer file.Close()
	appended := s.appended.Load()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return closed, ring
	}

	var offset int64
	if c.matches(day, info, appended, closed) {
		offset = c.file.Size()
	} else {
		c = &todaySummary{day: day, closed: closed, combined: closed.clone()}
	}
	complete := true
	if info.Size() > offset {
		if offset == 0 && s.onReadRaw != nil {
			s.onReadRaw(day)
		}
		if _, err := file.Seek(offset, io.SeekStart); err != nil {
			return closed, ring
		}
		r := &io.LimitedReader{R: file, N: info.Size() - offset}
		complete, err = readDayRecords(r, func(e Event) {
			c.maxSeq = max(c.maxSeq, e.Seq)
			if e.Timestamp.Before(start) {
				return
			}
			if c.oldest.IsZero() || e.Timestamp.Before(c.oldest) {
				c.oldest = e.Timestamp
			}
			c.combined.addEvent(&e, closed.Series[0].Start, time.Hour)
		})
		if err != nil || r.N != 0 {
			return closed, ring
		}
	}
	updateOldest(c.oldest)
	for len(ring) != 0 && ring[0].Seq <= max(openSeq, c.maxSeq) {
		ring = ring[1:]
	}
	if !c.combined.cacheable() || info.Size() == 0 || !complete {
		return c.combined, ring
	}
	c.file, c.appended = info, appended
	s.todayCache = c
	return c.combined.clone(), ring
}
