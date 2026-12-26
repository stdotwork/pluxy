package core

import (
	"maps"
	"slices"
	"strings"
	"sync"
)

type accountTags struct {
	mu   sync.Mutex
	file stateFile
	byID map[string]taggedAccount
}

type taggedAccount struct {
	Owner string   `json:"owner"`
	Tags  []string `json:"tags"`
}

func newAccountTags(dir string) *accountTags {
	s := &accountTags{file: newStateFile[map[string]taggedAccount](dir, "account-tags.json", "account tags", "no tags are shown")}
	if !s.file.load(&s.byID) || s.byID == nil {
		s.byID = map[string]taggedAccount{}
	}
	return s
}

func (s *accountTags) get(id, owner string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a := s.byID[id]; a.Owner == owner {
		return a.Tags
	}
	return nil
}

func (s *accountTags) change(id, owner, tag string, add bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.byID[id]
	if a.Owner != owner {
		a = taggedAccount{Owner: owner}
	}
	i := slices.Index(a.Tags, tag)
	if add == (i >= 0) {
		return nil
	}
	if add {
		a.Tags = append(slices.Clone(a.Tags), tag)
	} else {
		a.Tags = slices.Delete(slices.Clone(a.Tags), i, i+1)
	}
	next := maps.Clone(s.byID)
	if len(a.Tags) == 0 {
		delete(next, id)
	} else {
		next[id] = a
	}
	return s.save(next)
}

func (s *accountTags) forget(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.byID[id]; !ok {
		return
	}
	next := maps.Clone(s.byID)
	delete(next, id)
	s.file.Report(s.save(next))
}

func (s *accountTags) keepConfigured(ids []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := maps.Clone(s.byID)
	maps.DeleteFunc(next, func(id string, a taggedAccount) bool {
		return strings.HasPrefix(a.Owner, "config:") && !slices.Contains(ids, id)
	})
	if len(next) != len(s.byID) {
		s.file.Report(s.save(next))
	}
}

func (s *accountTags) save(next map[string]taggedAccount) error {
	if err := s.file.write(next); err != nil {
		return err
	}
	s.byID = next
	return nil
}
