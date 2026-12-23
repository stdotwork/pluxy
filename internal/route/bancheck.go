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

type banLevel struct {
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

func (s *State) banLevelFor(id string, now time.Time) int {
	l, ok := s.banLevels[id]
	if !ok {
		return 0
	}
	delete(s.banLevels, id)
	if now.Sub(l.at) > banLastCheck*s.checkEvery {
		return 0
	}
	return l.level + 1
}

func (s *State) rearmBan(id string, ban banState, level int, now time.Time) {
	ban.level, ban.pass, ban.probe = level, false, 0
	ban.check = now.Add(s.banCheckAfter(ban.class, level))
	s.bans[id] = ban
	s.notify()
}

func (s *State) autoUnban(id string, ban banState, how string, now time.Time) {
	delete(s.bans, id)
	delete(s.last, id)
	delete(s.streaks, id)
	s.banLevels[id] = banLevel{level: ban.level, at: now}
	s.unbannedSeq[id] = max(s.unbannedSeq[id], s.seq, ban.mark)
	s.notify()
	log.Printf("routing: account %q is back: %s", id, how)
}

func (s *State) heldByBan(id string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	held, due := s.banHolds(id, now)
	if due {
		ban := s.bans[id]
		ban.pass = true
		s.bans[id] = ban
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
	ban, ok := s.bans[id]
	switch {
	case !ok || ban.pass:
		return false, false
	case ban.check.IsZero() || TimeLeft(ban.check, now) > 0:
		return true, false
	}
	return false, true
}

func (s *State) dueBans(now time.Time, routes map[string]bool) map[string]uint64 {
	out := map[string]uint64{}
	for id, ban := range s.bans {
		if !routes[id] || ban.pass || ban.check.IsZero() || TimeLeft(ban.check, now) > 0 {
			continue
		}
		ban.check = now.Add(s.banCheckAfter(ban.class, ban.level))
		s.bans[id] = ban
		out[id] = ban.mark
	}
	return out
}

func (s *State) checkedBan(id string, mark uint64, q *protocol.Quota, e *llm.Error, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ban, ok := s.bans[id]
	if !ok || ban.mark != mark {
		return
	}
	switch {
	case e == nil && q != nil:
		s.autoUnban(id, ban, "a usage reading succeeded", now)
	case e == nil:
	case e.Code == llm.CodeUnsupported:
		ban.pass = true
		s.bans[id] = ban
		s.notify()
	case outClass(e) != "":
		class := outClass(e)
		ban.class, ban.reason, ban.why = class, e, outWhy(class, e)
		ban.count++
		ban.last = now
		s.rearmBan(id, ban, ban.level+1, now)
	}
}
