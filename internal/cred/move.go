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
	return m.startMove(id, home, move, func(Record) error { return nil })
}

func (m *Manager) StartHomeBound(id, home, move string) (Record, error) {
	return m.startMove(id, home, move, func(r Record) error {
		if r.ToHome != home {
			return fmt.Errorf("%w: account %q stays on this pluxy: %w", ErrConflict, id, ErrMoveEnded)
		}
		return nil
	})
}

func (m *Manager) startMove(id, home, move string, allowed func(Record) error) (Record, error) {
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
		if err := allowed(cur); err != nil {
			return cur, err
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

type heldSignIn struct {
	registration, home string
}

func (m *Manager) hold(r Record) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.held[r.ID] = heldSignIn{registration: r.Registration, home: m.leaseHome}
}

func (m *Manager) dropHold(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.held, id)
}

func (m *Manager) DropHolds() {
	m.mu.Lock()
	defer m.mu.Unlock()
	clear(m.held)
}

func (m *Manager) LetGo(id string) error {
	m.leaseMu.Lock()
	defer m.leaseMu.Unlock()
	for {
		cur, ok := m.store.Get(id)
		m.mu.Lock()
		held := m.held[id]
		m.mu.Unlock()
		if !ok || cur.Home != "" || cur.Moving != nil || m.leaseHome == "" || held != (heldSignIn{registration: cur.Registration, home: m.leaseHome}) {
			return nil
		}
		_, err := m.store.Update(id, cur.Registration, cur.Version, func(r *Record) { r.ToHome = m.leaseHome })
		if errors.Is(err, ErrStale) {
			continue
		}
		if err == nil {
			m.dropHold(id)
			m.changed()
		}
		return err
	}
}

func (m *Manager) SetOnlyHere(id string, only bool) (Record, error) {
	return m.setOnlyHere(id, only, false, func(Record) error { return nil })
}

var ErrChanged = errors.New("it changed since it was read")

func (m *Manager) SetOnlyHereIf(id string, only bool, signIn, home string) (Record, error) {
	return m.setOnlyHere(id, only, true, func(r Record) error {
		switch {
		case r.SignInID() != signIn:
			return fmt.Errorf("%w: account %q was added or signed in again meanwhile, so nothing was done with it", ErrChanged, id)
		case home != "" && home != m.leaseHome:
			return fmt.Errorf("%w: this pluxy is not linked to home %s, so nothing was done with account %q", ErrChanged, home, id)
		}
		return nil
	})
}

func (m *Manager) setOnlyHere(id string, only, chosen bool, allowed func(Record) error) (Record, error) {
	m.leaseMu.Lock()
	defer m.leaseMu.Unlock()
	m.dropHold(id)
	if only {
		return m.setToHome(id, "", false, allowed)
	}
	if m.leaseHome == "" {
		return Record{}, fmt.Errorf("%w: %w, so account %q stays here", ErrConflict, ErrNoHome, id)
	}
	return m.setToHome(id, m.leaseHome, chosen, allowed)
}

func (m *Manager) setToHome(id, home string, chosen bool, allowed func(Record) error) (Record, error) {
	for {
		cur, ok := m.store.Get(id)
		if !ok {
			return Record{}, noAccount(id)
		}
		if err := allowed(cur); err != nil {
			return cur, err
		}
		switch {
		case cur.Home != "":
			return cur, fmt.Errorf("%w: account %q is your home's already, which lends it to this pluxy: to have it on this computer only, remove it on your home, then sign in to it here and keep it here (only_here)", ErrConflict, id)
		case cur.Moving != nil && home == "" && cur.Moving.Home == m.leaseHome:
			return cur, fmt.Errorf("%w: account %q is on its way to your home, which may have it already; it finishes when your home confirms it", ErrConflict, id)
		case cur.ToHome == home && (chosen || !cur.ToHomeChosen):
			return cur, nil
		}
		next, err := m.store.Update(id, cur.Registration, cur.Version, func(r *Record) { r.ToHome, r.ToHomeChosen = home, chosen })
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
	return fmt.Errorf("%w: account %q is no longer moving to your home: %w, by a new sign-in or credential, or this pluxy linking to another home or becoming one", ErrConflict, id, ErrMoveEnded)
}

func (m *Manager) keyMovingError(r Record) error {
	m.leaseMu.Lock()
	linked := r.Moving.Home == m.leaseHome
	m.leaseMu.Unlock()
	if !linked {
		return fmt.Errorf("%w: account %q is still moving to a home, so its key cannot be replaced. Nothing was changed. This pluxy is no longer linked to that home. Sign in to the account again here to use the new key", ErrConflict, r.ID)
	}
	return fmt.Errorf("%w: account %q is moving to your home, so its key cannot be replaced yet. Nothing was changed. Once this pluxy has connected to your home and the move is done, replace the key on your home. If you sign in again here instead, the new key may still go to your home", ErrConflict, r.ID)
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
	return m.finishMove(id, move, false)
}

func (m *Manager) finishMove(id, move string, rememberPause bool) error {
	for {
		cur, ok := m.store.Get(id)
		if !ok {
			return noAccount(id)
		}
		if cur.Home != "" || cur.Moving == nil || cur.Moving.Move != move {
			return moveEnded(id)
		}
		err := m.store.finishMove(cur, rememberPause)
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

func (m *Manager) HandOver(id, move, as string, lease *protocol.Credential) (string, error) {
	m.leaseMu.Lock()
	defer m.leaseMu.Unlock()
	for {
		cur, ok := m.store.Get(id)
		if !ok {
			return "", noAccount(id)
		}
		if cur.Home != "" || cur.Moving == nil || cur.Moving.Move != move {
			return "", moveEnded(id)
		}
		if cur.Moving.Home != m.leaseHome {
			return "", m.FinishMove(id, move)
		}
		if protocol.LeaseProblem(&cur.Credential, lease) != "" {
			lease = nil
		}
		if held, ok := m.lentAs(as, cur.Extension); ok {
			err := m.joinLent(held, cur, lease)
			if errors.Is(err, ErrStale) || errors.Is(err, ErrNotFound) {
				continue
			}
			if err != nil {
				return "", err
			}
			return held.ID, m.FinishMove(id, move)
		}
		if lease == nil && as == id {
			return id, m.finishMove(id, move, true)
		}
		if lease == nil {
			lease = ranOutLease(cur.Credential.Kind)
		}
		_, err := m.store.Update(id, cur.Registration, cur.Version, func(r *Record) {
			r.Home, r.LeaseLink, r.Credential = cur.Moving.Home, m.leaseLink, *lease
			r.ToHome, r.ToHomeChosen, r.Moving, r.Renewing, r.MovedFrom, r.EarlierMoves = "", false, nil, nil, nil, nil
			if as != id {
				r.HomeID = as
			}
		})
		if errors.Is(err, ErrStale) {
			continue
		}
		if err != nil {
			return "", err
		}
		m.mu.Lock()
		delete(m.renewals, id)
		delete(m.refused, id)
		delete(m.spent, id)
		m.handed[id] = handover{as: as, until: m.now().Add(HandoverWait)}
		here := m.lentIDHereLocked(as, id)
		m.mu.Unlock()
		m.changed()
		m.credentialChanged(id)
		return here, nil
	}
}

func (m *Manager) lentAs(idAtHome, extension string) (Record, bool) {
	for _, r := range m.store.List() {
		if r.Home != "" && r.Home == m.leaseHome && r.idAtHome() == idAtHome && r.Extension == extension {
			return r, true
		}
	}
	return Record{}, false
}

func (m *Manager) joinLent(held, moved Record, lease *protocol.Credential) error {
	if held.tookMove(moved.Moving.Move) {
		return nil
	}
	waiting, _ := m.WaitingForHome(held, m.now())
	takes := waiting && lease != nil
	_, err := m.store.Update(held.ID, held.Registration, held.Version, func(r *Record) {
		r.takeMove(MovedFrom{Move: moved.Moving.Move, At: m.now().UTC()})
		if !moved.Disabled {
			r.Disabled, r.OffUntil = false, nil
		}
		if takes {
			r.Credential = *lease
		}
	})
	if err != nil {
		return err
	}
	m.changed()
	if takes {
		m.credentialChanged(held.ID)
	}
	return nil
}

func (m *Manager) lentIDHereLocked(idAtHome, moved string) string {
	givesWay := func(r Record) bool { return r.ID == moved || r.Home != "" && r.HomeID == "" }
	if m.reserved(idAtHome) || m.idTakenBesides(idAtHome, givesWay) {
		return moved
	}
	return idAtHome
}

func ranOutLease(kind string) *protocol.Credential {
	return &protocol.Credential{Kind: kind, ExpiresAt: 1}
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
	m.accepting.Lock()
	defer m.accepting.Unlock()
	state := movedUnchecked
	for {
		m.leaseMu.Lock()
		id, renewed, err := m.acceptMove(device, move, r, state)
		m.leaseMu.Unlock()
		if errors.Is(err, errUnchecked) {
			if state, err = m.renewMoved(id, &r); err != nil {
				return "", err
			}
			continue
		}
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
}

type movedSignIn int

const (
	movedUnchecked movedSignIn = iota
	movedRenews
	movedRefused
)

var (
	ErrMoveLater = errors.New("the move cannot end yet")
	errUnchecked = errors.New("the moved sign-in was not checked with its provider")
)

func (m *Manager) renewMoved(id string, r *Record) (movedSignIn, error) {
	held, ok := m.store.Get(id)
	p := m.provs.Provider(r.Extension)
	if !ok || p == nil {
		return movedUnchecked, fmt.Errorf("%w: account %q or its extension went away meanwhile", ErrMoveLater, id)
	}
	if !slices.Contains(p.Info().Operations, protocol.OpRefresh) {
		return movedRefused, nil
	}
	if m.guard != nil && r.Credential.RefreshToken != "" {
		finish, why := m.guard.BeginRenewal(held.SignInOrigin())
		if why != "" {
			return movedUnchecked, fmt.Errorf("%w: %s", ErrMoveLater, why)
		}
		defer finish()
	}
	c, perr := m.refresh(p, protocol.Account{ID: held.ID, Settings: held.Account.Settings, Credential: &r.Credential,
		ProxyURL: held.Account.ProxyURL, Headers: held.Account.Headers}, &flight{reason: protocol.RefreshManual})
	switch {
	case perr == nil && !keyless(*c):
		r.renewed(*c)
		r.IssuedAt, r.FromFile = m.now().UTC(), false
		return movedRenews, nil
	case perr == nil, rejectedGrant(perr), heldGrant(perr):
		return movedRefused, nil
	}
	return movedUnchecked, fmt.Errorf("%w: this home already has that account as %q, and checking the device's newer sign-in with the provider got no clear answer: %s", ErrMoveLater, id, perr.Message)
}

func (m *Manager) MovedHere(device, move string) (string, bool, error) {
	return m.store.MovedHere(device, move)
}

func (m *Manager) acceptMove(device, move string, r Record, state movedSignIn) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id, ok, err := m.store.MovedHere(device, move); err != nil || ok {
		return id, false, err
	}
	if !ValidID(r.ID) {
		return "", false, fmt.Errorf("%w: account ID %q is not valid", ErrInvalid, r.ID)
	}
	if m.provs.Provider(r.Extension) == nil {
		return "", false, fmt.Errorf("%w: this home does not run extension %s, so it could neither lend nor refresh account %q: install it on your home or turn it on there, then move the account again", ErrConflict, r.Extension, r.ID)
	}
	a := r.Account
	a.ID, a.Credential = r.ID, nil
	if err := a.Check(); err != nil {
		return "", false, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if held, ok := m.sameAccount(r.Extension, &protocol.Grant{Credential: &r.Credential, Identity: r.Identity}, r.Account, r.sameHere); ok {
		return m.joinMove(device, move, held.ID, r, state)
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
	rec.ToHomeChosen = false
	rec.Home, rec.ToHome, rec.Account, rec.Moving, rec.Renewing = "", "", a, nil, nil
	rec.State, rec.Reason, rec.Disabled = StateActive, "", false
	rec.MovedFrom, rec.EarlierMoves = &MovedFrom{Device: device, Move: move, At: m.now().UTC()}, nil
	next, err := m.store.Create(rec)
	if err != nil {
		return "", false, err
	}
	log.Printf("credentials: account %s moved here by its device %s", route.LogName(next.ID, next.Name()), device)
	return next.ID, false, nil
}

func (r Record) sameHere(held Record) bool {
	return held.Home == "" && (len(held.Identity) == 0 || len(r.Identity) == 0 || sameUser(held, r))
}

func (r Record) mayReplace(held Record) bool {
	switch {
	case r.Credential.RefreshToken == "", r.Credential.RefreshToken == held.Credential.RefreshToken:
		return false
	case held.Credential.RefreshToken == "":
		return true
	case r.Origin != "" && r.Origin == held.SignInOrigin() && r.Rotations != held.Rotations:
		return r.Rotations > held.Rotations
	case r.FromFile != held.FromFile:
		return held.FromFile
	case r.FromFile:
		return r.Credential.ExpiresAt > held.Credential.ExpiresAt
	}
	return r.IssuedAt.After(held.Issued())
}

func (m *Manager) joinMove(device, move, id string, r Record, state movedSignIn) (string, bool, error) {
	for {
		cur, ok := m.store.Get(id)
		if !ok {
			return "", false, noAccount(id)
		}
		switch {
		case r.IssuedAt.IsZero():
			return "", false, fmt.Errorf("%w: this home already has that account as %q, and the device's pluxy is too old to use it as that one: update pluxy on the device, or remove its own copy there", ErrConflict, cur.ID)
		case cur.Disabled && state != movedRenews:
			return "", false, fmt.Errorf("%w: this home already has that account as %q, which is turned off here: turn it on here, then move the account again", ErrConflict, cur.ID)
		}
		if cur.Usable() && state == movedUnchecked && r.mayReplace(cur) {
			return id, false, errUnchecked
		}
		take := !cur.Usable() || state == movedRenews
		next, err := m.store.Update(id, cur.Registration, cur.Version, func(x *Record) {
			x.takeMove(MovedFrom{Device: device, Move: move, At: m.now().UTC()})
			if take {
				x.take(&protocol.Grant{Credential: &r.Credential, Identity: r.Identity, Label: r.ProviderLabel})
				x.Origin, x.Rotations = r.Origin, r.Rotations
				x.IssuedAt, x.FromFile = r.IssuedAt, r.FromFile
			}
		})
		if errors.Is(err, ErrStale) {
			continue
		}
		if err != nil {
			return "", false, err
		}
		if take {
			delete(m.renewals, id)
		}
		log.Printf("credentials: device %s moved an account here that is already here as %s; one sign-in of the two stays (the device's: %v)", device, route.LogName(id, next.Name()), take)
		return id, take, nil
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

type TakeOverPlan struct {
	steps []takeStep
	ended map[string]string
}

func (m *Manager) PlanTakeOver(recs []Record, lentGo bool) (*TakeOverPlan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	own := m.store.List()
	gone := func(r Record) bool { return lentGo && r.Home != "" }
	var planned []string
	p := &TakeOverPlan{ended: map[string]string{}}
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
			ownSignIn := s.Home == "" && s.Extension == r.Extension
			backup := m.store.Viewed(r)
			switch {
			case backup.endsMoveOf(s):
				step.kind, step.id, step.move = takePaused, s.ID, s.Moving.Move
			case backup.showsMoveOf(s):
				step.kind, step.id = takeHeld, s.ID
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
		for _, s := range own {
			backup := m.store.Viewed(r)
			switch {
			case same(s.ID):
			case backup.endsMoveOf(s):
				p.ended[s.ID] = s.Moving.Move
			case backup.showsMoveOf(s) && sameRefreshToken(s.Credential, backup.Credential):
				p.ended[s.ID] = s.Moving.Move
				step.rec.Disabled = s.Disabled
			}
		}
		planned = append(planned, r.ID)
		p.steps = append(p.steps, step)
	}
	return p, nil
}

func (p *TakeOverPlan) Restoring() []string {
	var ids []string
	for _, s := range p.steps {
		if s.kind != takeHeld && s.rec.Credential.RefreshToken != "" {
			ids = append(ids, s.rec.SignInOrigin())
		}
	}
	return ids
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
	for id, move := range p.ended {
		if err := m.FinishMove(id, move); err != nil {
			undo()
			return nil, fmt.Errorf("account %s: %w", id, err)
		}
		log.Printf("credentials: account %s: its paused move ended with the backup's copy of that account, which has another ID", id)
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

func (r Record) endsMoveOf(s Record) bool {
	return r.showsMoveOf(s) && r.State == StateActive && (!r.Disabled || r.tookMove(s.Moving.Move))
}

func (r Record) showsMoveOf(s Record) bool {
	return s.Home == "" && s.Moving != nil && s.Extension == r.Extension &&
		(r.tookMove(s.Moving.Move) || sameRefreshToken(s.Credential, r.Credential))
}

func sameRefreshToken(a, b protocol.Credential) bool {
	return a.RefreshToken != "" && a.RefreshToken == b.RefreshToken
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
