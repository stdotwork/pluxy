package core

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/llm"
)

var (
	homeBoundRetry   = time.Minute
	homeRefusedRetry = 10 * time.Minute
	moveResendEvery  = 5 * time.Minute
)

type homeBound struct {
	c      *Core
	wake   chan struct{}
	moving chan struct{}

	mu     sync.Mutex
	stays  map[string]stay
	taken  map[string]takenAccount
	resend time.Time
}

type takenAccount struct{ home, signIn string }

type stay struct {
	why     string
	version uint64
	until   time.Time
}

func newHomeBound(c *Core) *homeBound {
	return &homeBound{c: c, wake: make(chan struct{}, 1), moving: make(chan struct{}, 1), stays: map[string]stay{}, taken: map[string]takenAccount{}}
}

func (h *homeBound) claim(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case h.moving <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (h *homeBound) release() { <-h.moving }

func (h *homeBound) poke() {
	if h == nil {
		return
	}
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

func (h *homeBound) again() {
	h.mu.Lock()
	h.resend = time.Time{}
	for id, s := range h.stays {
		s.until = time.Time{}
		h.stays[id] = s
	}
	h.mu.Unlock()
	h.poke()
}

func (h *homeBound) retry(id string) {
	r, ok := h.c.creds.Record(id)
	h.mu.Lock()
	if ok && r.Moving != nil {
		h.resend = time.Time{}
	}
	if s, ok := h.stays[id]; ok {
		s.until = time.Time{}
		h.stays[id] = s
	}
	h.mu.Unlock()
	h.poke()
}

func (h *homeBound) run(ctx context.Context) {
	for {
		t := time.NewTimer(h.pass(ctx))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-h.wake:
			t.Stop()
		case <-t.C:
		}
	}
}

func (h *homeBound) pass(ctx context.Context) time.Duration {
	s := h.c.node.Status()
	if s.State != management.LinkLinked || s.Home == nil || s.Connection != management.ConnectionOnline {
		return time.Hour
	}
	wait := h.resendPending(ctx, *s.Home)
	going := h.c.creds.ToHome()
	h.forget(going)
	for _, r := range going {
		if ctx.Err() != nil {
			return time.Hour
		}
		if left := h.holds(r); left > 0 {
			wait = min(wait, left)
			continue
		}
		wait = min(wait, h.send(ctx, r.ID))
	}
	return wait
}

func (h *homeBound) resendPending(ctx context.Context, home management.LinkHome) time.Duration {
	pending := h.c.creds.Moving()
	if len(pending) == 0 {
		return time.Hour
	}
	h.mu.Lock()
	left := time.Until(h.resend)
	if left <= 0 {
		h.resend = time.Now().Add(moveResendEvery)
	}
	h.mu.Unlock()
	if left > 0 {
		return left
	}
	for _, r := range pending {
		if r.Moving.Home == home.CoreID {
			h.sendAgain(ctx, r, home)
		}
	}
	return moveResendEvery
}

func (h *homeBound) sendAgain(ctx context.Context, r cred.Record, home management.LinkHome) {
	if h.claim(ctx) != nil {
		return
	}
	defer h.release()
	if _, err := h.c.creds.InMove(r.ID, home.CoreID, r.Moving.Move); err != nil {
		return
	}
	if _, err := h.c.sendMove(ctx, r.ID, r.Moving.Move, home, link.HomeDeclinedMove); err != nil {
		log.Printf("link: account %s: sending its move to your home again: %v", route.LogName(r.ID, r.Name()), err)
	}
}

func (h *homeBound) moveNow(ctx context.Context, id string) (management.MoveToHomeReply, error) {
	if err := h.claim(ctx); err != nil {
		return management.MoveToHomeReply{}, err
	}
	defer h.release()
	h.sending()
	reply, err := h.c.moveAccountToHome(ctx, id, h.c.creds.StartMove)
	if errors.As(err, new(*moveRefusedError)) || errors.As(err, new(*movePendingError)) {
		log.Printf("link: account %s: %v", id, err)
	}
	return reply, err
}

func (h *homeBound) sending() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.resend = time.Now().Add(moveResendEvery)
}

func (h *homeBound) send(ctx context.Context, id string) time.Duration {
	if h.claim(ctx) != nil {
		return time.Hour
	}
	defer h.release()
	r, ok := h.c.creds.Record(id)
	if !ok || r.ToHome == "" || r.Home != "" || r.Moving != nil {
		return time.Hour
	}
	err := h.movable(ctx, r)
	if err == nil {
		h.sending()
		_, err = h.c.moveAccountToHome(ctx, id, h.c.creds.StartHomeBound)
	}
	if errors.Is(err, cred.ErrMoveEnded) {
		return time.Second
	}
	retry := homeRefusedRetry
	if errors.Is(err, link.ErrUnreachable) || errors.As(err, new(*llm.Error)) {
		retry = homeBoundRetry
	}
	h.note(id, err, retry)
	return retry
}

func (h *homeBound) movable(ctx context.Context, r cred.Record) error {
	switch {
	case r.Disabled:
		return fmt.Errorf("it is turned off here: turn it on (pluxy account set %s disabled=false) and it goes to your home", r.ID)
	case !r.Usable():
		return fmt.Errorf("it needs a new sign-in first (pluxy account login %s)", r.ID)
	}
	_, refused := h.c.lender.lease(ctx, r)
	if refused == nil {
		return nil
	}
	e := *refused
	e.Message = cleanText(e.Message)
	if e.Code == llm.CodeUnsupported {
		return fmt.Errorf("your home could not lend it back to your computers: %s", e.Message)
	}
	return &e
}

func (h *homeBound) note(id string, err error, retry time.Duration) {
	r, ok := h.c.creds.Record(id)
	h.mu.Lock()
	was := h.stays[id].why
	delete(h.stays, id)
	why := ""
	if err != nil && ok && r.Home == "" && r.Moving == nil {
		why = err.Error()
		h.stays[id] = stay{why: why, version: r.Version, until: time.Now().Add(retry)}
	}
	h.mu.Unlock()
	if err != nil && why != was {
		log.Printf("link: account %s did not go to your home: %v", route.LogName(id, r.Name()), err)
	}
}

func (h *homeBound) forget(going []cred.Record) {
	h.mu.Lock()
	defer h.mu.Unlock()
	maps.DeleteFunc(h.stays, func(id string, _ stay) bool {
		return !slices.ContainsFunc(going, func(r cred.Record) bool { return r.ID == id })
	})
}

func (h *homeBound) holds(r cred.Record) time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s, ok := h.stays[r.ID]; ok && s.version == r.Version {
		return time.Until(s.until)
	}
	return 0
}

func (h *homeBound) tookIt(r cred.Record, home string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.taken[r.ID] = takenAccount{home: home, signIn: r.SignInID()}
}

func (h *homeBound) addAccounts(s *management.LinkStatus) {
	if s.State != management.LinkLinked || s.Home == nil {
		return
	}
	held := map[string]cred.Record{}
	for _, r := range h.c.creds.Records() {
		if r.Home != "" {
			continue
		}
		held[r.ID] = r
		if a, linked := h.here(r); linked {
			s.AccountsHere = append(s.AccountsHere, a)
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	maps.DeleteFunc(h.taken, func(id string, m takenAccount) bool {
		again, ok := held[id]
		return m.home != s.Home.CoreID || ok && (again.Moving == nil || again.SignInID() != m.signIn)
	})
	for _, id := range slices.Sorted(maps.Keys(h.taken)) {
		if _, still := held[id]; !still {
			s.AccountsMoved = append(s.AccountsMoved, id)
			s.MoveReceipts = append(s.MoveReceipts, management.MoveReceipt{ID: id, SignIn: h.taken[id].signIn, Home: h.taken[id].home})
		}
	}
}

func (h *homeBound) staysHere(r cred.Record) (onlyHere *bool, notMoved string) {
	a, linked := h.here(r)
	if !linked {
		return nil, ""
	}
	return &a.OnlyHere, a.NotMoved
}

func (h *homeBound) here(r cred.Record) (a management.AccountHere, linked bool) {
	s := h.c.node.Status()
	if s.State != management.LinkLinked || s.Home == nil {
		return a, false
	}
	going := false
	a = management.AccountHere{ID: r.ID, Name: r.Name(), SignIn: r.SignInID(), Going: &going}
	if r.Moving != nil {
		going, a.NotMoved = true, "it was sent to your home, which has not confirmed it yet; this pluxy does not renew it until then"
		return a, true
	}
	if r.ToHome == "" {
		a.OnlyHere = true
		if lent, ok := h.c.creds.LentToo(r); ok {
			a.NotMoved = fmt.Sprintf("your home lends this same account too, as %s, so it is here twice: give this one to your home (pluxy account set %s only_here=false), which keeps one of them, or remove it here", lent.ID, r.ID)
		}
		return a, true
	}
	h.mu.Lock()
	stays := h.stays[r.ID]
	h.mu.Unlock()
	switch {
	case s.Connection != management.ConnectionOnline:
		a.NotMoved = fmt.Sprintf("your home %s cannot be reached now: the account works here, and goes to your home by itself once it is back", s.Home.Name)
	case stays.version == r.Version:
		going, a.NotMoved = !time.Now().Before(stays.until), stays.why
	default:
		going, a.NotMoved = true, "it is on its way to your home "+s.Home.Name
	}
	return a, true
}
