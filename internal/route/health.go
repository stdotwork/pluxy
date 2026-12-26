package route

import (
	"cmp"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
)

type Health struct {
	State     string     `json:"state"`
	Until     *time.Time `json:"until,omitempty"`
	Why       string     `json:"why,omitempty"`
	Source    string     `json:"source,omitempty"`
	NextCheck *time.Time `json:"next_check,omitempty"`
	Failures  *Failures  `json:"failures,omitempty"`
	Action    string     `json:"action,omitempty"`
	Model     string     `json:"model,omitempty"`
}

const (
	HealthOK             = "ok"
	HealthCooling        = "cooling"
	HealthExhausted      = "exhausted"
	HealthNeedsLogin     = "needs_login"
	HealthBanned         = "banned"
	HealthDisabled       = "disabled"
	HealthBroken         = "broken"
	HealthWaitingForHome = "waiting_for_home"
	HealthNoProvider     = "no_provider"
)

const (
	SourceProvider   = "provider"
	SourceBackoff    = "backoff"
	SourceUnverified = "unverified"
)

type Hold struct {
	Disabled, NeedsLogin, OnHold, WaitingForHome, NoProvider bool
	Why, Action                                              string
	OffUntil                                                 *time.Time
}

var (
	minReset          = time.Second
	maxReset          = 8 * 24 * time.Hour
	maxWindow         = 31 * 24 * time.Hour
	resetSlack        = time.Hour
	defaultCheckEvery = 15 * time.Minute
	exhaustedFrom     = 5 * time.Minute
)

const waitingForHomeWhy = "its sign-in is on your home, and the home has not sent a new one yet"

const limitWhy = "its limit at the provider is used up; pluxy keeps trying it, in case it opens sooner"

const unverifiedWhy = "the provider named a reset too far off to believe: held until a check"

func (s *State) SetCheckInterval(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.checkEvery = d
}

func believableReset(windowMin int64) time.Duration {
	if windowMin > 0 && windowMin <= int64(maxWindow/time.Minute) {
		return max(maxReset, time.Duration(windowMin)*time.Minute+resetSlack)
	}
	return maxReset
}

func (s *State) resetFor(ms, windowMin int64) (time.Duration, string) {
	limit := believableReset(windowMin)
	switch {
	case ms > limit.Milliseconds():
		return 2 * s.checkEvery, SourceUnverified
	case ms < minReset.Milliseconds():
		return minReset, SourceProvider
	}
	return time.Duration(ms) * time.Millisecond, SourceProvider
}

func (s *State) set(b *block, k scopeKey, kind string, until time.Time, source, why string, now time.Time) {
	b.until, b.source, b.why, b.pass, b.check, b.since = until, source, why, false, time.Time{}, now
	b.told = kind == blockQuota && source == SourceProvider
	b.exhausted = kind == blockQuota && (source == SourceUnverified || until.Sub(now) >= exhaustedFrom)
	if s.checkable(b, k, kind) {
		b.check = now.Add(s.checkEvery)
	}
}

func (s *State) checkable(b *block, k scopeKey, kind string) bool {
	return kind != blockCooldown && k.kind != scopeEndpoint && (b.source == SourceUnverified || b.until.Sub(b.since) > s.checkEvery)
}

func (s *State) Health(a Account, now time.Time, h Hold) Health {
	if h.Disabled {
		return Health{State: HealthDisabled, Why: "turned off", Until: h.OffUntil, Action: ActionTurnOn}
	}
	if h.NoProvider {
		return Health{State: HealthNoProvider, Why: h.Why, Action: h.Action}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if ban, ok := s.bans[a.ID]; ok {
		out := Health{State: HealthBanned, Why: cmp.Or(ban.why, "the provider closed or suspended the account"), Source: SourceProvider,
			Failures: ban.failures(), Action: ActionCheckProvider}
		if ban.class == outSignIn {
			out.State, out.Action = HealthNeedsLogin, signInAction(a)
		}
		if !ban.pass && !ban.check.IsZero() {
			check := ban.check.UTC()
			out.NextCheck = &check
		}
		return out
	}
	if h.WaitingForHome {
		return Health{State: HealthWaitingForHome, Why: waitingForHomeWhy, Action: ActionCheckHome}
	}
	if h.OnHold {
		return Health{State: HealthBanned, Why: cmp.Or(h.Why, "the provider put the account on hold"), Source: SourceProvider, Action: ActionCheckProvider}
	}
	if h.NeedsLogin {
		return Health{State: HealthNeedsLogin, Why: cmp.Or(h.Why, "the provider refused the sign-in"), Action: signInAction(a)}
	}
	var top, missing *block
	var topKey, missingKey scopeKey
	var limited string
	var limitReset time.Time
	topKind := 0
	for k, st := range s.scopes {
		if !s.covers(k, &a) {
			continue
		}
		var reset time.Time
		if k.kind == scopeModel {
			reset = st.limitReset(now)
		}
		if reset.After(limitReset) || !reset.IsZero() && reset.Equal(limitReset) && k.model < limited {
			limited, limitReset = k.model, reset
		}
		for i := range st.blocks {
			b := &st.blocks[i]
			if !b.running(now) || i == kindIndex(blockRateLimit) && !reset.IsZero() {
				continue
			}
			if k.kind == scopeModel && lacksModel(b.reason) {
				if missing == nil || before(b, k, i, missing, missingKey, i) {
					missing, missingKey = b, k
				}
				continue
			}
			if top == nil || before(b, k, i, top, topKey, topKind) {
				top, topKey, topKind = b, k, i
			}
		}
	}
	paid, _, held := s.paidUsageHold(&a, "", now)
	if until, p := s.pausedUntil(&a, now); p != nil && !until.IsZero() && (top == nil || until.After(top.until)) && !(held && paid.After(until)) {
		return Health{State: HealthCooling, Source: SourceBackoff, Why: p.why(), Until: &until, Action: ActionWait}
	}
	if held && (top == nil || paid.After(top.until)) {
		return Health{State: HealthExhausted, Source: SourceProvider, Why: paidUsageWhy, Until: &paid, Action: ActionAllowPaid}
	}
	if out, ok := s.restHealth(&a, now); ok && top == nil {
		return out
	}
	if top == nil {
		out := Health{State: HealthOK, Failures: s.streaks[a.ID].failures()}
		if !limitReset.IsZero() && out.Failures == nil {
			out.Model = limited
			out.Why, out.Source, out.Until, out.Action = "model "+limited+": "+limitWhy, SourceProvider, &limitReset, ActionWait
		} else if missing != nil && out.Failures == nil {
			until := missing.until
			out.Model = missingKey.model
			out.Why, out.Source, out.Until, out.Action = blockWhy(missing, missingKey, kindIndex(blockCooldown)), cmp.Or(missing.source, SourceBackoff), &until, ActionWait
		}
		return out
	}
	out := Health{State: HealthCooling, Source: cmp.Or(top.source, SourceBackoff), Why: blockWhy(top, topKey, topKind), Action: ActionWait}
	if top.exhausted {
		out.State = HealthExhausted
	}
	until := top.until
	out.Until = &until
	if !top.check.IsZero() && !top.pass {
		check := top.check.UTC()
		out.NextCheck = &check
	}
	return out
}

func lacksModel(e *llm.Error) bool {
	return e != nil && (e.Code == llm.CodeNotFound || e.Code == llm.CodePermission)
}

func before(b *block, k scopeKey, i int, c *block, l scopeKey, j int) bool {
	if b.exhausted != c.exhausted {
		return b.exhausted
	}
	if !b.until.Equal(c.until) {
		return b.until.After(c.until)
	}
	if k.kind != l.kind {
		return k.kind < l.kind
	}
	if k.model != l.model {
		return k.model < l.model
	}
	return i < j
}

func blockWhy(b *block, k scopeKey, i int) string {
	why := b.why
	if why == "" {
		switch blockKinds[i] {
		case blockQuota:
			why = "usage window used up"
			if outOfCredit(b.reason) {
				why = strings.TrimSpace(b.reason.Message)
			}
		case blockRateLimit:
			why = "rate limited"
		default:
			why = "failing"
			if b.reason != nil && strings.TrimSpace(b.reason.Message) != "" {
				why = strings.TrimSpace(b.reason.Message)
			}
		}
	}
	switch k.kind {
	case scopeModel:
		return "model " + k.model + ": " + why
	case scopeEndpoint:
		return "endpoint: " + why
	}
	return why
}
