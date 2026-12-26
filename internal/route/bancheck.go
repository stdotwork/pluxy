package route

import (
	"log"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	banFirstCheck    = 4
	banLastCheck     = 96
	signInFirstCheck = 2
	signInLastCheck  = 32
)

type endedBan struct {
	level int
	at    time.Time
}

func (s *State) banCheckAfter(class string, level int) time.Duration {
	first, last := time.Duration(banFirstCheck), time.Duration(banLastCheck)
	if class == outSignIn {
		first, last = signInFirstCheck, signInLastCheck
	}
	d, most := first*s.checkEvery<<min(level, 16), last*s.checkEvery
	if d <= 0 || d > most {
		return most
	}
	return d
}

func (s *State) nextBanLevel(a *accountState, now time.Time) int {
	ended := a.lastBan
	a.lastBan = nil
	if ended == nil || now.Sub(ended.at) > banLastCheck*s.checkEvery {
		return 0
	}
	return ended.level + 1
}

func (s *State) rearmBan(ban *banState, level int, now time.Time) {
	ban.level, ban.pass, ban.probe = level, false, 0
	ban.check = now.Add(s.banCheckAfter(ban.class, level))
	s.notify()
}

func (s *State) refusedAgain(ban *banState, class string, e *llm.Error, now time.Time) {
	ban.class, ban.reason, ban.why = class, e, outWhy(class, e)
	ban.count++
	ban.last = now
	s.rearmBan(ban, ban.level+1, now)
}

func (s *State) autoUnban(id, how string, now time.Time) {
	a := s.account(id)
	a.lastBan = &endedBan{level: a.ban.level, at: now}
	a.last, a.streak = nil, nil
	a.lift(s.seq)
	s.notify()
	log.Printf("routing: account %q is back: %s", id, how)
}

func (s *State) heldByBan(id string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	held, due := s.banHolds(id, now)
	if due {
		s.account(id).ban.pass = true
		s.notify()
	}
	return held
}

func (s *State) wouldHoldByBan(id string, now time.Time) (held, due bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.banHolds(id, now)
}

func (s *State) banHolds(id string, now time.Time) (held, due bool) {
	ban := s.peek(id).ban
	switch {
	case ban == nil || ban.pass:
		return false, false
	case ban.check.IsZero() || TimeLeft(ban.check, now) > 0:
		return true, false
	}
	return false, true
}

func (s *State) dueBans(now time.Time, routes map[string]bool) map[string]uint64 {
	out := map[string]uint64{}
	for id, a := range s.accounts {
		ban := a.ban
		if ban == nil || !routes[id] || ban.pass || ban.check.IsZero() || TimeLeft(ban.check, now) > 0 {
			continue
		}
		ban.check = now.Add(s.banCheckAfter(ban.class, ban.level))
		out[id] = ban.mark
	}
	return out
}

func (s *State) checkedBan(id string, mark uint64, q *protocol.Quota, e *llm.Error, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ban := s.peek(id).ban
	if ban == nil || ban.mark != mark {
		return
	}
	switch {
	case e == nil && q != nil:
		s.autoUnban(id, "a usage reading succeeded", now)
	case e == nil:
	case e.Code == llm.CodeUnsupported:
		ban.pass = true
		s.notify()
	case outClass(e) != "":
		s.refusedAgain(ban, outClass(e), e, now)
	}
}
