package usage

import (
	"bytes"
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/stdotwork/pluxy/internal/private"
)

type DeviceRequests struct {
	LastHour int64
	Today    int64
}

func (s *Store) DeviceRequests(now time.Time, ids []string) map[string]DeviceRequests {
	if len(ids) == 0 {
		return nil
	}
	counts := make(map[string]DeviceRequests, len(ids))
	for _, id := range ids {
		counts[id] = DeviceRequests{}
	}
	_, includeLocal := counts[""]
	hour := now.Add(-time.Hour)
	y, m, d := now.Date()
	midnight := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	add := func(id string, n int64, lastHour, today bool) {
		count, ok := counts[id]
		if !ok {
			return
		}
		if lastHour {
			count.LastHour += n
		}
		if today {
			count.Today += n
		}
		counts[id] = count
	}
	countEvent := func(id string, at time.Time) {
		add(id, 1, !at.Before(hour), !at.Before(midnight))
	}

	start := now.UTC().Truncate(24 * time.Hour)
	day := start.Format(dayLayout)
	type hit struct {
		seq uint64
		id  string
		at  time.Time
	}
	var pending []hit
	s.mu.Lock()
	s.expire()
	incomplete, openSeq := s.incompleteToday(day), s.openSeq
	for i := range s.n {
		e := &s.ring[(s.head+i)%len(s.ring)]
		if e.Device == "" && !includeLocal || s.dir != "" && e.Timestamp.Before(start) {
			continue
		}
		if incomplete {
			if pending == nil {
				pending = make([]hit, 0, min(s.n, DefaultMaxEvents))
			}
			pending = append(pending, hit{e.Seq, e.Device, e.Timestamp})
		} else {
			countEvent(e.Device, e.Timestamp)
		}
	}
	s.mu.Unlock()
	if s.dir == "" {
		return counts
	}

	since := hour
	if midnight.Before(since) {
		since = midnight
	}
	closed := s.summaryDays(Filter{Since: since.Truncate(time.Hour)}, day, incomplete)
	if incomplete {
		last, ok := s.readDeviceLog(day, start, includeLocal, countEvent)
		if !ok {
			for _, id := range ids {
				counts[id] = DeviceRequests{}
			}
		}
		for _, e := range pending {
			if !ok || e.seq > max(openSeq, last) {
				countEvent(e.id, e.at)
			}
		}
	} else {
		s.deviceMu.Lock()
		if s.deviceLog.day < day {
			s.deviceLog = deviceLog{}
		}
		s.deviceMu.Unlock()
	}
	for _, ds := range closed {
		date, err := time.Parse(dayLayout, ds.Day)
		if err != nil {
			continue
		}
		for _, row := range ds.Rows {
			end := date.Add((time.Duration(row.Hour) + 1) * time.Hour)
			add(row.Device, row.Requests, end.After(hour), end.After(midnight))
		}
	}
	return counts
}

type deviceLog struct {
	day   string
	size  int64
	sum   []byte
	last  uint64
	times map[string][]time.Time
}

func (s *Store) readDeviceLog(day string, start time.Time, includeLocal bool, count func(string, time.Time)) (uint64, bool) {
	s.deviceMu.Lock()
	path := filepath.Join(s.dir, day+daySuffix)
	info, err := os.Lstat(path)
	if includeLocal || err == nil && info.Size() > maxTodayBytes {
		s.deviceLog = deviceLog{}
		s.deviceMu.Unlock()
		return s.readToday(day, start, func(e Event) { count(e.Device, e.Timestamp) })
	}
	defer s.deviceMu.Unlock()
	if err != nil || !info.Mode().IsRegular() {
		return 0, false
	}
	file, err := private.Open(path)
	if err != nil {
		return 0, false
	}
	defer file.Close()
	if s.onReadRaw != nil {
		s.onReadRaw(day)
	}
	return s.deviceLog.read(file, day, start, count)
}

func (log *deviceLog) read(file *os.File, day string, start time.Time, count func(string, time.Time)) (uint64, bool) {
	h := sha256.New()
	if log.day == day {
		if _, err := io.CopyN(h, file, log.size); err != nil || !bytes.Equal(h.Sum(nil), log.sum) {
			if _, err := file.Seek(0, io.SeekStart); err != nil {
				return 0, false
			}
			h.Reset()
			*log = deviceLog{}
		}
	}
	if log.day != day {
		*log = deviceLog{day: day, times: map[string][]time.Time{}}
	}
	for id, times := range log.times {
		for _, at := range times {
			count(id, at)
		}
	}
	keep := true
	err := readDayRecords(file, func(line []byte) bool {
		if len(line) == 0 {
			return false
		}
		log.size += int64(len(line))
		keep = log.size <= maxTodayBytes && line[len(line)-1] == '\n'
		if keep {
			h.Write(line)
		}
		return true
	}, func(e Event) {
		log.last = max(log.last, e.Seq)
		if e.Device != "" && !e.Timestamp.Before(start) {
			count(e.Device, e.Timestamp)
			if keep {
				log.times[e.Device] = append(log.times[e.Device], e.Timestamp)
			}
		}
	})
	last := log.last
	if err == nil && keep {
		log.sum = h.Sum(nil)
	} else {
		*log = deviceLog{}
	}
	return last, err == nil
}
