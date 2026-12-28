package quotastore

import (
	"cmp"
	"math"
	"slices"
	"time"
)

type sample struct {
	at   int64
	used float64
}

type providerSeries map[string]map[string]series

type series struct {
	reset, window int64
	samples       []sample
}

func (s *Store) sample(r Reading) {
	if s.recent[r.Account] == nil {
		s.recent[r.Account] = providerSeries{}
	}
	prev := s.recent[r.Account][r.Provider]
	next := map[string]series{}
	at := r.At.Unix()
	for _, l := range r.Quota.Limits {
		if l.ID == "" || l.Paid || l.Feature || l.Unlimited || l.UsedPercent == nil || !(*l.UsedPercent >= 0 && *l.UsedPercent < 100) || l.ResetsAt <= at || l.ResetsAt-at > l.WindowSeconds {
			continue
		}
		v := prev[l.ID]
		p := sample{at, *l.UsedPercent}
		if n := len(v.samples); n > 0 {
			last := v.samples[n-1]
			if p.at < last.at {
				continue
			}
			if v.reset != l.ResetsAt || v.window != l.WindowSeconds || p.used < last.used || p.at-last.at > 3600 {
				v.samples = nil
			} else if p.at/300 == last.at/300 {
				v.samples = v.samples[:n-1]
			}
		}
		horizon := min(l.WindowSeconds, 24*3600)
		for len(v.samples) > 0 && at-v.samples[0].at > horizon {
			v.samples = v.samples[1:]
		}
		next[l.ID] = series{l.ResetsAt, l.WindowSeconds, append(v.samples, p)}
	}
	s.recent[r.Account][r.Provider] = next
}

func (s *Store) Pace(account string, at time.Time) map[string]int64 {
	now := s.now().Unix()
	if now-at.Unix() > 1800 || at.Unix() > now {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out map[string]int64
	for id, v := range s.recent[account][s.providers[account]] {
		if v.reset <= now || len(v.samples) < 4 {
			continue
		}
		first, last := v.samples[0], v.samples[len(v.samples)-1]
		span, delta := last.at-first.at, last.used-first.used
		if last.at != at.Unix() || span < 1800 || delta < 3 || v.reset-last.at > 4*span {
			continue
		}
		mid, _ := slices.BinarySearchFunc(v.samples, first.at+span/2, func(p sample, t int64) int { return cmp.Compare(p.at, t) })
		m := v.samples[mid]
		share := float64(m.at-first.at) / float64(span)
		if share > 0.75 || math.Abs((m.used-first.used)/delta-share) > 0.2 {
			continue
		}
		secs := int64(math.Round((100 - last.used) * float64(span) / delta))
		remaining := v.reset - last.at
		if secs <= now-last.at || absDiff(secs, remaining) < max(300, remaining/10) {
			continue
		}
		if out == nil {
			out = map[string]int64{}
		}
		out[id] = last.at + secs
	}
	return out
}

func absDiff(a, b int64) int64 { return max(a, b) - min(a, b) }
