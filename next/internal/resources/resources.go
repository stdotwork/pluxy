package resources

import (
	"container/list"
	"sync"
	"time"
)

const (
	DefaultMax = 10000
	MaxIDBytes = 512
)

type Owner struct {
	Account string
	Model   string
}

type Store struct {
	max       int
	lifetimes map[string]time.Duration
	now       func() time.Time
	mu        sync.Mutex
	items     map[key]*list.Element
	order     *list.List
}

type key struct{ kind, id string }

type entry struct {
	key     key
	owner   Owner
	expires time.Time
}

func New(max int, lifetimes map[string]time.Duration) *Store {
	if max <= 0 {
		max = DefaultMax
	}
	return &Store{
		max:       max,
		lifetimes: lifetimes,
		now:       time.Now,
		items:     map[key]*list.Element{},
		order:     list.New(),
	}
}

func (s *Store) Bind(kind, id string, owner Owner) {
	s.BindUntil(kind, id, owner, time.Time{})
}

func (s *Store) BindUntil(kind, id string, owner Owner, expires time.Time) {
	if s == nil || id == "" || len(id) > MaxIDBytes || owner.Account == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if lifetime := s.lifetimes[kind]; expires.IsZero() && lifetime > 0 {
		expires = now.Add(lifetime)
	}
	k := key{kind, id}
	if !expires.IsZero() && !expires.After(now) {
		s.removeKey(k)
		return
	}
	if el, ok := s.items[k]; ok {
		e := el.Value.(*entry)
		e.owner, e.expires = owner, expires
		s.order.MoveToFront(el)
		return
	}
	s.items[k] = s.order.PushFront(&entry{key: k, owner: owner, expires: expires})
	for s.order.Len() > s.max {
		s.remove(s.order.Back())
	}
}

func (s *Store) Lookup(kind, id string) (Owner, bool) {
	if s == nil {
		return Owner{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	el, ok := s.items[key{kind, id}]
	if !ok {
		return Owner{}, false
	}
	e := el.Value.(*entry)
	if !e.expires.IsZero() && !e.expires.After(s.now()) {
		s.remove(el)
		return Owner{}, false
	}
	s.order.MoveToFront(el)
	return e.owner, true
}

func (s *Store) Forget(kind, id string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removeKey(key{kind, id})
}

func (s *Store) Len() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.order.Len()
}

func (s *Store) removeKey(k key) {
	if el, ok := s.items[k]; ok {
		s.remove(el)
	}
}

func (s *Store) remove(el *list.Element) {
	delete(s.items, el.Value.(*entry).key)
	s.order.Remove(el)
}
