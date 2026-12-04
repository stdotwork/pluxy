package server

import (
	"container/list"
	"sync"
)

const maxResourceNames = 10000

type Resources struct {
	mu    sync.Mutex
	names map[string]*list.Element
	order *list.List
}

type heldName struct{ name, account string }

func NewResources() *Resources {
	return &Resources{names: map[string]*list.Element{}, order: list.New()}
}

func (s *Resources) Account(name string) string {
	if s == nil || name == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.names[name]; ok {
		return e.Value.(heldName).account
	}
	return ""
}

func (s *Resources) Remember(account string, names ...string) {
	if s == nil || account == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, n := range names {
		if n == "" {
			continue
		}
		if e, ok := s.names[n]; ok {
			e.Value = heldName{n, account}
			s.order.MoveToBack(e)
			continue
		}
		s.names[n] = s.order.PushBack(heldName{n, account})
		if s.order.Len() > maxResourceNames {
			oldest := s.order.Front()
			s.order.Remove(oldest)
			delete(s.names, oldest.Value.(heldName).name)
		}
	}
}

func (s *Resources) Forget(name string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.names[name]; ok {
		s.order.Remove(e)
		delete(s.names, name)
	}
}
