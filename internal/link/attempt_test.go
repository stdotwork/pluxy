package link

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
)

type slowHome struct {
	*pair
	asked  chan struct{}
	answer func()
}

func newSlowHome(t *testing.T) *slowHome {
	t.Helper()
	asked, answers := make(chan struct{}, 8), make(chan struct{})
	h := &slowHome{asked: asked, answer: sync.OnceFunc(func() { close(answers) })}
	h.pair = newPairBehind(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case asked <- struct{}{}:
			default:
			}
			select {
			case <-answers:
				next.ServeHTTP(w, r)
			case <-r.Context().Done():
			}
		})
	})
	t.Cleanup(h.answer)
	return h
}

func (h *slowHome) start(ctx context.Context, address string) <-chan error {
	done := make(chan error, 1)
	go func() {
		_, err := h.node.Link(ctx, address, "")
		done <- err
	}()
	<-h.asked
	return done
}

func TestALinkTheHomeHasNotAnsweredYetIsShownAndNotCancelled(t *testing.T) {
	for _, way := range []string{"a join code", "an address"} {
		t.Run(way, func(t *testing.T) {
			h := newSlowHome(t)
			if _, err := h.home.Open(0); err != nil {
				t.Fatal(err)
			}
			address, shown, after := h.srv.URL, h.srv.URL, management.LinkWaiting
			if way == "a join code" {
				address, shown, after = madeCode(t, h.pair, 1).Join, "", management.LinkLinked
			}
			done := h.start(t.Context(), address)

			s := h.node.Status()
			if s.State != management.LinkNone || s.Attempt == nil || s.Attempt.StartedAt.IsZero() || s.Attempt.EndedAt != nil || s.Attempt.Address != shown || s.Attempt.JoinCode != (way == "a join code") {
				t.Fatalf("while the home is asked the status is %+v with attempt %+v; want none, for an older panel, and an attempt under way", s, s.Attempt)
			}
			if b, err := json.Marshal(s); err != nil || strings.Contains(string(b), management.JoinCodePrefix) {
				t.Errorf("the status holds the join code: %s, %v", b, err)
			}
			_, unlink := h.node.Unlink(t.Context())
			_, again := h.node.Link(t.Context(), address, "")
			for what, err := range map[string]error{"unlink": unlink, "link again": again, "look for homes": h.node.CanLink()} {
				if !errors.Is(err, ErrAsking) || strings.Contains(err.Error(), "pluxy unlink") {
					t.Errorf("%s: %v, want that this cannot be cancelled yet", what, err)
				}
			}

			h.answer()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if s := h.node.Status(); s.State != after || s.Attempt != nil {
				t.Fatalf("once the home answered: %+v with attempt %+v, want %s and no attempt", s, s.Attempt, after)
			}
			if after == management.LinkWaiting {
				if _, err := h.node.Link(t.Context(), address, ""); !errors.Is(err, ErrWaiting) {
					t.Errorf("linking again while the home decides: %v, want that pluxy unlink cancels it", err)
				}
			}
			if _, err := h.node.Unlink(t.Context()); err != nil {
				t.Fatal(err)
			}
			if s := h.node.Status(); s.State != management.LinkNone || s.Attempt != nil {
				t.Errorf("after an unlink: %+v with attempt %+v", s, s.Attempt)
			}
		})
	}
}

func TestALinkWhoseAskerLeftSaysSoAndTheSameCodeStillLinks(t *testing.T) {
	h := newSlowHome(t)
	join := madeCode(t, h.pair, 1).Join
	ctx, leave := context.WithCancel(t.Context())
	done := h.start(ctx, join)
	leave()
	if err := <-done; err == nil {
		t.Fatal("the link went on without the page that asked for it")
	}
	a := h.node.Status().Attempt
	if a == nil || a.EndedAt == nil || a.Code != management.LinkAskerLeft || a.Error != errAskerLeft.Error() {
		t.Fatalf("the attempt is %+v, want it ended because its page closed", a)
	}
	h.answer()
	if s, err := h.node.Link(t.Context(), join, ""); err != nil || s.State != management.LinkLinked || s.Attempt != nil {
		t.Fatalf("the same code again: %+v, %v", s, err)
	}
}

func TestAFailedLinkSaysWhyAndLeavesHowTheLastLinkEnded(t *testing.T) {
	p := newPair(t)
	ended := &management.LinkEnded{Why: management.EndedUnlinkedByHome, At: second(time.Now())}
	p.node.mu.Lock()
	p.node.setEnded(ended)
	p.node.mu.Unlock()
	if _, err := p.node.Link(t.Context(), p.srv.URL, ""); err == nil {
		t.Fatal("a home that takes no requests took one")
	}
	s := p.node.Status()
	if s.Attempt == nil || s.Attempt.EndedAt == nil || s.Attempt.Code != "link_closed" || !strings.Contains(s.Attempt.Error, "not taking link requests") || s.Ended == nil || *s.Ended != *ended {
		t.Fatalf("the status is %+v with attempt %+v", s, s.Attempt)
	}
	if again := newNodeIn(filepath.Dir(p.node.file.Path()), p.node.self).Status(); again.Attempt != nil || again.Ended == nil {
		t.Errorf("after a restart: attempt %+v, ended %+v; want only how the last link ended", again.Attempt, again.Ended)
	}
	if err := p.node.CanLink(); err != nil {
		t.Errorf("a failed try is in the way of the next: %v", err)
	}
}

func TestAPluxyThatIsLinkingSaysWhyDevicesCannotLinkToIt(t *testing.T) {
	h := newSlowHome(t)
	if _, err := h.home.Open(0); err != nil {
		t.Fatal(err)
	}
	here := NewHome(filepath.Join(t.TempDir(), "devices.json"), h.node.self)
	here.SetIsNode(h.node.HomeBlocker)
	t.Cleanup(here.Stop)
	refused := func(when, want, not string) {
		t.Helper()
		_, open := here.Open(0)
		_, code := here.NewCode(1, 0, []string{h.srv.URL}, nil)
		_, approve := here.Approve("a request")
		for what, err := range map[string]error{"taking requests": open, "making a join code": code, "approving": approve} {
			if !errors.Is(err, ErrIsNode) || !strings.Contains(err.Error(), want) || not != "" && strings.Contains(err.Error(), not) {
				t.Errorf("%s, %s: %v; want it to say %q", when, what, err, want)
			}
		}
	}
	done := h.start(t.Context(), h.srv.URL)
	refused("while your home is asked", "cannot be cancelled", "pluxy unlink")
	h.answer()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	refused("while your home decides", "pluxy unlink cancels the request", "is linked to a home")
	h.approve(t, h.node.Status().Match)
	refused("once linked", "is linked to a home", "")
	if _, err := h.node.Unlink(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := here.NewCode(1, 0, []string{h.srv.URL}, nil); err != nil {
		t.Errorf("after an unlink: %v", err)
	}
}

func TestAJoinCodeTakenForAnAddressIsNeverShown(t *testing.T) {
	p := newPair(t)
	join := madeCode(t, p, 1).Join
	bare := strings.TrimPrefix(join, management.JoinCodePrefix)
	for _, typed := range []string{bare, "http://" + join, strings.ToUpper(management.JoinCodePrefix) + bare, "https://" + bare + ":7589"} {
		_, err := p.node.Link(t.Context(), typed, "")
		if err == nil || !strings.Contains(err.Error(), "copy all of it") || strings.Contains(err.Error(), bare) {
			t.Errorf("Link = %v, want it refused without the code in the reply", err)
		}
		if a := p.node.Status().Attempt; a != nil {
			t.Errorf("the status shows an attempt %+v", a)
		}
	}
}

func TestInvalidHomeAddressDoesNotEchoPastedText(t *testing.T) {
	for _, address := range []string{"https://home.invalid/pasted-value", "https://pasted-value:badport", "https://home.invalid?code=pasted-value"} {
		if _, err := NormalizeAddress(address); err == nil || strings.Contains(err.Error(), "pasted-value") {
			t.Error("expected an address error without the pasted value")
		}
	}
}
