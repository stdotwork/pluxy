package cred

import (
	"log"
	"time"

	"github.com/stdotwork/pluxy/next/internal/route"
)

var (
	leaseLead    = 15 * time.Minute
	leaseRecheck = time.Minute
)

func (m *Manager) SetLeased(id string, leased bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if leased == m.leased[id] {
		return
	}
	if leased {
		m.leased[id] = true
	} else {
		delete(m.leased, id)
	}
	if m.leaseWake == nil {
		m.leaseWake = make(chan struct{}, 1)
		m.wg.Add(1)
		go m.renewLeased()
	}
	m.wakeLeasedLocked()
}

func (m *Manager) wakeLeasedLocked() {
	if m.leaseWake == nil {
		return
	}
	select {
	case m.leaseWake <- struct{}{}:
	default:
	}
}

func (m *Manager) Leased(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.leased[id]
}

func (m *Manager) renewAtFor(r Record) int64 {
	at := renewAt(r.Credential)
	exp := r.Credential.ExpiresAt
	if exp == 0 || !m.Leased(r.ID) {
		return at
	}
	latest := exp - int64(leaseLead/time.Second)
	issued := r.IssuedAt
	if issued.IsZero() {
		issued = r.UpdatedAt
	}
	if issued := issued.Unix(); issued < exp {
		latest = max(latest, issued+(exp-issued)/2)
	}
	if at == 0 || latest < at {
		return latest
	}
	return at
}

func (m *Manager) renewLeased() {
	defer m.wg.Done()
	t := time.NewTimer(time.Hour)
	defer t.Stop()
	for {
		t.Stop()
		var timeout <-chan time.Time
		if wait, leased := m.renewDueLeased(); leased {
			t.Reset(wait)
			timeout = t.C
		}
		select {
		case <-m.ctx.Done():
			return
		case <-m.leaseWake:
		case <-timeout:
		}
	}
}

func (m *Manager) renewDueLeased() (time.Duration, bool) {
	m.mu.Lock()
	ids := make([]string, 0, len(m.leased))
	for id := range m.leased {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	var started []string
	for _, id := range ids {
		rec, ok := m.store.Get(id)
		if !ok || !rec.Usable() || !m.due(rec) {
			continue
		}
		log.Printf("credentials: account %s: renewing its leased credential in the background (expires %s)",
			route.LogName(rec.ID, rec.Name()), expiry(rec))
		m.renewLater(rec)
		started = append(started, id)
	}
	for _, id := range started {
		_ = m.Settle(m.ctx, id)
	}
	now := m.now()
	next := now.Add(leaseRecheck)
	for _, id := range ids {
		if at, ok := m.nextLeasedRenewal(id, now); ok && at.Before(next) {
			next = at
		}
	}
	return max(next.Sub(now), time.Second), len(ids) > 0
}

func (m *Manager) nextLeasedRenewal(id string, now time.Time) (time.Time, bool) {
	rec, ok := m.store.Get(id)
	if !ok || !rec.Usable() || !m.Refreshable(rec) {
		return time.Time{}, false
	}
	at := now
	if !keyless(rec.Credential) {
		u := m.renewAtFor(rec)
		if u == 0 {
			return time.Time{}, false
		}
		at = time.Unix(u, 0)
	}
	if unansweredWaits(rec, now) {
		at = latest(at, time.Unix(rec.Credential.ExpiresAt, 0).Add(-unansweredLead))
	}
	return latest(at, m.retryAt(rec)), true
}

func latest(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func expiry(r Record) string {
	if r.Credential.ExpiresAt == 0 {
		return "at no known time"
	}
	return time.Unix(r.Credential.ExpiresAt, 0).UTC().Format(time.RFC3339)
}
