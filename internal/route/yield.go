package route

import (
	"slices"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func requestsOwn404(e *llm.Error) bool { return e.Code == llm.CodeNotFound && !e.Retryable }

func (b *block) yielding(now time.Time) bool { return b.yields && b.until.After(now) }

func (s *State) yields(a *Account, model string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range keysFor(a, model) {
		if st := s.scopes[k]; st != nil && st.blocks[kindIndex(blockCooldown)].yielding(now) {
			return true
		}
	}
	return false
}

func (s *State) yieldingLast(ts []target, now time.Time) []target {
	first := slices.DeleteFunc(slices.Clone(ts), func(t target) bool { return s.yields(t.a, t.model, now) })
	if len(first) == 0 {
		return ts
	}
	return first
}
