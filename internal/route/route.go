package route

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/internal/contrib"
	"github.com/stdotwork/pluxy/internal/span"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type Config struct {
	Strategy                 string             `json:"strategy,omitempty"`
	MaxAttempts              int                `json:"max_attempts,omitempty"`
	MaxAccounts              int                `json:"max_accounts,omitempty"`
	MaxWaitMS                int64              `json:"max_wait_ms,omitempty"`
	RequestRetry             *int               `json:"request_retry,omitempty"`
	DisableCooling           bool               `json:"disable_cooling,omitempty"`
	TransientErrorCooldownMS int64              `json:"transient_error_cooldown_ms,omitempty"`
	NonstreamKeepaliveMS     *int64             `json:"nonstream_keepalive_ms,omitempty"`
	SessionAffinity          *AffinityConfig    `json:"session_affinity,omitempty"`
	ForceModelPrefix         bool               `json:"force_model_prefix,omitempty"`
	QuotaResponseMode        string             `json:"quota_response_mode,omitempty"`
	Explain                  *bool              `json:"explain,omitempty"`
	Timeouts                 *protocol.Timeouts `json:"timeouts,omitempty"`
	Chains                   map[string][]Step  `json:"chains,omitempty"`
	QuotaRefreshMS           *int64             `json:"quota_refresh_ms,omitempty"`
	PauseProviderAfter       *int               `json:"pause_provider_after,omitempty"`
	MaxProviderAttempts      *int               `json:"max_provider_attempts,omitempty"`
	FaultWait                time.Duration      `json:"-"`
}

const (
	QuotaRetryable  = "retryable"
	QuotaUsageLimit = "usage-limit"
)

const usageLimitMinReset = 5 * time.Minute

type AffinityConfig struct {
	Enabled *bool `json:"enabled,omitempty"`
	TTLMS   int64 `json:"ttl_ms,omitempty"`
}

const defaultAffinityTTL = time.Hour

const defaultNonstreamKeepalive = 15 * time.Second

func (c *Config) MaxWait() time.Duration {
	return time.Duration(c.MaxWaitMS) * time.Millisecond
}

func (c *Config) TransientErrorCooldown() time.Duration {
	if c.TransientErrorCooldownMS < 0 {
		return -1
	}
	return time.Duration(c.TransientErrorCooldownMS) * time.Millisecond
}

func (c *Config) NonstreamKeepalive() time.Duration {
	if c.NonstreamKeepaliveMS == nil {
		return defaultNonstreamKeepalive
	}
	return time.Duration(*c.NonstreamKeepaliveMS) * time.Millisecond
}

func (c *Config) AffinityOn() bool {
	return c.SessionAffinity == nil || c.SessionAffinity.Enabled == nil || *c.SessionAffinity.Enabled
}

func (c *Config) AffinityTTL() time.Duration {
	if c.SessionAffinity == nil || c.SessionAffinity.TTLMS == 0 {
		return defaultAffinityTTL
	}
	return time.Duration(c.SessionAffinity.TTLMS) * time.Millisecond
}

func (c *Config) Validate() error {
	if _, err := builtinStrategy(c.Strategy); err != nil {
		return err
	}
	if c.MaxAttempts < 0 || c.MaxAccounts < 0 || c.RequestRetry != nil && *c.RequestRetry < 0 ||
		c.PauseProviderAfter != nil && *c.PauseProviderAfter < 0 || c.MaxProviderAttempts != nil && *c.MaxProviderAttempts < 0 {
		return fmt.Errorf("routing limits must not be negative")
	}
	if _, err := span.FromMillis(c.MaxWaitMS); err != nil {
		return fmt.Errorf("routing.max_wait_ms: %w", err)
	}
	if c.TransientErrorCooldownMS >= 0 {
		if _, err := span.FromMillis(c.TransientErrorCooldownMS); err != nil {
			return fmt.Errorf("routing.transient_error_cooldown_ms: %w", err)
		}
	}
	if c.NonstreamKeepaliveMS != nil {
		if _, err := span.FromMillis(*c.NonstreamKeepaliveMS); err != nil {
			return fmt.Errorf("routing.nonstream_keepalive_ms: %w", err)
		}
	}
	if c.QuotaRefreshMS != nil {
		if _, err := span.FromMillis(*c.QuotaRefreshMS); err != nil {
			return fmt.Errorf("routing.quota_refresh_ms: %w", err)
		}
	}
	if c.SessionAffinity != nil {
		if _, err := span.FromMillis(c.SessionAffinity.TTLMS); err != nil {
			return fmt.Errorf("routing.session_affinity.ttl_ms: %w", err)
		}
	}
	switch c.QuotaResponseMode {
	case "", QuotaRetryable, QuotaUsageLimit:
	default:
		return fmt.Errorf("routing.quota_response_mode %q: want %q or %q", c.QuotaResponseMode, QuotaRetryable, QuotaUsageLimit)
	}
	if err := ValidateTimeouts("routing.timeouts", c.Timeouts); err != nil {
		return err
	}
	return ValidateChains(c.Chains)
}

func ValidateTimeouts(prefix string, t *protocol.Timeouts) error {
	if t == nil {
		return nil
	}
	for _, f := range []struct {
		name string
		v    *int64
	}{
		{"header_ms", t.HeaderMS},
		{"idle_ms", t.IdleMS},
		{"total_ms", t.TotalMS},
	} {
		if f.v != nil {
			if _, err := span.FromMillis(*f.v); err != nil {
				return fmt.Errorf("%s.%s: %w", prefix, f.name, err)
			}
		}
	}
	return nil
}

type Stream interface {
	Next() llm.Event
	Close()
}

type AttemptFunc func(ctx context.Context, extension string, account protocol.Account, req llm.Request) Stream

type Request struct {
	LLM           llm.Request
	Tenant        string
	Caller        Caller
	Session       string
	Parent        func() string
	Pin           string
	Prefer        string
	Endpoint      bool
	Count         bool
	AnyModel      bool
	Serves        func(extension, kind string) bool
	Only          string
	EveryKind     bool
	ReadOnly      bool
	Free          bool
	Once          bool
	Attempt       AttemptFunc
	Attempting    func(Attempt)
	Waiting       func()
	AttemptFailed func(llm.Tried)
}

func (r *Request) takes(a *Account) bool {
	return r.Serves == nil || r.Serves(a.Extension, a.kind())
}

type Attempt struct {
	CancelSpend        func() `json:"-"`
	SpendID            string
	PaidExtra          bool
	Account, Extension string
	Name               string
	Public             string
	Kind               string
	Settings           json.RawMessage
	Model              string
	Step               int
	ChainModel         string
	Why                string
	ReplyModel         string
	LastChance         bool
}

const (
	WhyPinned   = "pinned"
	WhySession  = "session"
	WhyOnly     = "only"
	WhyFirst    = "first"
	WhyOnlyFree = "only-free"
	WhyBackup   = "backup"
)

type Credentials interface {
	Credential(ctx context.Context, extension, accountID string) (*protocol.Credential, uint64, *llm.Error)
	Rejected(ctx context.Context, accountID string, version uint64) bool
}

type Router struct {
	LinkChanged  func(context.Context) bool
	SpendBlocked func(*Account, []string, time.Time) bool
	ReserveSpend func(context.Context, *Account, []string, llm.Request) (string, func(), string)

	cfg      Config
	attempt  AttemptFunc
	state    *State
	picker   *picker
	affinity *affinity
	ttl      time.Duration
	gen      uint64
	created  time.Time

	mu        sync.RWMutex
	accounts  []*Account
	known     []*Account
	creds     Credentials
	readings  Readings
	catalog   CatalogFunc
	catalogue CatalogueFunc
	lists     catalogs
	contrib   *contrib.Registry
	prices    map[string]usage.Rates
	routers   *Routers
	orders    orders
	hold      HoldFunc
	waiting   func() []WaitingAccount
	same      func(old, cur *Account) bool

	now           func() time.Time
	sleep         func(ctx context.Context, d time.Duration) error
	rand          func() float64
	beforeReserve func(account string)
}

func New(cfg Config, accounts []Account, attempt AttemptFunc, state *State) (*Router, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if state == nil {
		state = NewState()
	}
	r := &Router{cfg: cfg, attempt: attempt, state: state, gen: state.nextGen(), created: time.Now(), now: time.Now, sleep: sleepCtx, rand: rand.Float64}
	var err error
	if r.known, err = accountList(accounts, r.gen, state); err != nil {
		return nil, err
	}
	r.accounts = inService(r.known)
	if r.picker, err = newPicker(cfg.Strategy, r.accounts, state.rotation, r.gen); err != nil {
		return nil, err
	}
	if cfg.AffinityOn() {
		r.affinity, r.ttl = state.affinity, cfg.AffinityTTL()
	}
	return r, nil
}

func inService(accounts []*Account) []*Account {
	return slices.DeleteFunc(slices.Clone(accounts), func(a *Account) bool { return a.Held != "" || a.QuotaOnly })
}

func accountList(accounts []Account, gen uint64, state *State) ([]*Account, error) {
	var out []*Account
	seen := map[string]bool{}
	for i := range accounts {
		a := accounts[i]
		if a.ID == "" || seen[a.ID] {
			return nil, fmt.Errorf("account IDs must be set and unique (%q)", a.ID)
		}
		if err := a.checkNames(); err != nil {
			return nil, fmt.Errorf("account %q: %w", a.ID, err)
		}
		seen[a.ID] = true
		a.gen, a.rev = gen, state.revision(a.ID)
		a.upstream = upstreamOf(&a)
		a.pooled = a.hasPool()
		a.table = new(nameTable)
		out = append(out, &a)
	}
	state.knowUpstreams(out)
	return out, nil
}

func (r *Router) SetAccounts(accounts []Account, same func(old, cur *Account) bool) error {
	known, err := accountList(accounts, r.gen, r.state)
	if err != nil {
		return err
	}
	list := inService(known)
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, a := range known {
		a.rev = r.state.revision(a.ID)
	}
	old, cur := tracked(r.known), tracked(known)
	var changed, fresh []*Account
	kept := map[string]bool{}
	for _, a := range old {
		i := slices.IndexFunc(cur, func(b *Account) bool { return b.ID == a.ID })
		switch {
		case i < 0:
		case same != nil && !same(a, cur[i]):
			changed, fresh = append(changed, a), append(fresh, cur[i])
		default:
			kept[a.endpoint()] = true
		}
	}
	r.state.restart(changed, fresh, kept)
	r.accounts, r.known = list, known
	r.picker.setOrder(list)
	r.same = same
	r.lists.retain(known, changed, same == nil)
	for _, a := range old {
		if !slices.ContainsFunc(cur, func(b *Account) bool { return b.ID == a.ID }) {
			r.state.forget(a.ID)
		}
	}
	return nil
}

func tracked(accounts []*Account) []*Account {
	return slices.DeleteFunc(slices.Clone(accounts), func(a *Account) bool { return a.QuotaOnly || a.Held != "" && a.Held != HealthWaitingForHome })
}

func (r *Router) Tracked() []Account {
	r.mu.RLock()
	accounts := tracked(r.known)
	r.mu.RUnlock()
	out := make([]Account, len(accounts))
	for i, a := range accounts {
		out[i] = *a
	}
	return out
}

func (r *Router) Accounts() []Account {
	accounts, _ := r.snapshot()
	out := make([]Account, len(accounts))
	for i, a := range accounts {
		out[i] = *a
	}
	return out
}

func (r *Router) UsePrices(entered map[string]usage.Rates) { r.prices = entered }

func (r *Router) UseContributions(c *contrib.Registry) { r.contrib = c }

type WaitingAccount struct {
	ID, HomeID, Why, Fix string
}

func (r *Router) UseWaiting(f func() []WaitingAccount) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.waiting = f
}

func (r *Router) waitingFor(w Caller) []WaitingAccount {
	return slices.DeleteFunc(r.waitingAccounts(), func(a WaitingAccount) bool {
		return !w.listed(&Account{ID: a.ID, HomeID: a.HomeID, Lent: true})
	})
}

func (r *Router) waitingAccounts() []WaitingAccount {
	r.mu.RLock()
	f := r.waiting
	r.mu.RUnlock()
	if f == nil {
		return nil
	}
	return f()
}

func (r *Router) UseCredentials(c Credentials) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.creds = c
}

func (r *Router) snapshot() ([]*Account, Credentials) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.accounts, r.creds
}

func (r *Router) knownSnapshot() ([]*Account, Credentials) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.known, r.creds
}

func (r *Router) routed(accounts []*Account) []*Account {
	weighted := r.picker.strategy == StrategyWeighted
	return slices.DeleteFunc(slices.Clone(accounts), func(a *Account) bool { return a.QuotaOnly || weighted && a.weight() == 0 })
}

func (r *Router) onlyQuotaOnly() bool {
	known, _ := r.knownSnapshot()
	return len(known) > 0 && !slices.ContainsFunc(known, func(a *Account) bool { return !a.QuotaOnly })
}

func quotaOnly(accounts []*Account) []*Account {
	return slices.DeleteFunc(slices.Clone(accounts), func(a *Account) bool { return !a.QuotaOnly })
}

const ProviderAccountNotFound = "account_not_found"

type Reach int

const (
	NeverRouted Reach = iota
	RoutedOnceBack
	Routed
)

func (r *Router) Reach(account string) Reach {
	accounts, _ := r.knownSnapshot()
	for _, a := range r.routed(accounts) {
		switch {
		case a.ID != account && r.state.PublicID(a.ID) != account:
		case a.Held != "":
			return RoutedOnceBack
		default:
			return Routed
		}
	}
	return NeverRouted
}

func split(targets []target) (serving, held []target) {
	for _, t := range targets {
		if t.a.Held != "" {
			held = append(held, t)
		} else {
			serving = append(serving, t)
		}
	}
	return serving, held
}

func (r *Router) catalogFunc() CatalogFunc {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.catalog
}

func (r *Router) catalogueFunc() CatalogueFunc {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.catalogue
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Router) Generate(ctx context.Context, req Request) Stream {
	c := &call{r: r, ctx: ctx, req: req, conv: conversationOf(req.LLM)}
	c.pinnedTo, c.pinSession = c.sessionPin()
	if req.Session == "" && c.conv.key != "" {
		c.req.Session, c.derived = c.conv.key, true
	}
	return c
}

func (c *call) sessionPin() (account, session string) {
	pins := c.r.state.pins
	if c.req.Session == "" || pins.empty() {
		return "", ""
	}
	now, ttl := c.r.now(), c.r.cfg.AffinityTTL()
	session = c.req.Session
	account, ok := pins.touch(session, now, ttl)
	if !ok && c.req.Pin == "" {
		if session = c.parentSession(); session != "" {
			account, ok = pins.touch(session, now, ttl)
		}
	}
	if !ok || c.req.Pin != "" {
		return "", ""
	}
	return account, session
}

type call struct {
	r          *Router
	leftOut    []PlanLeftOut
	ctx        context.Context
	req        Request
	conv       conversation
	derived    bool
	parent     string
	parentDone bool
	pairs      []uint64
	pairsDone  bool

	started   bool
	final     *llm.Event
	cur       Stream
	at        target
	seq       uint64
	tried     []triedAttempt
	steps     []Step
	chain     bool
	standIn   bool
	name      string
	capable   []target
	held      []target
	aside     []target
	quotaOnly []target
	ended     bool

	creds   Credentials
	renewed map[string]bool
	vm      VirtualModel
	vmName  string
	starts  []poolStart

	failedUpstream map[string]bool
	cuts           map[string]cut

	pinnedTo   string
	pinSession string
	pinAcct    *Account
	pinMissed  bool
	answer     routerAnswer
}

func (c *call) Next() llm.Event {
	if !c.started {
		c.started = true
		ev := c.route()
		if c.cur == nil {
			c.final = &ev
		}
		return ev
	}
	if c.final != nil {
		return *c.final
	}
	ev := c.cur.Next()
	if ev.Terminal() && !c.ended {
		c.virtualEnded(ev.Error)
		if ev.Type == llm.EventFinish {
			c.r.state.success(c.at.a, c.at.model, c.seq, c.r.now())
		} else if c.checkBorrowedLink(c.at.a) == nil {
			c.upstreamOutcome(c.at.a, c.seq, ev.Error)
			if !c.at.a.Lent || !credentialRefused(ev.Error) {
				c.r.failure(c.at.a, c.at.model, c.seq, ev.Error, c.r.cfg.TransientErrorCooldown())
			}
			ev.Error = c.finalError(ev.Error)
		}
		c.release()
	}
	return ev
}

func (c *call) Close() {
	if c.cur != nil {
		c.cur.Close()
		c.release()
	}
}

func (c *call) release() {
	if !c.ended {
		c.ended = true
		c.r.state.end(c.at.a, c.seq)
	}
}

func (c *call) anyModel() bool {
	return c.req.AnyModel && c.req.LLM.Model == ""
}

func (c *call) route() llm.Event {
	unpinned := c.req
	s := newSearch(c)
	ev := s.start()
	if c.pinMissed {
		*c = call{r: c.r, ctx: c.ctx, req: unpinned, conv: c.conv, derived: c.derived, started: true, answer: c.answer}
		ev = s.start()
	}
	if s.resumeAfterLease(ev) {
		c.virtualEnded(ev.Error)
		*c = call{r: c.r, ctx: c.ctx, req: c.req, conv: c.conv, derived: c.derived, started: true, answer: c.answer, tried: c.tried, renewed: c.renewed,
			pinnedTo: c.pinnedTo, pinSession: c.pinSession}
		ev = s.start()
	}
	if c.cur == nil {
		ev = s.leftToThePerson(ev)
		c.virtualEnded(ev.Error)
	}
	if ev.Type == llm.EventError && c.cur == nil {
		ev.Error = c.explained(c.finalError(ev.Error))
		if x := c.exhausted(ev.Error); x != nil {
			e := *ev.Error
			e.Exhausted = x
			ev.Error = &e
		}
		if note := c.limitNote(ev.Error); note != "" {
			e := *ev.Error
			e.Message += note
			ev.Error = &e
		}
		if c.pinnedTo != "" {
			e := *ev.Error
			e.Message += c.pinNote()
			ev.Error = &e
		}
	}
	return ev
}

func (c *call) limitNote(e *llm.Error) string {
	if e.Code != llm.CodeRateLimit {
		return ""
	}
	now := c.r.now()
	var soonest time.Time
	for _, t := range c.capable {
		if c.r.state.IsBanned(t.a.ID) {
			continue
		}
		reset := c.r.state.modelLimitReset(t.a.ID, t.model, now)
		if reset.IsZero() {
			return ""
		}
		if soonest.IsZero() || reset.Before(soonest) {
			soonest = reset
		}
	}
	if soonest.IsZero() {
		return ""
	}
	return fmt.Sprintf(" (the provider says the limit on model %q resets in %s)", c.req.LLM.Model, llm.WholeSeconds(soonest.Sub(now)))
}

func (c *call) pinNote() string {
	return fmt.Sprintf("; session %q is pinned to account %q: unpin it with the agent tool unpin_session or with pluxy session unpin %q",
		c.pinSession, c.r.state.PublicID(c.pinnedTo), c.pinSession)
}

func (c *call) missPin() llm.Event {
	if c.ctx.Err() != nil {
		return errorEvent(&llm.Error{Code: llm.CodeCancelled, Message: "the request was cancelled"})
	}
	c.pinMissed = true
	return errorEvent(&llm.Error{Code: llm.CodeNotFound, Message: "the session's pin does not cover this request", ProviderCode: "model_not_found"})
}

func (c *call) pinServes(steps []Step, eligible []*Account, served map[string][]string) bool {
	a := c.pinAcct
	use := useView
	if slices.Contains(eligible, a) {
		if c.r.pinServes(a, steps, served[a.ID]) {
			return true
		}
		use = useWake
	}
	return c.r.pinServes(a, steps, c.r.servedAfter(c.ctx, use, []*Account{a}, c.creds, c.r.catalogFunc())[a.ID])
}

func (r *Router) pinServes(a *Account, steps []Step, list []string) bool {
	return len(r.targets(steps, []*Account{a}, map[string][]string{a.ID: list})) > 0
}

func (c *call) setTargets(accounts []*Account, served map[string][]string) {
	var all []target
	all, c.aside = c.r.targetsAside(c.steps, accounts, served)
	c.capable, c.held = split(all)
}

func (c *call) wantLeases() {
	creds, ok := c.creds.(interface{ LeaseWanted(accountID string) })
	if !ok {
		return
	}
	for _, t := range c.held {
		if t.a.Held == HealthWaitingForHome {
			creds.LeaseWanted(t.a.ID)
		}
	}
}

func (s *search) resumeAfterLease(ev llm.Event) bool {
	c := s.c
	if s.attemptsSpent() || c.cur != nil || ev.Error == nil || ev.Error.ProviderCode != providerWaitingForHome || c.req.Once {
		return false
	}
	creds, ok := c.creds.(interface {
		AwaitLease(ctx context.Context, accountIDs []string) bool
	})
	if !ok {
		return false
	}
	var ids []string
	for id := range s.awaiting {
		if !c.renewed[id] {
			ids = append(ids, id)
		}
	}
	for _, t := range c.held {
		if t.a.Held == HealthWaitingForHome {
			ids = append(ids, t.a.ID)
		}
	}
	if len(ids) == 0 || !creds.AwaitLease(c.ctx, ids) {
		return false
	}
	for _, id := range ids {
		if key, ok := s.awaiting[id]; ok {
			delete(s.awaiting, id)
			delete(s.tried, key)
		}
	}
	return true
}

func (c *call) quotaOutUntil(e *llm.Error, now time.Time) (reset time.Time, window int64, cause *llm.Error, provider string, ok bool) {
	if e == nil || len(c.capable) == 0 ||
		e.Code != llm.CodeQuota && e.Code != llm.CodeRateLimit && e.Status != http.StatusTooManyRequests {
		return
	}
	r := c.r
	serving := false
	for _, t := range c.capable {
		if r.state.IsBanned(t.a.ID) {
			continue
		}
		until, w, why, out := r.state.quotaOut(t.a, t.model, now)
		if !out {
			return time.Time{}, 0, nil, "", false
		}
		if reset.IsZero() || until.Before(reset) {
			reset, window, cause = until, w, why
		}
		if !serving {
			provider, serving = t.a.Extension, true
		} else if t.a.Extension != provider {
			provider = ""
		}
	}
	return reset, window, cause, provider, serving
}

func (c *call) finalError(e *llm.Error) *llm.Error {
	if u := c.usageLimit(e); u != nil {
		e = u
	}
	if e == nil || c.req.Pin == "" || len(c.capable)+len(c.held) == 0 {
		return e
	}
	x := *e
	x.PinnedAccount = c.r.state.PublicID(c.req.Pin)
	return &x
}

func (c *call) usageLimit(e *llm.Error) *llm.Error {
	r := c.r
	if r.cfg.QuotaResponseMode == QuotaRetryable {
		return nil
	}
	now := r.now()
	reset, window, cause, provider, ok := c.quotaOutUntil(e, now)
	if !ok {
		return nil
	}
	wait := (reset.Sub(now) + time.Millisecond - 1).Milliseconds()
	if reset.Sub(now) <= usageLimitMinReset {
		x := *e
		x.QuotaResetsAt, x.RetryAfterMS = reset, wait
		return &x
	}
	if e.ProviderCode == "model_cooldown" && cause != nil {
		e = cause
	}
	if i := strings.LastIndexByte(provider, '/'); i >= 0 {
		provider = provider[i+1:]
	}
	u := &llm.UsageLimit{Model: c.req.LLM.Model, Pinned: c.req.Pin != "", Provider: provider, ResetsAt: reset, WindowMinutes: window,
		LastError: errorSummary(e), At: now}
	if e.ProviderCode == providerPaidUsage {
		u.Until = "To go on with paid extra usage until then, turn on spend_paid_usage for the account"
	}
	if u.Until == "" && keptForOthers(c.held) {
		u.Until = "Accounts kept for other tools or keys were not used"
	}
	return &llm.Error{Code: llm.CodeQuota, Status: http.StatusTooManyRequests, ProviderCode: "usage_limit_reached",
		Message: u.Message(), Scope: llm.ScopeCredential, RetryAfterMS: wait, QuotaResetsAt: reset, UsageLimit: u}
}

func errorSummary(e *llm.Error) string {
	code, msg := e.ProviderCode, e.Message
	var b struct {
		Error               json.RawMessage
		Code, Type, Message json.RawMessage
		Response            struct{ Error json.RawMessage }
	}
	if json.Unmarshal(e.Raw, &b) == nil {
		if len(b.Error) == 0 {
			b.Error = b.Response.Error
		}
		var c, m string
		if len(b.Error) > 0 {
			var o struct{ Code, Type, Message json.RawMessage }
			if json.Unmarshal(b.Error, &o) == nil {
				c, m = cmp.Or(jsonText(o.Code), jsonText(o.Type)), jsonText(o.Message)
			} else {
				m = jsonText(b.Error)
			}
		}
		if c == "" && m == "" {
			c, m = cmp.Or(jsonText(b.Code), jsonText(b.Type)), jsonText(b.Message)
		}
		if c != "" || m != "" {
			code, msg = c, m
		}
	}
	s := msg
	switch {
	case code != "" && msg == "":
		s = code
	case code != "" && !strings.Contains(strings.ToLower(msg), strings.ToLower(code)):
		s = code + ": " + msg
	}
	return sanitizeSummary(s)
}

func jsonText(v json.RawMessage) string {
	var s string
	if json.Unmarshal(v, &s) == nil {
		return strings.TrimSpace(s)
	}
	var x any
	if json.Unmarshal(v, &x) == nil {
		switch x.(type) {
		case float64, bool:
			return strings.TrimSpace(string(v))
		}
	}
	return ""
}

func (c *call) choose(cands []target, now time.Time) (chosen target, why string) {
	r := c.r
	if c.req.Pin != "" {
		why = WhyPinned
	}
	if r.affinity != nil && c.req.Session != "" {
		if t, ok := c.affinityTarget(cands, now); ok && !c.planReopened(cands, t) {
			c.startAt(t)
			return t, cmp.Or(why, WhySession)
		}
	}
	step := cands[0].step
	best, models, top := topTier(cands, step)
	for _, a := range best {
		if a.pooled {
			models[a] = cands[c.nextMember(cands, step, a)].model
		}
	}
	key := c.rotationKey(step)
	var a *Account
	decided := ""
	if s := r.strategy(); s != nil && len(best) > 1 {
		if a = c.strategyPick(s, key, step, best, now); a != nil {
			decided = s.Name()
		}
	}
	if a == nil {
		a = r.picker.pick(key, best, r.state.activeCount, r.state.ranker(models), now)
	}
	i := c.member(cands, step, a)
	w := r.whyChosen(c.capable, step, top, len(best))
	if decided != "" && w == r.picker.strategy {
		w = decided
	}
	return cands[i], cmp.Or(why, w)
}

func (c *call) planReopened(cands []target, bound target) bool {
	return c.vm == nil && bound.a.kind() == protocol.CredentialAPIKey && slices.ContainsFunc(cands, func(t target) bool {
		return t.step < bound.step && t.a.kind() != protocol.CredentialAPIKey
	})
}

func topTier(cands []target, step int) (best []*Account, models map[*Account]string, top int) {
	first := true
	for _, t := range cands {
		if t.step == step && (first || t.a.Priority > top) {
			top, first = t.a.Priority, false
		}
	}
	models = map[*Account]string{}
	for _, t := range cands {
		if t.step == step && t.a.Priority == top && !slices.Contains(best, t.a) {
			best = append(best, t.a)
			models[t.a] = t.model
		}
	}
	return best, models, top
}

func (r *Router) whyChosen(capable []target, step, chosen, n int) string {
	serving := stepTargetsOf(capable, step)
	top, accounts, inTop := serving[0].a.Priority, 0, 0
	for i, t := range serving {
		if !repeatsAccount(serving, i) {
			accounts++
			top = max(top, t.a.Priority)
		}
	}
	if accounts == 1 {
		return WhyOnly
	}
	for i, t := range serving {
		if t.a.Priority == top && !repeatsAccount(serving, i) {
			inTop++
		}
	}
	switch {
	case chosen < top:
		return WhyBackup
	case inTop == 1:
		return WhyFirst
	case n == 1:
		return WhyOnlyFree
	}
	return r.picker.strategy
}

func (c *call) rotationKey(step int) string {
	if c.vm != nil {
		return c.steps[step].Model
	}
	return rotationKey(c.name, c.chain, step)
}

func (c *call) pinned(a *Account) bool {
	return a.ID == c.req.Pin || c.r.state.PublicID(a.ID) == c.req.Pin
}

func (c *call) prefers(a *Account) bool {
	return a.ID == c.req.Prefer || c.r.state.PublicID(a.ID) == c.req.Prefer
}

func (c *call) affinityKey() affinityKey {
	return affinityKey{tenant: c.req.Tenant, model: c.name, session: c.req.Session}
}

func (c *call) continuationPairs() []uint64 {
	if !c.pairsDone {
		c.pairsDone = true
		c.pairs = pairs(c.conv, maxContinuationPairs)
	}
	return c.pairs
}

func (c *call) parentSession() string {
	if !c.parentDone {
		c.parentDone = true
		if c.req.Parent != nil {
			c.parent = c.req.Parent()
		}
	}
	return c.parent
}

func matchCandidate(cands []target, b binding) (target, bool) {
	for _, t := range cands {
		if t.a.ID == b.account && t.upstream == b.model {
			return t, true
		}
	}
	return target{}, false
}

func (c *call) affinityTarget(cands []target, now time.Time) (target, bool) {
	a := c.r.affinity
	if b, ok := a.lookup(c.affinityKey(), now); ok {
		if t, ok := matchCandidate(cands, b); ok {
			return t, true
		}
	}
	if p := c.parentSession(); p != "" {
		if b, ok := a.lookup(affinityKey{tenant: c.req.Tenant, model: c.name, session: p}, now); ok {
			if t, ok := matchCandidate(cands, b); ok {
				return t, true
			}
		}
	}
	if c.derived && c.conv.hasOpening {
		if b, ok := a.lookupOpening(openingKey{tenant: c.req.Tenant, model: c.name, opening: c.conv.opening}, now); ok {
			if t, ok := matchCandidate(cands, b); ok {
				return t, true
			}
		}
	}
	if sess, ok := a.continued(c.req.Tenant, c.name, c.conv.sys, c.continuationPairs(), now); ok {
		if b, ok := a.lookup(affinityKey{tenant: c.req.Tenant, model: c.name, session: sess}, now); ok {
			if t, ok := matchCandidate(cands, b); ok {
				return t, true
			}
		}
	}
	return target{}, false
}

type result int

const (
	replied result = iota
	failed
	lostUnpaid
	signInRenewed
	noSignIn
	notSent
)

type outcome struct {
	result
	ev llm.Event
}

func (c *call) checkBorrowedLink(a *Account) *llm.Error {
	if !a.Lent || c.r.LinkChanged == nil || !c.r.LinkChanged(c.ctx) {
		return nil
	}
	return &llm.Error{Code: llm.CodeUnavailable, Status: http.StatusServiceUnavailable, Scope: llm.ScopeRequest,
		Message: "The link to your home changed during this request. Try again."}
}

func (c *call) try(t target, seq uint64, spendID string, cancelSpend func(), why string, lastChance bool) outcome {
	r, a := c.r, t.a
	if c.req.Attempting != nil {
		var chainModel string
		if c.chain && c.steps[t.step].Model != c.req.LLM.Model {
			chainModel = c.steps[t.step].Model
		}
		c.req.Attempting(Attempt{CancelSpend: cancelSpend, SpendID: spendID, PaidExtra: r.state.PaidExtra(a, t.model, r.now()), Account: a.ID, Name: cmp.Or(a.Name, a.ID), Extension: a.Extension, Public: r.state.PublicID(a.ID), Kind: a.kind(), Settings: a.Settings, Model: t.model, ReplyModel: t.reply, Step: c.stepNumber(t), ChainModel: chainModel, Why: why, LastChance: lastChance})
	}
	call := a.call()
	var version uint64
	if a.Managed {
		var e *llm.Error
		if c.creds == nil {
			e = &llm.Error{Code: llm.CodeUnavailable, Scope: llm.ScopeCredential, Message: "the account has no credential store"}
		} else {
			call.Credential, version, e = c.creds.Credential(c.ctx, a.Extension, a.ID)
		}
		if e != nil {
			if !a.Lent {
				r.failure(a, t.model, seq, e, r.cfg.TransientErrorCooldown())
			}
			if e.ProviderCode == providerWaitingForHome {
				return outcome{notSent, errorEvent(e)}
			}
			return outcome{noSignIn, errorEvent(e)}
		}
	}
	attempt := r.attempt
	if c.req.Attempt != nil {
		attempt = c.req.Attempt
	}
	req := SentAs(c.req.LLM, t.upstream)
	req.Caller = caller(a.Extension, c.req.Tenant)
	req.MayMoveOn = !lastChance
	var lost []llm.Loss
	if takesNoImages(r.inputModalities(a, t.upstream)) {
		if req, lost = withoutImages(req, t.upstream); len(lost) > 0 && req.DropPolicy == llm.DropReject {
			return outcome{notSent, errorEvent(refuseImages(t.upstream, lost))}
		}
	}
	if r.contrib != nil {
		at := contrib.Attempt{Account: a.ID, Public: r.state.PublicID(a.ID), Extension: a.Extension, Model: t.model, LLM: &req, Headers: maps.Clone(call.Headers)}
		if e := r.contrib.Attempt(c.ctx, &at); e != nil {
			return outcome{notSent, errorEvent(e)}
		}
		call.Headers = at.Headers
	}
	if e := c.checkBorrowedLink(a); e != nil {
		return outcome{noSignIn, errorEvent(e)}
	}
	began := r.now()
	s := attempt(c.ctx, a.Extension, call, req)
	ev := s.Next()
	if ev.Type == llm.EventError {
		s.Close()
		result := failed
		if ev.Error.ProviderCode == llm.ProviderConnectionLost && c.unpaid(t) {
			result, ev.Error = lostUnpaid, unpaidLoss(ev.Error)
		}
		if e := c.checkBorrowedLink(a); e != nil {
			if credentialRefused(ev.Error) {
				ev = errorEvent(e)
			}
			return outcome{result, ev}
		}
		transient := r.cfg.TransientErrorCooldown()
		if neverConnected(ev.Error) && r.now().Sub(began) <= quickDialFailure {
			if transient == 0 {
				transient = noConnectionCooldown
			}
		} else {
			c.upstreamOutcome(a, seq, ev.Error)
		}
		if _, asked := c.renewed[a.ID]; a.Managed && c.creds != nil && credentialRefused(ev.Error) && !asked {
			if c.renewed == nil {
				c.renewed = map[string]bool{}
			}
			c.renewed[a.ID] = c.creds.Rejected(c.ctx, a.ID, version)
			if c.renewed[a.ID] {
				return outcome{signInRenewed, ev}
			}
		}
		if a.Lent && credentialRefused(ev.Error) {
			return outcome{failed, errorEvent(WaitingForHomeError("the provider refused the account's token and your home has not sent a new sign-in; waiting for your home to send one"))}
		}
		r.failure(a, t.model, seq, c.memberFailure(t, ev.Error), transient)
		return outcome{result, ev}
	}
	ev = withLosses(ev, lost)
	c.upstreamOutcome(a, seq, nil)
	r.state.served(a.ID, r.now())
	c.cur, c.at, c.seq = s, t, seq
	c.req.LLM = llm.Request{Model: c.req.LLM.Model}
	c.req.Parent = nil
	if r.affinity != nil && !c.req.Count {
		if c.req.Session != "" {
			r.affinity.bind(c.affinityKey(), a, t.upstream, c.conv.sys, c.conv.tail, c.conv.hasTail, r.now(), r.ttl)
		} else if c.conv.hasOpening {
			r.affinity.recordOpening(openingKey{tenant: c.req.Tenant, model: c.name, opening: c.conv.opening}, a, t.upstream, r.now(), r.ttl)
		}
	}
	c.conv.items = nil
	c.conv.seq = nil
	c.pairs = nil
	if ev.Terminal() {
		c.r.state.success(a, t.model, seq, r.now())
		c.release()
	}
	return outcome{replied, ev}
}

const roundRateLimitFloor = 10 * time.Second

type standing struct {
	banned, probe bool
	busy          bool
	until         time.Time
	reason        *llm.Error
}

func (r *Router) standing(t target, now time.Time, request bool) standing {
	var st standing
	if request {
		st.banned = r.state.heldByBan(t.a.ID, now)
	} else {
		st.banned, st.probe = r.state.wouldHoldByBan(t.a.ID, now)
	}
	if st.banned {
		return st
	}
	st.until, st.reason, st.busy = r.state.availability(t.a, t.model, now)
	if !request && st.until.IsZero() {
		st.probe = st.probe || r.state.passing(t.a, t.model, now)
	}
	return st
}

func (st standing) free() bool { return !st.banned && !st.busy && st.until.IsZero() }

func (r *Router) cooling(a *Account) bool {
	if a.DisableCooling != nil {
		return !*a.DisableCooling
	}
	return !r.cfg.DisableCooling
}

func (r *Router) failure(a *Account, model string, seq uint64, e *llm.Error, transient time.Duration) {
	if (e == nil || e.Code != llm.CodeAccountClosed) && !r.cooling(a) {
		return
	}
	r.state.failure(a, model, seq, e, r.now(), transient)
}

func (c *call) searchGoesOn(e *llm.Error) bool {
	return c.req.ReadOnly && e.Scope != llm.ScopeRequest && e.Code != llm.CodeCancelled
}

func MayHaveRun(e *llm.Error) bool {
	if e == nil || e.ProviderCode == providerWaitingForHome || e.Status >= 400 && e.Status < 500 {
		return false
	}
	switch e.Code {
	case llm.CodeInvalidRequest, llm.CodeAuth, llm.CodePermission, llm.CodeAccountClosed, llm.CodeNotFound,
		llm.CodeRateLimit, llm.CodeQuota, llm.CodeUnsupported, llm.CodeExtensionUnavailable:
		return false
	case llm.CodeExtensionTimeout, llm.CodeExtensionCrashed, llm.CodeExtensionProtocol, llm.CodeInternal:
		return true
	}
	return e.Status >= 500 || !e.Retryable
}

func retrySafe(e *llm.Error) bool {
	if e == nil || !e.Retryable {
		return false
	}
	if e.Code == llm.CodeAccountClosed {
		return e.Scope != llm.ScopeRequest
	}
	if e.Code == llm.CodeUnsupported {
		return e.Scope != "" && e.Scope != llm.ScopeRequest
	}
	kind, _, _, _, _ := classify(e)
	return kind != ""
}

func credentialRefused(e *llm.Error) bool {
	return e != nil && e.Code == llm.CodeAuth && (e.Scope == "" || e.Scope == llm.ScopeCredential)
}

func outOfCredit(e *llm.Error) bool {
	return e != nil && e.Code == llm.CodeQuota && (e.Scope == llm.ScopeCredential || e.ProviderCode == "insufficient_quota") && e.RetryAfterMS == 0 && e.Message != "" && e.ProviderCode != providerPaidUsage
}

func accountScope(pinned bool) string {
	if pinned {
		return "the pinned account"
	}
	return "every account"
}

func coolingError(model string, wait time.Duration, reason *llm.Error, pinned bool) *llm.Error {
	if reason != nil && reason.ProviderCode == ProviderPaused {
		paused := *reason
		return &paused
	}
	if wait <= 0 {
		wait = time.Second
	}
	if outOfCredit(reason) {
		return &llm.Error{Code: llm.CodeQuota, Status: http.StatusTooManyRequests, ProviderCode: "model_cooldown",
			Message:      fmt.Sprintf("%s for model %q has run out of credit. The provider said: %s", accountScope(pinned), model, reason.Message),
			RetryAfterMS: (wait + time.Millisecond - 1).Milliseconds()}
	}
	what := "is cooling down"
	if reason != nil && reason.ProviderCode == providerPaidUsage {
		what = "has its plan limits used up and spend_paid_usage off"
	}
	e := &llm.Error{
		Code:         llm.CodeRateLimit,
		Status:       429,
		ProviderCode: "model_cooldown",
		Message:      fmt.Sprintf("%s for model %q %s; try again in %s", accountScope(pinned), model, what, llm.WholeSeconds(wait)),
		RetryAfterMS: (wait + time.Millisecond - 1).Milliseconds(),
	}
	if reason == nil {
		return e
	}
	if !accepted(reason) {
		e.Message = fmt.Sprintf("%s (last error: %s)", e.Message, pauseCause(reason))
	}
	switch reason.Code {
	case llm.CodeQuota:
		e.Code = llm.CodeQuota
	case llm.CodeUpstream, llm.CodeUnavailable, llm.CodeExtensionTimeout:
		e.Code, e.Status = llm.CodeUnavailable, http.StatusServiceUnavailable
	}
	return e
}

const (
	maxServedNamed  = 8
	maxLeftOutNamed = 3
)

func (r *Router) namedOut(steps []Step, accounts []*Account, served map[string][]string) []PlanLeftOut {
	var drops []dropped
	type inStep struct {
		account *Account
		step    int
	}
	outside := map[inStep]bool{}
	r.targetsWhy(steps, accounts, served, func(d dropped) {
		switch d.Reason {
		case DropNotInStep:
			outside[inStep{d.a, d.step}] = true
		case MissExcluded, MissAlias, MissPrefix:
			drops = append(drops, d)
		}
	})
	drops = slices.DeleteFunc(drops, func(d dropped) bool { return outside[inStep{d.a, d.step}] })
	return r.droppedLeftOut(drops, nil, func(target) int { return 0 })
}

func pinnedWaiting(waiting []WaitingAccount, pin string, state *State) (WaitingAccount, bool) {
	for _, w := range waiting {
		if w.ID == pin || state.PublicID(w.ID) == pin {
			return w, true
		}
	}
	return WaitingAccount{}, false
}

func waitingWhy(w WaitingAccount) string {
	return fmt.Sprintf("it waits for its provider: %s; %s", w.Why, w.Fix)
}

func (r *Router) notServed(ctx context.Context, caller Caller, model string, leftOut []PlanLeftOut, waiting []WaitingAccount) string {
	msg := fmt.Sprintf("no account serves model %q", model)
	if caller.limited() {
		msg = fmt.Sprintf("no account this key may use serves model %q", model)
	}
	var why []string
	for _, w := range waiting[:min(len(waiting), maxLeftOutNamed)] {
		why = append(why, fmt.Sprintf("account %s waits for its provider: %s; %s", w.ID, w.Why, w.Fix))
	}
	if more := len(waiting) - maxLeftOutNamed; more > 0 {
		why = append(why, fmt.Sprintf("%d more accounts wait for their providers", more))
	}
	for _, l := range leftOut[:min(len(leftOut), maxLeftOutNamed)] {
		why = append(why, fmt.Sprintf("account %s: %s", l.Account, l.Why))
	}
	if more := len(leftOut) - maxLeftOutNamed; more > 0 {
		why = append(why, fmt.Sprintf("%d more (pluxy route %q shows them)", more, model))
	}
	if len(why) > 0 {
		msg += " (" + strings.Join(why, "; ") + ")"
	}
	var names []string
	for _, m := range r.servedModels(ctx, caller, useNoWait, false) {
		names = append(names, m.ID)
	}
	switch {
	case len(names) == 0 && (len(leftOut) > 0 || len(waiting) > 0):
		return msg + "."
	case len(names) == 0 && r.onlyQuotaOnly():
		return msg + ". pluxy serves no models yet: every account only shows its quota and takes no requests, so add one that does."
	case len(names) == 0:
		return msg + ". pluxy serves no models yet: add an account first."
	}
	more := ""
	if len(names) > maxServedNamed {
		more = fmt.Sprintf(" and %d more (pluxy model list shows them all)", len(names)-maxServedNamed)
		names = names[:maxServedNamed]
	}
	return fmt.Sprintf("%s. pluxy serves: %s%s. Set the tool's model to one of them, or add a model alias to an account so that %q goes to one of them.",
		msg, strings.Join(names, ", "), more, model)
}

func heldMessage(held []target, model, pin string) string {
	state := held[0].a.Held
	for _, t := range held[1:] {
		if t.a.Held != state {
			state = ""
		}
	}
	verb := "is turned off or needs a new sign-in"
	if state == "" && slices.ContainsFunc(held, func(t target) bool { return t.a.Held == HealthWaitingForHome }) {
		verb = "is waiting for your home to send a new sign-in, or is turned off or needs a new sign-in"
	}
	switch state {
	case HealthDisabled:
		verb = "is turned off"
	case HealthNeedsLogin:
		verb = "needs a new sign-in"
	case HealthWaitingForHome:
		verb = "is waiting for your home to send a new sign-in"
	case HealthBanned:
		verb = "was closed or put on hold by its provider"
	case HeldForOthers:
		verb = "is kept for other tools or keys (only_for and not_for, on the account)"
	}
	switch {
	case pin != "" && model == "":
		return fmt.Sprintf("account %q %s", pin, verb)
	case pin != "":
		return fmt.Sprintf("account %q cannot serve model %q: it %s", pin, model, verb)
	case model == "":
		return "no account can take the request: every account " + verb
	}
	return fmt.Sprintf("no account can serve model %q: every account that serves it %s", model, verb)
}

func (c *call) banned() *llm.Error {
	var reason *llm.Error
	var retry time.Time
	signedOut := true
	for _, t := range c.capable {
		e, class, check := c.r.state.banReason(t.a.ID)
		if e == nil {
			return nil
		}
		if reason == nil || signedOut && class != outSignIn {
			reason = e
		}
		signedOut = signedOut && class == outSignIn
		if !check.IsZero() && (retry.IsZero() || check.Before(retry)) {
			retry = check
		}
	}
	if reason == nil {
		return nil
	}
	if signedOut {
		return signedOutError(c.req.LLM.Model, c.req.Pin, retry, c.r.now())
	}
	return refusedError(c.req.LLM.Model, c.req.Pin, reason, retry, c.r.now())
}

func refusedError(model, pin string, reason *llm.Error, check, now time.Time) *llm.Error {
	msg := noAccountServes(model, pin) + ": pluxy took out every account that serves it, because the provider kept refusing them"
	if pin != "" {
		msg = noAccountServes(model, pin) + ": pluxy took it out, because its provider kept refusing it"
	}
	msg += "; fix it with the provider, then run pluxy account enable"
	if left := TimeLeft(check, now); left > 0 {
		msg += fmt.Sprintf(" (pluxy checks again in %s)", llm.WholeSeconds(left))
	}
	if reason.Message != "" {
		msg += ". The provider said: " + reason.Message
	}
	e := *reason
	e.Message, e.Raw = msg, nil
	return &e
}

func noAccountServes(model, pin string) string {
	who, what := "no account can ", "take the request"
	if pin != "" {
		who = fmt.Sprintf("account %q cannot ", pin)
	}
	if model != "" {
		what = fmt.Sprintf("serve model %q", model)
	}
	return who + what
}

func (c *call) modelRefused(next, now time.Time) *llm.Error {
	var refusal *llm.Error
	for _, t := range c.capable {
		until, reason, _ := c.r.state.availability(t.a, t.model, now)
		if c.r.state.IsBanned(t.a.ID) {
			continue
		}
		if until.IsZero() || !lacksModel(reason) {
			return nil
		}
		refusal = cmp.Or(refusal, reason)
	}
	if refusal == nil {
		return nil
	}
	e := *refusal
	e.Raw = nil
	e.Message += fmt.Sprintf(" (pluxy asks the provider again in %s)", llm.WholeSeconds(next.Sub(now)))
	return &e
}

const (
	providerWaitingForHome = "waiting_for_home"
	waitingForHomeRetry    = 10 * time.Second
)

func WaitingForHomeError(msg string) *llm.Error {
	return &llm.Error{Code: llm.CodeUnavailable, Scope: llm.ScopeCredential, Retryable: true, Status: http.StatusServiceUnavailable,
		ProviderCode: providerWaitingForHome, Message: msg, RetryAfterMS: waitingForHomeRetry.Milliseconds()}
}

func (c *call) keyRefused(e *llm.Error) *llm.Error {
	last, out := c.tried[len(c.tried)-1], *e
	out.Raw, out.Status, out.ProviderCode = nil, http.StatusServiceUnavailable, AccountSignedOut
	out.Message = fmt.Sprintf("The provider refused the sign-in or key that pluxy has for account %s (%s). Sign in to it again or enter a new key in pluxy; your tool's own key is fine. The provider said: %s",
		last.Account, last.Provider, e.Message)
	return &out
}

const AccountSignedOut = "account_signed_out"

func signedOutError(model, pin string, retry, now time.Time) *llm.Error {
	msg := noAccountServes(model, pin) + ": its provider refused the sign-in or key of every account that serves it"
	if pin != "" {
		msg = noAccountServes(model, pin) + ": its provider refused its sign-in or key"
	}
	msg += "; sign in again or enter a new key"
	if left := TimeLeft(retry, now); left > 0 {
		msg += fmt.Sprintf(" (pluxy tries again in %s)", llm.WholeSeconds(left))
	}
	return &llm.Error{Code: llm.CodeUnavailable, Status: http.StatusServiceUnavailable, ProviderCode: AccountSignedOut, Message: msg}
}

func (c *call) noAccountEvent(last, missing *llm.Error) llm.Event {
	if !c.req.Endpoint || last == nil || last.Code != llm.CodeUnsupported || last.Scope == "" || last.Scope == llm.ScopeRequest ||
		slices.Contains([]int{http.StatusBadRequest, http.StatusPaymentRequired, http.StatusTooManyRequests}, last.Status) || missingHere(last) {
		return errorEvent(last)
	}
	if missing != nil {
		return errorEvent(missing)
	}
	return errorEvent(&llm.Error{
		Code:         llm.CodeUnavailable,
		Status:       http.StatusServiceUnavailable,
		ProviderCode: "auth_not_found",
		Message:      "no auth available",
	})
}

func missingHere(e *llm.Error) bool {
	return e.Code == llm.CodeUnsupported && e.Scope != "" && e.Scope != llm.ScopeRequest &&
		(e.Status == http.StatusForbidden || e.Status == http.StatusNotFound)
}

func errorEvent(e *llm.Error) llm.Event {
	return llm.Event{Type: llm.EventError, Error: e}
}
