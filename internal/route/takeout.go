package route

import (
	"cmp"
	"log"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	outProvider = "provider"
	outSignIn   = "sign_in"
)

const defaultTakeOutAfter = 3

const (
	ActionSignIn        = "sign_in"
	ActionNewKey        = "new_key"
	ActionEditConfig    = "edit_config"
	ActionCheckProvider = "check_provider"
	ActionWait          = "wait"
	ActionTurnOn        = "turn_on"
	ActionCheckHome     = "check_home"
	ActionAllowPaid     = "allow_paid_usage"

	ActionInstallExtension = "install_extension"
	ActionEnableExtension  = "enable_extension"
	ActionCheckExtension   = "check_extension"
)

func ExtensionFix(action, extension string) string {
	switch action {
	case ActionInstallExtension:
		return "pluxy ext install " + extension
	case ActionEnableExtension:
		return "pluxy ext enable " + extension
	case ActionCheckExtension:
		return "pluxy ext list shows why " + extension + " does not run"
	case ActionWait:
		return "wait until pluxy has installed " + extension
	}
	return ""
}

type Failures struct {
	Count  int       `json:"count"`
	Since  time.Time `json:"since"`
	Last   time.Time `json:"last"`
	Code   string    `json:"code,omitempty"`
	Status int       `json:"status,omitempty"`
	Said   string    `json:"said,omitempty"`
}

type streak struct {
	count       int
	first, last time.Time
	mark, won   uint64
	err         *llm.Error
}

func outClass(e *llm.Error) string {
	switch {
	case e == nil:
		return ""
	case e.Code == llm.CodeAccountClosed:
		return outProvider
	case e.Scope != "" && e.Scope != llm.ScopeCredential:
		return ""
	case e.Code == llm.CodePermission:
		return outProvider
	case e.Code == llm.CodeAuth:
		return outSignIn
	}
	return ""
}

func accepted(e *llm.Error) bool {
	return e != nil && (e.Code == llm.CodeQuota || e.Code == llm.CodeRateLimit)
}

func outWhy(class string, e *llm.Error) string {
	if why := sanitizeSummary(singleLine(e.Message)); why != "" {
		return why
	}
	switch {
	case e.Code == llm.CodeAccountClosed:
		return "the provider closed or suspended the account"
	case class == outSignIn:
		return "the provider refused the sign-in"
	}
	return "the provider refused the account"
}

func (s *State) streakFor(id string) *streak {
	st := s.streaks[id]
	if st == nil {
		st = &streak{}
		s.streaks[id] = st
	}
	return st
}

func (s *State) streakOK(id string, seq uint64) {
	st := s.streaks[id]
	if st == nil {
		return
	}
	st.won = max(st.won, seq)
	if st.count > 0 && (seq == 0 || st.mark < seq) {
		st.count, st.err = 0, nil
		s.notify()
	}
}

func (s *State) accountFailure(a *Account, class string, seq uint64, e *llm.Error, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stale(scopeKey{kind: scopeCredential, id: a.ID}, a) || (seq > 0 && seq <= s.unbannedSeq[a.ID]) {
		return
	}
	if ban, banned := s.bans[a.ID]; banned {
		if seq > 0 && ban.probe == seq {
			ban.class, ban.reason, ban.why = class, e, outWhy(class, e)
			ban.count++
			ban.last = now
			s.rearmBan(a.ID, ban, ban.level+1, now)
		}
		return
	}
	st := s.streakFor(a.ID)
	if seq > 0 && seq < st.won {
		return
	}
	if st.count == 0 {
		st.first = now
	}
	st.count++
	st.last, st.err, st.mark = now, e, max(st.mark, seq)
	s.last[a.ID] = lastFailure{at: now, mark: seq, err: e}
	if st.count < s.takeOutAfter {
		s.notify()
		return
	}
	why := outWhy(class, e)
	level := s.banLevelFor(a.ID, now)
	s.bans[a.ID] = banState{class: class, why: why, mark: seq, at: now.UTC(), reason: e, level: level,
		check: now.Add(s.banCheckAfter(class, level)), count: st.count, first: st.first, last: now}
	count := st.count
	st.count, st.err = 0, nil
	for k := range s.scopes {
		if k.kind != scopeEndpoint && k.id == a.ID {
			s.drop(k)
		}
	}
	s.notify()
	log.Printf("error: routing: account %s taken out after %d failures in a row: %s", LogName(a.ID, a.Name), count, why)
}

func (s *State) Renewed(id string) bool { return s.liftSignInBan(id, "its credential was renewed") }

func (s *State) Answered(a Account, model string) bool {
	lifted := s.liftSignInBan(a.ID, "a test request was answered")
	model, _ = llm.SplitThinkingSuffix(model)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, banned := s.bans[a.ID]; banned {
		return false
	}
	for _, k := range keysFor(&a, model) {
		s.drop(k)
	}
	return lifted
}

func (s *State) liftSignInBan(id, how string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	ban, ok := s.bans[id]
	if !ok || ban.class != outSignIn {
		return false
	}
	s.autoUnban(id, ban, how, time.Now())
	return true
}

func (b banState) failures() *Failures {
	f := &Failures{Count: b.count, Since: b.first.UTC(), Last: b.last.UTC()}
	if f.Count == 0 {
		f.Count, f.Since, f.Last = 1, b.at.UTC(), b.at.UTC()
	}
	if b.reason != nil {
		f.Code, f.Status, f.Said = b.reason.Code, b.reason.Status, said(b.reason)
	}
	return f
}

func (st *streak) failures() *Failures {
	if st == nil || st.count == 0 || st.err == nil {
		return nil
	}
	return &Failures{Count: st.count, Since: st.first.UTC(), Last: st.last.UTC(), Code: st.err.Code, Status: st.err.Status, Said: said(st.err)}
}

func said(e *llm.Error) string {
	return sanitizeSummary(cmp.Or(singleLine(e.Message), strings.TrimSpace(e.ProviderCode)))
}

func signInAction(a Account) string {
	switch {
	case !a.Managed:
		return ActionEditConfig
	case a.Lent:
		return ActionCheckHome
	case a.kind() == protocol.CredentialAPIKey:
		return ActionNewKey
	}
	return ActionSignIn
}
