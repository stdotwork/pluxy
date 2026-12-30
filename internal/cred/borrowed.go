package cred

import (
	"context"
	"time"
)

var (
	askWait    = 5 * time.Second
	refusedFor = 5 * time.Minute

	leaseWait    = 9 * time.Second
	homeAskedFor = 250 * time.Millisecond
)

type refusal struct {
	version uint64
	until   time.Time
}

func (m *Manager) OnLeaseRefused(ask func(id string) bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.askHome = ask
}

func (m *Manager) OnLeaseRanOut(nudge func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nudgeHome = nudge
}

func (m *Manager) LeaseWanted(id string) {
	if rec, ok := m.store.Get(id); ok && rec.LeaseRanOut(m.now()) {
		m.nudge()
	}
}

func (m *Manager) OnLeaseAwaited(homeMayAnswer func() bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.homeMayAnswer = homeMayAnswer
}

func (m *Manager) AwaitLease(ctx context.Context, ids []string) bool {
	m.mu.Lock()
	mayAnswer := m.homeMayAnswer
	m.mu.Unlock()
	if mayAnswer == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, leaseWait)
	defer cancel()
	look := time.NewTicker(homeAskedFor)
	defer look.Stop()
	for mayAnswer() {
		m.mu.Lock()
		arrived := m.leaseCh
		m.mu.Unlock()
		for _, id := range ids {
			if rec, ok := m.store.Get(id); ok && rec.Usable() {
				if waiting, _ := m.WaitingForHome(rec, m.now()); !waiting {
					m.changed()
					return true
				}
			}
		}
		select {
		case <-ctx.Done():
			return false
		case <-arrived:
		case <-look.C:
		}
	}
	return false
}

func (m *Manager) nudge() {
	m.mu.Lock()
	f := m.nudgeHome
	m.mu.Unlock()
	if f != nil {
		f()
	}
}

func (m *Manager) WaitingForHome(r Record, now time.Time) (bool, time.Time) {
	if r.Home == "" {
		return false, time.Time{}
	}
	if r.LeaseRanOut(now) {
		return true, time.Time{}
	}
	m.mu.Lock()
	rf, refused := m.refused[r.ID]
	m.mu.Unlock()
	if refused && rf.version == r.Version && now.Before(rf.until) {
		return true, rf.until
	}
	if r.Credential.ExpiresAt == 0 {
		return false, time.Time{}
	}
	return false, time.Unix(r.Credential.ExpiresAt, 0).Add(-leaseExpiryLead)
}

func (m *Manager) leaseArrivedLocked() {
	close(m.leaseCh)
	m.leaseCh = make(chan struct{})
}

func (m *Manager) askForLease(ctx context.Context, rec Record, version uint64) bool {
	fresh := func(r Record) bool { return r.Version != version && r.Usable() && !r.LeaseRanOut(m.now()) }
	if rec.Version != version {
		return fresh(rec)
	}
	m.mu.Lock()
	if m.linkChanged != nil && m.linkChanged(ctx) {
		m.mu.Unlock()
		return false
	}
	m.refused[rec.ID] = refusal{version: version, until: m.now().Add(refusedFor)}
	ask, arrived := m.askHome, m.leaseCh
	m.mu.Unlock()
	m.changed()
	if ask == nil || !ask(rec.idAtHome()) {
		return false
	}
	t := time.NewTimer(askWait)
	defer t.Stop()
	for {
		select {
		case <-arrived:
			m.mu.Lock()
			arrived = m.leaseCh
			m.mu.Unlock()
			if cur, ok := m.store.Get(rec.ID); ok && fresh(cur) {
				return true
			}
		case <-ctx.Done():
			return false
		case <-t.C:
			return false
		}
	}
}

func (m *Manager) AskAgain() {
	now := m.now()
	m.mu.Lock()
	ask := m.askHome
	var ids []string
	for id, rf := range m.refused {
		if now.Before(rf.until) {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	if ask == nil {
		return
	}
	for _, id := range ids {
		if rec, ok := m.store.Get(id); ok && rec.Home != "" {
			ask(rec.idAtHome())
		}
	}
}
