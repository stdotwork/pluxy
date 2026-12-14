package cred

import (
	"errors"
	"fmt"
	"log"

	"github.com/stdotwork/pluxy/next/internal/route"
)

func (m *Manager) StartMove(id, home, move string) (Record, error) {
	for {
		cur, ok := m.store.Get(id)
		if !ok {
			return Record{}, noAccount(id)
		}
		if cur.Home != "" {
			return cur, leasedError(id)
		}
		if cur.Moving != nil {
			if cur.Moving.Home != home || cur.Moving.Move != move {
				return cur, fmt.Errorf("%w: account %q is already moving to home %s", ErrConflict, id, cur.Moving.Home)
			}
			return cur, nil
		}
		if !cur.Usable() {
			return cur, fmt.Errorf("%w: account %q is %s, so it cannot move", ErrConflict, id, describeState(cur))
		}
		m.mu.Lock()
		busy := m.flights[id] != nil
		m.mu.Unlock()
		if busy {
			return cur, fmt.Errorf("%w: account %q is renewing its sign-in; try again", ErrConflict, id)
		}
		next, err := m.store.Update(id, cur.Registration, cur.Version, func(r *Record) {
			r.Moving = &Moving{Home: home, Move: move, Since: m.now().UTC()}
		})
		if errors.Is(err, ErrStale) {
			continue
		}
		if err != nil {
			return next, err
		}
		m.changed()
		return next, nil
	}
}

func (m *Manager) Moving() []Record {
	var out []Record
	for _, r := range m.store.List() {
		if r.Moving != nil {
			out = append(out, r)
		}
	}
	return out
}

func (m *Manager) FinishMove(id, move string) error {
	cur, ok := m.store.Get(id)
	if !ok || cur.Moving == nil || cur.Moving.Move != move {
		return nil
	}
	return m.remove(id)
}

func (m *Manager) AbortMove(id, move string) error {
	for {
		cur, ok := m.store.Get(id)
		if !ok || cur.Moving == nil || cur.Moving.Move != move {
			return nil
		}
		_, err := m.store.Update(id, cur.Registration, cur.Version, func(r *Record) { r.Moving = nil })
		if errors.Is(err, ErrStale) {
			continue
		}
		if err != nil {
			return err
		}
		m.changed()
		return nil
	}
}

func (m *Manager) AcceptMove(device, move string, r Record) (string, error) {
	m.leaseMu.Lock()
	id, err := m.acceptMove(device, move, r)
	m.leaseMu.Unlock()
	if err != nil {
		return "", err
	}
	m.changed()
	return id, nil
}

func (m *Manager) acceptMove(device, move string, r Record) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.store.List() {
		if s.MovedFrom != nil && s.MovedFrom.Device == device && s.MovedFrom.Move == move {
			return s.ID, nil
		}
	}
	if m.reserved(r.ID) {
		return "", fmt.Errorf("%w: account %q is set in core's config", ErrConflict, r.ID)
	}
	if !ValidID(r.ID) {
		return "", fmt.Errorf("%w: account ID %q is not valid", ErrInvalid, r.ID)
	}
	a := r.Account
	a.ID, a.Credential = r.ID, nil
	if err := a.Check(); err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if err := m.clashLocked(r.ID, nil); err != nil {
		return "", fmt.Errorf("%w: this pluxy already has an account %q: %v", ErrConflict, r.ID, err)
	}
	for _, s := range m.store.List() {
		if s.Credential.RefreshToken != "" && s.Credential.RefreshToken == r.Credential.RefreshToken {
			return "", fmt.Errorf("%w: this pluxy already holds that sign-in as account %q", ErrConflict, s.ID)
		}
	}
	rec := r
	rec.Home, rec.Account, rec.Moving, rec.Renewing = "", a, nil, nil
	rec.State, rec.Reason, rec.Disabled = StateActive, "", false
	rec.MovedFrom = &MovedFrom{Device: device, Move: move, At: m.now().UTC()}
	next, err := m.store.Create(rec)
	if err != nil {
		return "", err
	}
	log.Printf("credentials: account %s moved here by its device %s", route.LogName(next.ID, next.Name()), device)
	return next.ID, nil
}
