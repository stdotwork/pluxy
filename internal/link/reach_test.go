package link

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/management"
)

type tokensSeen struct {
	mu   sync.Mutex
	asks int
	seen []string
}

func (s *tokensSeen) watch(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.asks++
		if a := r.Header.Get("Authorization"); a != "" {
			s.seen = append(s.seen, r.Method+" "+r.URL.Path)
		}
		s.mu.Unlock()
		h.ServeHTTP(w, r)
	})
}

func (s *tokensSeen) read() (int, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.asks, s.seen
}

func TestADeviceGivesItsTokenOnlyToItsHome(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		now  http.HandlerFunc
		says string
	}{
		"another pluxy": {func(w http.ResponseWriter, _ *http.Request) {
			respond.JSON(w, http.StatusOK, management.Descriptor{CoreID: strings.Repeat("9", 32), Name: "someone-else"})
		}, "answers as another pluxy (someone-else)"},
		"a web server": {func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>hello</html>")) }, "did not answer as a pluxy home"},
		"a server that refuses everything": {func(w http.ResponseWriter, _ *http.Request) {
			respond.Error(w, http.StatusUnauthorized, "unauthorized", "sign in")
		}, "sign in"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := newPair(t)
			p.approve(t, p.link(t).Match)
			p.node.Stop()
			var seen tokensSeen
			mux := http.NewServeMux()
			mux.Handle("/", seen.watch(c.now))
			p.serving.Store(mux)
			p.node = p.newNode(t)
			eventually(t, "the device looks for its home", func() bool { asks, _ := seen.read(); return asks > 0 })
			if _, tokens := seen.read(); len(tokens) > 0 {
				t.Fatalf("the device sent its token with %v to a server that is not its home", tokens)
			}
			eventually(t, "the device says who answers at its home's address", func() bool {
				return strings.Contains(p.node.Status().LastError, c.says)
			})
			if _, err := p.node.MoveAccount(context.Background(), homeOf(p.node), "m1", json.RawMessage(`{"secret":"x"}`)); !NotSent(err) || !MoveRefused(err) || HomeDeclinedMove(err) {
				t.Errorf("a move to it: %v, want it not sent, and no answer from the home", err)
			}
			if s := p.node.Status(); s.State != management.LinkLinked {
				t.Errorf("the device is %+v, want it still linked", s)
			}
			if r, err := p.node.Unlink(context.Background()); err != nil || r.HomeTold {
				t.Errorf("Unlink: %+v, %v; want it unlinked with the home not told", r, err)
			}
			if _, tokens := seen.read(); len(tokens) > 0 {
				t.Fatalf("the device sent its token with %v to a server that is not its home", tokens)
			}
		})
	}
}

func TestTheTokenGoesToTheMachineThatAnsweredAsTheHome(t *testing.T) {
	t.Parallel()
	f := &fakeNetwork{peers: []string{"100.100.5.5"}, answers: map[string][][]string{"home.tail.test": {{"100.100.5.5"}, {"192.168.1.20"}}}}
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	f.home = p.srv.Listener.Addr().String()
	restartNode(t, p, func(n *Node) {
		n.resolve, n.dialIP = f.resolve, f.dial
		n.SetEncrypts(f.encrypts)
		n.link.Address, n.link.Addresses = "http://home.tail.test", nil
	})
	eventually(t, "the device is online", func() bool { return online(p.node) })
	if d := f.dials(); slices.ContainsFunc(d, func(a string) bool { return a != "100.100.5.5:80" }) {
		t.Fatalf("the device dialed %v, want only the machine it checked", d)
	}
}

func TestAMoveThatFindsNoHomeKeepsTheReason(t *testing.T) {
	t.Parallel()
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	p.srv.Close()
	_, err := p.node.MoveAccount(context.Background(), homeOf(p.node), "m1", json.RawMessage(`{}`))
	if !NotSent(err) || !errors.Is(err, ErrUnreachable) {
		t.Fatalf("a move with no home at its address: %v, want the home unreachable and nothing sent", err)
	}
}
