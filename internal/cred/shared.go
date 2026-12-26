package cred

import (
	"log"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

var (
	shareLead    = 15 * time.Minute
	shareRecheck = time.Minute
)

func (m *Manager) SetSharing(on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if on == m.sharing {
		return
	}
	m.sharing = on
	if m.shareWake == nil {
		m.shareWake = make(chan struct{}, 1)
		m.wg.Add(1)
		go m.renewShared()
	}
	m.wakeSharedLocked()
}

func (m *Manager) RenewSharedNow() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.wakeSharedLocked()
}

func (m *Manager) wakeSharedLocked() {
	if m.shareWake == nil {
		return
	}
	select {
	case m.shareWake <- struct{}{}:
	default:
	}
}

func (m *Manager) Sharing() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sharing
}

func (m *Manager) Shared(r Record) bool {
	if !m.Sharing() {
		return false
	}
	p := m.provs.Provider(r.Extension)
	if p == nil {
		return false
	}
	info := p.Info()
	return info.ProtocolMinor >= protocol.LeaseMinor && slices.Contains(info.Operations, protocol.OpLease)
}

func (m *Manager) renewAtFor(r Record) int64 {
	at := renewAt(r.Credential)
	exp := r.Credential.ExpiresAt
	if exp == 0 || !m.Shared(r) {
		return at
	}
	latest := exp - int64(shareLead/time.Second)
	if issued := r.Issued().Unix(); issued < exp {
		latest = max(latest, issued+(exp-issued)/2)
	}
	if at == 0 || latest < at {
		return latest
	}
	return at
}

func (m *Manager) renewShared() {
	defer m.wg.Done()
	t := time.NewTimer(time.Hour)
	defer t.Stop()
	for {
		t.Stop()
		var timeout <-chan time.Time
		if wait, sharing := m.renewDueShared(); sharing {
			t.Reset(wait)
			timeout = t.C
		}
		select {
		case <-m.ctx.Done():
			return
		case <-m.shareWake:
		case <-timeout:
		}
	}
}

func (m *Manager) paused(r Record) bool {
	return m.guard != nil && r.Credential.RefreshToken != "" && m.guard.RenewalPause(r.SignInOrigin()) != ""
}

func (m *Manager) renewDueShared() (time.Duration, bool) {
	if !m.Sharing() {
		return 0, false
	}
	var shared []Record
	for _, rec := range m.store.List() {
		if m.Shared(rec) {
			shared = append(shared, rec)
		}
	}
	var started []string
	for _, rec := range shared {
		if !rec.Usable() || !m.due(rec) || m.paused(rec) {
			continue
		}
		log.Printf("credentials: account %s: renewing the sign-in it shares with devices in the background (expires %s)",
			route.LogName(rec.ID, rec.Name()), expiry(rec))
		m.renewLater(rec)
		started = append(started, rec.ID)
	}
	for _, id := range started {
		_ = m.Settle(m.ctx, id)
	}
	now := m.now()
	next := now.Add(shareRecheck)
	for _, rec := range shared {
		if at, ok := m.nextSharedRenewal(rec.ID, now); ok && at.Before(next) {
			next = at
		}
	}
	return max(next.Sub(now), time.Second), true
}

func (m *Manager) nextSharedRenewal(id string, now time.Time) (time.Time, bool) {
	rec, ok := m.store.Get(id)
	if !ok || !rec.Usable() || !m.Refreshable(rec) || m.paused(rec) {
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
