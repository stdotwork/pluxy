package route

import (
	"cmp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/llm"
)

type SavedBan struct {
	Account   string      `json:"account"`
	Class     string      `json:"class,omitempty"`
	Why       string      `json:"why,omitempty"`
	At        time.Time   `json:"at,omitempty"`
	NextCheck *time.Time  `json:"next_check,omitempty"`
	Checks    int         `json:"checks,omitempty"`
	Failures  int         `json:"failures,omitempty"`
	Since     *time.Time  `json:"since,omitempty"`
	Error     *SavedError `json:"error,omitempty"`
}

type SavedBlock struct {
	Account string      `json:"account"`
	Scope   string      `json:"scope"`
	Model   string      `json:"model,omitempty"`
	Kind    string      `json:"kind"`
	Until   time.Time   `json:"until"`
	Source  string      `json:"source"`
	Error   *SavedError `json:"error,omitempty"`
}

type SavedError struct {
	Code    string     `json:"code"`
	Status  int        `json:"status,omitempty"`
	Message string     `json:"message,omitempty"`
	At      *time.Time `json:"at,omitempty"`
}

func (s *State) Changes() <-chan struct{} { return s.changes }

func (s *State) OnChange(f func()) { s.observer.Store(&f) }

func (s *State) notify() {
	select {
	case s.changes <- struct{}{}:
	default:
	}
	if f := s.observer.Load(); f != nil {
		(*f)()
	}
}

const minSaved = 30 * time.Second

const maxSavedMessage = 256

const restartedWhy = "a usage window was used up before pluxy restarted"

func (s *State) Saved(now time.Time) []SavedBlock {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []SavedBlock{}
	for k, st := range s.scopes {
		if k.kind == scopeEndpoint {
			continue
		}
		last := s.last[k.id]
		for i := range st.blocks {
			b := &st.blocks[i]
			if b.until.Sub(now) <= minSaved {
				continue
			}
			sb := SavedBlock{Account: k.id, Scope: k.kind, Model: k.model, Kind: blockKinds[i], Until: b.until.UTC(),
				Source: cmp.Or(b.source, SourceBackoff), Error: savedError(b.reason)}
			if sb.Error != nil && last.err != nil && last.err == b.reason {
				at := last.at.UTC()
				sb.Error.At = &at
			}
			out = append(out, sb)
		}
	}
	slices.SortFunc(out, func(x, y SavedBlock) int {
		return cmp.Or(strings.Compare(x.Account, y.Account), strings.Compare(x.Scope, y.Scope), strings.Compare(x.Model, y.Model),
			strings.Compare(x.Kind, y.Kind))
	})
	return out
}

func redacted(e *llm.Error) *llm.Error {
	if e == nil {
		return nil
	}
	c := *e
	c.Message = redactSummary(c.Message)
	return &c
}

func savedError(e *llm.Error) *SavedError {
	if e == nil {
		return nil
	}
	msg := e.Message
	if len(msg) > maxSavedMessage {
		n := maxSavedMessage
		for n > 0 && !utf8.RuneStart(msg[n]) {
			n--
		}
		msg = msg[:n]
	}
	return &SavedError{Code: e.Code, Status: e.Status, Message: msg}
}

func (s *State) Load(saved []SavedBlock, now time.Time, known func(id string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sb := range saved {
		if sb.Account == "" || !sb.Until.After(now) || known != nil && !known(sb.Account) {
			continue
		}
		kind := cmp.Or(sb.Kind, blockQuota)
		if kind != blockQuota && kind != blockRateLimit && kind != blockCooldown {
			continue
		}
		var k scopeKey
		switch {
		case sb.Scope == scopeCredential:
			k = scopeKey{kind: scopeCredential, id: sb.Account}
		case sb.Scope == scopeModel && sb.Model != "":
			k = scopeKey{kind: scopeModel, id: sb.Account, model: sb.Model}
		default:
			continue
		}
		st := s.scopes[k]
		if st == nil {
			if k.kind == scopeModel && s.models >= maxModelKeys {
				continue
			}
			st = &scopeState{}
			s.scopes[k] = st
			if k.kind == scopeModel {
				s.models++
			}
		}
		b := &st.blocks[kindIndex(kind)]
		until, source, why := sb.Until, sb.Source, ""
		switch source {
		case SourceProvider, SourceBackoff, SourceUnverified:
		default:
			source = SourceBackoff
		}
		if until.Sub(now) > maxReset {
			until, source = now.Add(2*s.checkEvery), SourceUnverified
		}
		if source == SourceUnverified {
			why = unverifiedWhy
		}
		if !until.After(b.until) {
			continue
		}
		s.set(b, k, kind, until, source, why, now)
		if kind == blockQuota && !b.check.IsZero() {
			b.check = now
		}
		switch e := sb.Error; {
		case e != nil:
			b.reason = &llm.Error{Code: e.Code, Status: e.Status, Scope: k.kind, Message: e.Message}
			if l, ok := s.last[sb.Account]; e.At != nil && (!ok || e.At.After(l.at)) {
				s.last[sb.Account] = lastFailure{at: *e.At, err: b.reason}
			}
		case kind == blockQuota:
			b.reason = &llm.Error{Code: llm.CodeQuota, Status: 429, Scope: k.kind, Message: restartedWhy}
		}
	}
	s.notify()
}

func (s *State) SavedBans() []SavedBan {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.bans) == 0 {
		return nil
	}
	out := make([]SavedBan, 0, len(s.bans))
	for id, ban := range s.bans {
		sb := SavedBan{Account: id, Why: ban.why, At: ban.at.UTC(), Checks: ban.level, Failures: ban.count, Error: savedError(redacted(ban.reason))}
		if ban.class == outSignIn {
			sb.Class = outSignIn
		}
		if !ban.first.IsZero() {
			since := ban.first.UTC()
			sb.Since = &since
		}
		if sb.Error != nil && !ban.last.IsZero() {
			last := ban.last.UTC()
			sb.Error.At = &last
		}
		if !ban.check.IsZero() && !ban.pass {
			check := ban.check.UTC()
			sb.NextCheck = &check
		}
		out = append(out, sb)
	}
	slices.SortFunc(out, func(x, y SavedBan) int { return strings.Compare(x.Account, y.Account) })
	return out
}

func (s *State) LoadBans(saved []SavedBan, now time.Time, known func(id string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for _, sb := range saved {
		if sb.Account == "" || known != nil && !known(sb.Account) {
			continue
		}
		class := outProvider
		if sb.Class == outSignIn {
			class = outSignIn
		}
		why := strings.TrimSpace(sb.Why)
		if why == "" {
			why = "the provider closed or suspended the account"
		}
		check := now
		if sb.NextCheck != nil && sb.NextCheck.Before(now.Add(banLastCheck*s.checkEvery)) {
			check = *sb.NextCheck
		}
		reason := &llm.Error{Code: llm.CodeAccountClosed, Scope: llm.ScopeCredential, Message: why}
		if e := sb.Error; e != nil && outClass(&llm.Error{Code: e.Code, Scope: llm.ScopeCredential}) != "" {
			reason = &llm.Error{Code: e.Code, Status: e.Status, Scope: llm.ScopeCredential, Message: cmp.Or(e.Message, why)}
		}
		ban := banState{class: class, why: why, at: sb.At, reason: reason, level: max(sb.Checks, 0), check: check, count: max(sb.Failures, 0)}
		if sb.Since != nil {
			ban.first = *sb.Since
		}
		if sb.Error != nil && sb.Error.At != nil {
			ban.last = *sb.Error.At
		}
		s.bans[sb.Account] = ban
		for k := range s.scopes {
			if k.kind != scopeEndpoint && k.id == sb.Account {
				s.drop(k)
			}
		}
		changed = true
	}
	if changed {
		s.notify()
	}
}
