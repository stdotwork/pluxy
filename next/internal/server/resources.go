package server

import (
	"container/list"
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"
)

const (
	maxResourceNames = 10000
	maxUploads       = 10000
	uploadLife       = 7 * 24 * time.Hour
)

type Resources struct {
	mu      sync.Mutex
	names   map[string]*list.Element
	order   *list.List
	uploads map[string]openUpload
	now     func() time.Time
}

type heldName struct{ name, account string }

type openUpload struct {
	account, url string
	at           time.Time
}

func NewResources() *Resources {
	return &Resources{names: map[string]*list.Element{}, order: list.New(), uploads: map[string]openUpload{}, now: time.Now}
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

func (s *Resources) StartUpload(account, url string) string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if len(s.uploads) >= maxUploads {
		var oldest string
		for k, u := range s.uploads {
			if now.Sub(u.at) > uploadLife {
				delete(s.uploads, k)
			} else if oldest == "" || u.at.Before(s.uploads[oldest].at) {
				oldest = k
			}
		}
		if len(s.uploads) >= maxUploads {
			delete(s.uploads, oldest)
		}
	}
	s.uploads[id] = openUpload{account: account, url: url, at: now}
	return id
}

func (s *Resources) Upload(id string) (account, url string, ok bool) {
	if s == nil {
		return "", "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.uploads[id]
	if !ok {
		return "", "", false
	}
	if s.now().Sub(u.at) > uploadLife {
		delete(s.uploads, id)
		return "", "", false
	}
	return u.account, u.url, true
}

func (s *Resources) EndUpload(id string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.uploads, id)
}
