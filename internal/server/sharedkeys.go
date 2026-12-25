package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"slices"
	"sync/atomic"
)

type SharedKey struct {
	ID     string
	SHA256 [sha256.Size]byte
	Label  string
	Limit  KeyLimit
	Tools  []string
}

type SharedKeys struct {
	set atomic.Pointer[sharedSet]
}

type sharedSet struct {
	client, quota []SharedKey
}

func (s *SharedKeys) Set(client, quota []SharedKey) {
	s.set.Store(&sharedSet{client: slices.Clone(client), quota: slices.Clone(quota)})
}

func (s *SharedKeys) Client() []SharedKey {
	if set := s.current(); set != nil {
		return set.client
	}
	return nil
}

func (s *SharedKeys) Quota() []SharedKey {
	if set := s.current(); set != nil {
		return set.quota
	}
	return nil
}

func (s *SharedKeys) current() *sharedSet {
	if s == nil {
		return nil
	}
	return s.set.Load()
}

func matchShared(keys []SharedKey, token string) (SharedKey, bool) {
	if len(keys) == 0 {
		return SharedKey{}, false
	}
	sent := sha256.Sum256([]byte(token))
	found, match := SharedKey{}, 0
	for _, k := range keys {
		if subtle.ConstantTimeCompare(sent[:], k.SHA256[:]) == 1 {
			found, match = k, 1
		}
	}
	return found, match == 1
}

func (c *Config) UseSharedKeys(s *SharedKeys) { c.shared = s }

func (c *Config) sharedClientKey(token string) (SharedKey, bool) {
	return matchShared(c.shared.Client(), token)
}

func (c *Config) KeyLabel(id string) string {
	if l, ok := c.ClientKeyLabels[id]; ok {
		return l
	}
	for _, list := range [][]SharedKey{c.shared.Client(), c.shared.Quota()} {
		if i := slices.IndexFunc(list, func(k SharedKey) bool { return k.ID == id }); i >= 0 {
			return list[i].Label
		}
	}
	return ""
}
