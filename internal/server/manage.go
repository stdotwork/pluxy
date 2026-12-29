package server

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/internal/buildinfo"
	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/gzipped"
	"github.com/stdotwork/pluxy/internal/jsonerr"
	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/proxyurl"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/thismachine"
	"github.com/stdotwork/pluxy/internal/upheader"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
	"github.com/stdotwork/pluxy/sdk/wirecase"
)

const ManagementPrefix = management.Prefix

type AccountView = management.Account

const (
	CheckRunning    = management.CheckRunning
	CheckOK         = management.CheckOK
	CheckFailed     = management.CheckFailed
	CheckNotChecked = management.CheckNotChecked
)

type AccountCheck = management.AccountCheck

func setFields(v *AccountView, a route.Account, state *route.State, hold route.Hold, red AccountRedactor) {
	v.Priority, v.Weight, v.MaxConcurrency, v.Prefix, v.QuotaOnly = a.Priority, a.Weight, a.MaxConcurrency, a.Prefix, a.QuotaOnly
	v.DisableCooling, v.RequestRetry, v.SpendPaidUsage = a.DisableCooling, a.RequestRetry, a.SpendPaidUsage
	v.OnlyFor, v.NotFor = a.OnlyFor, a.NotFor
	if state != nil {
		if q, ok := state.LastQuota(a.ID); ok {
			v.Quota = &management.QuotaReply{FetchedAt: q.At.UTC(), Source: q.Source, Quota: q.Quota}
		}
		if e, ok := state.NoQuota(a.ID, time.Now()); ok {
			v.NoQuota = e.Message
		}
	}
	v.Models, v.ExcludedModels, v.ModelAlias, v.Endpoint = a.Models, a.ExcludedModels, a.ModelAlias, a.Endpoint
	v.Timeouts = a.Timeouts
	v.ProxyURL = proxyurl.Redact(a.ProxyURL)
	if red != nil {
		v.Headers = red.Headers(a.Headers)
	} else if len(a.Headers) > 0 {
		v.Headers = map[string]string{}
		for k, val := range a.Headers {
			if upheader.Secret(k) {
				val = protocol.Redacted
			}
			v.Headers[k] = val
		}
	}
	now := time.Now()
	if state == nil {
		state = route.NewState()
		v.Health, v.PublicID = state.Health(a, now, hold), state.PublicID(a.ID)
		return
	}
	v.PublicID = state.PublicID(a.ID)
	v.Health = state.Health(a, now, hold)
	rt := state.Runtime(a, now)
	if !rt.CooldownUntil.IsZero() {
		v.CooldownUntil = &rt.CooldownUntil
	}
	v.Cooldowns, v.LastError, v.ActiveRequests = rt.Cooldowns, rt.LastError, rt.Active
	if rt.LastError != nil {
		v.LastErrorAt = &rt.LastErrorAt
	}
}

type Management struct {
	SafeMode          bool
	mux               *http.ServeMux
	cfg               func() *Config
	creds             *cred.Manager
	Check             func(id string) *AccountCheck
	AccountTags       func(id, owner string) []string
	ChangeTag         func(id, owner, tag string, add bool) error
	TurnedOff         func(id string) cred.Switch
	TurnOff           func(id string, turn cred.Switch, check func(cred.Switch) error) (cred.Switch, error)
	ConfigFileOnly    func() string
	ConfigLock        sync.Locker
	EditConfigAccount func(w http.ResponseWriter, read *Config, id string, fields map[string]json.RawMessage) *Config
	QuotaPace         func(string, time.Time) map[string]int64
	ReadsOnlyQuota    func(extension string) bool
	CheckCallerNames  func(names []string) error
	ProviderGap       func(extension string, lent bool) (why, action string)
	Shape             func(extension string) *protocol.CredentialShape
	AccountChanged    func(r *http.Request, before, after cred.Record)
	StaysHere         func(r cred.Record) (onlyHere *bool, notMoved string)
	SendHome          func(id string)
	state             *route.State
	throttle          *throttle
	routes            []string
	Redactor          AccountRedactor
	Keys              *KeyCheck
	LocalKey          string
	panelCodes        *panelCodes
	sessions          panelSessions
}

type AccountRedactor interface {
	ID(secret string) string
	Headers(h map[string]string) map[string]string
	RestoreHeaders(sent, cur map[string]string) (map[string]string, error)
	RedactSettings(settings []byte) ([]byte, error)
	RestoreSettings(sent, current []byte) ([]byte, error)
	HoldsSecrets(settings []byte) bool
	IsPlaceholder(s string) bool
}

var ErrStaleSecret = errors.New("a redacted value matches no secret the account's settings hold now")

var ErrSecretCopy = errors.New("settings")

func NewManagement(cfg func() *Config, creds *cred.Manager, state *route.State) *Management {
	m := &Management{mux: http.NewServeMux(), cfg: cfg, creds: creds, state: state, throttle: newThrottle("management"),
		Keys: NewKeyCheck(), panelCodes: newPanelCodes()}
	m.mux.HandleFunc("GET "+ManagementPrefix+"/{$}", m.index)
	m.Handle("GET /accounts", m.list)
	m.Handle("GET /accounts/{id}", m.show)
	m.Handle("POST /accounts", m.add)
	m.Handle("PATCH /accounts/{id}", m.patch)
	m.Handle("DELETE /accounts/{id}", m.remove)
	m.Handle("POST /accounts/{id}/refresh", m.refresh)
	m.Handle("POST /accounts/{id}/login", m.reauth)
	m.Handle("GET /logins/{id}", m.login)
	m.Handle("POST /logins/{id}/input", m.input)
	m.Handle("DELETE /logins/{id}", m.cancel)
	m.Handle("POST /logins/{id}/update-account", m.updateAccount)
	m.Handle("POST /vertex/import", m.importFile("vertex"))
	m.Handle("POST /codex/import", m.importFile("codex"))
	m.Handle("POST /accounts/import", m.importAuthFile)
	m.Handle("POST "+sessionPath, m.startSession)
	m.Handle("GET "+sessionPath, m.listSessions)
	m.Handle("POST "+sessionPath+"/current/confirm", m.confirmSession)
	m.Handle("DELETE "+sessionPath+"/{id}", m.endSession)
	m.Handle("POST "+panelCodesPath, m.panelCode)
	m.Handle("POST "+panelSignInPath, m.panelSignIn)
	return m
}

func (m *Management) Routes() []string { return slices.Clone(m.routes) }

func (m *Management) Handle(pattern string, h http.HandlerFunc) {
	m.routes = append(m.routes, pattern)
	method, path, _ := strings.Cut(pattern, " ")
	m.mux.HandleFunc(method+" "+ManagementPrefix+path, h)
}

func (m *Management) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost && r.URL.Path == ManagementPrefix+panelSignInPath {
		m.panelSignIn(w, r)
		return
	}
	cfg := m.cfg()
	if !cfg.ManagementAllowRemote && !FromThisMachine(r) {
		m.sessions.failure(r, "Remote sign-in off")
		respond.Error(w, http.StatusForbidden, "remote_disabled",
			"remote management is off: the management API answers only this machine (management_allow_remote turns on other machines)")
		return
	}
	token, ok := wirecase.Bearer(r.Header.Get("Authorization"))
	if !ok {
		respond.Error(w, http.StatusUnauthorized, "unauthorized", "missing management key")
		return
	}
	here := FromThisMachine(r)
	if strings.HasPrefix(token, sessionPrefix) && len(token) == len(sessionPrefix)+26 {
		m.sessionRequest(w, r, token, cfg, here)
		return
	}
	if here && m.isLocalKey(token) {
		w.Header().Set("Cache-Control", "no-store")
		m.route(w, r)
		return
	}
	g := m.throttle.gateFor(r)
	switch {
	case here:
		g = m.throttle.localGate()
	case !g.proxy.IsValid() && throughUnknownLocalProxy(r) && passedOnByTailscale(r):
		g = m.throttle.tailscaleGate(r)
	}
	if left := g.blocked(); left > 0 {
		m.sessions.failure(r, "Blocked")
		writeBlocked(w, left, "management keys")
		return
	}
	key := sent(token)
	key.against = cfg.managementKeyDigest()
	right, err := m.isManagementKey(cfg, token, func() bool { return g.refused(key) })
	if err != nil {
		respond.Error(w, http.StatusServiceUnavailable, "unavailable", err.Error())
		return
	}
	if left := g.record(key, right, "management keys"); left > 0 {
		m.sessions.failure(r, "Blocked")
		writeBlocked(w, left, "management keys")
		return
	}
	if !right {
		m.sessions.failure(r, "Wrong key")
		respond.Error(w, http.StatusUnauthorized, "unauthorized", "invalid management key")
		return
	}
	if r.Method == http.MethodPost && r.URL.Path == ManagementPrefix+sessionPath {
		r = r.WithContext(context.WithValue(r.Context(), loginGeneration{}, key.against))
	}
	w.Header().Set("Cache-Control", "no-store")
	m.route(w, r)
}

func (m *Management) ServeTrusted(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	m.route(w, r)
}

func (m *Management) route(w http.ResponseWriter, r *http.Request) {
	version, _, _ := buildinfo.Get()
	w.Header().Set(management.APIHeader, strconv.Itoa(management.APIVersion))
	w.Header().Set(management.VersionHeader, version)
	if m.SafeMode {
		w.Header().Set(management.SafeModeHeader, "true")
	}
	gzipped.JSON(w, r, func(w http.ResponseWriter) { respond.Mux(m.mux, w, r, "management") })
}

func (m *Management) CheckToken(w http.ResponseWriter, r *http.Request, what string, valid func(token string) bool) (string, bool) {
	g := m.throttle.gateFor(r)
	if left := g.blocked(); left > 0 {
		writeBlocked(w, left, what)
		return "", false
	}
	token, _ := wirecase.Bearer(r.Header.Get("Authorization"))
	if token == "" {
		respond.Error(w, http.StatusUnauthorized, "unauthorized", "missing "+strings.TrimSuffix(what, "s"))
		return "", false
	}
	if !valid(token) {
		if left := g.record(sent(token), false, what); left > 0 {
			writeBlocked(w, left, what)
		} else {
			respond.Error(w, http.StatusUnauthorized, "unauthorized", "invalid "+strings.TrimSuffix(what, "s"))
		}
		return "", false
	}
	w.Header().Set("Cache-Control", "no-store")
	return token, true
}

const (
	panelCodesPath  = "/panel/codes"
	panelSignInPath = "/panel/sign-in"
	panelCodeFor    = time.Minute
	panelCodesHeld  = 16
)

type connUser int

const (
	connUserUnknown connUser = iota
	connUserThis
	connUserOther
)

var sameUser = openedByThisUser

type panelCodes struct {
	mu    sync.Mutex
	until map[[sha256.Size]byte]time.Time
	now   func() time.Time
}

func newPanelCodes() *panelCodes {
	return &panelCodes{until: map[[sha256.Size]byte]time.Time{}, now: time.Now}
}

func (p *panelCodes) issue() (string, time.Time) {
	code := rand.Text()
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	maps.DeleteFunc(p.until, func(_ [sha256.Size]byte, until time.Time) bool { return !now.Before(until) })
	for len(p.until) >= panelCodesHeld {
		var soonest [sha256.Size]byte
		first := true
		for d, until := range p.until {
			if first || until.Before(p.until[soonest]) {
				soonest, first = d, false
			}
		}
		delete(p.until, soonest)
	}
	until := now.Add(panelCodeFor)
	p.until[sha256.Sum256([]byte(code))] = until
	return code, until
}

func (p *panelCodes) take(code string) bool {
	d := sha256.Sum256([]byte(code))
	p.mu.Lock()
	defer p.mu.Unlock()
	until, ok := p.until[d]
	delete(p.until, d)
	return ok && p.now().Before(until)
}

func (m *Management) panelCode(w http.ResponseWriter, r *http.Request) {
	if !FromThisMachine(r) {
		respond.Error(w, http.StatusForbidden, "local_only", "a panel sign-in code is given only to a program on the computer pluxy runs on")
		return
	}
	if m.LocalKey == "" {
		respond.Error(w, http.StatusServiceUnavailable, "unavailable", "this pluxy has no local key to sign the panel in with")
		return
	}
	if token, _ := wirecase.Bearer(r.Header.Get("Authorization")); !m.isLocalKey(token) {
		respond.Error(w, http.StatusForbidden, "local_key_only", "a panel sign-in code is given only to a call that uses core's local key, as the desktop app's calls do, not to one with a management key")
		return
	}
	code, until := m.panelCodes.issue()
	respond.JSON(w, http.StatusOK, management.PanelCodeReply{Code: code, ExpiresAt: until.UTC()})
}

func (m *Management) panelSignIn(w http.ResponseWriter, r *http.Request) {
	if why := panelSignInRefusal(r); why != "" {
		m.sessions.failure(r, "Local link refused")
		respond.Error(w, http.StatusForbidden, "local_only", why)
		return
	}
	g := m.throttle.codeGate()
	if left := g.blocked(); left > 0 {
		writeBlocked(w, left, "sign-in codes")
		return
	}
	var req management.PanelSignInRequest
	if !respond.ReadStrict(w, r, &req) {
		return
	}
	if req.Code == "" {
		respond.Error(w, http.StatusUnauthorized, "unauthorized", "missing sign-in code")
		return
	}
	if m.LocalKey == "" {
		respond.Error(w, http.StatusServiceUnavailable, "unavailable", "this pluxy has no local key to sign the panel in with")
		return
	}
	right := m.panelCodes.take(req.Code)
	if left := g.record(sent(req.Code), right, "sign-in codes"); left > 0 {
		writeBlocked(w, left, "sign-in codes")
		return
	}
	if !right {
		m.sessions.failure(r, "Invalid or expired link")
		respond.Error(w, http.StatusUnauthorized, "unauthorized", "this sign-in code is wrong, already used or expired")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond.JSON(w, http.StatusOK, management.PanelSignInReply{Key: m.sessions.issue(r, m.cfg().managementKeyDigest(), true, false)})
}

const panelHere = "a panel sign-in code is taken only by pluxy's panel, opened at a loopback address in a browser on the computer pluxy runs on"

func panelSignInRefusal(r *http.Request) string {
	if !fromOwnPanelHere(r) {
		return panelHere
	}
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return panelHere
	}
	switch sameUser(netip.AddrPortFrom(peer.Addr().Unmap(), peer.Port()), localAddrPort(r)) {
	case connUserOther:
		return "a panel sign-in code is taken only by a program of the user pluxy runs as"
	case connUserUnknown:
		return "pluxy could not tell which user opened this connection, so it did not take the sign-in code: try again, or sign in with the management key"
	}
	return ""
}

func fromOwnPanelHere(r *http.Request) bool {
	if !FromThisMachine(r) || !thismachine.IsLoopback(remoteAddr(r).String()) {
		return false
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if !thismachine.IsLoopback(host) {
		return false
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return strings.EqualFold(r.Header.Get("Origin"), scheme+"://"+r.Host)
}

func (m *Management) isLocalKey(token string) bool {
	return m.LocalKey != "" && sameKey(token, sha256.Sum256([]byte(m.LocalKey)))
}

func writeBlocked(w http.ResponseWriter, left time.Duration, what string) {
	wait := llm.WholeSeconds(left)
	w.Header().Set("Retry-After", strconv.FormatInt(int64(wait/time.Second), 10))
	respond.Error(w, http.StatusForbidden, "blocked",
		fmt.Sprintf("too many failed %s from this address; try again in %s", what, wait))
}

func (m *Management) isManagementKey(cfg *Config, token string, refusedBefore func() bool) (bool, error) {
	if IsKeyHash(cfg.ManagementKey) {
		return m.Keys.MatchesSoon(cfg.ManagementKey, token, refusedBefore)
	}
	return sameKey(token, cfg.managementKeyDigest()), nil
}

func sameKey(sent string, key [sha256.Size]byte) bool {
	a := sha256.Sum256([]byte(sent))
	return subtle.ConstantTimeCompare(a[:], key[:]) == 1
}

func (m *Management) configured(id string) (route.Account, bool) {
	return configured(m.cfg(), id)
}

func configured(cfg *Config, id string) (route.Account, bool) {
	accounts := cfg.Accounts()
	i := slices.IndexFunc(accounts, func(a route.Account) bool { return a.ID == id })
	if i < 0 {
		return route.Account{}, false
	}
	return accounts[i], true
}

func (m *Management) view(r cred.Record) AccountView {
	source := "login"
	if r.Home != "" {
		source = "home"
	}
	v := AccountView{ID: r.ID, HomeID: r.HomeID, Name: r.Name(), Source: source, Extension: r.Extension, Kind: r.Credential.Kind, State: r.State,
		Disabled: r.Disabled, DisabledUntil: r.OffUntil, Reason: r.Reason, Label: r.Label, Version: r.Version, SignIn: r.SignInID(), ExpiresAt: r.Credential.ExpiresAt,
		Refreshable: m.creds.Refreshable(r), RenewalError: m.creds.LastRenewalError(r)}
	v.SettingsRevision = m.storedRevision(r)
	v.PauseRevision = m.storedPauseRevision(r)
	if m.AccountTags != nil {
		v.Tags = m.AccountTags(r.ID, r.Registration)
	}
	created, updated := r.CreatedAt, r.UpdatedAt
	v.CreatedAt, v.UpdatedAt = &created, &updated
	if r.Moving != nil {
		v.Moving = &management.AccountMoving{Home: r.Moving.Home, Since: r.Moving.Since}
	}
	if m.StaysHere != nil && r.Home == "" && r.Moving == nil {
		v.OnlyHere, v.NotMoved = m.StaysHere(r)
	}
	a := r.Account
	a.ID, a.Managed, a.Kind, a.Lent = r.ID, true, r.Credential.Kind, r.Home != ""
	a.QuotaOnly = a.QuotaOnly || m.readsOnlyQuota(r.Extension)
	waiting, _ := m.creds.WaitingForHome(r, time.Now())
	why := r.Reason
	until, lasts := m.creds.LastsUntil(r)
	until = until.UTC()
	if lasts {
		why = fmt.Sprintf("%s; its current sign-in still works until %s", cmp.Or(why, "the provider refused to renew the sign-in"), until.Format(time.RFC3339))
	}
	hold := route.Hold{Disabled: r.Disabled, OffUntil: r.OffUntil, NeedsLogin: r.State == cred.StateReauth, OnHold: r.State == cred.StateHeld, WaitingForHome: waiting, Why: why}
	if gapWhy, action := m.providerGap(r.Extension, r.Home != ""); action != "" {
		hold.NoProvider, hold.Why, hold.Action = true, gapWhy, action
	}
	setFields(&v, a, m.state, hold, m.Redactor)
	if r.Home == "" {
		v.GoneKeys = m.goneKeys(a)
	}
	if lasts && v.Health.State == route.HealthNeedsLogin && v.Health.Failures == nil {
		v.ServesUntil = &until
	}
	a.Name = r.Name()
	v.Settings, v.SettingsInexact = m.shownSettings(a)
	v.Check = m.check(r.ID)
	return v
}

func (m *Management) brokenView(b cred.Broken) AccountView {
	v := AccountView{ID: b.ID, Name: b.ID, Source: "login", Health: route.Health{State: route.HealthBroken, Why: b.Why()}}
	if m.state != nil {
		v.PublicID = m.state.PublicID(b.ID)
	}
	return v
}

func inexact(b []byte) bool {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	for {
		t, err := d.Token()
		if err != nil {
			return false
		}
		n, ok := t.(json.Number)
		if !ok {
			continue
		}
		sent := decimalOf(n.String())
		if sent.digits == "" {
			continue
		}
		mag := sent.exp + int64(len(sent.digits))
		if mag > 400 || mag < -400 {
			return true
		}
		sign := ""
		if sent.neg {
			sign = "-"
		}
		f, err := strconv.ParseFloat(sign+"0."+sent.digits+"e"+strconv.FormatInt(mag, 10), 64)
		if err != nil || decimalOf(strconv.FormatFloat(f, 'g', -1, 64)) != sent {
			return true
		}
	}
}

type decimal struct {
	neg    bool
	digits string
	exp    int64
}

func decimalOf(s string) decimal {
	var d decimal
	s, d.neg = strings.CutPrefix(s, "-")
	mantissa, e, _ := strings.Cut(strings.ToLower(s), "e")
	whole, frac, _ := strings.Cut(mantissa, ".")
	if e != "" {
		eneg := false
		if e[0] == '+' || e[0] == '-' {
			eneg, e = e[0] == '-', e[1:]
		}
		for i := 0; i < len(e); i++ {
			d.exp = min(d.exp*10+int64(e[i]-'0'), 1<<40)
		}
		if eneg {
			d.exp = -d.exp
		}
	}
	digits := strings.TrimLeft(whole+frac, "0")
	trimmed := strings.TrimRight(digits, "0")
	d.exp += int64(len(digits)-len(trimmed)) - int64(len(frac))
	d.digits = trimmed
	if d.digits == "" {
		return decimal{}
	}
	return d
}

func (m *Management) providerGap(extension string, lent bool) (why, action string) {
	if m.ProviderGap == nil {
		return "", ""
	}
	return m.ProviderGap(extension, lent)
}

func (m *Management) readsOnlyQuota(extension string) bool {
	return m.ReadsOnlyQuota != nil && m.ReadsOnlyQuota(extension)
}

func (m *Management) check(id string) *AccountCheck {
	if m.Check == nil {
		return nil
	}
	return m.Check(id)
}

func (m *Management) configView(cfg *Config, a route.Account) AccountView {
	var pause cred.Switch
	if m.TurnedOff != nil {
		pause = m.TurnedOff(a.ID)
	}
	return m.configViewAt(cfg, a, pause)
}

func (m *Management) configViewAt(cfg *Config, a route.Account, pause cred.Switch) AccountView {
	v := AccountView{ID: a.ID, Name: a.ID, Source: "config", Extension: a.Extension, State: cred.StateActive, SettingsRevision: m.configRevision(cfg, a)}
	if a.Credential != nil {
		v.Kind = a.Credential.Kind
		if m.Shape != nil {
			v.Kind = m.Shape(a.Extension).SignInToken(*a.Credential).Kind
		}
	}
	v.Disabled, v.DisabledUntil = pause.Off, pause.Until
	hold := route.Hold{Disabled: pause.Off, OffUntil: pause.Until}
	if why, action := m.providerGap(a.Extension, false); action != "" {
		hold.NoProvider, hold.Why, hold.Action = true, why, action
	}
	a.QuotaOnly = a.QuotaOnly || m.readsOnlyQuota(a.Extension)
	setFields(&v, a, m.state, hold, m.Redactor)
	v.GoneKeys = m.goneKeys(a)
	v.Settings, v.SettingsInexact = m.shownSettings(a)
	if m.AccountTags != nil {
		v.Tags = m.AccountTags(a.ID, "config:"+a.Extension)
	}
	v.SettingsIdentity = m.configIdentity(cfg, a, v.Settings)
	v.PauseRevision = m.settingsRevision("config pause", v.SettingsIdentity, pause)
	v.EditInFile = m.configFileOnly()
	v.Check = m.check(a.ID)
	return v
}

func (m *Management) shownSettings(a route.Account) (json.RawMessage, bool) {
	if len(a.Settings) == 0 || m.Redactor == nil {
		return nil, false
	}
	s, err := m.Redactor.RedactSettings(a.Settings)
	if err != nil {
		log.Printf("management: account %s: its settings cannot be shown with their secrets hidden", route.LogName(a.ID, a.Name))
		return nil, false
	}
	return s, inexact(s)
}

func (m *Management) View(id string) (AccountView, bool) {
	cfg := m.cfg()
	if a, ok := configured(cfg, id); ok {
		return m.configView(cfg, a), true
	}
	for _, rec := range m.creds.Records() {
		if rec.ID == id {
			return m.view(rec), true
		}
	}
	for _, b := range m.creds.Broken() {
		if b.ID == id {
			return m.brokenView(b), true
		}
	}
	return AccountView{}, false
}

func (m *Management) Views() []AccountView {
	cfg := m.cfg()
	accounts := cfg.Accounts()
	records := m.creds.Records()
	views := make([]AccountView, 0, len(accounts)+len(records))
	configIDs := make(map[string]bool, len(accounts))
	for _, a := range accounts {
		configIDs[a.ID] = true
		views = append(views, m.configView(cfg, a))
	}
	for _, rec := range records {
		if !configIDs[rec.ID] {
			views = append(views, m.view(rec))
		}
	}
	for _, b := range m.creds.Broken() {
		if !configIDs[b.ID] {
			views = append(views, m.brokenView(b))
		}
	}
	return views
}

func (m *Management) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	views := m.Views()
	extension, health, kind := q.Get("extension"), q.Get("health"), q.Get("kind")
	switch kind {
	case protocol.AccessSubscription:
		kind = protocol.CredentialOAuth
	case protocol.AccessKey:
		kind = protocol.CredentialAPIKey
	}
	tag := strings.TrimSpace(q.Get("tag"))
	if extension != "" || health != "" || kind != "" || q.Has("tag") {
		views = slices.DeleteFunc(views, func(v AccountView) bool {
			return extension != "" && v.Extension != extension || health != "" && v.Health.State != health || kind != "" && v.Kind != kind ||
				q.Has("tag") && !slices.Contains(v.Tags, tag)
		})
	}
	now := time.Now()
	for _, v := range views {
		if v.Disabled || v.Quota == nil {
			continue
		}
		q := route.QuotaReading{At: v.Quota.FetchedAt, Quota: v.Quota.Quota}
		v.Quota.FreshForMS = q.FreshFor(now, 2*time.Minute).Milliseconds()
		if m.QuotaPace != nil {
			v.Quota.EstimatedDepletion = m.QuotaPace(v.ID, v.Quota.FetchedAt)
		}
	}
	respond.JSON(w, http.StatusOK, management.AccountsReply{Accounts: views})
}

func (m *Management) show(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	v, ok := m.View(id)
	if !ok {
		respond.Error(w, http.StatusNotFound, "not_found", fmt.Sprintf("no account %q", id))
		return
	}
	respond.JSON(w, http.StatusOK, management.AccountReply{Account: v})
}

func (m *Management) index(w http.ResponseWriter, r *http.Request) {
	routes := make([]management.RouteEntry, 0, len(m.routes)+1)
	routes = append(routes, management.RouteEntry{Method: http.MethodGet, Path: management.Prefix + "/"})
	for _, pattern := range m.routes {
		method, path, _ := strings.Cut(pattern, " ")
		routes = append(routes, management.RouteEntry{Method: method, Path: management.Prefix + path})
	}
	slices.SortStableFunc(routes, func(a, b management.RouteEntry) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.Method, b.Method))
	})
	respond.JSON(w, http.StatusOK, management.IndexReply{ManagementAPI: management.APIVersion, Routes: routes})
}

type addRequest struct {
	route.Account
	Label         string            `json:"label"`
	Extension     string            `json:"extension"`
	Method        string            `json:"method"`
	Input         map[string]string `json:"input,omitempty"`
	LoginProxyURL string            `json:"login_proxy_url,omitempty"`
	OnlyHere      bool              `json:"only_here,omitempty"`
}

func (m *Management) add(w http.ResponseWriter, r *http.Request) {
	var req addRequest
	if !respond.ReadJSON(w, r, &req) {
		return
	}
	if len(req.Settings) > 0 {
		var settings map[string]json.RawMessage
		if json.Unmarshal(req.Settings, &settings) != nil {
			respond.Error(w, http.StatusBadRequest, "invalid_request", "account settings must be an object")
			return
		}
	}
	if req.Credential != nil {
		respond.Error(w, http.StatusBadRequest, "invalid_request", "an added account's credential comes from its login; send method and input instead")
		return
	}
	if req.MaxConcurrency < 0 {
		respond.Error(w, http.StatusBadRequest, "invalid_request", "max_concurrency must not be negative")
		return
	}
	if req.RequestRetry != nil && *req.RequestRetry < 0 {
		respond.Error(w, http.StatusBadRequest, "invalid_request", "request_retry must not be negative")
		return
	}
	if err := proxyurl.Check("proxy_url", req.ProxyURL); err != nil {
		respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if err := proxyurl.Check("login_proxy_url", req.LoginProxyURL); err != nil {
		respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if err := upheader.Check("headers", req.Headers); err != nil {
		respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if err := route.ValidateTimeouts("timeouts", req.Timeouts); err != nil {
		respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	label, err := CheckLabel(req.Label)
	if err != nil {
		respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	m.startLogin(w, r, cred.LoginRequest{Account: req.Account, Extension: req.Extension, Method: req.Method, Input: req.Input, Label: label,
		LoginProxyURL: req.LoginProxyURL, OnlyHere: req.OnlyHere})
}

const (
	maxLabel       = 64
	maxSignInLabel = 256
)

func CheckLabel(label string) (string, error) { return oneLineLabel(label, maxLabel) }

func CheckSignInLabel(label string) error {
	_, err := oneLineLabel(label, maxSignInLabel)
	return err
}

func oneLineLabel(label string, most int) (string, error) {
	label = strings.TrimSpace(label)
	notOneLine := strings.ContainsFunc(label, func(r rune) bool { return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' })
	if notOneLine || utf8.RuneCountInString(label) > most {
		return "", fmt.Errorf("label must be one line of at most %d characters", most)
	}
	return label, nil
}

func (m *Management) reauth(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Method        string            `json:"method"`
		Input         map[string]string `json:"input,omitempty"`
		LoginProxyURL string            `json:"login_proxy_url,omitempty"`
	}
	if !respond.ReadJSON(w, r, &req) {
		return
	}
	if err := proxyurl.Check("login_proxy_url", req.LoginProxyURL); err != nil {
		respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	m.startLogin(w, r, cred.LoginRequest{Account: route.Account{ID: id}, Method: req.Method, Input: req.Input, Reauth: true,
		LoginProxyURL: req.LoginProxyURL})
}

func (m *Management) startLogin(w http.ResponseWriter, r *http.Request, req cred.LoginRequest) {
	if _, ok := m.configured(req.Account.ID); ok {
		respond.Error(w, http.StatusConflict, "in_config", fmt.Sprintf("account %q is set in core's config", req.Account.ID))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	l, err := m.creds.StartLogin(ctx, req)
	if err != nil {
		writeCredError(w, err)
		return
	}
	writeLogin(w, r, http.StatusAccepted, l)
}

func writeLogin(w http.ResponseWriter, r *http.Request, status int, l cred.LoginView) {
	l.FromThisComputer = FromThisMachine(r)
	respond.JSON(w, status, map[string]any{"login": l})
}

func (m *Management) login(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	l, ok := m.creds.Login(id)
	if !ok {
		writeCredError(w, &cred.NotFoundError{Kind: "sign-in", ID: id})
		return
	}
	writeLogin(w, r, http.StatusOK, l)
}

func (m *Management) input(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Input map[string]string `json:"input"`
	}
	if !respond.ReadJSON(w, r, &req) {
		return
	}
	if err := m.creds.LoginInput(r.PathValue("id"), req.Input); err != nil {
		writeCredError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (m *Management) updateAccount(w http.ResponseWriter, r *http.Request) {
	l, err := m.creds.UpdateFromLogin(r.PathValue("id"))
	if err != nil {
		writeCredError(w, err)
		return
	}
	writeLogin(w, r, http.StatusOK, l)
}

func (m *Management) cancel(w http.ResponseWriter, r *http.Request) {
	if err := m.creds.CancelLogin(r.PathValue("id")); err != nil {
		writeCredError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (m *Management) stored(w http.ResponseWriter, id string) bool {
	if _, ok := m.configured(id); ok {
		respond.Error(w, http.StatusConflict, "in_config", fmt.Sprintf("account %q is set in core's config; change it there", id))
		return false
	}
	return true
}

func (m *Management) goneKeys(a route.Account) []string {
	if m.CheckCallerNames == nil || a.QuotaOnly {
		return nil
	}
	var gone []string
	for _, name := range a.NotFor {
		if m.CheckCallerNames([]string{name}) != nil {
			gone = append(gone, name)
		}
	}
	return gone
}

func (m *Management) checkedNames(set func(a *route.Account, raw json.RawMessage) error) func(a *route.Account, raw json.RawMessage) error {
	return func(a *route.Account, raw json.RawMessage) error {
		var names []string
		if err := unmarshalSet(raw, &names); err != nil {
			return err
		}
		if names != nil && len(names) == 0 {
			return errors.New("name at least one tool or client key, or send null for no rule")
		}
		if m.CheckCallerNames == nil {
			return set(a, raw)
		}
		if err := m.CheckCallerNames(names); err != nil {
			return err
		}
		return set(a, raw)
	}
}

var patchFields = map[string]func(a *route.Account, raw json.RawMessage) error{
	"priority": func(a *route.Account, raw json.RawMessage) error {
		a.Priority = 0
		return unmarshalSet(raw, &a.Priority)
	},
	"weight": func(a *route.Account, raw json.RawMessage) error { a.Weight = nil; return unmarshalSet(raw, &a.Weight) },
	"quota_only": func(a *route.Account, raw json.RawMessage) error {
		a.QuotaOnly = false
		return unmarshalSet(raw, &a.QuotaOnly)
	},
	"spend_paid_usage": func(a *route.Account, raw json.RawMessage) error {
		a.SpendPaidUsage = false
		return unmarshalSet(raw, &a.SpendPaidUsage)
	},
	"only_for": func(a *route.Account, raw json.RawMessage) error {
		a.OnlyFor = nil
		return unmarshalSet(raw, &a.OnlyFor)
	},
	"not_for": func(a *route.Account, raw json.RawMessage) error { a.NotFor = nil; return unmarshalSet(raw, &a.NotFor) },
	"disable_cooling": func(a *route.Account, raw json.RawMessage) error {
		a.DisableCooling = nil
		return unmarshalSet(raw, &a.DisableCooling)
	},
	"max_concurrency": func(a *route.Account, raw json.RawMessage) error {
		a.MaxConcurrency = 0
		return unmarshalSet(raw, &a.MaxConcurrency)
	},
	"request_retry": func(a *route.Account, raw json.RawMessage) error {
		a.RequestRetry = nil
		return unmarshalSet(raw, &a.RequestRetry)
	},
	"prefix": func(a *route.Account, raw json.RawMessage) error { a.Prefix = ""; return unmarshalSet(raw, &a.Prefix) },
	"models": func(a *route.Account, raw json.RawMessage) error { a.Models = nil; return unmarshalSet(raw, &a.Models) },
	"excluded_models": func(a *route.Account, raw json.RawMessage) error {
		a.ExcludedModels = nil
		return unmarshalSet(raw, &a.ExcludedModels)
	},
	"model_alias": func(a *route.Account, raw json.RawMessage) error {
		a.ModelAlias = nil
		return unmarshalSet(raw, &a.ModelAlias)
	},
	"proxy_url": func(a *route.Account, raw json.RawMessage) error {
		cur := a.ProxyURL
		a.ProxyURL = ""
		if err := unmarshalSet(raw, &a.ProxyURL); err != nil {
			return err
		}
		if len(proxyurl.Password(cur)) > 0 && strings.TrimSpace(a.ProxyURL) == proxyurl.Redact(cur) {
			a.ProxyURL = cur
		}
		return proxyurl.Check("value", a.ProxyURL)
	},
	"headers": nil,
	"timeouts": func(a *route.Account, raw json.RawMessage) error {
		a.Timeouts = nil
		if err := unmarshalSet(raw, &a.Timeouts); err != nil {
			return err
		}
		return route.ValidateTimeouts("value", a.Timeouts)
	},
}

func (m *Management) patchHeaders(a *route.Account, raw json.RawMessage) error {
	var sent map[string]string
	if err := unmarshalSet(raw, &sent); err != nil {
		return err
	}
	if m.Redactor == nil {
		return errors.New("headers cannot be changed here")
	}
	h, err := m.Redactor.RestoreHeaders(sent, a.Headers)
	if err != nil {
		return err
	}
	if err := upheader.Check("value", h); err != nil {
		return err
	}
	a.Headers = h
	return nil
}

func unmarshalSet(raw json.RawMessage, v any) error {
	if string(raw) == "null" {
		return nil
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return errors.New(jsonerr.Text(err, v))
	}
	return nil
}

func (m *Management) patchTag(w http.ResponseWriter, r *http.Request, req map[string]json.RawMessage) {
	raw, add := req["add_tag"]
	if !add {
		raw = req["remove_tag"]
	}
	var tag string
	if len(req) != 1 || json.Unmarshal(raw, &tag) != nil {
		respond.Error(w, http.StatusBadRequest, "invalid_request", "send add_tag or remove_tag on its own with a tag name")
		return
	}
	tag, err := oneLineLabel(tag, 32)
	if err != nil || tag == "" {
		respond.Error(w, http.StatusBadRequest, "invalid_request", "a tag needs a name on one line of up to 32 characters")
		return
	}
	id := r.PathValue("id")
	var owner string
	if a, ok := m.configured(id); ok {
		owner = "config:" + a.Extension
	} else if rec, ok := m.creds.Record(id); ok {
		owner = rec.Registration
	} else {
		respond.Error(w, http.StatusNotFound, "not_found", fmt.Sprintf("no readable account %q", id))
		return
	}
	if m.ChangeTag == nil || m.ChangeTag(id, owner, tag, add) != nil {
		respond.Error(w, http.StatusInternalServerError, "internal", "could not save account tags on this computer")
		return
	}
	m.show(w, r)
}

func (m *Management) patch(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req map[string]json.RawMessage
	if !respond.ReadJSON(w, r, &req) {
		return
	}
	if req["add_tag"] != nil || req["remove_tag"] != nil {
		m.patchTag(w, r, req)
		return
	}
	var pauseRevision string
	if raw, sent := req["pause_revision"]; sent {
		delete(req, "pause_revision")
		if json.Unmarshal(raw, &pauseRevision) != nil || pauseRevision == "" || req["disabled"] == nil || len(req) > 2 || len(req) == 2 && req["disabled_until"] == nil {
			respond.Error(w, http.StatusBadRequest, "invalid_request", "send a pause_revision from /accounts with only disabled and optional disabled_until")
			return
		}
	}
	var revision string
	if raw, sent := req["settings_revision"]; sent {
		if json.Unmarshal(raw, &revision) != nil || revision == "" || req["disabled"] != nil || req["disabled_until"] != nil || req["only_here"] != nil {
			respond.Error(w, http.StatusBadRequest, "invalid_request", "send a settings_revision from /accounts with account settings only")
			return
		}
		delete(req, "settings_revision")
	}
	cfg := m.cfg()
	if cfgAcct, ok := configured(cfg, id); ok {
		if revision != "" && revision != m.configRevision(cfg, cfgAcct) {
			writeCredError(w, errSettingsChanged)
			return
		}
		m.patchConfigured(w, cfg, id, cfgAcct, req, pauseRevision)
		return
	}
	turn, err := readSwitch(req)
	if err != nil {
		respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	var onlyHere *bool
	var onlyIf *management.AccountCondition
	var label *string
	var settings json.RawMessage
	var apiKey string
	var changes []func(*route.Account) error
	for name, raw := range req {
		if name == "label" {
			var sent *string
			if json.Unmarshal(raw, &sent) != nil {
				respond.Error(w, http.StatusBadRequest, "invalid_request", "label must be a string, or null for none")
				return
			}
			l := ""
			if sent != nil {
				var err error
				if l, err = CheckLabel(*sent); err != nil {
					respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
					return
				}
			}
			label = &l
			continue
		}
		if name == "disabled" || name == "disabled_until" {
			continue
		}
		if name == "only_here" {
			if err := json.Unmarshal(raw, &onlyHere); err != nil || onlyHere == nil {
				respond.Error(w, http.StatusBadRequest, "invalid_request", "only_here must be true or false")
				return
			}
			continue
		}
		if name == "only_if" {
			conditions := json.NewDecoder(bytes.NewReader(raw))
			conditions.DisallowUnknownFields()
			if _, sent := req["only_here"]; !sent || len(req) != 2 || conditions.Decode(&onlyIf) != nil || onlyIf == nil || onlyIf.SignIn == "" {
				respond.Error(w, http.StatusBadRequest, "invalid_request", "only_if must be an object with sign_in and, if wanted, home, and goes with only_here alone")
				return
			}
			continue
		}
		if name == "api_key" {
			if json.Unmarshal(raw, &apiKey) != nil || strings.TrimSpace(apiKey) == "" {
				respond.Error(w, http.StatusBadRequest, "invalid_request", "api_key must be the key as a string")
				return
			}
			apiKey = strings.TrimSpace(apiKey)
			continue
		}
		if name == "settings" {
			if m.Redactor == nil {
				respond.Error(w, http.StatusInternalServerError, "internal", "settings cannot be changed: core set no redactor for them")
				return
			}
			var obj map[string]json.RawMessage
			if string(raw) != "null" && (json.Unmarshal(raw, &obj) != nil || obj == nil) {
				respond.Error(w, http.StatusBadRequest, "invalid_request", "settings must be an object, or null for none")
				return
			}
			settings = raw
			continue
		}
		set, ok := patchFields[name]
		if ok && (name == "only_for" || name == "not_for") {
			set = m.checkedNames(set)
		}
		if ok && set == nil {
			set = m.patchHeaders
		}
		if !ok {
			respond.Error(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("%q cannot be changed here: send disabled, only_here, label, settings, api_key or any of %s",
				name, strings.Join(slices.Sorted(maps.Keys(patchFields)), ", ")))
			return
		}
		changes = append(changes, func(a *route.Account) error {
			if err := set(a, raw); err != nil {
				return fmt.Errorf("%s: %v", name, err)
			}
			return nil
		})
	}
	if turn == nil && label == nil && settings == nil && apiKey == "" && len(changes) == 0 {
		if onlyHere == nil {
			respond.Error(w, http.StatusBadRequest, "invalid_request", "nothing to change: send disabled, only_here, label, settings, api_key or a routing field")
			return
		}
		m.setOnlyHere(w, id, *onlyHere, onlyIf)
		return
	}
	current, found := m.creds.Record(id)
	if revision != "" && found && revision != m.storedRevision(current) {
		writeCredError(w, errSettingsChanged)
		return
	}
	probe := current.Account
	for _, c := range changes {
		if err := c(&probe); err != nil {
			respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
	}
	if _, sent := req["quota_only"]; sent && !probe.QuotaOnly && found && m.readsOnlyQuota(current.Extension) {
		respond.Error(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf(
			"quota_only: account %q belongs to %s, which only reads quota, so it can only show its quota", id, current.Extension))
		return
	}
	var change func(*route.Account, cred.Record) error
	if len(changes) > 0 || settings != nil || apiKey != "" {
		change = func(a *route.Account, rec cred.Record) error {
			before := cloneAccount(*a)
			for _, c := range changes {
				if err := c(a); err != nil {
					return fmt.Errorf("%w: %v; the account changed while it was being edited: read it again", cred.ErrConflict, err)
				}
			}
			if settings != nil {
				if err := m.restoreSettings(a, settings); err != nil {
					return err
				}
			}
			if err := m.movedSecrets(before, *a, &rec.Credential, storedAccount, req); err != nil {
				return err
			}
			if apiKey != "" {
				a.Credential = &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: apiKey}
			}
			return nil
		}
	}
	if onlyHere != nil && *onlyHere {
		if _, err := m.creds.SetOnlyHere(id, true); err != nil {
			writeCredError(w, err)
			return
		}
	}
	replaced, rec, err := m.editStoredAccount(id, revision, pauseRevision, change, turn, label)
	if err != nil {
		writeCredError(w, err)
		return
	}
	m.accountChanged(r, replaced, rec)
	if turn != nil && !turn.Off && m.state != nil {
		m.state.Unban(id)
	}
	if onlyHere != nil && !*onlyHere {
		m.setOnlyHere(w, id, false, nil)
		return
	}
	respond.JSON(w, http.StatusOK, management.AccountReply{Account: m.view(rec)})
}

func readSwitch(req map[string]json.RawMessage) (*cred.Switch, error) {
	raw, sent := req["disabled"]
	rawUntil, timed := req["disabled_until"]
	if !sent && !timed {
		return nil, nil
	}
	var off *bool
	if sent && (json.Unmarshal(raw, &off) != nil || off == nil) {
		return nil, errors.New("disabled must be true or false")
	}
	var until *time.Time
	if timed && json.Unmarshal(rawUntil, &until) != nil {
		return nil, errors.New("disabled_until must be a time such as 2026-12-27T09:00:00+11:00, or null")
	}
	if until != nil && (off == nil || !*off) {
		return nil, errors.New("disabled_until goes with disabled set to true")
	}
	if until != nil && !until.After(time.Now()) {
		return nil, errors.New("disabled_until must be in the future")
	}
	if off == nil {
		return nil, errors.New("disabled_until goes with disabled")
	}
	if until != nil {
		utc := until.UTC()
		until = &utc
	}
	return &cred.Switch{Off: *off, Until: until}, nil
}

func (m *Management) setOnlyHere(w http.ResponseWriter, id string, only bool, onlyIf *management.AccountCondition) {
	var rec cred.Record
	var err error
	if onlyIf == nil {
		rec, err = m.creds.SetOnlyHere(id, only)
	} else {
		rec, err = m.creds.SetOnlyHereIf(id, only, onlyIf.SignIn, onlyIf.Home)
	}
	if err != nil {
		writeCredError(w, err)
		return
	}
	if !only && m.SendHome != nil {
		m.SendHome(id)
	}
	respond.JSON(w, http.StatusOK, management.AccountReply{Account: m.view(rec)})
}

func (m *Management) patchConfigured(w http.ResponseWriter, cfg *Config, id string, a route.Account, req map[string]json.RawMessage, pauseRevision string) {
	turn, err := readSwitch(req)
	if err != nil {
		respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	fields := maps.Clone(req)
	delete(fields, "disabled")
	delete(fields, "disabled_until")
	if turn == nil && len(fields) == 0 {
		respond.Error(w, http.StatusBadRequest, "invalid_request", "nothing to change: send disabled, settings or a routing field")
		return
	}
	if turn != nil && (turn.Off || pauseRevision != "") && m.TurnOff == nil {
		m.stored(w, id)
		return
	}
	if len(fields) > 0 {
		cfg = m.patchConfigFields(w, cfg, id, a, fields)
		if cfg == nil {
			return
		}
		var ok bool
		if a, ok = configured(cfg, id); !ok {
			respond.Error(w, http.StatusInternalServerError, "internal", "the saved config does not contain the edited account")
			return
		}
	}
	if turn == nil {
		respond.JSON(w, http.StatusOK, management.AccountReply{Account: m.configView(cfg, a)})
		return
	}
	var saved cred.Switch
	if m.TurnOff != nil {
		saved, err = m.turnConfigured(cfg, a, *turn, pauseRevision)
		if errors.Is(err, cred.ErrConflict) {
			writeCredError(w, err)
			return
		}
		if err != nil {
			respond.Error(w, http.StatusInternalServerError, "internal", fmt.Sprintf("account %q could not be changed: %v", id, err))
			return
		}
	}
	if !turn.Off && m.state != nil {
		m.state.Unban(id)
	}
	respond.JSON(w, http.StatusOK, management.AccountReply{Account: m.configViewAt(cfg, a, saved)})
}

func (m *Management) patchConfigFields(w http.ResponseWriter, cfg *Config, id string, a route.Account, req map[string]json.RawMessage) *Config {
	if why := m.configFileOnly(); why != "" {
		respond.Error(w, http.StatusConflict, "in_config", fmt.Sprintf("account %q is set in core's config; %s", id, why))
		return nil
	}
	if _, sent := req["label"]; sent {
		respond.Error(w, http.StatusConflict, "conflict", fmt.Sprintf("account %q comes from the config file, where its ID is its name; it takes no label", id))
		return nil
	}
	probe := a
	for _, name := range slices.Sorted(maps.Keys(req)) {
		raw := req[name]
		if name == "api_key" {
			respond.Error(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("api_key cannot be changed here: account %q is set in the config, so its key changes only in the file", id))
			return nil
		}
		if name == "settings" {
			if m.Redactor == nil {
				respond.Error(w, http.StatusInternalServerError, "internal", "settings cannot be changed: core set no redactor for them")
				return nil
			}
			var obj map[string]json.RawMessage
			if string(raw) != "null" && (json.Unmarshal(raw, &obj) != nil || obj == nil) {
				respond.Error(w, http.StatusBadRequest, "invalid_request", "settings must be an object, or null for none")
				return nil
			}
			if err := m.restoreSettings(&probe, raw); err != nil {
				writeCredError(w, err)
				return nil
			}
			continue
		}
		set, ok := patchFields[name]
		if ok && (name == "only_for" || name == "not_for") {
			set = m.checkedNames(set)
		}
		if ok && set == nil {
			set = m.patchHeaders
		}
		if !ok {
			respond.Error(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("%q cannot be changed here: send disabled, settings or any of %s",
				name, strings.Join(slices.Sorted(maps.Keys(patchFields)), ", ")))
			return nil
		}
		if err := set(&probe, raw); err != nil {
			respond.Error(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("%s: %v", name, err))
			return nil
		}
	}
	if _, sent := req["quota_only"]; sent && !probe.QuotaOnly && m.readsOnlyQuota(a.Extension) {
		respond.Error(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf(
			"quota_only: account %q belongs to %s, which only reads quota, so it can only show its quota", id, a.Extension))
		return nil
	}
	if err := probe.Check(); err != nil {
		respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
		return nil
	}
	if err := m.movedSecrets(a, probe, a.Credential, configAccount, req); err != nil {
		writeCredError(w, err)
		return nil
	}
	before, err := accountFields(a)
	if err != nil {
		respond.Error(w, http.StatusInternalServerError, "internal", err.Error())
		return nil
	}
	now, err := accountFields(probe)
	if err != nil {
		respond.Error(w, http.StatusInternalServerError, "internal", err.Error())
		return nil
	}
	fields := map[string]json.RawMessage{}
	for name := range req {
		if !bytes.Equal(before[name], now[name]) {
			fields[name] = now[name]
		}
	}
	if len(fields) == 0 {
		return cfg
	}
	if m.EditConfigAccount == nil {
		m.stored(w, id)
		return nil
	}
	return m.EditConfigAccount(w, cfg, id, fields)
}

func accountFields(a route.Account) (map[string]json.RawMessage, error) {
	b, err := json.Marshal(a)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	err = json.Unmarshal(b, &fields)
	return fields, err
}

func (m *Management) configFileOnly() string {
	if m.ConfigFileOnly == nil {
		return ""
	}
	return m.ConfigFileOnly()
}

func (m *Management) restoreSettings(a *route.Account, sent json.RawMessage) error {
	if string(sent) == "null" {
		a.Settings = nil
		return nil
	}
	b, err := m.Redactor.RestoreSettings(sent, a.Settings)
	switch {
	case errors.Is(err, ErrStaleSecret):
		return fmt.Errorf("%w: settings: a redacted value matches no secret the account's settings hold now; read the account again", cred.ErrConflict)
	case errors.Is(err, ErrSecretCopy):
		return fmt.Errorf("%w: %v", cred.ErrInvalid, err)
	case err != nil:
		return fmt.Errorf("%w: settings: a redacted value is where no secret goes; write the value itself there", cred.ErrInvalid)
	}
	a.Settings = b
	return nil
}

func (m *Management) remove(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !m.stored(w, id) {
		return
	}
	if err := m.creds.Remove(id); err != nil {
		writeCredError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (m *Management) refresh(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !m.stored(w, id) {
		return
	}
	rec, err := m.creds.Refresh(r.Context(), id)
	if err != nil {
		writeCredError(w, err)
		return
	}
	respond.JSON(w, http.StatusOK, management.AccountReply{Account: m.view(rec)})
}

func writeCredError(w http.ResponseWriter, err error) {
	if errors.Is(err, errSettingsChanged) {
		respond.Error(w, http.StatusConflict, "settings_changed", err.Error())
		return
	}
	e := credImportError(err)
	respond.JSON(w, e.Status, e.Body)
}
