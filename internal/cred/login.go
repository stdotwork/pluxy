package cred

import (
	"cmp"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	LoginPending   = "pending"
	LoginDone      = "done"
	LoginFailed    = "failed"
	LoginCancelled = "cancelled"

	CodeDifferentAccount = "different_account"
	CodeSameAccount      = "same_account"
)

type sameAccountError struct {
	id, name  string
	lent, off bool
}

func (e *sameAccountError) Error() string {
	if e.lent {
		msg := fmt.Sprintf("this sign-in is for account %q, which your home already lends to this pluxy, so no account was added", e.name)
		if e.off {
			msg += fmt.Sprintf("; it is turned off here: turn it on to use it (pluxy account set %s disabled=false)", e.id)
		}
		return msg
	}
	return fmt.Sprintf("this sign-in is for account %q, which pluxy already has, so no account was added; update that account's sign-in with it instead", e.name)
}

type LoginRunningError struct {
	Account string
	Login   string
}

func (e *LoginRunningError) Error() string {
	return fmt.Sprintf("%s: a login for account %q is already running (%s)", ErrConflict, e.Account, e.Login)
}

func (e *LoginRunningError) Is(target error) bool {
	return target == ErrConflict
}

type LoginRequest struct {
	Account       route.Account
	Extension     string
	Label         string
	Registration  string
	Method        string
	Input         map[string]string
	Reauth        bool
	LoginProxyURL string
	OnlyHere      bool
	HoldHere      bool
}

type LoginView struct {
	ID        string           `json:"id"`
	Account   string           `json:"account"`
	Name      string           `json:"name,omitempty"`
	Extension string           `json:"extension"`
	Method    string           `json:"method"`
	State     string           `json:"state"`
	Prompt    *protocol.Prompt `json:"prompt,omitempty"`
	Error     *llm.Error       `json:"error,omitempty"`
	SameAs    string           `json:"same_as,omitempty"`

	MoveCancelled bool `json:"move_cancelled,omitempty"`

	ToHome bool `json:"to_home,omitempty"`

	FromThisComputer bool `json:"from_this_computer"`
}

type login struct {
	id, account, method string
	name, extension     string
	reauth              bool
	onlyHere, toHome    bool
	holdHere            bool
	fromFile            bool
	registration        string
	label               string
	fields              route.Account
	call                LoginCall
	cancel              context.CancelFunc
	first               chan struct{}
	firstOnce           bool

	state  string
	prompt *protocol.Prompt
	err    *llm.Error
	ended  time.Time
	sameAs string
	held   *protocol.Grant

	moveCancelled bool
}

func (l *login) view() LoginView {
	return LoginView{ID: l.id, Account: l.account, Name: l.name, Extension: l.extension, Method: l.method, State: l.state, Prompt: l.prompt, Error: l.err, SameAs: l.sameAs, MoveCancelled: l.moveCancelled, ToHome: l.toHome}
}

func (l *login) notifyFirst() {
	if !l.firstOnce {
		l.firstOnce = true
		close(l.first)
	}
}

func (m *Manager) StartLogin(ctx context.Context, req LoginRequest) (LoginView, error) {
	id := req.Account.ID
	fresh := id == "" && !req.Reauth
	if !fresh && !ValidID(id) {
		return LoginView{}, fmt.Errorf("%w: account ID %q is not valid: use letters, digits, '.', '_' and '-' (at most 128)", ErrInvalid, id)
	}
	if !fresh && m.reserved(id) {
		return LoginView{}, fmt.Errorf("%w: account %q is set in core's config", ErrInConfig, id)
	}
	if req.Reauth {
		if rec, ok := m.store.Get(id); ok && rec.Home != "" {
			return LoginView{}, leasedError(id)
		}
	}
	ext := req.Extension
	rec, stored := m.store.Get(id)
	if stored && req.Reauth && ext == "" {
		ext = rec.Extension
	}
	if ext == "" {
		running := m.provs.Running()
		switch len(running) {
		case 0:
			if req.Reauth && !stored {
				return LoginView{}, noAccount(id)
			}
			return LoginView{}, fmt.Errorf("%w: no extension runs to log in with", ErrConflict)
		case 1:
			ext = running[0]
		default:
			if req.Reauth && !stored {
				return LoginView{}, noAccount(id)
			}
			return LoginView{}, fmt.Errorf("%w: name the extension to log in with (extension): %s run", ErrInvalid, strings.Join(running, ", "))
		}
	}
	prov := m.provs.Provider(ext)
	if prov == nil {
		return LoginView{}, fmt.Errorf("%w: extension %s does not run", ErrConflict, ext)
	}
	info := prov.Info()
	if !slices.Contains(info.Operations, protocol.OpLogin) {
		return LoginView{}, fmt.Errorf("%w: extension %s does not log in", ErrConflict, info.ID)
	}
	mi := slices.IndexFunc(info.LoginMethods, func(lm protocol.LoginMethod) bool { return lm.Method == req.Method })
	if mi < 0 {
		return LoginView{}, fmt.Errorf("%w: extension %s has no login method %q", ErrInvalid, info.ID, req.Method)
	}
	if err := checkLoginInputs(info.ID, info.LoginMethods[mi], req.Input); err != nil {
		return LoginView{}, err
	}
	l := &login{account: id, extension: ext, method: req.Method, reauth: req.Reauth, onlyHere: req.OnlyHere, holdHere: req.HoldHere, fromFile: takesFile(info.LoginMethods[mi], req.Input),
		fields: req.Account, label: req.Label, first: make(chan struct{}), state: LoginPending}
	m.mu.Lock()
	m.dropOldLogins()
	if fresh {
		id = m.newAccountID()
		l.account, l.fields.ID = id, id
	}
	for _, o := range m.logins {
		if o.account == id && o.state == LoginPending {
			m.mu.Unlock()
			return LoginView{}, &LoginRunningError{Account: id, Login: o.id}
		}
	}
	rec, exists := m.store.Get(id)
	switch {
	case exists && !req.Reauth:
		m.mu.Unlock()
		return LoginView{}, ErrExists
	case !exists && req.Reauth:
		m.mu.Unlock()
		return LoginView{}, noAccount(id)
	case exists && rec.Home != "":
		m.mu.Unlock()
		return LoginView{}, leasedError(id)
	case exists && rec.Extension != ext:
		m.mu.Unlock()
		return LoginView{}, fmt.Errorf("%w: account %q belongs to extension %s", ErrConflict, id, rec.Extension)
	case exists && req.Registration != "" && rec.Registration != req.Registration:
		m.mu.Unlock()
		return LoginView{}, fmt.Errorf("%w: account %q was removed and added again", ErrConflict, id)
	case exists:
		l.registration, l.fields = rec.Registration, rec.Account
	case !fresh && m.idTaken(id):
		m.mu.Unlock()
		return LoginView{}, idTakenError(id)
	}
	m.loginSeq++
	l.id = "login-" + strconv.FormatUint(m.loginSeq, 10)
	lctx, cancel := context.WithTimeout(m.ctx, LoginTimeout)
	l.cancel = cancel
	m.logins[l.id] = l
	m.wg.Add(1)
	m.mu.Unlock()

	proxy := cmp.Or(strings.TrimSpace(req.LoginProxyURL), l.fields.ProxyURL)
	call := prov.Login(lctx, protocol.Account{ID: id, Settings: l.fields.Settings, ProxyURL: proxy, Headers: l.fields.Headers}, protocol.Login{Method: req.Method, Input: req.Input})
	m.mu.Lock()
	l.call = call
	m.mu.Unlock()
	go m.runLogin(l)
	select {
	case <-l.first:
	case <-ctx.Done():
	}
	return m.loginView(l), nil
}

func takesFile(method protocol.LoginMethod, input map[string]string) bool {
	return method.File != nil && input[method.File.Input] != ""
}

func checkLoginInputs(extension string, method protocol.LoginMethod, input map[string]string) error {
	var unknown []string
	for name := range input {
		if !slices.ContainsFunc(method.Inputs, func(in protocol.LoginInput) bool { return in.Name == name }) {
			unknown = append(unknown, strconv.Quote(name))
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	slices.Sort(unknown)
	takes := "it takes no inputs"
	if len(method.Inputs) > 0 {
		names := make([]string, len(method.Inputs))
		for i, in := range method.Inputs {
			names[i] = in.Name
		}
		takes = "its inputs are " + strings.Join(names, ", ")
	}
	noun := "input"
	if len(unknown) > 1 {
		noun = "inputs"
	}
	return fmt.Errorf("%w: extension %s's login method %q has no %s %s; %s", ErrInvalid, extension, method.Method, noun, strings.Join(unknown, ", "), takes)
}

func (m *Manager) loginView(l *login) LoginView {
	m.mu.Lock()
	defer m.mu.Unlock()
	return l.view()
}

func (m *Manager) runLogin(l *login) {
	defer m.wg.Done()
	defer l.cancel()
	defer l.call.Close()
	var end *protocol.LoginEnd
	for {
		r := l.call.Next()
		switch r.Type {
		case protocol.TypeLoginPrompt:
			m.mu.Lock()
			l.prompt = r.Prompt
			l.notifyFirst()
			m.mu.Unlock()
			continue
		case protocol.TypeLoginDone:
			err := m.finishLogin(l, r.Grant)
			m.mu.Lock()
			if err != nil {
				l.state, l.err = LoginFailed, &llm.Error{Code: llm.CodeInternal, Message: err.Error()}
				var same *sameAccountError
				switch {
				case errors.As(err, &same):
					l.err.Code = CodeSameAccount
					if !same.lent {
						l.sameAs, l.held = same.id, r.Grant
					}
				case errors.Is(err, ErrIdentity):
					l.err.Code = CodeDifferentAccount
				case errors.Is(err, ErrExists), errors.Is(err, ErrNotFound), errors.Is(err, ErrStale), errors.Is(err, ErrConflict):
					l.err.Code = llm.CodeInvalidRequest
				}
			} else {
				l.state = LoginDone
				if rec, ok := m.store.Get(l.account); ok {
					l.name = rec.Name()
				}
			}
			end = &protocol.LoginEnd{State: string(l.state)}
			if l.err != nil {
				end.Code, end.Message = l.err.Code, l.err.Message
			}
		default:
			m.mu.Lock()
			l.state, l.err = LoginFailed, r.Error
			if r.Error != nil && r.Error.Code == llm.CodeCancelled {
				l.state = LoginCancelled
			}
		}
		l.prompt = nil
		l.ended = m.now()
		l.notifyFirst()
		m.mu.Unlock()
		if end != nil {
			if e, ok := l.call.(interface{ End(protocol.LoginEnd) }); ok {
				e.End(*end)
			}
		}
		return
	}
}

func (m *Manager) finishLogin(l *login, g *protocol.Grant) error {
	if l.reauth {
		cancelled, err := m.signInAgain(l, l.account, l.registration, g)
		m.mu.Lock()
		l.moveCancelled = cancelled
		m.mu.Unlock()
		return err
	}
	fields := l.fields
	if len(g.Settings) > 0 {
		var defaults, explicit map[string]json.RawMessage
		_ = json.Unmarshal(g.Settings, &defaults)
		_ = json.Unmarshal(fields.Settings, &explicit)
		maps.Copy(defaults, explicit)
		fields.Settings, _ = json.Marshal(defaults)
	}
	m.adding.Lock()
	defer m.adding.Unlock()
	if same, ok := m.sameAccount(l.extension, g, fields, m.servesHere); ok {
		log.Printf("credentials: a new sign-in is for account %s, which is already stored; no account was added", route.LogName(same.ID, same.Name()))
		return &sameAccountError{id: same.ID, name: same.Name(), lent: same.Home != "", off: same.Disabled}
	}
	if m.reserved(l.account) {
		return fmt.Errorf("%w: account %q is now set in core's config", ErrInConfig, l.account)
	}
	if m.configTaken(l.account) {
		return fmt.Errorf("%w: account ID %q or its public ID is now an account's ID or public ID in core's config; choose another account ID", ErrConflict, l.account)
	}
	label := l.label
	if label == "" {
		label = g.Label
	}
	rec, err := m.createLogin(Record{ID: l.account, Extension: l.extension, State: StateActive, Label: label, Named: l.label != "", ProviderLabel: g.Label,
		Identity: g.Identity, Account: fields, Credential: *g.Credential, FromFile: l.fromFile}, l)
	if err != nil {
		return err
	}
	m.mu.Lock()
	l.toHome = rec.ToHome != ""
	m.mu.Unlock()
	log.Printf("credentials: account %s added", route.LogName(rec.ID, rec.Name()))
	m.changed()
	return nil
}

func (m *Manager) createLogin(r Record, l *login) (Record, error) {
	m.leaseMu.Lock()
	defer m.leaseMu.Unlock()
	if !l.onlyHere && !l.holdHere {
		r.ToHome = m.leaseHome
	}
	next, err := m.store.Create(r)
	if err == nil && l.holdHere && !l.onlyHere {
		m.hold(next)
	}
	return next, err
}

func (r *Record) take(g *protocol.Grant) {
	r.newSignIn(len(r.Identity) > 0 || r.identityLabel() != "" && strings.EqualFold(r.identityLabel(), g.Label))
	r.Credential, r.Moving = *g.Credential, nil
	r.State, r.Reason = StateActive, ""
	if g.Label != "" {
		if !r.Named {
			r.Label = g.Label
		}
		r.ProviderLabel = g.Label
	}
	if len(g.Identity) > 0 {
		r.Identity = g.Identity
	}
}

func (m *Manager) signInAgain(l *login, id, registration string, g *protocol.Grant) (bool, error) {
	for {
		cur, ok := m.store.Get(id)
		if !ok || cur.Registration != registration {
			return false, fmt.Errorf("account %q was removed during the login", id)
		}
		if err := sameIdentity(cur, g); err != nil {
			log.Printf("credentials: new login to account %s refused: %v", route.LogName(cur.ID, cur.Name()), err)
			return false, err
		}
		if l.onlyHere {
			m.dropHold(id)
		}
		next, err := m.store.Update(id, cur.Registration, cur.Version, func(r *Record) {
			r.take(g)
			r.FromFile = l.fromFile
			if l.onlyHere {
				r.ToHome, r.ToHomeChosen = "", false
			}
			r.Account.Settings = withMissingSettings(r.Account.Settings, g.Settings)
		})
		if errors.Is(err, ErrStale) {
			continue
		}
		if err != nil {
			return false, err
		}
		m.mu.Lock()
		delete(m.renewals, id)
		m.mu.Unlock()
		log.Printf("credentials: account %s signed in again", route.LogName(id, cur.Name()))
		stays := cur.Moving != nil && next.ToHome == ""
		if stays {
			log.Printf("credentials: account %s: the new sign-in cancelled its move to home %s; this pluxy keeps it and refreshes it", route.LogName(id, cur.Name()), cur.Moving.Home)
		}
		if m.onReauth != nil {
			m.onReauth(id)
		}
		m.changed()
		m.credentialChanged(id)
		return stays, nil
	}
}

func (m *Manager) LentToo(r Record) (Record, bool) {
	return m.sameAccount(r.Extension, &protocol.Grant{Credential: &r.Credential, Identity: r.Identity}, r.Account, func(x Record) bool { return x.Home != "" })
}

func (m *Manager) servesHere(r Record) bool {
	waiting, _ := m.WaitingForHome(r, m.now())
	return !waiting
}

func (m *Manager) sameAccount(extension string, g *protocol.Grant, fields route.Account, counts func(Record) bool) (Record, bool) {
	if g == nil || g.Credential == nil {
		return Record{}, false
	}
	for _, r := range m.store.List() {
		if r.Extension != extension || !counts(r) {
			continue
		}
		if len(r.Identity) > 0 && len(g.Identity) > 0 {
			if sameIdentity(r, g) == nil {
				return r, true
			}
			continue
		}
		if sameSecret(r.Credential, *g.Credential) && sameAddress(r.Account, fields) {
			return r, true
		}
	}
	return Record{}, false
}

func sameAddress(a, b route.Account) bool {
	return a.ProxyURL == b.ProxyURL && settingText(a.Settings, "base_url") == settingText(b.Settings, "base_url")
}

func settingText(settings json.RawMessage, name string) string {
	var all map[string]json.RawMessage
	_ = json.Unmarshal(settings, &all)
	var v string
	_ = json.Unmarshal(all[name], &v)
	return strings.TrimRight(v, "/")
}

func sameSecret(a, b protocol.Credential) bool {
	switch {
	case a.Kind != b.Kind:
		return false
	case a.Kind == protocol.CredentialAPIKey:
		return a.APIKey != "" && a.APIKey == b.APIKey
	case a.Kind == protocol.CredentialOAuth:
		return a.AccessToken != "" && a.AccessToken == b.AccessToken || a.RefreshToken != "" && a.RefreshToken == b.RefreshToken
	}
	return false
}

func (m *Manager) UpdateFromLogin(id string) (LoginView, error) {
	m.mu.Lock()
	l, ok := m.logins[id]
	if !ok {
		m.mu.Unlock()
		return LoginView{}, noSignIn(id)
	}
	g, target := l.held, l.sameAs
	if g == nil || target == "" {
		m.mu.Unlock()
		return LoginView{}, fmt.Errorf("%w: sign-in %s holds no sign-in of an account pluxy already has", ErrConflict, id)
	}
	l.held = nil
	m.mu.Unlock()
	rec, ok := m.store.Get(target)
	var err error
	cancelled := false
	switch {
	case !ok:
		err = noAccount(target)
	case rec.Home != "":
		err = leasedError(target)
	default:
		cancelled, err = m.signInAgain(l, target, rec.Registration, g)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		l.held = g
		return LoginView{}, err
	}
	l.state, l.err, l.account, l.sameAs, l.reauth, l.moveCancelled = LoginDone, nil, target, "", true, cancelled
	if cur, ok := m.store.Get(target); ok {
		l.name = cur.Name()
	}
	return l.view(), nil
}

func withMissingSettings(own, grant json.RawMessage) json.RawMessage {
	var have, add map[string]json.RawMessage
	if json.Unmarshal(grant, &add) != nil || len(add) == 0 {
		return own
	}
	if len(own) > 0 && json.Unmarshal(own, &have) != nil {
		return own
	}
	if have == nil {
		have = map[string]json.RawMessage{}
	}
	added := false
	for k, v := range add {
		if _, ok := have[k]; !ok {
			have[k], added = v, true
		}
	}
	if !added {
		return own
	}
	merged, _ := json.Marshal(have)
	return merged
}

func sameIdentity(cur Record, g *protocol.Grant) error {
	if len(cur.Identity) > 0 {
		for _, k := range slices.Sorted(maps.Keys(cur.Identity)) {
			if v, ok := g.Identity[k]; !ok || !strings.EqualFold(v, cur.Identity[k]) {
				return fmt.Errorf("%w (its %s differs from account %q's); to use the other account, add it as a new one", ErrIdentity, k, cur.ID)
			}
		}
		return nil
	}
	if want := cur.identityLabel(); want != "" && g.Label != "" && !strings.EqualFold(want, g.Label) {
		return fmt.Errorf("%w (its label differs from account %q's); to use the other account, add it as a new one", ErrIdentity, cur.ID)
	}
	return nil
}

func (m *Manager) newAccountID() string {
	b := make([]byte, 4)
	for {
		if _, err := io.ReadFull(m.random, b); err != nil {
			panic("cred: reading random bytes: " + err.Error())
		}
		if id := "acc_" + hex.EncodeToString(b); !m.idTaken(id) {
			return id
		}
	}
}

func (m *Manager) publicIDOf(id string) string {
	if m.publicID == nil {
		return id
	}
	return m.publicID(id)
}

func (m *Manager) ConfigTaken(id string) bool { return m.configTaken(id) }

func (m *Manager) configTaken(id string) bool {
	return m.taken != nil && (m.taken(id) || m.taken(m.publicIDOf(id)))
}

func (m *Manager) idTaken(id string, planned ...string) bool {
	return m.idTakenBesides(id, nil, planned...)
}

func (m *Manager) idTakenBesides(id string, gone func(Record) bool, planned ...string) bool {
	if m.configTaken(id) {
		return true
	}
	pub := m.publicIDOf(id)
	clash := func(k string) bool {
		pk := m.publicIDOf(k)
		return strings.EqualFold(k, id) || strings.EqualFold(k, pub) || pk == id || pk == pub
	}
	if slices.ContainsFunc(m.store.List(), func(r Record) bool { return (gone == nil || !gone(r)) && clash(r.ID) }) ||
		slices.ContainsFunc(m.store.Broken(), func(b Broken) bool { return clash(b.ID) }) ||
		slices.ContainsFunc(planned, clash) {
		return true
	}
	for _, l := range m.logins {
		if l.state == LoginPending && clash(l.account) {
			return true
		}
	}
	return false
}

func idTakenError(id string) error {
	return fmt.Errorf("%w: account ID %q or its public ID is another account's ID or public ID; choose another account ID", ErrConflict, id)
}

func (m *Manager) Login(id string) (LoginView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.logins[id]
	if !ok {
		return LoginView{}, false
	}
	return l.view(), true
}

func (m *Manager) LoginInput(id string, input map[string]string) error {
	m.mu.Lock()
	l, ok := m.logins[id]
	var call LoginCall
	pending := ok && l.state == LoginPending
	if ok {
		call = l.call
	}
	m.mu.Unlock()
	switch {
	case !ok:
		return noSignIn(id)
	case !pending:
		return fmt.Errorf("%w: login %s has finished", ErrConflict, id)
	case call == nil:
		return fmt.Errorf("%w: login %s is still starting; try again", ErrConflict, id)
	}
	if err := call.Send(input); err != nil {
		if errors.Is(err, net.ErrClosed) {
			return fmt.Errorf("%w: login %s has finished", ErrConflict, id)
		}
		return err
	}
	return nil
}

func (m *Manager) CancelLogin(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.logins[id]
	if !ok {
		return noSignIn(id)
	}
	l.cancel()
	return nil
}

func (m *Manager) dropOldLogins() {
	for id, l := range m.logins {
		if l.state != LoginPending && m.now().Sub(l.ended) > loginKeep {
			delete(m.logins, id)
		}
	}
}
