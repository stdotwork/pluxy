package server

import (
	"crypto/rand"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/next/internal/resources"
)

const (
	maxUploads = 10000
	uploadLife = 7 * 24 * time.Hour
	fileLife   = 48 * time.Hour
)

type Resources struct {
	held    *resources.Store
	mu      sync.Mutex
	uploads map[string]openUpload
	now     func() time.Time
	newID   func() string
}

type openUpload struct {
	account, url string
	at           time.Time
}

type madeResource struct {
	name    string
	expires time.Time
}

func NewResources() *Resources {
	return &Resources{
		held:    resources.New(0, map[string]time.Duration{"files": fileLife}),
		uploads: map[string]openUpload{},
		now:     time.Now,
		newID:   rand.Text,
	}
}

func resourceKind(name string) string {
	kind, _, _ := strings.Cut(name, "/")
	return kind
}

func (s *Resources) Account(name string) string {
	if s == nil || name == "" {
		return ""
	}
	owner, _ := s.held.Lookup(resourceKind(name), name)
	return owner.Account
}

func (s *Resources) Remember(account string, names ...string) {
	if s == nil {
		return
	}
	for _, n := range names {
		s.held.Bind(resourceKind(n), n, resources.Owner{Account: account})
	}
}

func (s *Resources) RememberMade(account string, made []madeResource) {
	if s == nil {
		return
	}
	for _, m := range made {
		s.held.BindUntil(resourceKind(m.name), m.name, resources.Owner{Account: account}, m.expires)
	}
}

func (s *Resources) Forget(name string) {
	if s == nil {
		return
	}
	s.held.Forget(resourceKind(name), name)
}

func (s *Resources) StartUpload(account, url string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.newID()
	for _, taken := s.uploads[id]; taken; _, taken = s.uploads[id] {
		id = s.newID()
	}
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
