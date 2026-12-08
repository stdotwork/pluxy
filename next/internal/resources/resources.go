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
	changes   chan struct{}
}

// Saved is one binding as Saved lists it and Restore takes it back, for keeping bindings across
// a restart.
type Saved struct {
	Kind    string    `json:"kind"`
	ID      string    `json:"id"`
	Account string    `json:"account"`
	Model   string    `json:"model,omitempty"`
	Expires time.Time `json:"expires,omitzero"`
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
		changes:   make(chan struct{}, 1),
	}
}

// Changes signals after a binding was added, moved to another owner or removed. A binding bound
// again to the same owner, which only renews its expiry, does not signal.
func (s *Store) Changes() <-chan struct{} {
	if s == nil {
		return nil
	}
	return s.changes
}

func (s *Store) changed() {
	select {
	case s.changes <- struct{}{}:
	default:
	}
}

// Saved lists the bindings that have not expired, the most recently used first.
func (s *Store) Saved() []Saved {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	out := make([]Saved, 0, s.order.Len())
	for el := s.order.Front(); el != nil; el = el.Next() {
		e := el.Value.(*entry)
		if !e.expires.IsZero() && !e.expires.After(now) {
			continue
		}
		out = append(out, Saved{Kind: e.key.kind, ID: e.key.id, Account: e.owner.Account, Model: e.owner.Model, Expires: e.expires})
	}
	return out
}

// Restore adds saved bindings, most recently used first, behind the ones the store holds. It
// skips one that has expired, names no kind or account, has an id Bind would refuse, or is
// already held, and stops when the store is full.
func (s *Store) Restore(saved []Saved) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for _, b := range saved {
		if s.order.Len() >= s.max {
			return
		}
		k := key{b.Kind, b.ID}
		if b.Kind == "" || b.ID == "" || len(b.ID) > MaxIDBytes || b.Account == "" || !b.Expires.IsZero() && !b.Expires.After(now) {
			continue
		}
		if _, ok := s.items[k]; ok {
			continue
		}
		s.items[k] = s.order.PushBack(&entry{key: k, owner: Owner{Account: b.Account, Model: b.Model}, expires: b.Expires})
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
		moved := e.owner != owner
		e.owner, e.expires = owner, expires
		s.order.MoveToFront(el)
		if moved {
			s.changed()
		}
		return
	}
	s.items[k] = s.order.PushFront(&entry{key: k, owner: owner, expires: expires})
	for s.order.Len() > s.max {
		s.remove(s.order.Back())
	}
	s.changed()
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
	s.changed()
}
