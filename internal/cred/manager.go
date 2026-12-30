package cred

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/internal/nostart"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type Providers interface {
	Provider(id string) Provider
	Running() []string
}

type Provider interface {
	Info() protocol.Info
	Login(ctx context.Context, account protocol.Account, login protocol.Login) LoginCall
	Refresh(ctx context.Context, account protocol.Account, reason string) (*protocol.Credential, *llm.Error)
}

type LoginCall interface {
	Next() protocol.Reply
	Send(input map[string]string) error
	Close()
}

var (
	refreshLead        = 5 * time.Minute
	unansweredLead     = 2 * time.Minute
	leaseExpiryLead    = 2 * time.Minute
	failedBackoff      = 5 * time.Minute
	unreachedBackoff   = time.Second
	unreachedMax       = time.Minute
	ineffectiveBackoff = 30 * time.Second
	expiryRecheck      = time.Minute
	renewedRecently    = time.Minute
	refreshTimeout     = time.Minute
	saveRetry          = time.Second
	saveRetryMax       = time.Minute
	LoginTimeout       = 15 * time.Minute
	loginKeep          = 10 * time.Minute
)

var (
	ErrInvalid  = errors.New("invalid request")
	ErrConflict = errors.New("conflict")
	ErrInConfig = fmt.Errorf("%w", ErrConflict)
	ErrIdentity = errors.New("the login signed in to a different account")
)

type RenewalGuard interface {
	BeginRenewal(signIn string) (func(), string)
	RenewalPause(signIn string) string
}

type Manager struct {
	guard    RenewalGuard
	store    *Store
	provs    Providers
	reserved func(id string) bool
	publicID func(id string) string
	taken    func(id string) bool
	now      func() time.Time
	random   io.Reader

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu                 sync.Mutex
	flights            map[string]*flight
	renewals           map[string]*renewal
	saving             map[string]bool
	logins             map[string]*login
	loginSeq           uint64
	onChange           func()
	onCredentialChange func(id string)
	onReauth           func(id string)
	onRemove           func(id string)
	sharing            bool
	accepting          sync.Mutex
	leaseMu            sync.Mutex
	leaseHome          string
	leaseLink          string
	shareWake          chan struct{}
	linkChanged        func(context.Context) bool
	askHome            func(id string) bool
	nudgeHome          func()
	homeMayAnswer      func() bool
	refused            map[string]refusal
	leaseCh            chan struct{}
	lapsing            map[string]chan struct{}
	spent              map[string]spentToken
	handed             map[string]handover
	held               map[string]heldSignIn
	stopping           bool
	adding             sync.Mutex
}

type spentToken struct {
	reg  string
	cred protocol.Credential
}

type flight struct {
	version uint64
	noting  bool
	noStart bool
	reason  string
	done    chan struct{}
	rec     Record
	err     *llm.Error
}

type renewal struct {
	reg      string
	cred     protocol.Credential
	settings json.RawMessage
	at       time.Time
	until    time.Time
	err      *llm.Error
	backoff  time.Duration
}

type Options struct {
	Renewals RenewalGuard
	Reserved func(id string) bool
	PublicID func(id string) string
	Taken    func(id string) bool
	OnReauth func(id string)
	OnRemove func(id string)

	LinkChanged func(context.Context) bool
}

func NewManager(store *Store, provs Providers, opts Options) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{guard: opts.Renewals, store: store, provs: provs, reserved: opts.Reserved, publicID: opts.PublicID, taken: opts.Taken,
		linkChanged: opts.LinkChanged, onReauth: opts.OnReauth, onRemove: opts.OnRemove, now: time.Now, random: rand.Reader, ctx: ctx, cancel: cancel,
		flights: map[string]*flight{}, renewals: map[string]*renewal{}, saving: map[string]bool{}, logins: map[string]*login{},
		refused: map[string]refusal{}, leaseCh: make(chan struct{}), lapsing: map[string]chan struct{}{}, spent: map[string]spentToken{}, handed: map[string]handover{}, held: map[string]heldSignIn{}}
	if m.reserved == nil {
		m.reserved = func(string) bool { return false }
	}
	for _, r := range store.List() {
		if _, lasts := m.LastsUntil(r); lasts {
			m.watchExpiry(r.ID)
		}
	}
	return m
}

func (m *Manager) LastsUntil(r Record) (time.Time, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastsUntilLocked(r)
}

func (m *Manager) lastsUntilLocked(r Record) (time.Time, bool) {
	if s, ok := m.spent[r.ID]; ok && s.reg == r.Registration && sameCredential(s.cred, r.Credential) {
		return time.Time{}, false
	}
	return r.lastsUntil(m.now())
}

func (m *Manager) Serves(r Record) bool {
	_, lasts := m.LastsUntil(r)
	return r.Usable() || lasts && !r.Disabled
}

func (m *Manager) watchExpiry(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.wakeExpiryLocked(id) {
		return
	}
	wake := make(chan struct{}, 1)
	m.lapsing[id] = wake
	m.wg.Add(1)
	go m.waitForExpiry(id, wake)
}

func (m *Manager) wakeExpiryLocked(id string) bool {
	wake, ok := m.lapsing[id]
	if ok {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	return ok
}

func (m *Manager) waitForExpiry(id string, wake <-chan struct{}) {
	defer m.wg.Done()
	for {
		m.mu.Lock()
		r, ok := m.store.Get(id)
		until, lasts := m.lastsUntilLocked(r)
		if !ok || !lasts {
			delete(m.lapsing, id)
			m.mu.Unlock()
			if ok {
				m.changed()
			}
			return
		}
		m.mu.Unlock()
		t := time.NewTimer(min(until.Sub(m.now()), expiryRecheck))
		select {
		case <-m.ctx.Done():
			t.Stop()
			m.mu.Lock()
			delete(m.lapsing, id)
			m.mu.Unlock()
			return
		case <-wake:
			t.Stop()
		case <-t.C:
		}
	}
}

func (m *Manager) OnChange(f func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onChange = f
}

func (m *Manager) changed() {
	m.mu.Lock()
	f := m.onChange
	m.wakeSharedLocked()
	m.mu.Unlock()
	if f != nil {
		f()
	}
}

func (m *Manager) OnCredentialChange(f func(id string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onCredentialChange = f
}

func (m *Manager) credentialChanged(id string) {
	m.mu.Lock()
	f := m.onCredentialChange
	m.wakeSharedLocked()
	m.mu.Unlock()
	if f != nil {
		f(id)
	}
}

func (m *Manager) FinishRenewals(wait time.Duration) {
	m.mu.Lock()
	m.stopping = true
	running := make([]*flight, 0, len(m.flights))
	for _, f := range m.flights {
		running = append(running, f)
	}
	m.mu.Unlock()
	if len(running) == 0 {
		return
	}
	what := fmt.Sprintf("%d credential renewals", len(running))
	if len(running) == 1 {
		what = "a credential renewal"
	}
	log.Printf("credentials: waiting up to %s for %s to finish before stopping, so a renewed sign-in is saved", llm.WholeSeconds(wait), what)
	t := time.NewTimer(wait)
	defer t.Stop()
	for _, f := range running {
		select {
		case <-f.done:
		case <-t.C:
			log.Printf("error: credentials: a credential renewal was still running after %s, so core stops it; the account keeps its note that a renewal is out and keeps using its current sign-in after the restart", llm.WholeSeconds(wait))
			return
		}
	}
}

func (m *Manager) Close() {
	m.mu.Lock()
	m.stopping = true
	m.mu.Unlock()
	m.cancel()
	m.wg.Wait()
	for _, id := range m.store.Unsaved() {
		if err := m.store.Flush(id); err != nil {
			log.Printf("error: credentials: account %s: saving its credential record failed again as core stops, so the next start reads the older record on disk: %v", m.logName(id), err)
		}
	}
	if err := m.store.Close(); err != nil {
		log.Printf("error: closing credential store: %v", err)
	}
}

func (m *Manager) Accounts() []route.Account {
	var out []route.Account
	for _, r := range m.store.List() {
		if m.Serves(r) {
			a := r.Account
			a.ID, a.Credential, a.Managed, a.Kind, a.Extension = r.ID, nil, true, r.Credential.Kind, r.Extension
			out = append(out, a)
		}
	}
	return out
}

func (m *Manager) Records() []Record { return m.store.List() }

func (m *Manager) logName(id string) string {
	if r, ok := m.store.Get(id); ok {
		return route.LogName(id, r.Name())
	}
	return route.LogName(id, "")
}

func (m *Manager) Record(id string) (Record, bool) { return m.store.Get(id) }

func (m *Manager) Broken() []Broken { return m.store.Broken() }

func (m *Manager) StoredCredential(extension, id string) (*protocol.Credential, *llm.Error) {
	rec, ok := m.store.Get(id)
	if !ok || rec.Extension != extension || !m.Serves(rec) {
		return nil, credentialError(llm.CodeUnavailable, fmt.Sprintf("the account of extension %s is unavailable", extension))
	}
	if rec.LeaseRanOut(m.now()) {
		return nil, leaseRanOutError()
	}
	return &rec.Credential, nil
}

func (r Record) LeaseRanOut(now time.Time) bool {
	return r.Home != "" && r.Credential.ExpiresAt != 0 && r.Credential.ExpiresAt <= now.Add(leaseExpiryLead).Unix()
}

func leaseRanOutError() *llm.Error {
	return route.WaitingForHomeError("the account's sign-in is on your home and its token ran out; waiting for your home to send a new one")
}

func (m *Manager) LastRenewalError(r Record) *llm.Error {
	m.mu.Lock()
	rn := m.renewalFor(r)
	f := m.flights[r.ID]
	m.mu.Unlock()
	return m.renewalError(r, rn, f != nil && f.noting)
}

func (m *Manager) renewalError(r Record, rn *renewal, noteIsInFlight bool) *llm.Error {
	var last *llm.Error
	if rn != nil && rn.err != nil && route.TimeLeft(rn.until, m.now()) > 0 {
		last = rn.err
	}
	if r.Renewing == nil || noteIsInFlight {
		return last
	}
	msg := fmt.Sprintf("a renewal sent at %s got no clear answer, so the provider may have spent the sign-in; "+
		"pluxy keeps using the current sign-in and renews it again shortly before it expires", r.Renewing.Since.UTC().Format(time.RFC3339))
	if last == nil {
		return credentialError(llm.CodeUnavailable, msg)
	}
	out := *last
	out.Message = msg + ": " + last.Message
	return &out
}

func unansweredWaits(rec Record, now time.Time) bool {
	c := rec.Credential
	return rec.Renewing != nil && !keyless(c) &&
		(c.ExpiresAt == 0 || now.Before(time.Unix(c.ExpiresAt, 0).Add(-unansweredLead)))
}

func (m *Manager) renewalFor(r Record) *renewal {
	rn := m.renewals[r.ID]
	if rn == nil || rn.reg != r.Registration || !sameCredential(rn.cred, r.Credential) || !bytes.Equal(rn.settings, r.Account.Settings) {
		return nil
	}
	return rn
}

func (m *Manager) Refreshable(r Record) bool {
	if r.Home != "" || r.Moving != nil || r.Credential.Kind == protocol.CredentialAPIKey || tokenOnly(r.Credential) {
		return false
	}
	p := m.provs.Provider(r.Extension)
	return p != nil && slices.Contains(p.Info().Operations, protocol.OpRefresh)
}

func credentialError(code, msg string) *llm.Error {
	return &llm.Error{Code: code, Scope: llm.ScopeCredential, Retryable: true, Message: msg}
}

func (m *Manager) Credential(ctx context.Context, extension, id string) (*protocol.Credential, uint64, *llm.Error) {
	rec, ok := m.store.Get(id)
	if !ok || rec.Extension != extension {
		return nil, 0, credentialError(llm.CodeUnavailable, fmt.Sprintf("the account of extension %s is not in the credential store", extension))
	}
	if !rec.Usable() {
		if !m.Serves(rec) {
			return nil, 0, credentialError(llm.CodeAuth, "the account is "+describeState(rec))
		}
		c := rec.Credential
		return &c, rec.Version, nil
	}
	now := m.now()
	if rec.Home != "" {
		if rec.LeaseRanOut(now) {
			m.nudge()
			return nil, 0, leaseRanOutError()
		}
		c := rec.Credential
		return &c, rec.Version, nil
	}
	due := m.due(rec)
	if due && rec.Credential.ExpiresAt > now.Unix() && !keyless(rec.Credential) {
		if !nostart.In(ctx) {
			m.renewLater(rec)
		}
	} else if due {
		reason := m.timedReason(rec.Credential)
		r, e := m.renew(ctx, rec, false, reason)
		if e == nil && r.Version != rec.Version && r.Usable() && sameRenewalInputs(rec, r) && m.due(r) {
			r, e = m.renew(ctx, r, false, reason)
		}
		now = m.now()
		switch {
		case e == nil && (r.Registration != rec.Registration || r.Extension != extension):
			return nil, 0, credentialError(llm.CodeUnavailable, "the account was removed")
		case e == nil:
			rec = r
			if !rec.Usable() {
				return nil, 0, credentialError(llm.CodeAuth, "the account is "+describeState(rec))
			}
		case e.Code == llm.CodeCancelled && ctx.Err() != nil:
			return nil, 0, &llm.Error{Code: llm.CodeCancelled, Message: "the request was cancelled"}
		default:
			out := credentialError(llm.CodeUnavailable, "the credential has expired and renewing it failed: "+e.Message)
			if rejectedGrant(e) {
				out.Code = llm.CodeAuth
			} else if heldGrant(e) {
				out.Code, out.Retryable = llm.CodeAccountClosed, false
			} else if left := route.TimeLeft(m.retryAt(rec), now); left > 0 {
				out.RetryAfterMS = left.Milliseconds()
			}
			return nil, 0, out
		}
	}
	expired := rec.Credential.ExpiresAt != 0 && rec.Credential.ExpiresAt <= now.Unix()
	if (expired || keyless(rec.Credential)) && (due || m.Refreshable(rec)) {
		return nil, 0, m.waitingError(rec, now)
	}
	c := rec.Credential
	return &c, rec.Version, nil
}

func sameRenewalInputs(a, b Record) bool {
	return a.Registration == b.Registration && a.Extension == b.Extension && a.SignIn == b.SignIn &&
		sameCredential(a.Credential, b.Credential) && bytes.Equal(a.Account.Settings, b.Account.Settings) &&
		a.Account.ProxyURL == b.Account.ProxyURL && maps.Equal(a.Account.Headers, b.Account.Headers)
}

func (m *Manager) waitingError(rec Record, now time.Time) *llm.Error {
	msg := "the account has no usable credential yet"
	if last := m.LastRenewalError(rec); last != nil {
		msg = "the credential has expired and renewal is waiting after a failure: " + last.Message
	}
	out := credentialError(llm.CodeUnavailable, msg)
	if left := route.TimeLeft(m.retryAt(rec), now); left > 0 {
		out.RetryAfterMS = left.Milliseconds()
	}
	return out
}

func (m *Manager) Rejected(ctx context.Context, id string, version uint64) bool {
	rec, ok := m.store.Get(id)
	if ok && rec.Home != "" {
		return m.askForLease(ctx, rec, version)
	}
	if !ok || rec.State == StateReauth || !m.Refreshable(rec) {
		return false
	}
	if rec.Version != version {
		return rec.Usable()
	}
	m.mu.Lock()
	rn := m.renewalFor(rec)
	recent := rn != nil && rn.err == nil && route.TimeLeft(rn.at.Add(renewedRecently), m.now()) > 0
	m.mu.Unlock()
	if recent {
		return false
	}
	r, e := m.renew(ctx, rec, false, protocol.RefreshRejected)
	if rejectedGrant(e) && r.Registration == rec.Registration && r.State == StateReauth {
		m.mu.Lock()
		m.spent[id] = spentToken{reg: r.Registration, cred: r.Credential}
		m.wakeExpiryLocked(id)
		m.mu.Unlock()
		log.Printf("error: credentials: account %s: the provider refused its access token and then its renewal, so it waits for a new login", route.LogName(r.ID, r.Name()))
		m.changed()
		return false
	}
	return e == nil && r.Version != version && r.Usable()
}

func (m *Manager) Refresh(ctx context.Context, id string) (Record, error) {
	rec, ok := m.store.Get(id)
	if !ok {
		return Record{}, noAccount(id)
	}
	if !m.Refreshable(rec) {
		return rec, fmt.Errorf("%w: account %q's credential cannot be refreshed", ErrConflict, id)
	}
	if rec.Disabled {
		return rec, fmt.Errorf("%w: account %q is disabled", ErrConflict, id)
	}
	r, e := m.renew(ctx, rec, true, protocol.RefreshManual)
	if e != nil {
		return r, e
	}
	return r, nil
}

func renewAt(c protocol.Credential) int64 {
	switch {
	case c.RefreshAt != 0:
		return c.RefreshAt
	case c.ExpiresAt != 0:
		return c.ExpiresAt - int64(refreshLead/time.Second)
	}
	return 0
}

func tokenOnly(c protocol.Credential) bool {
	return c.Kind == protocol.CredentialOAuth && c.AccessToken != "" && c.RefreshToken == "" &&
		(len(c.Data) == 0 || string(c.Data) == "null")
}

func keyless(c protocol.Credential) bool {
	return c.Kind == protocol.CredentialOAuth && c.AccessToken == ""
}

func (m *Manager) due(rec Record) bool {
	if !m.Refreshable(rec) {
		return false
	}
	now := m.now()
	if !keyless(rec.Credential) {
		if at := m.renewAtFor(rec); at == 0 || now.Unix() < at {
			return false
		}
	}
	if unansweredWaits(rec, now) {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	rn := m.renewalFor(rec)
	return rn == nil || route.TimeLeft(rn.until, now) <= 0
}

func (m *Manager) retryAt(r Record) time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rn := m.renewalFor(r); rn != nil {
		return rn.until
	}
	return time.Time{}
}

func (m *Manager) renew(ctx context.Context, seen Record, force bool, reason string) (Record, *llm.Error) {
	for {
		m.mu.Lock()
		cur, ok := m.store.Get(seen.ID)
		if !ok || cur.Registration != seen.Registration {
			m.mu.Unlock()
			return Record{}, credentialError(llm.CodeUnavailable, "the account was removed")
		}
		if cur.Version != seen.Version {
			m.mu.Unlock()
			return cur, nil
		}
		f := m.flights[seen.ID]
		if f != nil && f.version != cur.Version {
			m.mu.Unlock()
			select {
			case <-f.done:
				continue
			case <-ctx.Done():
				return Record{}, &llm.Error{Code: llm.CodeCancelled, Message: "cancelled while waiting for a credential renewal"}
			}
		}
		if f == nil {
			if m.stopping {
				m.mu.Unlock()
				return cur, credentialError(llm.CodeUnavailable, "core is stopping, so it starts no credential renewal")
			}
			if rn := m.renewalFor(cur); !force && rn != nil && route.TimeLeft(rn.until, m.now()) > 0 {
				m.mu.Unlock()
				return cur, rn.err
			}
			if !force && cur.Renewing != nil && m.now().Before(cur.Renewing.Since.Add(failedBackoff)) {
				e := m.renewalError(cur, m.renewalFor(cur), false)
				m.mu.Unlock()
				return cur, e
			}
			f = m.startFlight(cur, nostart.In(ctx), reason)
		}
		m.mu.Unlock()
		select {
		case <-f.done:
			if nostart.Refused(f.err) && !nostart.In(ctx) {
				continue
			}
			return f.rec, f.err
		case <-ctx.Done():
			return Record{}, &llm.Error{Code: llm.CodeCancelled, Message: "cancelled while waiting for a credential renewal"}
		}
	}
}

func (m *Manager) renewLater(seen Record) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.store.Get(seen.ID)
	if m.stopping || !ok || cur.Registration != seen.Registration || cur.Version != seen.Version || m.flights[seen.ID] != nil {
		return
	}
	if rn := m.renewalFor(cur); rn != nil && route.TimeLeft(rn.until, m.now()) > 0 {
		return
	}
	m.startFlight(cur, false, m.timedReason(cur.Credential))
}

func (m *Manager) timedReason(c protocol.Credential) string {
	if c.ExpiresAt != 0 && c.ExpiresAt-int64(refreshLead/time.Second) <= m.now().Unix() {
		return protocol.RefreshExpiry
	}
	return protocol.RefreshScheduled
}

func (m *Manager) startFlight(cur Record, noStart bool, reason string) *flight {
	f := &flight{version: cur.Version, noting: cur.Renewing == nil, noStart: noStart, reason: reason, done: make(chan struct{})}
	m.flights[cur.ID] = f
	m.wg.Add(1)
	go m.runRenewal(cur, f)
	return f
}

func (m *Manager) refresh(p Provider, acct protocol.Account, f *flight) (*protocol.Credential, *llm.Error) {
	ctx, cancel := context.WithTimeout(m.ctx, refreshTimeout)
	defer cancel()
	if f.noStart {
		ctx = nostart.With(ctx)
	}
	cred, perr := p.Refresh(ctx, acct, f.reason)
	if perr != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) && m.ctx.Err() == nil {
		return nil, &llm.Error{Code: llm.CodeExtensionTimeout, Scope: llm.ScopeEndpoint,
			Message: fmt.Sprintf("the extension did not finish the refresh within %s", llm.WholeSeconds(refreshTimeout))}
	}
	return cred, perr
}

func (m *Manager) runRenewal(seen Record, f *flight) {
	defer m.wg.Done()
	var rec Record
	var e *llm.Error
	cur, ok := m.store.Get(seen.ID)
	switch {
	case !ok || cur.Registration != seen.Registration:
		e = credentialError(llm.CodeUnavailable, "the account was removed")
	case cur.Version != seen.Version:
		rec = cur
	default:
		p := m.provs.Provider(cur.Extension)
		if p == nil {
			rec, e = cur, credentialError(llm.CodeExtensionUnavailable, fmt.Sprintf("extension %s does not run", cur.Extension))
			break
		}
		if m.guard != nil && cur.Credential.RefreshToken != "" {
			finish, why := m.guard.BeginRenewal(cur.SignInOrigin())
			if why != "" {
				rec, e = cur, credentialError(llm.CodeUnavailable, why)
				break
			}
			defer finish()
		}
		earlier := cur.Renewing
		claimed, err := m.claim(cur)
		var unsaved *UnsavedError
		switch {
		case errors.Is(err, ErrNotFound):
			e = credentialError(llm.CodeUnavailable, "the account was removed")
		case errors.Is(err, ErrStale):
			rec = claimed
		case errors.As(err, &unsaved):
			log.Printf("error: credentials: account %s: noting the renewal on disk failed; core keeps the note in memory and tries again to save it: %v",
				route.LogName(cur.ID, cur.Name()), unsaved.Err)
			m.saveLater(cur.ID)
			err = nil
		}
		if err != nil {
			break
		}
		if unsaved != nil && f.reason != protocol.RefreshRejected && m.timedReason(cur.Credential) == protocol.RefreshScheduled {
			rec, e = m.apply(claimed, earlier, nil, &llm.Error{Code: llm.CodeUnavailable, Scope: llm.ScopeCredential, Retryable: true,
				Message: fmt.Sprintf("not renewed yet, because the new sign-in could not be saved (%v) and the current one still works", unsaved.Err)})
			break
		}
		cur = claimed
		acct := protocol.Account{ID: cur.ID, Settings: cur.Account.Settings, Credential: &cur.Credential, ProxyURL: cur.Account.ProxyURL, Headers: cur.Account.Headers}
		cred, perr := m.refresh(p, acct, f)
		rec, e = m.apply(cur, earlier, cred, perr)
	}
	m.mu.Lock()
	f.rec, f.err = rec, e
	delete(m.flights, seen.ID)
	m.mu.Unlock()
	close(f.done)
}

func (m *Manager) claim(cur Record) (Record, error) {
	since := m.now()
	if cur.Renewing != nil {
		since = cur.Renewing.Since
	}
	return m.store.SetRenewing(cur.ID, cur.Registration, cur.Version, &Renewing{Since: since.UTC()})
}

func (m *Manager) unclaim(cur Record, earlier *Renewing) Record {
	for base := cur; base.Renewing != earlier; {
		next, err := m.store.SetRenewing(base.ID, base.Registration, base.Version, earlier)
		var unsaved *UnsavedError
		switch {
		case err == nil:
			return next
		case errors.As(err, &unsaved):
			m.saveLater(cur.ID)
			return next
		case errors.Is(err, ErrStale) && next.Registration == cur.Registration && sameCredential(next.Credential, cur.Credential):
			base = next
		default:
			return next
		}
	}
	return cur
}

func (m *Manager) unclaimStale(latest, cur Record, earlier *Renewing) Record {
	if latest.Registration != cur.Registration || !sameCredential(latest.Credential, cur.Credential) {
		return latest
	}
	return m.unclaim(latest, earlier)
}

func neverSent(e *llm.Error) bool {
	return e.Retryable || e.Code == llm.CodeExtensionUnavailable
}

func neverReachedProvider(e *llm.Error) bool {
	return e.Code == llm.CodeExtensionUnavailable || e.Code == llm.CodeUnavailable && e.Retryable && e.Status == 0
}

func (m *Manager) unreachedWait(r Record) time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rn := m.renewalFor(r); rn != nil && rn.backoff > 0 {
		return min(2*rn.backoff, unreachedMax)
	}
	return unreachedBackoff
}

func rejectedGrant(e *llm.Error) bool {
	return e != nil && e.Code == llm.CodeAuth && e.Scope == llm.ScopeCredential && !e.Retryable
}

func heldGrant(e *llm.Error) bool {
	return e != nil && e.Code == llm.CodeAccountClosed && e.Scope == llm.ScopeCredential && !e.Retryable
}

func (m *Manager) apply(cur Record, earlier *Renewing, cred *protocol.Credential, perr *llm.Error) (Record, *llm.Error) {
	now := m.now()
	switch {
	case perr == nil:
		next, err := m.updateRenewed(m.store.Keep, cur, false, func(r *Record) {
			r.renewed(*cred)
			r.State, r.Reason, r.Renewing = StateActive, "", nil
		})
		var unsaved *UnsavedError
		switch {
		case errors.Is(err, ErrNotFound):
			log.Printf("credentials: account %s: refused a renewed credential: the account was removed while it was being renewed", route.LogName(cur.ID, cur.Name()))
			return Record{}, credentialError(llm.CodeUnavailable, "the account was removed")
		case errors.Is(err, ErrStale):
			log.Printf("credentials: account %s: refused a renewed credential: the account's credential was replaced while it was being renewed", route.LogName(cur.ID, cur.Name()))
			return next, nil
		case errors.As(err, &unsaved):
			log.Printf("error: credentials: account %s: saving the renewed credential failed; core uses it and tries again to save it: %v", route.LogName(cur.ID, cur.Name()), unsaved.Err)
			m.saveLater(cur.ID)
		}
		rn := &renewal{at: now}
		if at := m.renewAtFor(next); at != 0 && now.Unix() >= at || keyless(*cred) {
			rn.until = now.Add(ineffectiveBackoff)
		}
		m.setRenewal(next, rn)
		m.credentialChanged(next.ID)
		return next, nil
	case heldGrant(perr):
		next, err := m.updateRenewed(m.store.Keep, cur, true, func(r *Record) {
			r.State, r.Reason, r.Renewing = StateHeld, perr.Message, nil
		})
		var unsaved *UnsavedError
		switch {
		case errors.Is(err, ErrNotFound):
			return Record{}, credentialError(llm.CodeUnavailable, "the account was removed")
		case errors.Is(err, ErrStale):
			return m.unclaimStale(next, cur, earlier), nil
		case errors.As(err, &unsaved):
			log.Printf("error: credentials: account %s: saving that the provider put it on hold failed; core keeps that in memory and tries again to save it: %v", route.LogName(cur.ID, cur.Name()), unsaved.Err)
			m.saveLater(cur.ID)
		}
		log.Printf("error: credentials: account %s: the provider put it on hold, so core stops renewing it: %s", route.LogName(cur.ID, cur.Name()), perr.Message)
		m.setRenewal(next, &renewal{at: now, err: perr})
		m.changed()
		return next, perr
	case rejectedGrant(perr):
		reason := perr.Message
		if earlier != nil {
			reason += fmt.Sprintf(" (a renewal sent at %s got no clear answer; the provider may have spent the sign-in then)", earlier.Since.UTC().Format(time.RFC3339))
		}
		next, err := m.updateRenewed(m.store.Keep, cur, true, func(r *Record) {
			r.State, r.Reason, r.Renewing = StateReauth, reason, nil
		})
		var unsaved *UnsavedError
		switch {
		case errors.Is(err, ErrNotFound):
			return Record{}, credentialError(llm.CodeUnavailable, "the account was removed")
		case errors.Is(err, ErrStale):
			return m.unclaimStale(next, cur, earlier), nil
		case errors.As(err, &unsaved):
			log.Printf("error: credentials: account %s: saving that it needs a new login failed; core keeps that in memory and tries again to save it: %v", route.LogName(cur.ID, cur.Name()), unsaved.Err)
			m.saveLater(cur.ID)
		}
		if until, lasts := m.LastsUntil(next); lasts {
			log.Printf("error: credentials: account %s needs a new login; it serves with its current sign-in until that expires at %s: %s",
				route.LogName(cur.ID, cur.Name()), until.UTC().Format(time.RFC3339), perr.Message)
			m.watchExpiry(next.ID)
		} else {
			log.Printf("error: credentials: account %s needs a new login: %s", route.LogName(cur.ID, cur.Name()), perr.Message)
		}
		m.setRenewal(next, &renewal{at: now, err: perr})
		m.changed()
		return next, perr
	case perr.Code == llm.CodeCancelled:
		return cur, perr
	case nostart.Refused(perr):
		return m.unclaim(cur, earlier), perr
	default:
		if latest, ok := m.store.Get(cur.ID); !ok {
			return Record{}, credentialError(llm.CodeUnavailable, "the account was removed")
		} else if latest.Registration != cur.Registration || !sameCredential(latest.Credential, cur.Credential) ||
			!bytes.Equal(latest.Account.Settings, cur.Account.Settings) {
			if neverSent(perr) {
				latest = m.unclaimStale(latest, cur, earlier)
			}
			return latest, nil
		}
		if neverSent(perr) {
			cur = m.unclaim(cur, earlier)
		}
		rn := &renewal{at: now, err: perr}
		wait := failedBackoff
		switch {
		case perr.RetryAfterMS > 0:
			wait = time.Duration(perr.RetryAfterMS) * time.Millisecond
		case neverReachedProvider(perr):
			rn.backoff = m.unreachedWait(cur)
			wait = rn.backoff
		}
		if unansweredWaits(cur, now) {
			at := time.Unix(cur.Credential.ExpiresAt, 0).Add(-unansweredLead)
			log.Printf("credentials: account %s: renewing the credential got no clear answer, so the provider may have spent the sign-in; pluxy keeps using the current one and renews again at %s: %s",
				route.LogName(cur.ID, cur.Name()), at.UTC().Format(time.RFC3339), perr.Message)
		} else {
			log.Printf("credentials: account %s: renewing the credential failed (next try in %s): %s", route.LogName(cur.ID, cur.Name()), llm.WholeSeconds(wait), perr.Message)
		}
		rn.until = now.Add(wait)
		m.setRenewal(cur, rn)
		return cur, perr
	}
}

type update func(id, registration string, version uint64, change func(*Record)) (Record, error)

func (m *Manager) updateRenewed(save update, cur Record, sameSettings bool, change func(*Record)) (Record, error) {
	base := cur
	for {
		next, err := save(base.ID, base.Registration, base.Version, change)
		if !errors.Is(err, ErrStale) {
			return next, err
		}
		if next.Registration != cur.Registration || !sameCredential(next.Credential, cur.Credential) ||
			sameSettings && !bytes.Equal(next.Account.Settings, cur.Account.Settings) {
			return next, ErrStale
		}
		base = next
	}
}

func (m *Manager) saveLater(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.saving[id] {
		return
	}
	m.saving[id] = true
	m.wg.Add(1)
	go m.retrySave(id)
}

func (m *Manager) retrySave(id string) {
	defer m.wg.Done()
	wait := saveRetry
	for {
		t := time.NewTimer(wait)
		select {
		case <-m.ctx.Done():
			t.Stop()
			m.mu.Lock()
			delete(m.saving, id)
			m.mu.Unlock()
			return
		case <-t.C:
		}
		err := m.store.Flush(id)
		m.mu.Lock()
		if err == nil && !slices.Contains(m.store.Unsaved(), id) {
			delete(m.saving, id)
			m.mu.Unlock()
			log.Printf("credentials: account %s: its credential file is saved", m.logName(id))
			return
		}
		m.mu.Unlock()
		wait = min(2*wait, saveRetryMax)
		if err != nil {
			log.Printf("error: credentials: account %s: saving its credential file failed again (next try in %s): %v", m.logName(id), llm.WholeSeconds(wait), err)
		}
	}
}

func sameCredential(a, b protocol.Credential) bool {
	return reflect.DeepEqual(a, b)
}

func (m *Manager) setRenewal(r Record, rn *renewal) {
	rn.reg, rn.cred, rn.settings = r.Registration, r.Credential, r.Account.Settings
	m.mu.Lock()
	defer m.mu.Unlock()
	m.renewals[r.ID] = rn
}

func describeState(r Record) string {
	switch {
	case r.Disabled:
		return "disabled"
	case r.State == StateReauth:
		return "waiting for a new login"
	case r.State == StateHeld:
		return "on hold with its provider"
	}
	return r.State
}

func (m *Manager) Settle(ctx context.Context, id string) error {
	for {
		m.mu.Lock()
		f := m.flights[id]
		m.mu.Unlock()
		if f == nil {
			return nil
		}
		select {
		case <-f.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func leasedError(id string) error {
	return fmt.Errorf("%w: account %q is your home's; change it on your home", ErrConflict, id)
}

func (m *Manager) Adopt(id string, c protocol.Credential) (Record, error) {
	for {
		cur, ok := m.store.Get(id)
		if !ok {
			return Record{}, noAccount(id)
		}
		if cur.Home != "" {
			return cur, leasedError(id)
		}
		if !cur.Disabled {
			return cur, fmt.Errorf("%w: account %q is in use; turn it off before replacing its credential", ErrConflict, id)
		}
		m.mu.Lock()
		busy := m.flights[id] != nil
		m.mu.Unlock()
		if busy {
			return cur, fmt.Errorf("%w: account %q's credential is being renewed", ErrConflict, id)
		}
		next, err := m.store.Update(id, cur.Registration, cur.Version, func(r *Record) {
			r.newSignIn(false)
			r.Credential, r.Moving, r.FromFile = c, nil, true
			r.State, r.Reason = StateActive, ""
		})
		if errors.Is(err, ErrStale) {
			continue
		}
		if err != nil {
			return next, err
		}
		m.mu.Lock()
		delete(m.renewals, id)
		m.mu.Unlock()
		if cur.Moving != nil {
			log.Printf("credentials: account %s: the credential put on it cancelled its move to home %s; this pluxy keeps it and refreshes it", route.LogName(id, cur.Name()), cur.Moving.Home)
		}
		m.changed()
		m.credentialChanged(id)
		return next, nil
	}
}

func (m *Manager) SetDisabled(id string, disabled bool) (Record, error) {
	return m.SetAccount(id, nil, &disabled, nil)
}

type Switch struct {
	Off     bool
	Until   *time.Time
	Version uint64
}

func (s Switch) SamePause(other Switch) bool {
	return s.Off == other.Off && (s.Until == other.Until || s.Until != nil && other.Until != nil && s.Until.Equal(*other.Until))
}

func (r Record) Pause() Switch {
	return Switch{Off: r.Disabled, Until: r.OffUntil, Version: r.PauseVersion}
}

func (m *Manager) TurnOnDue(id string, now time.Time) (before, after Record, err error) {
	due := func(r Record) error {
		if !r.Disabled || r.OffUntil == nil || r.OffUntil.After(now) {
			return fmt.Errorf("%w: account %q is not due to turn on", ErrConflict, id)
		}
		return nil
	}
	return m.UpdateAccount(id, due, nil, &Switch{}, nil)
}

func (m *Manager) SetAccount(id string, change func(*route.Account) error, disabled *bool, label *string) (Record, error) {
	var with func(*route.Account, Record) error
	if change != nil {
		with = func(a *route.Account, _ Record) error { return change(a) }
	}
	return m.SetAccountWith(id, with, disabled, label)
}

func (m *Manager) SetAccountWith(id string, change func(*route.Account, Record) error, disabled *bool, label *string) (Record, error) {
	var turn *Switch
	if disabled != nil {
		turn = &Switch{Off: *disabled}
	}
	_, next, err := m.UpdateAccount(id, nil, change, turn, label)
	return next, err
}

func (m *Manager) UpdateAccount(id string, check func(Record) error, change func(*route.Account, Record) error, turn *Switch, label *string) (replaced, next Record, err error) {
	for {
		cur, ok := m.store.Get(id)
		if !ok {
			return Record{}, Record{}, noAccount(id)
		}
		if cur.Home != "" && (change != nil || label != nil || turn == nil) {
			return Record{}, cur, leasedError(id)
		}
		if check != nil {
			if err := check(cur); err != nil {
				return Record{}, Record{}, err
			}
		}
		a := cur.Account
		newKey := ""
		if change != nil {
			if err := change(&a, cur); err != nil {
				return Record{}, Record{}, err
			}
			if a.Credential != nil {
				if cur.Credential.Kind != protocol.CredentialAPIKey {
					return Record{}, Record{}, fmt.Errorf("%w: account %q does not sign in with an API key", ErrInvalid, id)
				}
				if cur.Moving != nil && a.Credential.APIKey != cur.Credential.APIKey {
					return Record{}, cur, m.keyMovingError(cur)
				}
				newKey = a.Credential.APIKey
			}
			a.ID, a.Credential = cur.Account.ID, nil
			if err := a.Check(); err != nil {
				return Record{}, Record{}, fmt.Errorf("%w: %v", ErrInvalid, err)
			}
		}
		next, err := m.store.Update(id, cur.Registration, cur.Version, func(r *Record) {
			r.Account = a
			if newKey != "" && newKey != r.Credential.APIKey {
				r.newSignIn(false)
				r.Credential.APIKey = newKey
			}
			if turn != nil {
				r.Disabled, r.OffUntil = turn.Off, nil
				if turn.Off {
					r.OffUntil = turn.Until
				}
			}
			if label != nil {
				r.setLabel(*label)
			}
		})
		if errors.Is(err, ErrStale) {
			continue
		}
		if err == nil {
			m.changed()
			if newKey != "" {
				m.mu.Lock()
				delete(m.renewals, id)
				m.mu.Unlock()
				m.credentialChanged(id)
			}
			return cur, next, nil
		}
		return Record{}, next, err
	}
}

func (m *Manager) Create(r Record) (Record, error) {
	if err := m.admit(r); err != nil {
		return Record{}, err
	}
	m.mu.Lock()
	if err := m.clashLocked(r.ID, nil); err != nil {
		m.mu.Unlock()
		return Record{}, err
	}
	rec, err := m.store.Create(r)
	m.mu.Unlock()
	if err != nil {
		return Record{}, err
	}
	log.Printf("credentials: account %s added", route.LogName(rec.ID, rec.Name()))
	m.changed()
	return rec, nil
}

func (m *Manager) PutLeased(home string, r Record) (Record, error) {
	m.leaseMu.Lock()
	defer m.leaseMu.Unlock()
	return m.borrow(home, r, m.movedCopies(home)[r.ID])
}

func (m *Manager) SetLeased(home string, leases []Record, keep []string) []error {
	m.leaseMu.Lock()
	defer m.leaseMu.Unlock()
	var errs []error
	if err := m.store.retryLeaseChoices(); err != nil {
		errs = append(errs, err)
	}
	offered, kept, lent := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, id := range keep {
		offered[id], kept[id] = true, true
	}
	for _, r := range leases {
		offered[r.ID] = true
	}
	errs = append(errs, m.dropLeased(home, offered)...)
	copies := m.movedCopies(home)
	var moved, others []Record
	for _, r := range leases {
		if len(copies[r.ID]) > 0 {
			moved = append(moved, r)
		} else {
			others = append(others, r)
		}
	}
	for _, r := range append(moved, others...) {
		next, err := m.borrow(home, r, copies[r.ID])
		if err != nil {
			errs = append(errs, fmt.Errorf("account %s: %w", route.LogName(r.ID, r.Name()), err))
			continue
		}
		kept[next.idAtHome()], lent[next.idAtHome()] = true, true
	}
	m.homeLent(lent)
	return append(errs, m.dropLeased(home, kept)...)
}

func (m *Manager) dropLeased(home string, kept map[string]bool) []error {
	var errs []error
	for _, r := range m.store.List() {
		if r.Home == "" || r.Home != home || kept[r.idAtHome()] || m.AwaitsLease(r.ID) {
			continue
		}
		if err := m.dropLease(r); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

func (m *Manager) dropLease(r Record) error {
	removed, err := m.store.dropLease(r)
	if removed {
		m.forget(r.ID)
		log.Printf("credentials: account %s removed: its home %s no longer lends it", route.LogName(r.ID, r.Name()), r.Home)
	}
	return err
}

func (m *Manager) movedCopies(home string) map[string][]Record {
	copies := map[string][]Record{}
	for _, r := range m.store.List() {
		if r.Home == home && r.HomeID != "" {
			copies[r.HomeID] = append(copies[r.HomeID], r)
		}
	}
	return copies
}

func (m *Manager) borrow(home string, r Record, copies []Record) (Record, error) {
	matching := copies[:0]
	for _, c := range copies {
		if sameLeaseOwner(c, r) {
			matching = append(matching, c)
		} else if err := m.dropLease(c); err != nil {
			return Record{}, err
		}
	}
	copies = matching
	id, key, pause, err := m.store.leaseChoices(home, r)
	if err != nil && len(copies) == 0 {
		return Record{}, err
	}
	if len(copies) > 0 {
		id, r.Disabled, r.OffUntil, r.MovedFrom, r.EarlierMoves = copies[0].ID, copies[0].Disabled, copies[0].OffUntil, copies[0].MovedFrom, copies[0].EarlierMoves
	} else if pause.Off && (pause.Until == nil || pause.Until.After(m.now())) {
		r.Disabled, r.OffUntil = true, pause.Until
	}
	next, err := m.putLeased(home, r)
	if id != "" && errors.Is(err, ErrConflict) {
		r.HomeID, r.ID = r.ID, id
		next, err = m.putLeased(home, r)
	}
	if err != nil {
		return next, err
	}
	if pause.Off {
		if err := m.store.clearPause(key); err != nil {
			log.Printf("error: clearing a restored account pause: %v", err)
		}
	}
	for _, c := range copies {
		if c.ID == next.ID {
			continue
		}
		if err := m.remove(c.ID); err != nil && !errors.Is(err, ErrNotFound) {
			log.Printf("error: credentials: account %s: its home %s lends it as %s now, but the copy the move left could not be removed: %v", route.LogName(c.ID, c.Name()), home, next.ID, err)
		}
	}
	return next, nil
}

func sameLease(cur, r Record, a route.Account) bool {
	cc, rc := cur.Credential, r.Credential
	cc.Data, rc.Data = compactJSON(cc.Data), compactJSON(rc.Data)
	ca := cur.Account
	ca.Settings, a.Settings = compactJSON(ca.Settings), compactJSON(a.Settings)
	return cur.State == StateActive && cur.Renewing == nil && sameCredential(cc, rc) &&
		reflect.DeepEqual(ca, a) && maps.Equal(cur.Identity, r.Identity) &&
		cur.Label == r.Label && cur.Named == r.Named && cur.ProviderLabel == r.ProviderLabel && cur.PublicID == r.PublicID && cur.HomeID == r.HomeID
}

func compactJSON(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	var b bytes.Buffer
	if json.Compact(&b, raw) != nil {
		return raw
	}
	return b.Bytes()
}

func (m *Manager) putLeased(home string, r Record) (Record, error) {
	if home == "" || home != m.leaseHome {
		return Record{}, fmt.Errorf("%w: this pluxy is not linked to home %q", ErrConflict, home)
	}
	if err := checkLease(r); err != nil {
		return Record{}, err
	}
	if !ValidID(r.ID) {
		return Record{}, fmt.Errorf("%w: account ID %q is not valid: use letters, digits, '.', '_' and '-' (at most 128)", ErrInvalid, r.ID)
	}
	if m.reserved(r.ID) {
		return Record{}, fmt.Errorf("%w: account %q is set in core's config", ErrConflict, r.ID)
	}
	a := r.Account
	a.ID, a.Credential = r.ID, nil
	if err := a.Check(); err != nil {
		return Record{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	for {
		cur, found := m.findFold(r.ID)
		switch {
		case found && cur.Home == "":
			return Record{}, fmt.Errorf("%w: account %q is this pluxy's own, so its home's account of that ID is not used here", ErrConflict, cur.ID)
		case found && (cur.HomeID != "" || r.HomeID != "") && cur.idAtHome() != r.idAtHome():
			return Record{}, fmt.Errorf("%w: account %q here is the one its home has as %q, so its home's account %q is not used here", ErrConflict, cur.ID, cur.idAtHome(), r.idAtHome())
		case found && (cur.ID != r.ID || cur.Extension != r.Extension):
			if err := m.dropLease(cur); err != nil && !errors.Is(err, ErrNotFound) {
				return Record{}, err
			}
			continue
		case found && cur.Home == home && sameLease(cur, m.store.Viewed(r), a):
			return cur, nil
		case found:
			next, err := m.store.Update(cur.ID, cur.Registration, cur.Version, func(u *Record) {
				if r.Disabled && !sameLeaseOwner(*u, r) {
					u.Disabled, u.OffUntil = true, r.OffUntil
				}
				u.Home, u.LeaseLink, u.HomeID = home, m.leaseLink, r.HomeID
				u.Credential, u.Account, u.Identity = r.Credential, a, maps.Clone(r.Identity)
				u.Label, u.Named, u.ProviderLabel, u.PublicID = r.Label, r.Named, r.ProviderLabel, r.PublicID
				u.State, u.Reason, u.Renewing = StateActive, "", nil
			})
			if errors.Is(err, ErrStale) {
				continue
			}
			if err != nil {
				return next, err
			}
			m.mu.Lock()
			delete(m.renewals, next.ID)
			m.mu.Unlock()
			log.Printf("credentials: account %s: its home %s sent a new lease", route.LogName(next.ID, next.Name()), home)
			m.changed()
			m.credentialChanged(next.ID)
			m.mu.Lock()
			m.leaseArrivedLocked()
			m.mu.Unlock()
			return next, nil
		}
		m.mu.Lock()
		if m.idTaken(r.ID) {
			m.mu.Unlock()
			return Record{}, idTakenError(r.ID)
		}
		rec := r
		rec.Home, rec.LeaseLink, rec.Account, rec.Identity = home, m.leaseLink, a, maps.Clone(r.Identity)
		rec.State, rec.Reason, rec.Renewing = StateActive, "", nil
		next, err := m.store.Create(rec)
		if err == nil {
			delete(m.renewals, next.ID)
			m.leaseArrivedLocked()
		}
		m.mu.Unlock()
		if errors.Is(err, ErrExists) {
			continue
		}
		if err != nil {
			return Record{}, err
		}
		log.Printf("credentials: account %s added, lent by its home %s", route.LogName(next.ID, next.Name()), home)
		m.changed()
		return next, nil
	}
}

func (m *Manager) findFold(id string) (Record, bool) {
	if r, ok := m.store.Get(id); ok {
		return r, true
	}
	for _, r := range m.store.List() {
		if strings.EqualFold(r.ID, id) {
			return r, true
		}
	}
	return Record{}, false
}

func checkLease(r Record) error {
	c := r.Credential
	if r.Extension == "" {
		return fmt.Errorf("%w: a lease names no extension", ErrInvalid)
	}
	if problem := protocol.LeaseProblem(nil, &c); problem != "" {
		return fmt.Errorf("%w: the lease %s", ErrInvalid, problem)
	}
	return nil
}

func (m *Manager) SetLeaseHome(home string) error {
	return m.SetLeaseLink(home, "")
}

func (m *Manager) SetLeaseLink(home, leaseLink string) error {
	m.leaseMu.Lock()
	defer m.leaseMu.Unlock()
	m.leaseHome, m.leaseLink = home, leaseLink
	var errs []error
	if err := m.store.keepIDsOnlyOf(home, leaseLink); err != nil {
		errs = append(errs, err)
	}
	if home != "" {
		if _, err := m.AbortMoves(home, "this pluxy is linked to another home now"); err != nil {
			errs = append(errs, err)
		}
	}
	for _, r := range m.store.List() {
		if r.ToHome != "" && r.ToHome != home {
			if _, err := m.setToHome(r.ID, "", false, func(Record) error { return nil }); err != nil && !errors.Is(err, ErrNotFound) {
				errs = append(errs, err)
			}
		}
		if r.Home == "" || r.Home == home && r.LeaseLink == leaseLink {
			continue
		}
		removed, err := m.store.retireLease(r)
		if removed {
			m.forget(r.ID)
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

type Plan struct {
	m   *Manager
	ids []string
}

func (m *Manager) Plan() *Plan { return &Plan{m: m} }

func (p *Plan) Create(r Record) (Record, error) {
	if err := p.m.admit(r); err != nil {
		return Record{}, err
	}
	p.m.mu.Lock()
	err := p.m.clashLocked(r.ID, p.ids)
	p.m.mu.Unlock()
	if err == nil {
		err = checkID(r.ID)
	}
	if err != nil {
		return Record{}, err
	}
	p.ids = append(p.ids, r.ID)
	return r, nil
}

func (m *Manager) admit(r Record) error {
	if m.reserved(r.ID) {
		return fmt.Errorf("%w: account %q is set in core's config", ErrInConfig, r.ID)
	}
	a := r.Account
	a.ID, a.Credential = r.ID, nil
	if err := a.Check(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return nil
}

func (m *Manager) clashLocked(id string, planned []string) error {
	for _, l := range m.logins {
		if l.state == LoginPending && strings.EqualFold(l.account, id) {
			return &LoginRunningError{Account: l.account, Login: l.id}
		}
	}
	same := func(k string) bool { return strings.EqualFold(k, id) }
	if slices.ContainsFunc(m.store.List(), func(s Record) bool { return same(s.ID) }) || slices.ContainsFunc(planned, same) {
		return ErrExists
	}
	if m.idTaken(id, planned...) {
		return idTakenError(id)
	}
	return nil
}

func (m *Manager) Remove(id string) error {
	if rec, ok := m.store.Get(id); ok && rec.Home != "" {
		return leasedError(id)
	}
	if err := m.store.Delete(id); err != nil {
		return err
	}
	m.forget(id)
	return nil
}

func (m *Manager) remove(id string) error {
	if err := m.store.DeleteUnrecorded(id); err != nil {
		return err
	}
	m.forget(id)
	return nil
}

func (m *Manager) forget(id string) {
	m.mu.Lock()
	delete(m.renewals, id)
	delete(m.refused, id)
	delete(m.spent, id)
	delete(m.handed, id)
	m.wakeExpiryLocked(id)
	for _, l := range m.logins {
		if l.account == id && l.state == LoginPending {
			l.cancel()
		}
	}
	m.mu.Unlock()
	if m.onRemove != nil {
		m.onRemove(id)
	}
	m.changed()
}
