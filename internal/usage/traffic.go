package usage

import (
	"cmp"
	"slices"
	"time"
)

type TrafficUse struct {
	Device, Provider, Account, KeyID string
	Requests, Failed                 int64
}

type Traffic struct {
	Since  time.Time
	Hours  map[string][]int64
	Uses   []TrafficUse
	Labels map[string]string
}

func (s *Store) Traffic(hours int) Traffic {
	for mark := s.summarizedToday(); ; mark = (todayMark{}) {
		if t, ok := s.traffic(hours, mark); ok {
			return t
		}
	}
}

func (s *Store) KeyLabels() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.keyLabels()
}

func (s *Store) keyLabels() map[string]string {
	labels := map[string]string{}
	for i := range s.n {
		if e := &s.ring[(s.head+i)%len(s.ring)]; e.KeyID != "" && e.Label != "" {
			labels[e.KeyID] = e.Label
		}
	}
	return labels
}

func (s *Store) traffic(hours int, mark todayMark) (Traffic, bool) {
	s.mu.Lock()
	s.expire()
	now := s.now().UTC()
	since := now.Truncate(time.Hour).Add(-time.Duration(hours-1) * time.Hour)
	start := now.Truncate(24 * time.Hour)
	day := start.Format(dayLayout)
	incomplete := s.incompleteToday(day)
	labels := s.keyLabels()
	var events []Event
	var snap ringSnapshot
	if s.dir == "" {
		events = s.events()
	} else {
		snap = s.snapshotRing(day, start, incomplete, mark)
	}
	s.mu.Unlock()

	out := Traffic{Since: since, Hours: map[string][]int64{}, Labels: labels}
	uses := map[TrafficUse]int{}
	add := func(at time.Time, device, provider, account, keyID string, requests int64, failed bool) {
		h := int(at.Sub(since) / time.Hour)
		if at.Before(since) || h >= hours {
			return
		}
		hourly := out.Hours[device]
		if hourly == nil {
			hourly = make([]int64, hours)
			out.Hours[device] = hourly
		}
		hourly[h] += requests
		k := TrafficUse{Device: device, Provider: provider, Account: account, KeyID: keyID}
		i, ok := uses[k]
		if !ok {
			i = len(out.Uses)
			uses[k] = i
			out.Uses = append(out.Uses, k)
		}
		out.Uses[i].Requests += requests
		if failed {
			out.Uses[i].Failed += requests
		}
	}

	if s.dir != "" {
		f := Filter{Since: since}
		days := s.summaryDays(f, day, incomplete)
		s.todayMu.Lock()
		defer s.todayMu.Unlock()
		today, ok := s.viewTodayLocked(f, snap)
		if !ok {
			return Traffic{}, false
		}
		events = today.unread
		for _, ds := range append(days, today.summary) {
			date, err := time.Parse(dayLayout, ds.Day)
			if err != nil {
				continue
			}
			for i := range ds.Rows {
				r := &ds.Rows[i]
				add(date.Add(time.Duration(r.Hour)*time.Hour), r.Device, r.Provider, r.Account, r.KeyID, r.Requests, r.Failed)
			}
		}
	}
	for i := range events {
		e := &events[i]
		add(e.Timestamp.UTC(), e.Device, e.Provider, e.Account, e.KeyID, 1, e.Failed)
	}

	slices.SortFunc(out.Uses, func(a, b TrafficUse) int {
		return cmp.Or(cmp.Compare(a.Device, b.Device), cmp.Compare(b.Requests, a.Requests), cmp.Compare(a.Provider, b.Provider), cmp.Compare(a.Account, b.Account), cmp.Compare(a.KeyID, b.KeyID))
	})
	return out, true
}
