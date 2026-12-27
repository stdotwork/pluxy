package main

import (
	"cmp"
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/extensions/cache-keeper/windowstart"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	windowPiece    = "window-starts"
	windowTick     = time.Second
	accountsEvery  = 30 * time.Second
	startTimeout   = 2 * time.Minute
	startPrompt    = "Hi"
	startMaxTokens = 16
	healthOK       = "ok"
	rateLimitWait  = time.Minute
)

var notRouted = map[string]string{
	"needs_login":      "the account needs a new sign-in",
	"broken":           "the account cannot be used",
	"waiting_for_home": "the account waits for its home to send a new sign-in",
}

type windowHost interface {
	Accounts(ctx context.Context, provider string) ([]protocol.HostAccount, error)
	RefreshQuota(ctx context.Context, account string) (protocol.QuotaReading, error)
	AccountModels(ctx context.Context, account string) ([]protocol.AccountModel, error)
	Generate(ctx context.Context, c protocol.GenerateCall) (protocol.Generated, error)
}

type starter struct {
	now     func() time.Time
	planner *windowstart.Planner

	mu       sync.Mutex
	cfg      *windowstart.Config
	accounts []protocol.HostAccount
	listed   time.Time
	stale    bool
}

func newStarter(now func() time.Time) *starter {
	return &starter{now: now, planner: windowstart.NewPlanner(), cfg: &defaultSettings.windows}
}

func (s *starter) configure(c windowstart.Config) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !reflect.DeepEqual(*s.cfg, c) {
		s.cfg = &c
	}
}

func (s *starter) accountsChanged() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stale = true
}

func (s *starter) current(cfg *windowstart.Config) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cfg == s.cfg && !s.stale
}

func (s *starter) config() *windowstart.Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

func (s *starter) run(ctx context.Context, h windowHost) {
	t := time.NewTicker(windowTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.round(ctx, h)
		}
	}
}

func (s *starter) round(ctx context.Context, h windowHost) {
	cfg := s.config()
	if !cfg.On() {
		s.planner.Set(nil, nil, s.now())
		return
	}
	if s.listDue(s.now()) && !s.list(ctx, h) {
		return
	}
	s.planner.Set(cfg, s.refs(), s.now())
	if len(s.planner.Due(s.now())) == 0 {
		return
	}
	if !s.list(ctx, h) {
		return
	}
	s.planner.Set(cfg, s.refs(), s.now())
	for _, id := range s.planner.Due(s.now()) {
		a, ok := s.account(id)
		if !ok {
			continue
		}
		if ctx.Err() != nil || !s.current(cfg) || !s.start(ctx, h, a, cfg) {
			return
		}
	}
}

func (s *starter) listDue(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stale || s.listed.IsZero() || now.Sub(s.listed) >= accountsEvery
}

func (s *starter) list(ctx context.Context, h windowHost) bool {
	accounts, err := h.Accounts(ctx, "")
	if err != nil {
		if ctx.Err() == nil {
			logf("listing the accounts to start usage windows on: %v", err)
		}
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.accounts, s.listed, s.stale = accounts, s.now(), false
	return true
}

func (s *starter) refs() []windowstart.Ref {
	s.mu.Lock()
	defer s.mu.Unlock()
	var refs []windowstart.Ref
	for _, a := range s.accounts {
		if !a.Disabled && !a.QuotaOnly && notRouted[a.State] == "" {
			ref := windowstart.Ref{ID: a.ID, Extension: a.Provider}
			if a.Until != nil {
				ref.Until = *a.Until
			}
			refs = append(refs, ref)
		}
	}
	return refs
}

func (s *starter) account(id string) (protocol.HostAccount, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range s.accounts {
		if a.ID == id || a.PublicID != "" && a.PublicID == id {
			return a, true
		}
	}
	return protocol.HostAccount{}, false
}

func (s *starter) start(ctx context.Context, h windowHost, a protocol.HostAccount, cfg *windowstart.Config) bool {
	reading, err := h.RefreshQuota(ctx, a.ID)
	now := s.now()
	switch {
	case ctx.Err() != nil || !s.current(cfg):
		return false
	case hostCode(err) == llm.CodeUnsupported:
		s.planner.NoReading(a.ID, errText(err))
		return true
	case hostCode(err) == llm.CodeRateLimit:
		s.planner.Wait(a.ID, now.Add(retryAfter(err)))
		return true
	case err != nil:
		s.planner.ReadFailed(a.ID, errText(err), now)
		return true
	case reading.Quota == nil:
		s.planner.ReadFailed(a.ID, "the provider gave no usage reading", now)
		return true
	}
	health := windowstart.Health{OK: a.State == healthOK, Why: a.Reason}
	if a.Until != nil {
		health.Until = *a.Until
	}
	for _, f := range s.planner.Plan(a.ID, reading.Quota, health, now) {
		if ctx.Err() != nil || !s.current(cfg) || !s.fire(ctx, h, a.ID, f, cfg) {
			s.planner.Wait(a.ID, s.now())
			return false
		}
	}
	return true
}

func (s *starter) fire(ctx context.Context, h windowHost, account string, f windowstart.Fire, cfg *windowstart.Config) bool {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	model, fail := startModel(ctx, h, account, f)
	now := s.now()
	if ctx.Err() != nil || !s.current(cfg) || cfg.InHours(now).After(now) {
		return false
	}
	if fail != nil {
		s.planner.Done(account, f.Window.ID, "", fail, now)
		return true
	}
	maxTokens := startMaxTokens
	req := llm.Request{Model: model, Items: []llm.Item{{Type: llm.ItemMessage, Role: llm.RoleUser,
		Content: []llm.Part{{Type: llm.PartText, Text: startPrompt}}}}, Options: llm.Options{MaxOutputTokens: &maxTokens}}
	if _, err := h.Generate(ctx, protocol.GenerateCall{Account: account, Request: req}); err != nil {
		logf("account %s: window %s: the request with %s failed: %s", account, f.Window.ID, model, errText(err))
		fail = &windowstart.Failure{Message: errText(err), Hard: hardFailure(err)}
	} else {
		logf("account %s: sent the request that starts window %s, with %s", account, f.Window.ID, model)
	}
	s.planner.Done(account, f.Window.ID, model, fail, s.now())
	return true
}

func startModel(ctx context.Context, h windowHost, account string, f windowstart.Fire) (string, *windowstart.Failure) {
	models, err := h.AccountModels(ctx, account)
	if f.Model != "" {
		if err != nil {
			return f.Model, nil
		}
		return servedAs(models, f.Model), nil
	}
	if err != nil {
		logf("account %s: window %s: its models cannot be listed: %s", account, f.Window.ID, errText(err))
		return "", &windowstart.Failure{Message: "the account's models cannot be listed: " + errText(err)}
	}
	var ids []string
	served := map[string]string{}
	for _, m := range models {
		if !m.Excluded {
			ids = append(ids, m.ID)
			served[m.ID] = servedName(m)
		}
	}
	chosen := windowstart.ChooseModel(ids, f.Window.Models)
	if chosen == "" {
		logf("account %s: window %s: the account lists no model to start it with; set one in window_choices", account, f.Window.ID)
		return "", &windowstart.Failure{Message: "the account lists no model to start the window with; set one in window_choices", Hard: true}
	}
	return served[chosen], nil
}

func servedAs(models []protocol.AccountModel, model string) string {
	if slices.ContainsFunc(models, func(m protocol.AccountModel) bool { return slices.Contains(m.Names, model) }) {
		return model
	}
	if i := slices.IndexFunc(models, func(m protocol.AccountModel) bool { return m.ID == model }); i >= 0 {
		return servedName(models[i])
	}
	return model
}

func servedName(m protocol.AccountModel) string {
	if len(m.Names) == 0 || slices.Contains(m.Names, m.ID) {
		return m.ID
	}
	return m.Names[0]
}

func hostCode(err error) string {
	var le *llm.Error
	if errors.As(err, &le) {
		return le.Code
	}
	return ""
}

func retryAfter(err error) time.Duration {
	var le *llm.Error
	if errors.As(err, &le) && le.RetryAfterMS > 0 {
		return time.Duration(le.RetryAfterMS) * time.Millisecond
	}
	return rateLimitWait
}

func errText(err error) string {
	var le *llm.Error
	if errors.As(err, &le) {
		return le.Message
	}
	return err.Error()
}

func hardFailure(err error) bool {
	switch hostCode(err) {
	case llm.CodeAuth, llm.CodePermission, llm.CodeAccountClosed, llm.CodeNotFound, llm.CodeInvalidRequest, llm.CodeUnsupported, protocol.CodePermissionDenied:
		return true
	}
	return false
}

func (s *starter) piece(account string) protocol.List {
	now := s.now()
	cfg := s.config()
	one := func(title, detail, tone string) protocol.List {
		return protocol.List{Items: []protocol.ListItem{{Title: title, Detail: clip(detail, protocol.MaxPieceDetail), Tone: tone}}}
	}
	if !cfg.On() {
		return one("Starting usage windows is off", "Turn on \"Start usage windows early\" in this package's settings to start them.", protocol.ToneNeutral)
	}
	a, known := s.account(account)
	switch {
	case !known:
		return one("Waiting for the account list", "The account is not in the list this package read last; it is read again within 30 seconds.", protocol.ToneNeutral)
	case a.Disabled:
		return one("The account is turned off", "No usage window is started on an account that is turned off.", protocol.ToneNeutral)
	case a.QuotaOnly:
		return one("The account only shows its quota", "pluxy sends it no requests, so no usage window is started on it.", protocol.ToneNeutral)
	case notRouted[a.State] != "":
		why := ""
		if a.Reason != "" {
			why = " (" + a.Reason + ")"
		}
		return one("Not started: "+notRouted[a.State], "No usage window is started on it until core can send it requests again"+why+".", protocol.ToneWarn)
	case !cfg.AccountOn(a.ID, a.Provider):
		detail := "The package's window settings do not select this account or its provider."
		if cfg.Accounts[a.ID].Enabled != nil {
			detail = "The window_choices setting turns off early starts for this account. Account settings take priority over provider settings."
		} else if cfg.Extensions[a.Provider].Enabled != nil {
			detail = "The window_choices setting turns off early starts for this provider."
		}
		return one("Not in scope", detail, protocol.ToneNeutral)
	}
	v := s.planner.View(a.ID)
	switch {
	case v == nil || len(v.Windows) == 0 && v.Error == "" && !v.Read:
		return one("Waiting for the first usage reading", "Its usage windows show here once this package has read the account's usage.", protocol.ToneNeutral)
	case len(v.Windows) == 0 && v.Error != "":
		return one("No usage reading", v.Error, protocol.ToneWarn)
	case len(v.Windows) == 0 && cfg.Chosen:
		return one("No usage window to start", "The account's last usage reading shows no usage window this package starts.", protocol.ToneNeutral)
	case len(v.Windows) == 0:
		return one("No 5-hour usage window", "The account's last usage reading shows no 5-hour window, so none is started early.", protocol.ToneNeutral)
	}
	items := make([]protocol.ListItem, 0, len(v.Windows))
	for _, w := range v.Windows {
		items = append(items, windowItem(w, now))
	}
	return protocol.List{Items: items}
}

func windowItem(w windowstart.WindowView, now time.Time) protocol.ListItem {
	it := protocol.ListItem{Title: clip(cmp.Or(w.Label, w.ID), protocol.MaxPieceLabel)}
	next := func(prefix, suffix string) string {
		if w.Next == nil {
			return ""
		}
		return prefix + clock(*w.Next, now) + suffix
	}
	var parts []string
	switch w.State {
	case windowstart.StateRunning:
		it.Badge, it.Tone = "Running", protocol.ToneGood
		parts = append(parts, next("next start ", ", once this window resets"))
	case windowstart.StateWaiting:
		it.Badge, it.Tone = "Waiting", protocol.ToneInfo
		why := ""
		if w.Why != "" {
			why = ", waiting for " + w.Why
		}
		parts = append(parts, next("next start ", why))
	case windowstart.StateStarting:
		it.Badge, it.Tone = "Starting", protocol.ToneInfo
		parts = append(parts, "the request that starts it is sent; the next usage reading shows whether it started")
	case windowstart.StatePaused:
		it.Badge, it.Tone = "Paused", protocol.ToneWarn
		parts = append(parts, next("paused after failures until ", ", the next start of the hours"))
	}
	if w.Last != nil && w.Model != "" {
		parts = append(parts, "last start "+clock(*w.Last, now)+" with "+w.Model)
	}
	if w.Error != "" {
		parts = append(parts, "last error: "+w.Error)
	}
	it.Detail = clip(sentence(strings.Join(nonEmpty(parts), " · ")), protocol.MaxPieceDetail)
	return it
}

func nonEmpty(parts []string) []string {
	out := parts[:0]
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func sentence(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}
