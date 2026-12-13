package route

import (
	"context"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type Readings interface {
	Reading(ctx context.Context, a Account) (*protocol.Quota, *llm.Error)
}

func (r *Router) UseReadings(rd Readings) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.readings = rd
}

var noReading = &llm.Error{Code: llm.CodeUnsupported, Message: "no usage reading"}

func (r *Router) Check(ctx context.Context) {
	accounts, _ := r.snapshot()
	r.mu.RLock()
	rd := r.readings
	r.mu.RUnlock()
	now := r.now()
	probe := make(map[string]bool, len(accounts))
	wanted := make(map[string]bool, len(accounts))
	for _, a := range accounts {
		wanted[a.ID] = r.state.wantedRecently(a.ID, now)
		_, release, running := r.holdRunning(ctx, a)
		if running {
			release()
		}
		probe[a.ID] = running || wanted[a.ID]
	}
	due, bans := r.state.due(now, probe)
	for _, a := range accounts {
		claims := due[a.ID]
		mark, banned := bans[a.ID]
		if len(claims) == 0 && !banned {
			continue
		}
		actx, release, held := r.holdRunning(ctx, a)
		switch {
		case held:
		case wanted[a.ID]:
			actx, release = ctx, func() {}
		default:
			continue
		}
		q, e, asked := (*protocol.Quota)(nil), noReading, r.now()
		if rd != nil {
			q, e = rd.Reading(actx, *a)
		}
		release()
		if banned {
			r.state.checkedBan(a.ID, mark, q, e, r.now())
		}
		r.state.checked(claims, q, e, r.now())
		r.state.noteReading(a.ID, q, e, asked, r.now())
	}
	r.state.forgetWanted(now)
}

func (s *State) nextCheck(until, now time.Time) time.Time {
	if until.Sub(now) > s.checkEvery {
		return now.Add(s.checkEvery)
	}
	return time.Time{}
}

type claim struct {
	key   scopeKey
	i     int
	mark  uint64
	until time.Time
}

func (s *State) due(now time.Time, routes map[string]bool) (map[string][]claim, map[string]uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string][]claim{}
	for k, st := range s.scopes {
		if k.kind == scopeEndpoint || !routes[k.id] {
			continue
		}
		if _, banned := s.bans[k.id]; banned {
			continue
		}
		for i := range st.blocks {
			b := &st.blocks[i]
			if b.check.IsZero() || b.check.After(now) || b.pass || !b.until.After(now) {
				continue
			}
			b.check = s.nextCheck(b.until, now)
			out[k.id] = append(out[k.id], claim{key: k, i: i, mark: b.mark, until: b.until})
		}
	}
	return out, s.dueBans(now, routes)
}

func (s *State) checked(claims []claim, q *protocol.Quota, e *llm.Error, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range claims {
		st := s.scopes[c.key]
		if st == nil {
			continue
		}
		b := &st.blocks[c.i]
		if b.mark != c.mark || !b.until.Equal(c.until) || !b.until.After(now) {
			continue
		}
		switch {
		case e != nil && e.Code == llm.CodeUnsupported:
			b.pass, b.check = true, time.Time{}
			s.notify()
		case e != nil || q == nil:
		default:
			s.readInto(b, c.key, c.i, q, now)
		}
	}
}

func (s *State) applyReading(id string, q *protocol.Quota, asked, now time.Time) {
	i := kindIndex(blockQuota)
	for k, st := range s.scopes {
		if k.kind == scopeEndpoint || k.id != id {
			continue
		}
		b := &st.blocks[i]
		if !s.checkable(b, k, blockQuota) || b.since.After(asked) || !b.until.After(now) {
			continue
		}
		s.readInto(b, k, i, q, now)
	}
}

func (s *State) readInto(b *block, k scopeKey, i int, q *protocol.Quota, now time.Time) {
	reset, window, full, covered := fullWindow(q, k, now)
	switch {
	case !covered:
		return
	case !full:
		*b = block{mark: b.mark, reason: b.reason}
		s.notify()
		return
	}
	d, source := s.resetFor(reset.Sub(now).Milliseconds(), window)
	if until := now.Add(d); until.Equal(b.until) && source == b.source {
		return
	}
	why := ""
	if source == SourceUnverified {
		why = unverifiedWhy
	}
	s.set(b, k, blockKinds[i], now.Add(d), source, why, now)
	b.window = window
	s.notify()
}

func fullWindow(q *protocol.Quota, k scopeKey, now time.Time) (reset time.Time, window int64, full, covered bool) {
	for _, l := range q.Limits {
		if l.Paid || l.Feature || l.Unlimited || l.ResetsAt <= now.Unix() {
			continue
		}
		if len(l.Models) > 0 && (k.kind != scopeModel || !slices.Contains(l.Models, k.model)) {
			continue
		}
		covered = true
		if !(l.UsedPercent != nil && *l.UsedPercent >= 100 || l.Remaining != nil && *l.Remaining <= 0) {
			continue
		}
		if t := time.Unix(l.ResetsAt, 0); t.After(reset) {
			reset, window, full = t, l.WindowSeconds/60, true
		}
	}
	return reset, window, full, covered
}
