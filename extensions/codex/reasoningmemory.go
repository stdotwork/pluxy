package main

import (
	"container/list"
	"crypto/sha256"
	"io"
	"strings"
	"sync"
	"time"
)

const (
	rememberedReasoning    = 16384
	rememberedReasoningFor = 24 * time.Hour
)

type reasoningKey [sha256.Size]byte

type reasoningOwner string

func ownerOf(pluxyID string, s settings, a account) reasoningOwner {
	parts := []string{pluxyID, baseURL(s, a), a.accountID}
	if a.byKey() {
		parts = append(parts, a.token)
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return reasoningOwner(sum[:])
}

func (o reasoningOwner) key(encrypted string) reasoningKey {
	h := sha256.New()
	_, _ = io.WriteString(h, string(o))
	_, _ = io.WriteString(h, encrypted)
	return reasoningKey(h.Sum(nil))
}

type reasoningOrigin int

const (
	reasoningUnknown reasoningOrigin = iota
	reasoningMade
	reasoningRefused
)

type reasoningEntry struct {
	key    reasoningKey
	origin reasoningOrigin
	used   time.Time
}

type reasoningMemory struct {
	mu      sync.Mutex
	limit   int
	entries map[reasoningKey]*list.Element
	recent  *list.List
}

func newReasoningMemory(limit int) *reasoningMemory {
	return &reasoningMemory{limit: limit, entries: map[reasoningKey]*list.Element{}, recent: list.New()}
}

var seenReasoning = newReasoningMemory(rememberedReasoning)

func (m *reasoningMemory) origin(key reasoningKey) reasoningOrigin {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expire()
	el := m.entries[key]
	if el == nil {
		return reasoningUnknown
	}
	e := el.Value.(*reasoningEntry)
	e.used = time.Now()
	m.recent.MoveToFront(el)
	return e.origin
}

func (m *reasoningMemory) remember(origin reasoningOrigin, keys ...reasoningKey) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expire()
	for _, key := range keys {
		if el := m.entries[key]; el != nil {
			m.forget(el)
		}
		m.entries[key] = m.recent.PushFront(&reasoningEntry{key: key, origin: origin, used: time.Now()})
	}
	for m.recent.Len() > m.limit {
		m.forget(m.recent.Back())
	}
}

func (m *reasoningMemory) expire() {
	for el := m.recent.Back(); el != nil && time.Since(el.Value.(*reasoningEntry).used) >= rememberedReasoningFor; el = m.recent.Back() {
		m.forget(el)
	}
}

func (m *reasoningMemory) forget(el *list.Element) {
	delete(m.entries, el.Value.(*reasoningEntry).key)
	m.recent.Remove(el)
}
