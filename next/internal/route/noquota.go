package route

import (
	"time"

	"github.com/stdotwork/pluxy/next/llm"
)

type noQuotaNote struct {
	until time.Time
	err   llm.Error
}

func (s *State) NoteNoQuota(id string, e llm.Error, until time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.noQuota == nil {
		s.noQuota = map[string]noQuotaNote{}
	}
	s.noQuota[id] = noQuotaNote{until: until, err: e}
}

func (s *State) ForgetNoQuota(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.noQuota, id)
}

func (s *State) NoQuota(id string, now time.Time) (llm.Error, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, ok := s.noQuota[id]
	if !ok {
		return llm.Error{}, false
	}
	if !now.Before(n.until) {
		delete(s.noQuota, id)
		return llm.Error{}, false
	}
	return n.err, true
}
