package usage

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/stdotwork/pluxy/internal/private"
)

const (
	maxTodayBytes = 32 << 20
	hourRowBytes  = 512
)

type hourRows struct {
	midnights []time.Time
	rows      []summaryRow
	lastEvent []uint64
	index     map[summaryKey]int
	events    uint64
	oldest    *time.Time
	bytes     int
}

func (e *Event) summaryKey(hour int) summaryKey {
	return summaryKey{
		Hour:       hour,
		Model:      e.Model,
		Provider:   e.Provider,
		Account:    e.Account,
		KeyID:      e.KeyID,
		HomeKeyID:  e.homeKeyID(),
		Device:     e.Device,
		DeviceName: e.DeviceName,
		Failed:     e.Failed,
	}
}

func (k summaryKey) bytes() int {
	return hourRowBytes + len(k.Model) + len(k.Provider) + len(k.Account) + len(k.KeyID) + len(k.HomeKeyID) + len(k.Device) + len(k.DeviceName)
}

func (h *hourRows) midnight(hour int) time.Time {
	for _, at := range h.midnights {
		if at.Hour() == hour {
			return at
		}
	}
	return time.Time{}
}

func (h *hourRows) add(e *Event, hour int) {
	if !e.Timestamp.IsZero() && (h.oldest == nil || e.Timestamp.Before(*h.oldest)) {
		oldest := e.Timestamp
		h.oldest = &oldest
	}
	k := e.summaryKey(hour)
	if at := h.midnight(hour); !at.IsZero() {
		k.afterMidnight = !e.Timestamp.Before(at)
	}
	i, ok := h.index[k]
	if !ok {
		if h.index == nil {
			h.index = map[summaryKey]int{}
		}
		i = len(h.rows)
		h.index[k] = i
		h.rows = append(h.rows, summaryRow{summaryKey: k})
		h.lastEvent = append(h.lastEvent, 0)
		h.bytes += k.bytes()
	}
	h.events++
	h.lastEvent[i] = h.events
	h.rows[i].add(e)
}

func (r *summaryRow) add(e *Event) {
	r.Requests++
	r.LatencyMS += e.LatencyMS
	r.Input += deref(e.Tokens.Input)
	r.Output += deref(e.Tokens.Output)
	r.Reasoning += deref(e.Tokens.Reasoning)
	r.Cached += deref(e.Tokens.Cached)
	r.CacheWrite += deref(e.Tokens.CacheWrite)
	r.Total += deref(e.Tokens.Total)
	if e.TTFTMS != nil {
		r.TTFTMS += *e.TTFTMS
		r.TTFTCount++
	}
	if e.CostUSD != nil {
		if e.Subscription() {
			r.SubscriptionCostUSD += *e.CostUSD
		} else {
			r.CostUSD += *e.CostUSD
		}
	}
	if e.CostMissing == MissingPrice {
		r.Unpriced++
		if e.Subscription() {
			r.UnpricedSubscription++
		}
	}
}

type todayMark struct {
	day         string
	fromFile    bool
	first, last uint64
}

type todayRows struct {
	todayMark
	hourRows
	info     os.FileInfo
	offset   int64
	lastLine []byte
}

type ringSnapshot struct {
	midnights         []time.Time
	day               string
	start             time.Time
	incomplete        bool
	openSeq           uint64
	floor, first, seq uint64
	events            []Event
}

type todayView struct {
	summary     *daySummaryFile
	deviceNames map[string]string
	unread      []Event
}

func (f Filter) wholeHours(start time.Time, bucket time.Duration) bool {
	insideHour := func(t time.Time) bool { return t.After(start) && t.Sub(start)%time.Hour != 0 }
	if len(f.ErrorCodes) != 0 || insideHour(f.Since) || insideHour(f.Until) {
		return false
	}
	if bucket <= 0 {
		return !f.Since.IsZero() || !f.Until.IsZero()
	}
	return bucket%time.Hour == 0
}

func (s *Store) summarizedToday() todayMark {
	s.todayMu.Lock()
	defer s.todayMu.Unlock()
	if s.today == nil {
		return todayMark{}
	}
	return s.today.todayMark
}

func (s *Store) snapshotRing(day string, start time.Time, incomplete bool, mark todayMark) ringSnapshot {
	snap := ringSnapshot{day: day, start: start, incomplete: incomplete, openSeq: s.openSeq, first: s.seq + 1, seq: s.seq}
	if s.n > 0 {
		snap.first = s.ring[s.head].Seq
	}
	if mark.day == day && mark.fromFile == incomplete && (incomplete || snap.holds(mark)) {
		snap.floor = mark.last
	}
	at := func(i int) *Event { return &s.ring[(s.head+i)%len(s.ring)] }
	from := sort.Search(s.n, func(i int) bool { return at(i).Seq > snap.floor })
	count := 0
	for i := from; i < s.n; i++ {
		if !at(i).Timestamp.Before(start) {
			count++
		}
	}
	snap.events = make([]Event, 0, count)
	for i := from; i < s.n; i++ {
		if e := at(i); !e.Timestamp.Before(start) {
			snap.events = append(snap.events, *e)
		}
	}
	return snap
}

func (snap *ringSnapshot) holds(mark todayMark) bool {
	return mark.first == 0 || snap.first <= mark.first
}

func (s *Store) viewTodayLocked(f Filter, snap ringSnapshot) (todayView, bool) {
	c := s.today
	if c != nil && (c.day != snap.day || c.fromFile != snap.incomplete || len(snap.midnights) > 0 && !slices.Equal(c.midnights, snap.midnights)) {
		c = nil
	}
	if snap.incomplete {
		return s.viewTodayFileLocked(f, snap, c)
	}
	if c == nil || c.last < snap.floor || !snap.holds(c.todayMark) {
		if snap.floor != 0 {
			return todayView{}, false
		}
		c = &todayRows{todayMark: todayMark{day: snap.day}, hourRows: hourRows{midnights: snap.midnights}}
	}
	for i := range snap.events {
		e := &snap.events[i]
		if e.Seq <= c.last {
			continue
		}
		if c.first == 0 {
			c.first = e.Seq
		}
		c.addSince(e, snap.start)
	}
	c.last = max(c.last, snap.seq)
	s.keepToday(c)
	return c.view(f, snap.start), true
}

func (s *Store) viewTodayFileLocked(f Filter, snap ringSnapshot, c *todayRows) (todayView, bool) {
	c, unfinished, err := s.readTodayRows(snap, c)
	if err != nil {
		s.today = nil
		return todayView{summary: &daySummaryFile{Day: snap.day}, unread: snap.events}, snap.floor == 0
	}
	s.keepToday(c)
	last := max(c.last, snap.openSeq)
	view := c.view(f, snap.start)
	if unfinished != nil {
		last = max(last, unfinished.Seq)
		if !unfinished.Timestamp.Before(snap.start) {
			view.unread = append(view.unread, *unfinished)
		}
	}
	if last < snap.floor {
		return todayView{}, false
	}
	for _, e := range snap.events {
		if e.Seq > last {
			view.unread = append(view.unread, e)
		}
	}
	return view, true
}

func (s *Store) keepToday(c *todayRows) {
	s.today = nil
	if c.bytes <= maxTodayBytes {
		s.today = c
	}
}

func (s *Store) readTodayRows(snap ringSnapshot, c *todayRows) (*todayRows, *Event, error) {
	path := filepath.Join(s.dir, snap.day+daySuffix)
	at, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if !at.Mode().IsRegular() {
		return nil, nil, errors.New("usage: " + path + " is not a regular file")
	}
	file, err := private.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, nil, err
	}
	if c == nil || !c.continuesIn(file, info) {
		if s.onReadRaw != nil {
			s.onReadRaw(snap.day)
		}
		c = &todayRows{todayMark: todayMark{day: snap.day, fromFile: true}, hourRows: hourRows{midnights: snap.midnights}}
	}
	unfinished, err := c.readFrom(file, info, snap.start)
	return c, unfinished, err
}

func (c *todayRows) continuesIn(file io.ReaderAt, info os.FileInfo) bool {
	if !os.SameFile(c.info, info) || info.Size() < c.offset {
		return false
	}
	if info.Size() == c.info.Size() {
		return info.ModTime().Equal(c.info.ModTime())
	}
	line := make([]byte, len(c.lastLine))
	_, err := file.ReadAt(line, c.offset-int64(len(line)))
	return (err == nil || errors.Is(err, io.EOF)) && bytes.Equal(line, c.lastLine)
}

func (c *todayRows) readFrom(file io.ReadSeeker, info os.FileInfo, start time.Time) (*Event, error) {
	c.info = info
	size := info.Size() - c.offset
	if size == 0 {
		return nil, nil
	}
	if _, err := file.Seek(c.offset, io.SeekStart); err != nil {
		return nil, err
	}
	r := bufio.NewReaderSize(io.LimitReader(file, size), int(min(size, 64<<10)))
	for {
		line, err := r.ReadBytes('\n')
		e, ok := decodeRecord(line)
		if errors.Is(err, io.EOF) {
			if ok {
				return &e, nil
			}
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		c.offset += int64(len(line))
		c.lastLine = line
		if ok {
			c.last = max(c.last, e.Seq)
			if !e.Timestamp.Before(start) {
				c.addSince(&e, start)
			}
		}
	}
}

func (c *todayRows) addSince(e *Event, start time.Time) {
	c.add(e, int(e.Timestamp.Sub(start)/time.Hour))
}

func (c *todayRows) view(f Filter, start time.Time) todayView {
	view := todayView{summary: &daySummaryFile{Day: c.day, Oldest: c.oldest, Rows: c.rows}, deviceNames: map[string]string{}}
	named := map[string]uint64{}
	for i := range c.rows {
		r := &c.rows[i]
		if r.Device == "" || r.DeviceName == "" || c.lastEvent[i] < named[r.Device] {
			continue
		}
		hourStart := start.Add(time.Duration(r.Hour) * time.Hour)
		if f.matchSummaryRow(r, hourStart, hourStart.Add(time.Hour)) {
			named[r.Device], view.deviceNames[r.Device] = c.lastEvent[i], r.DeviceName
		}
	}
	return view
}
