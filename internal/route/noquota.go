package route

import (
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
)

type noQuotaNote struct {
	until time.Time
	err   llm.Error
}

func (s *State) NoteNoQuota(id string, e llm.Error, until time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.account(id).noQuota = &noQuotaNote{until: until, err: e}
}

func (s *State) ForgetNoQuota(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.peek(id).noQuota = nil
}

func (s *State) NoQuota(id string, now time.Time) (llm.Error, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.peek(id)
	if a.noQuota == nil {
		return llm.Error{}, false
	}
	if !now.Before(a.noQuota.until) {
		a.noQuota = nil
		return llm.Error{}, false
	}
	return a.noQuota.err, true
}
