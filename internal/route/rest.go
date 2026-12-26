package route

import (
	"slices"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
)

type rest struct {
	until time.Time
	level int
	probe uint64
}

func (r *rest) holds(now time.Time) bool { return TimeLeft(r.until, now) > 0 || r.probe != 0 }

func (r *rest) begin(seq uint64, now time.Time) {
	if seq != 0 && seq == r.probe {
		r.level++
	}
	r.until = now.Add(doubled(restFor, r.level))
}

func unanswered(e *llm.Error) bool { return e.IsTimeout() && e.Retryable }

func (s *State) restOf(a *Account) (scopeKey, *block) {
	k := scopeKey{kind: scopeEndpoint, id: a.endpoint()}
	if st := s.scopes[k]; st != nil {
		if b := &st.blocks[kindIndex(blockCooldown)]; !b.rest.until.IsZero() {
			return k, b
		}
	}
	return k, nil
}

func (s *State) awake(ts []target, now time.Time) []target {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(ts), func(t target) bool {
		_, b := s.restOf(t.a)
		return b != nil && b.rest.holds(now)
	})
}

func (s *State) endRest(a *Account, seq uint64, now time.Time) {
	k, b := s.restOf(a)
	if b != nil {
		b.rest = rest{}
		s.notify()
	}
	if o := s.oldest(); o == 0 || o >= seq {
		return
	}
	st := s.scopes[k]
	if st == nil {
		st = s.newScope(k, now)
	}
	st.answered = max(st.answered, seq)
}

func (s *State) claimRest(a *Account, seq uint64, now time.Time) {
	if _, b := s.restOf(a); b != nil && !b.rest.holds(now) {
		b.rest.probe = seq
	}
}

func (s *State) releaseRest(a *Account, seq uint64) {
	if _, b := s.restOf(a); b != nil && b.rest.probe == seq {
		b.rest.probe = 0
	}
}

func (s *State) restHealth(a *Account, now time.Time) (Health, bool) {
	k, b := s.restOf(a)
	if b == nil || !b.rest.holds(now) {
		return Health{}, false
	}
	out := Health{State: HealthOK, Source: SourceBackoff, Failures: s.peek(a.ID).streak.failures(), Action: ActionWait,
		Why: "it did not answer, so other accounts go first: " + blockWhy(b, k, kindIndex(blockCooldown))}
	if TimeLeft(b.rest.until, now) > 0 {
		until := wallEnd(b.rest.until, now)
		out.Until = &until
	}
	return out, true
}
