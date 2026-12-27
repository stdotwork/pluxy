package route

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
)

const (
	defaultPauseAfter          = 5
	defaultMaxProviderAttempts = 3
	maxTimeoutsPerUpstream     = 2
	maxTimeoutsPerRequest      = 4
	noConnectionCooldown       = 2 * time.Second
	quickDialFailure           = 300 * time.Millisecond
	incidentWindow             = 3 * time.Second
	ProviderPaused             = "provider_paused"
	ScopeProvider              = "provider"
)

var (
	pauseFor    = 5 * time.Second
	restFor     = time.Minute
	pauseForMax = 5 * time.Minute
	probeWait   = time.Second
)

type pause struct {
	provider  string
	fails     int
	last      uint64
	counted   uint64
	countedAt time.Time
	answered  uint64
	since     time.Time
	until     time.Time
	level     int
	probe     uint64
	reason    *llm.Error
	seen      time.Time
	failing   failing
}

type cut struct {
	since time.Time
	last  time.Time
}

func (c *Config) PauseAfter() int {
	if c.PauseProviderAfter == nil {
		return defaultPauseAfter
	}
	return *c.PauseProviderAfter
}

func (c *Config) ProviderAttempts() int {
	if c.MaxProviderAttempts == nil {
		return defaultMaxProviderAttempts
	}
	return *c.MaxProviderAttempts
}

func pauseLength(level int) time.Duration { return doubled(pauseFor, level) }

func doubled(first time.Duration, level int) time.Duration {
	if level >= 8 {
		return pauseForMax
	}
	return min(first<<level, pauseForMax)
}

func (a *Account) upstreamKey() string {
	if a.upstream == "" {
		return upstreamOf(a)
	}
	return a.upstream
}

func (s *State) upstreamOf(a *Account) string {
	if a.upstream != "" {
		return a.upstream
	}
	if key := s.peek(a.ID).upstream; key != "" {
		return key
	}
	return upstreamOf(a)
}

func (s *State) knowUpstreams(accounts []*Account) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range accounts {
		s.account(a.ID).upstream = a.upstream
	}
}

func upstreamOf(a *Account) string {
	if a.Endpoint != "" {
		return "endpoint\x00" + a.Endpoint
	}
	var settings map[string]json.RawMessage
	_ = json.Unmarshal(a.Settings, &settings)
	names := make([]string, 0, len(settings))
	for name := range settings {
		if namesUpstream(name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	h := sha256.New()
	h.Write([]byte(a.ProxyURL))
	for _, name := range names {
		var v any
		_ = json.Unmarshal(settings[name], &v)
		b, _ := json.Marshal(v)
		fmt.Fprintf(h, "\x00%s\x00%s", name, b)
	}
	return a.Extension + "\x00" + hex.EncodeToString(h.Sum(nil)[:8])
}

func namesUpstream(setting string) bool {
	s := strings.ToLower(setting)
	return strings.Contains(s, "url") || strings.Contains(s, "endpoint") || strings.Contains(s, "host") ||
		s == "location" || s == "region"
}

func endpointFailure(e *llm.Error) bool {
	switch e.Code {
	case llm.CodeUpstream, llm.CodeUnavailable, llm.CodeExtensionTimeout:
		return e.Scope == "" || e.Scope == llm.ScopeEndpoint
	}
	return false
}

func neverConnected(e *llm.Error) bool {
	return e.Code == llm.CodeUnavailable && e.Retryable && e.Status == 0 && e.RetryAfterMS == 0 && endpointFailure(e)
}

func upstreamAnswered(e *llm.Error) bool {
	switch e.Code {
	case llm.CodeCancelled, llm.CodeInternal, llm.CodeUnsupported, llm.CodeExtensionCrashed, llm.CodeExtensionProtocol,
		llm.CodeExtensionUnavailable:
		return false
	}
	return !endpointFailure(e)
}

func (c *call) upstreamOutcome(a *Account, seq uint64, e *llm.Error) {
	key, now := a.upstreamKey(), c.r.now()
	failed := e != nil && endpointFailure(e)
	if !failed && (e == nil || upstreamAnswered(e)) {
		delete(c.failedUpstream, a.ID)
		delete(c.cuts, key)
	}
	wave := c.cuts[key]
	repeat := c.failedUpstream[a.ID] || now.Sub(wave.since) < incidentWindow
	counted, skipped := c.r.state.upstreamOutcome(a, seq, e, now, c.r.cfg.PauseAfter(), repeat)
	if counted {
		if c.failedUpstream == nil {
			c.failedUpstream = map[string]bool{}
		}
		c.failedUpstream[a.ID] = true
	}
	if skipped && now.Sub(wave.last) >= incidentWindow {
		wave.since = now
	}
	if failed && !wave.since.IsZero() {
		if c.cuts == nil {
			c.cuts = map[string]cut{}
		}
		wave.last = now
		c.cuts[key] = wave
	}
}

func (s *State) upstreamOutcome(a *Account, seq uint64, e *llm.Error, now time.Time, after int, repeat bool) (counted, skipped bool) {
	failed := e != nil && endpointFailure(e)
	if e != nil && !failed && !upstreamAnswered(e) {
		return false, false
	}
	key := a.upstreamKey()
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.pauses[key]
	if p != nil {
		p.seen = now
	}
	if !failed {
		s.endRest(a, seq, now)
		if p == nil {
			if after > 0 {
				s.tellFirstAnswer(key, time.Time{})
				s.pauses[key] = &pause{provider: a.Extension, answered: seq, seen: now, failing: failing{answeredAt: now}}
			}
			return false, false
		}
		if seq <= p.last && seq != p.probe {
			return false, false
		}
		if !p.until.IsZero() {
			log.Printf("routing: %s is answering again: pluxy no longer holds back its accounts", p.provider)
			s.notify()
		} else {
			s.tellFirstAnswer(key, p.failing.answeredAt)
		}
		*p = pause{provider: p.provider, answered: max(p.answered, seq), seen: now, failing: failing{answeredAt: now}}
		s.dropStandInLocked(p.provider)
		return false, false
	}
	if p == nil {
		if after <= 0 {
			return false, false
		}
		p = &pause{provider: a.Extension, seen: now}
		s.pauses[key] = p
	}
	if seq < p.answered {
		return false, false
	}
	p.reason = Brief(e)
	p.failing.add(a.ID, e, now)
	if seq != 0 && seq == p.probe {
		p.probe, p.level, p.fails = 0, p.level+1, p.fails+1
		p.until = now.Add(pauseLength(p.level))
		log.Printf("routing: %s still fails; pluxy tries it again in %s", p.provider, llm.WholeSeconds(p.until.Sub(now)))
		s.notify()
		return true, false
	}
	if !p.until.IsZero() {
		return false, false
	}
	p.last = max(p.last, seq)
	if repeat {
		return false, false
	}
	if seq <= p.counted && now.Sub(p.countedAt) < incidentWindow {
		return false, true
	}
	p.counted, p.countedAt = s.seq, now
	p.fails++
	if after > 0 && p.fails >= after {
		p.since, p.until = now, now.Add(pauseLength(p.level))
		log.Printf("error: routing: %s failed %d times in a row: pluxy holds back its accounts for %s", p.provider, p.fails, llm.WholeSeconds(p.until.Sub(now)))
		s.notify()
	}
	return true, false
}

func (s *State) pausesOnNextFailure(a *Account, after int) bool {
	if after <= 0 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	fails := 0
	if p := s.pauses[a.upstreamKey()]; p != nil {
		fails = p.fails
	}
	return fails+1 >= after
}

func (s *State) pausedUntil(a *Account, now time.Time) (time.Time, *pause) {
	if len(s.pauses) == 0 {
		return time.Time{}, nil
	}
	p := s.pauses[s.upstreamOf(a)]
	switch {
	case p == nil || p.until.IsZero():
		return time.Time{}, nil
	case TimeLeft(p.until, now) > 0:
		return wallEnd(p.until, now), p
	case p.probe != 0:
		return now.Add(probeWait), p
	}
	return time.Time{}, p
}

func (s *State) claimProbe(p *pause, seq uint64) {
	if p != nil && !p.until.IsZero() && p.probe == 0 {
		p.probe = seq
	}
}

func (s *State) endProbe(a *Account, seq uint64) {
	if len(s.pauses) == 0 {
		return
	}
	if p := s.pauses[s.upstreamOf(a)]; p != nil && p.probe == seq {
		p.probe = 0
	}
}

func (s *State) clearPause(a *Account) bool {
	key := s.upstreamOf(a)
	p := s.pauses[key]
	if p == nil || p.until.IsZero() {
		return false
	}
	*p = pause{provider: p.provider, answered: s.seq, seen: p.seen}
	s.dropStandInLocked(p.provider)
	s.notify()
	return true
}

func (p *pause) idle(cutoff time.Time, oldest uint64) bool {
	return p.probe == 0 && p.seen.Before(cutoff) && p.until.Before(cutoff) && (oldest == 0 || oldest > max(p.last, p.answered))
}

func (s *State) prunePauses(cutoff time.Time) {
	oldest := s.oldest()
	changed := false
	for key, p := range s.pauses {
		if p.idle(cutoff, oldest) {
			delete(s.pauses, key)
			changed = changed || !p.until.IsZero()
		}
	}
	if changed {
		for provider := range s.standIns {
			s.dropStandInLocked(provider)
		}
		s.notify()
	}
}

func (p *pause) error(now time.Time) *llm.Error {
	wait := max(TimeLeft(p.until, now), time.Second)
	return &llm.Error{Code: llm.CodeUnavailable, Status: http.StatusServiceUnavailable, ProviderCode: ProviderPaused,
		Paused: p.provider, RetryAfterMS: (wait + time.Millisecond - 1).Milliseconds(),
		Message: fmt.Sprintf("%s failed %d times in a row (%s), so pluxy holds back its accounts; it tries again in %s",
			shortProvider(p.provider), p.fails, pauseCause(p.reason), llm.WholeSeconds(wait))}
}

func (p *pause) why() string {
	return fmt.Sprintf("%s failed %d times in a row (%s): paused", shortProvider(p.provider), p.fails, pauseCause(p.reason))
}

func pauseCause(e *llm.Error) string {
	if e == nil {
		return "no answer"
	}
	if s := errorSummary(e); s != "" {
		return s
	}
	if e.Status > 0 {
		return fmt.Sprintf("status %d", e.Status)
	}
	return e.Code
}

func shortProvider(id string) string {
	if i := strings.LastIndexByte(id, '/'); i >= 0 {
		id = id[i+1:]
	}
	if id == "" {
		return "the provider"
	}
	return id
}
