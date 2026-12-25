package server

import (
	"crypto/rand"
	"sync"
	"time"
)

const (
	maxUploads = 10000
	uploadLife = 7 * 24 * time.Hour
)

type openUploads struct {
	mu      sync.Mutex
	uploads map[string]openUpload
	now     func() time.Time
	newID   func() string
}

type openUpload struct {
	account, url string
	key          string
	at           time.Time
}

func newOpenUploads() *openUploads {
	return &openUploads{
		uploads: map[string]openUpload{},
		now:     time.Now,
		newID:   rand.Text,
	}
}

func (s *openUploads) StartUpload(account, url, key string) string {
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
	s.uploads[id] = openUpload{account: account, url: url, key: key, at: now}
	return id
}

func (s *openUploads) Upload(id string) (account, url string, ok bool) {
	u, ok := s.find(id)
	return u.account, u.url, ok
}

func (s *openUploads) find(id string) (openUpload, bool) {
	if s == nil {
		return openUpload{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.uploads[id]
	if !ok {
		return openUpload{}, false
	}
	if s.now().Sub(u.at) > uploadLife {
		delete(s.uploads, id)
		return openUpload{}, false
	}
	return u, true
}

func (s *openUploads) EndUpload(id string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.uploads, id)
}
