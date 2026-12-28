package cred

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/scrub"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const RecordFormat = 0

const (
	StateActive = "active"
	StateReauth = "reauth_required"
	StateHeld   = "on_hold"
)

type Record struct {
	SettingsVersion uint64 `json:"-"`
	PauseVersion    uint64 `json:"-"`

	Format        int                 `json:"format"`
	ID            string              `json:"id"`
	Extension     string              `json:"extension"`
	Home          string              `json:"home,omitempty"`
	HomeID        string              `json:"home_id,omitempty"`
	ToHome        string              `json:"to_home,omitempty"`
	ToHomeChosen  bool                `json:"to_home_chosen,omitempty"`
	PublicID      string              `json:"public_id,omitempty"`
	Registration  string              `json:"registration"`
	SignIn        string              `json:"sign_in,omitempty"`
	Origin        string              `json:"origin,omitempty"`
	Rotations     uint64              `json:"rotations,omitempty"`
	Restored      bool                `json:"restored,omitempty"`
	Version       uint64              `json:"version"`
	State         string              `json:"state"`
	Disabled      bool                `json:"disabled,omitempty"`
	OffUntil      *time.Time          `json:"off_until,omitempty"`
	Reason        string              `json:"reason,omitempty"`
	Label         string              `json:"label,omitempty"`
	Named         bool                `json:"named,omitempty"`
	ProviderLabel string              `json:"provider_label,omitempty"`
	Identity      map[string]string   `json:"identity,omitempty"`
	Account       route.Account       `json:"account"`
	Credential    protocol.Credential `json:"credential"`
	Renewing      *Renewing           `json:"renewing,omitempty"`
	Moving        *Moving             `json:"moving,omitempty"`
	MovedFrom     *MovedFrom          `json:"moved_from,omitempty"`
	EarlierMoves  []string            `json:"earlier_moves,omitempty"`
	CreatedAt     time.Time           `json:"created_at"`
	UpdatedAt     time.Time           `json:"updated_at"`
	IssuedAt      time.Time           `json:"issued_at,omitzero"`
	FromFile      bool                `json:"from_file,omitempty"`
}

type Renewing struct {
	Since time.Time `json:"since"`
}

type Moving struct {
	Home  string    `json:"home"`
	Move  string    `json:"move"`
	Since time.Time `json:"since"`
}

type MovedFrom struct {
	Device string    `json:"device"`
	Move   string    `json:"move"`
	At     time.Time `json:"at"`
}

type TakenMove struct {
	Device  string    `json:"device"`
	Move    string    `json:"move"`
	Account string    `json:"account"`
	At      time.Time `json:"at"`
}

type KeptID struct {
	Home      string            `json:"home"`
	HomeID    string            `json:"home_id"`
	ID        string            `json:"id"`
	Extension string            `json:"extension"`
	Identity  map[string]string `json:"identity,omitempty"`
}

const (
	maxTakenMoves   = 1024
	maxEarlierMoves = 256
)

func (r Record) idAtHome() string {
	if r.HomeID != "" {
		return r.HomeID
	}
	return r.ID
}

func (r Record) tookMove(move string) bool {
	return r.MovedFrom != nil && r.MovedFrom.Move == move || slices.Contains(r.EarlierMoves, move)
}

func (r *Record) takeMove(from MovedFrom) {
	if r.MovedFrom != nil {
		moves := append(slices.Clone(r.EarlierMoves), r.MovedFrom.Move)
		r.EarlierMoves = moves[max(0, len(moves)-maxEarlierMoves):]
	}
	r.MovedFrom = &from
}

func (r Record) cleanReason() string {
	if r.Reason == "" {
		return ""
	}
	cr := r.Credential
	secrets := protocol.AccountSecrets(protocol.Account{Settings: r.Account.Settings, Credential: &cr, ProxyURL: r.Account.ProxyURL, Headers: r.Account.Headers})
	return protocol.RemovePieces(scrub.Text(r.Reason), secrets...)
}

func (r Record) SignInID() string {
	sum := sha256.Sum256([]byte(r.Registration + "\x00" + r.SignIn))
	return hex.EncodeToString(sum[:16])
}

func (r Record) SignInOrigin() string {
	if r.Origin != "" {
		return r.Origin
	}
	return r.SignInID()
}

func (r *Record) renewed(c protocol.Credential) {
	if r.Credential.RefreshToken != "" && r.Credential.RefreshToken != c.RefreshToken {
		r.Rotations++
	}
	r.Credential = c
}

func (r *Record) newSignIn(sameUpstream bool) {
	r.Origin, r.Rotations, r.Restored = "", 0, false
	r.SignIn = newRegistration()
	if r.ToHomeChosen && !sameUpstream {
		r.ToHome, r.ToHomeChosen = "", false
	}
}

func (r Record) identityLabel() string {
	if r.Named || r.ProviderLabel != "" {
		return r.ProviderLabel
	}
	return r.Label
}

func (r *Record) setLabel(label string) {
	r.ProviderLabel = r.identityLabel()
	r.Label, r.Named = label, label != ""
	if label == "" {
		r.Label = r.ProviderLabel
	}
}

func (r Record) Issued() time.Time {
	if r.IssuedAt.IsZero() {
		return r.UpdatedAt
	}
	return r.IssuedAt
}

func issuedBy(issued, now time.Time) time.Time {
	if issued.IsZero() || issued.After(now) {
		return now
	}
	return issued
}

func (r Record) Usable() bool { return r.State == StateActive && !r.Disabled }

func (r Record) lastsUntil(now time.Time) (time.Time, bool) {
	c := r.Credential
	if r.State != StateReauth || keyless(c) || c.ExpiresAt <= now.Unix() {
		return time.Time{}, false
	}
	return time.Unix(c.ExpiresAt, 0), true
}

type Broken struct {
	ID   string
	Path string
	Err  error
}

func (b Broken) Why() string { return b.Path + ": " + b.Err.Error() }

type Backend interface {
	Lock() (io.Closer, error)
	Load() ([]Record, []Broken, error)
	Save(Record) error
	Delete(id string) error
	LoadMoves() ([]TakenMove, error)
	SaveMoves([]TakenMove) error
	LoadKeptIDs() ([]KeptID, error)
	SaveKeptIDs([]KeptID) error
}

var (
	ErrExists   = errors.New("an account with this ID already exists")
	ErrNotFound = errors.New("not found")
	ErrStale    = errors.New("the account changed since it was read")
)

type NotFoundError struct {
	Kind string
	ID   string
}

func (e *NotFoundError) Error() string { return fmt.Sprintf("no %s %q", e.Kind, e.ID) }

func (e *NotFoundError) Is(target error) bool { return target == ErrNotFound }

func noAccount(id string) error { return &NotFoundError{Kind: "account", ID: id} }

func noSignIn(id string) error { return &NotFoundError{Kind: "sign-in", ID: id} }

var idPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

func ValidID(id string) bool { return idPattern.MatchString(id) && !strings.HasSuffix(id, ".") }

type Store struct {
	mu      sync.Mutex
	b       Backend
	lock    io.Closer
	recs    map[string]Record
	unsaved map[string]bool
	broken  []Broken
	moves   []TakenMove
	keptIDs []KeptID
	lost    error
	now     func() time.Time
	shape   func(extension string) *protocol.CredentialShape
}

type UnsavedError struct{ Err error }

func (e *UnsavedError) Error() string { return "kept in memory, not saved: " + e.Err.Error() }
func (e *UnsavedError) Unwrap() error { return e.Err }

type OpenError struct{ Err error }

func (e *OpenError) Error() string { return e.Err.Error() }
func (e *OpenError) Unwrap() error { return e.Err }

func Open(b Backend) (*Store, error) {
	s, err := open(b)
	if err != nil {
		return nil, &OpenError{err}
	}
	return s, nil
}

func open(b Backend) (*Store, error) {
	lock, err := b.Lock()
	if err != nil {
		return nil, err
	}
	s, err := load(b)
	if err != nil {
		lock.Close()
		return nil, err
	}
	s.lock = lock
	return s, nil
}

func load(b Backend) (*Store, error) {
	recs, broken, err := b.Load()
	if err != nil {
		return nil, err
	}
	s := &Store{b: b, recs: map[string]Record{}, unsaved: map[string]bool{}, broken: broken, now: time.Now}
	for _, r := range recs {
		if r.Format != RecordFormat {
			return nil, fmt.Errorf("credential store: account %q has record format %d; this core reads %d", r.ID, r.Format, RecordFormat)
		}
		dup := false
		for id := range s.recs {
			dup = dup || strings.EqualFold(id, r.ID)
		}
		if dup || !ValidID(r.ID) {
			return nil, fmt.Errorf("credential store: account ID %q is not valid or is used twice", r.ID)
		}
		r.Reason = r.cleanReason()
		s.recs[r.ID] = r
	}
	slices.SortFunc(s.broken, func(a, b Broken) int { return strings.Compare(a.ID, b.ID) })
	if s.moves, err = b.LoadMoves(); err != nil {
		s.lost = err
		log.Printf("error: %v; until it is fixed or removed, this pluxy takes no account its devices move to it and removes none they moved here", err)
	}
	if s.keptIDs, err = b.LoadKeptIDs(); err != nil {
		log.Printf("error: %v; a moved account whose ID on your home is another account's here may not come back once your home stops lending it", err)
	}
	return s, nil
}

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lock == nil {
		return nil
	}
	err := s.lock.Close()
	s.lock = nil
	return err
}

func (s *Store) UseShapes(shape func(extension string) *protocol.CredentialShape) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.shape = shape
}

func (s *Store) view(r Record) Record {
	if s.shape != nil {
		r.Credential = s.shape(r.Extension).SignInToken(r.Credential)
	}
	return r
}

func (s *Store) Viewed(r Record) Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.view(r)
}

func (s *Store) Get(id string) (Record, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.recs[id]
	return s.view(r), ok
}

func (s *Store) List() []Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Record, 0, len(s.recs))
	for _, r := range s.recs {
		out = append(out, s.view(r))
	}
	slices.SortFunc(out, func(a, b Record) int { return strings.Compare(a.ID, b.ID) })
	return out
}

func (s *Store) Broken() []Broken {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.broken)
}

func checkID(id string) error {
	if !ValidID(id) {
		return fmt.Errorf("account ID %q is not valid: use letters, digits, '.', '_' and '-'", id)
	}
	return nil
}

func (s *Store) Create(r Record) (Record, error) {
	if err := checkID(r.ID); err != nil {
		return Record{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id := range s.recs {
		if strings.EqualFold(id, r.ID) {
			return Record{}, ErrExists
		}
	}
	r.Format, r.Version, r.Registration = RecordFormat, 1, newRegistration()
	r.SettingsVersion, r.PauseVersion = 0, 0
	r.CreatedAt = s.now().UTC()
	r.UpdatedAt, r.IssuedAt = r.CreatedAt, issuedBy(r.IssuedAt, r.CreatedAt)
	r.Account.ID, r.Account.Credential = r.ID, nil
	if err := s.b.Save(r); err != nil {
		return Record{}, err
	}
	s.recs[r.ID] = r
	s.broken = slices.DeleteFunc(s.broken, func(b Broken) bool { return strings.EqualFold(b.ID, r.ID) })
	return s.view(r), nil
}

func (s *Store) Update(id, registration string, version uint64, change func(*Record)) (Record, error) {
	return s.update(id, registration, version, change, false)
}

func (s *Store) Keep(id, registration string, version uint64, change func(*Record)) (Record, error) {
	return s.update(id, registration, version, change, true)
}

func (s *Store) update(id, registration string, version uint64, change func(*Record), keep bool) (Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.recs[id]
	if !ok {
		return Record{}, noAccount(id)
	}
	if cur.Registration != registration || cur.Version != version {
		return s.view(cur), ErrStale
	}
	next := cur
	next.IssuedAt, next.FromFile = time.Time{}, false
	change(&next)
	next.ID, next.Format, next.Registration, next.Extension, next.CreatedAt = cur.ID, RecordFormat, cur.Registration, cur.Extension, cur.CreatedAt
	next.Account.ID, next.Account.Credential = cur.ID, nil
	next.Version = cur.Version + 1
	next.PauseVersion = cur.PauseVersion
	if !cur.Pause().SamePause(next.Pause()) {
		next.PauseVersion = next.Version
	}
	next.SettingsVersion = cur.SettingsVersion
	if cur.Named != next.Named || cur.Label != next.Label || cur.ToHome != next.ToHome || cur.ToHomeChosen != next.ToHomeChosen ||
		cur.Home != next.Home || cur.HomeID != next.HomeID || !reflect.DeepEqual(cur.Moving, next.Moving) || !reflect.DeepEqual(cur.Account, next.Account) {
		next.SettingsVersion = next.Version
	}
	next.UpdatedAt = s.now().UTC()
	if sameCredential(next.Credential, cur.Credential) {
		next.IssuedAt, next.FromFile = cur.Issued(), cur.FromFile
	} else {
		next.Renewing, next.IssuedAt = nil, issuedBy(next.IssuedAt, next.UpdatedAt)
	}
	if next.MovedFrom != cur.MovedFrom && next.Home == "" {
		if err := s.keepMoveLocked(cur); err != nil {
			return s.view(cur), err
		}
	}
	if err := s.b.Save(next); err != nil {
		if !keep {
			return s.view(cur), err
		}
		s.recs[id] = next
		s.unsaved[id] = true
		return s.view(next), &UnsavedError{err}
	}
	s.recs[id] = next
	delete(s.unsaved, id)
	return s.view(next), nil
}

func (s *Store) SetRenewing(id, registration string, version uint64, renewing *Renewing) (Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.recs[id]
	if !ok {
		return Record{}, noAccount(id)
	}
	if cur.Registration != registration || cur.Version != version {
		return s.view(cur), ErrStale
	}
	next := cur
	next.Renewing = renewing
	s.recs[id] = next
	if err := s.b.Save(next); err != nil {
		s.unsaved[id] = true
		return s.view(next), &UnsavedError{err}
	}
	delete(s.unsaved, id)
	return s.view(next), nil
}

func (s *Store) Unsaved() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]string, 0, len(s.unsaved))
	for id := range s.unsaved {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func (s *Store) Flush(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.recs[id]
	if !ok || !s.unsaved[id] {
		return nil
	}
	if err := s.b.Save(r); err != nil {
		return err
	}
	delete(s.unsaved, id)
	return nil
}

func (s *Store) Delete(id string) error {
	return s.delete(id, true)
}

func (s *Store) DeleteUnrecorded(id string) error {
	return s.delete(id, false)
}

func (s *Store) delete(id string, record bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, known := s.recs[id]
	broken := slices.ContainsFunc(s.broken, func(b Broken) bool { return b.ID == id })
	if !known && !broken {
		return noAccount(id)
	}
	if record {
		if err := s.keepMoveLocked(cur); err != nil {
			return err
		}
	}
	if err := s.b.Delete(id); err != nil {
		return err
	}
	delete(s.recs, id)
	delete(s.unsaved, id)
	s.broken = slices.DeleteFunc(s.broken, func(b Broken) bool { return b.ID == id })
	return nil
}

func (s *Store) DeleteAt(id, registration string, version uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.recs[id]
	if !ok {
		return noAccount(id)
	}
	if cur.Registration != registration || cur.Version != version {
		return ErrStale
	}
	if err := s.b.Delete(id); err != nil {
		return err
	}
	delete(s.recs, id)
	delete(s.unsaved, id)
	return nil
}

func (s *Store) MovedHere(device, move string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.recs {
		if r.MovedFrom != nil && r.MovedFrom.Device == device && r.MovedFrom.Move == move {
			return r.ID, true, nil
		}
	}
	if err := s.movesLocked(); err != nil {
		return "", false, err
	}
	for _, t := range s.moves {
		if t.Device == device && t.Move == move {
			return t.Account, true, nil
		}
	}
	return "", false, nil
}

func (s *Store) movesLocked() error {
	if s.lost == nil {
		return nil
	}
	moves, err := s.b.LoadMoves()
	if err != nil {
		s.lost = err
		return err
	}
	s.moves, s.lost = moves, nil
	return nil
}

func (s *Store) keepMoveLocked(r Record) error {
	f := r.MovedFrom
	if f == nil {
		return nil
	}
	if err := s.movesLocked(); err != nil {
		return fmt.Errorf("account %q was moved here by device %s, and the record of the moves this pluxy took cannot be read (%w), so removing the account would let that device move it here again", r.ID, f.Device, err)
	}
	if slices.ContainsFunc(s.moves, func(t TakenMove) bool { return t.Device == f.Device && t.Move == f.Move }) {
		return nil
	}
	next := append(slices.Clone(s.moves), TakenMove{Device: f.Device, Move: f.Move, Account: r.ID, At: f.At})
	next = next[max(0, len(next)-maxTakenMoves):]
	if err := s.b.SaveMoves(next); err != nil {
		return err
	}
	s.moves = next
	return nil
}

func (s *Store) KeepID(r Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := KeptID{Home: r.Home, HomeID: r.HomeID, ID: r.ID, Extension: r.Extension, Identity: r.Identity}
	next := slices.DeleteFunc(slices.Clone(s.keptIDs), func(k KeptID) bool { return k.Home == r.Home && k.HomeID == r.HomeID })
	return s.saveKeptIDsLocked(append(next, kept))
}

func (s *Store) KeptID(home string, lent Record) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range s.keptIDs {
		if k.Home == home && k.HomeID == lent.ID && k.Extension == lent.Extension && maps.EqualFunc(k.Identity, lent.Identity, strings.EqualFold) {
			return k.ID, true
		}
	}
	return "", false
}

func (s *Store) KeepIDsOnlyOf(home string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := slices.DeleteFunc(slices.Clone(s.keptIDs), func(k KeptID) bool { return k.Home != home })
	if len(next) == len(s.keptIDs) {
		return nil
	}
	return s.saveKeptIDsLocked(next)
}

func (s *Store) saveKeptIDsLocked(next []KeptID) error {
	if err := s.b.SaveKeptIDs(next); err != nil {
		return err
	}
	s.keptIDs = next
	return nil
}

func newRegistration() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
