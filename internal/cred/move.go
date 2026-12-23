package cred

import (
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/protocol"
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
				return cur, fmt.Errorf("%w: account %q already has a move pending to home %s; it finishes when that home confirms it", ErrConflict, id, cur.Moving.Home)
			}
			return cur, nil
		}
		if !cur.Usable() {
			return cur, fmt.Errorf("%w: account %q is %s, so it cannot move", ErrConflict, id, describeState(cur))
		}
		renewing := fmt.Errorf("%w: account %q is renewing its sign-in; try again", ErrConflict, id)
		if cur.Renewing != nil {
			return cur, renewing
		}
		m.mu.Lock()
		if m.flights[id] != nil {
			m.mu.Unlock()
			return cur, renewing
		}
		next, err := m.store.Update(id, cur.Registration, cur.Version, func(r *Record) {
			r.Moving = &Moving{Home: home, Move: move, Since: m.now().UTC()}
		})
		m.mu.Unlock()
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
	return m.which(func(r Record) bool { return r.Moving != nil })
}

func (m *Manager) ToHome() []Record {
	return m.which(func(r Record) bool { return r.ToHome != "" && r.Home == "" && r.Moving == nil })
}

func (m *Manager) which(match func(Record) bool) []Record {
	var out []Record
	for _, r := range m.store.List() {
		if match(r) {
			out = append(out, r)
		}
	}
	return out
}

var ErrNoHome = errors.New("this pluxy is linked to no home")

func (m *Manager) SetOnlyHere(id string, only bool) (Record, error) {
	m.leaseMu.Lock()
	defer m.leaseMu.Unlock()
	if only {
		return m.setToHome(id, "")
	}
	if m.leaseHome == "" {
		return Record{}, fmt.Errorf("%w: %w, so account %q stays here", ErrConflict, ErrNoHome, id)
	}
	return m.setToHome(id, m.leaseHome)
}

func (m *Manager) setToHome(id, home string) (Record, error) {
	for {
		cur, ok := m.store.Get(id)
		switch {
		case !ok:
			return Record{}, noAccount(id)
		case cur.Home != "":
			return cur, fmt.Errorf("%w: account %q is your home's already, which lends it to this pluxy: to have it on this computer only, remove it on the home, then sign in to it here and keep it here (only_here)", ErrConflict, id)
		case cur.Moving != nil && home == "" && cur.Moving.Home == m.leaseHome:
			return cur, fmt.Errorf("%w: account %q is on its way to your home, which may have it already; it finishes when the home confirms it", ErrConflict, id)
		case cur.ToHome == home:
			return cur, nil
		}
		next, err := m.store.Update(id, cur.Registration, cur.Version, func(r *Record) { r.ToHome = home })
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

var ErrMoveEnded = errors.New("its move was cancelled here")

func moveEnded(id string) error {
	return fmt.Errorf("%w: account %q is no longer moving to the home: %w, by a new sign-in or credential, or this pluxy linking to another home or becoming one", ErrConflict, id, ErrMoveEnded)
}

func (m *Manager) InMove(id, home, move string) (Record, error) {
	cur, ok := m.store.Get(id)
	if !ok {
		return Record{}, noAccount(id)
	}
	if cur.Home != "" || cur.Moving == nil || cur.Moving.Home != home || cur.Moving.Move != move {
		return cur, moveEnded(id)
	}
	return cur, nil
}

func (m *Manager) FinishMove(id, move string) error {
	for {
		cur, ok := m.store.Get(id)
		if !ok {
			return noAccount(id)
		}
		if cur.Home != "" || cur.Moving == nil || cur.Moving.Move != move {
			return moveEnded(id)
		}
		err := m.store.DeleteAt(id, cur.Registration, cur.Version)
		if errors.Is(err, ErrStale) {
			continue
		}
		if err != nil {
			return err
		}
		m.forget(id)
		return nil
	}
}

var HandoverWait = 30 * time.Second

type handover struct {
	as    string
	until time.Time
}

func (m *Manager) HandOver(id, move, as string, lease *protocol.Credential) error {
	m.leaseMu.Lock()
	defer m.leaseMu.Unlock()
	for {
		cur, ok := m.store.Get(id)
		if !ok {
			return noAccount(id)
		}
		if cur.Home != "" || cur.Moving == nil || cur.Moving.Move != move {
			return moveEnded(id)
		}
		if lease == nil || cur.Moving.Home != m.leaseHome || protocol.LeaseProblem(&cur.Credential, lease) != "" {
			return m.FinishMove(id, move)
		}
		_, err := m.store.Update(id, cur.Registration, cur.Version, func(r *Record) {
			r.Home, r.Credential = cur.Moving.Home, *lease
			r.ToHome, r.Moving, r.Renewing, r.MovedFrom = "", nil, nil, nil
		})
		if errors.Is(err, ErrStale) {
			continue
		}
		if err != nil {
			return err
		}
		m.mu.Lock()
		delete(m.renewals, id)
		delete(m.refused, id)
		delete(m.spent, id)
		m.handed[id] = handover{as: as, until: m.now().Add(HandoverWait)}
		m.mu.Unlock()
		m.changed()
		m.credentialChanged(id)
		return nil
	}
}

func (m *Manager) AwaitsLease(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	h, ok := m.handed[id]
	return ok && m.now().Before(h.until)
}

func (m *Manager) homeLent(ids map[string]bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	maps.DeleteFunc(m.handed, func(id string, h handover) bool { return ids[id] || ids[h.as] })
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
	id, renewed, err := m.acceptMove(device, move, r)
	m.leaseMu.Unlock()
	if err != nil {
		return "", err
	}
	if renewed && m.onReauth != nil {
		m.onReauth(id)
	}
	m.changed()
	if renewed {
		m.credentialChanged(id)
	}
	return id, nil
}

func (m *Manager) MovedHere(device, move string) (string, bool, error) {
	return m.store.MovedHere(device, move)
}

func (m *Manager) acceptMove(device, move string, r Record) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id, ok, err := m.store.MovedHere(device, move); err != nil || ok {
		return id, false, err
	}
	if !ValidID(r.ID) {
		return "", false, fmt.Errorf("%w: account ID %q is not valid", ErrInvalid, r.ID)
	}
	if m.provs.Provider(r.Extension) == nil {
		return "", false, fmt.Errorf("%w: this home does not run extension %s, so it could neither lend nor refresh account %q: install it on the home or turn it on there, then move the account again", ErrConflict, r.Extension, r.ID)
	}
	a := r.Account
	a.ID, a.Credential = r.ID, nil
	if err := a.Check(); err != nil {
		return "", false, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if held, ok := m.sameAccount(r.Extension, &protocol.Grant{Credential: &r.Credential, Identity: r.Identity}, r.Account, isOwn); ok {
		return m.joinMove(device, move, held.ID, r)
	}
	if m.reserved(r.ID) {
		return "", false, fmt.Errorf("%w: account %q is set in core's config", ErrConflict, r.ID)
	}
	if err := m.clashLocked(r.ID, nil); err != nil {
		return "", false, fmt.Errorf("%w: this pluxy already has another account %q: %v; remove it on the device and add it there again with an ID of its own", ErrConflict, r.ID, err)
	}
	for _, s := range m.store.List() {
		if s.Credential.RefreshToken != "" && s.Credential.RefreshToken == r.Credential.RefreshToken {
			return "", false, fmt.Errorf("%w: this pluxy already holds that sign-in as account %q", ErrConflict, s.ID)
		}
	}
	rec := r
	rec.Home, rec.ToHome, rec.Account, rec.Moving, rec.Renewing = "", "", a, nil, nil
	rec.State, rec.Reason, rec.Disabled = StateActive, "", false
	rec.MovedFrom = &MovedFrom{Device: device, Move: move, At: m.now().UTC()}
	next, err := m.store.Create(rec)
	if err != nil {
		return "", false, err
	}
	log.Printf("credentials: account %s moved here by its device %s", route.LogName(next.ID, next.Name()), device)
	return next.ID, false, nil
}

func isOwn(r Record) bool { return r.Home == "" }

func (m *Manager) joinMove(device, move, id string, r Record) (string, bool, error) {
	for {
		cur, ok := m.store.Get(id)
		if !ok {
			return "", false, noAccount(id)
		}
		switch {
		case r.IssuedAt.IsZero():
			return "", false, fmt.Errorf("%w: this home already has that account as %q, and the device's pluxy is too old to use it as that one: update pluxy on the device, or remove its own copy there", ErrConflict, cur.ID)
		case cur.Disabled:
			return "", false, fmt.Errorf("%w: this home already has that account as %q, which is turned off here: turn it on here, then move the account again", ErrConflict, cur.ID)
		}
		newer := !cur.Usable() || r.IssuedAt.After(cur.Issued())
		next, err := m.store.Update(id, cur.Registration, cur.Version, func(x *Record) {
			x.MovedFrom = &MovedFrom{Device: device, Move: move, At: m.now().UTC()}
			if newer {
				x.take(&protocol.Grant{Credential: &r.Credential, Identity: r.Identity, Label: r.ProviderLabel})
			}
		})
		if errors.Is(err, ErrStale) {
			continue
		}
		if err != nil {
			return "", false, err
		}
		if newer {
			delete(m.renewals, id)
		}
		log.Printf("credentials: device %s moved an account here that is already here as %s; the newer sign-in of the two stays (the device's: %v)", device, route.LogName(id, next.Name()), newer)
		return id, newer, nil
	}
}

type takeKind int

const (
	takeNew takeKind = iota
	takePaused
	takeHeld
)

type takeStep struct {
	kind takeKind
	id   string
	move string
	rec  Record
}

type TakeOverPlan struct{ steps []takeStep }

func (m *Manager) PlanTakeOver(recs []Record, lentGo bool) (*TakeOverPlan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	own := m.store.List()
	gone := func(r Record) bool { return lentGo && r.Home != "" }
	var planned []string
	p := &TakeOverPlan{}
	for _, r := range recs {
		if err := m.admit(r); err != nil {
			return nil, fmt.Errorf("backup account %s: %w", r.ID, err)
		}
		if err := checkID(r.ID); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		same := func(id string) bool { return strings.EqualFold(id, r.ID) }
		if slices.ContainsFunc(planned, same) {
			return nil, fmt.Errorf("%w: the backup holds account %q twice", ErrInvalid, r.ID)
		}
		step := takeStep{kind: takeNew, id: r.ID, rec: r}
		if i := slices.IndexFunc(own, func(s Record) bool { return same(s.ID) && !gone(s) }); i >= 0 {
			s := own[i]
			ownSignIn := s.Home == "" && s.Moving == nil && s.Extension == r.Extension
			backup := m.store.Viewed(r)
			switch {
			case s.Home == "" && s.Moving != nil && r.MovedFrom != nil && r.MovedFrom.Move == s.Moving.Move && s.Extension == r.Extension:
				step.kind, step.id, step.move = takePaused, s.ID, s.Moving.Move
			case ownSignIn && sameCredential(s.Credential, backup.Credential):
				step.kind, step.id = takeHeld, s.ID
			case ownSignIn && sameUser(s, backup) && s.Usable():
				step.kind, step.id = takeHeld, s.ID
			case ownSignIn && sameUser(s, backup):
				return nil, fmt.Errorf("%w: this pluxy already has an account %q for the same user, but it is %s, so taking over would drop the backup's sign-in for it: remove it here (pluxy account remove %s) or sign it in again, then take over again", ErrConflict, s.ID, describeState(s), s.ID)
			default:
				return nil, fmt.Errorf("%w: this pluxy already has an account %q", ErrConflict, s.ID)
			}
		} else {
			for _, l := range m.logins {
				if l.state == LoginPending && same(l.account) {
					return nil, &LoginRunningError{Account: l.account, Login: l.id}
				}
			}
			if m.idTakenBesides(r.ID, gone, planned...) {
				return nil, idTakenError(r.ID)
			}
		}
		planned = append(planned, r.ID)
		p.steps = append(p.steps, step)
	}
	return p, nil
}

func (m *Manager) TakeOver(p *TakeOverPlan) ([]string, error) {
	var made []string
	undo := func() {
		for _, id := range made {
			if err := m.remove(id); err != nil {
				log.Printf("error: credentials: account %s: removing it after the take-over failed: %v", id, err)
			}
		}
	}
	for _, s := range p.steps {
		if s.kind != takeNew {
			continue
		}
		next, err := m.Create(s.rec)
		if err != nil {
			undo()
			return nil, fmt.Errorf("account %s: %w", s.id, err)
		}
		made = append(made, next.ID)
	}
	for _, s := range p.steps {
		if s.kind != takePaused {
			continue
		}
		if err := m.replacePaused(s.id, s.move, s.rec); err != nil {
			undo()
			return nil, fmt.Errorf("account %s: %w", s.id, err)
		}
	}
	ids := make([]string, 0, len(p.steps))
	for _, s := range p.steps {
		ids = append(ids, s.id)
	}
	return ids, nil
}

func (m *Manager) AbortMoves(keep, why string) ([]string, error) {
	var ids []string
	var errs []error
	for _, r := range m.Moving() {
		if r.Home != "" || r.Moving.Home == keep {
			continue
		}
		if err := m.AbortMove(r.ID, r.Moving.Move); err != nil {
			errs = append(errs, fmt.Errorf("account %s: %w", r.ID, err))
			continue
		}
		ids = append(ids, r.ID)
		log.Printf("credentials: account %s: its move to home %s was cancelled, as %s; this pluxy keeps it and refreshes it again", route.LogName(r.ID, r.Name()), r.Moving.Home, why)
	}
	return ids, errors.Join(errs...)
}

func sameUser(own, backup Record) bool {
	return len(own.Identity) > 0 && len(backup.Identity) > 0 && maps.EqualFunc(own.Identity, backup.Identity, strings.EqualFold)
}

func (m *Manager) replacePaused(id, move string, r Record) error {
	for {
		cur, ok := m.store.Get(id)
		if !ok || cur.Home != "" || cur.Moving == nil || cur.Moving.Move != move {
			return fmt.Errorf("%w: account %q changed during the take-over", ErrConflict, id)
		}
		_, err := m.store.Update(id, cur.Registration, cur.Version, func(x *Record) {
			*x = r
			x.Home, x.Moving, x.Renewing = "", nil, nil
		})
		if errors.Is(err, ErrStale) {
			continue
		}
		if err != nil {
			return err
		}
		m.mu.Lock()
		delete(m.renewals, id)
		delete(m.refused, id)
		delete(m.spent, id)
		m.mu.Unlock()
		log.Printf("credentials: account %s: its paused move ended with the backup's copy, which this pluxy refreshes now", route.LogName(id, r.Name()))
		m.changed()
		m.credentialChanged(id)
		return nil
	}
}
