package usage

import "time"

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
		if e.Device == "" || s.dir != "" && e.Timestamp.Before(start) {
			continue
		}
		if incomplete {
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
	closed := s.summaryDays(Filter{Since: since}, day, incomplete)
	if incomplete {
		last, ok := s.readToday(day, start, func(e Event) { countEvent(e.Device, e.Timestamp) })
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
