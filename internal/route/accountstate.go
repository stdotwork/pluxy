package route

import "time"

type accountState struct {
	active    int
	turns     map[string]uint64
	upstream  string
	rev       uint64
	since     uint64
	liftedSeq uint64

	ban      *banState
	lastBan  *endedBan
	last     *lastFailure
	streak   *streak
	reading  *accountReading
	noQuota  *noQuotaNote
	readAt   time.Time
	servedAt time.Time
	wantedAt time.Time
}

func (s *State) account(id string) *accountState {
	a := s.accounts[id]
	if a == nil {
		a = &accountState{}
		s.accounts[id] = a
	}
	return a
}

func (s *State) peek(id string) *accountState {
	if a := s.accounts[id]; a != nil {
		return a
	}
	return &accountState{}
}

func (a *accountState) forgetSettings() {
	a.last, a.streak, a.readAt = nil, nil, time.Time{}
	a.distrust()
}

func (a *accountState) lift(seq uint64) {
	a.liftedSeq = max(a.liftedSeq, seq, a.ban.mark)
	a.ban = nil
}

func (s *State) dropAccountScopes(id string) {
	for k := range s.scopes {
		if k.kind != scopeEndpoint && k.id == id {
			s.drop(k)
		}
	}
}
