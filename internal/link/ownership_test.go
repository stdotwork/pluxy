package link

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
)

func TestAnOldOrLimitedLinkCannotSilentlyReplaceAHome(t *testing.T) {
	for _, older := range []bool{false, true} {
		t.Run(map[bool]string{true: "older", false: "limited"}[older], func(t *testing.T) {
			p := newPairBehind(t, func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if older && r.URL.Path == replacedPath {
						http.NotFound(w, r)
						return
					}
					next.ServeHTTP(w, r)
				})
			})
			p.approve(t, p.link(t).Match)
			if !older {
				if _, err := p.home.Limit(nodeID, &[]string{"work"}); err != nil {
					t.Fatal(err)
				}
			}
			_, err := p.node.Replace(t.Context())
			var he *HomeError
			if !errors.As(err, &he) || older && !strings.Contains(he.Message, "Update") || !older && he.Status != http.StatusForbidden {
				t.Fatalf("take-over result: %v", err)
			}
			if _, found, err := p.node.replacementFile().load(); found || err != nil {
				t.Fatal("a refused takeover left a notice to send later")
			}
			if p.node.Status().State != management.LinkLinked || p.home.RenewalPause("work") != "" {
				t.Fatal("the refused takeover changed the link or stopped renewals")
			}
		})
	}
}

func TestAReplacementNoticeSurvivesARestartWithoutKeepingTheLinkToken(t *testing.T) {
	var offline atomic.Bool
	p := newPairBehind(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if offline.Load() {
				http.Error(w, "away", http.StatusServiceUnavailable)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	p.approve(t, p.link(t).Match)
	p.node.mu.Lock()
	token := p.node.link.Token
	p.node.mu.Unlock()
	offline.Store(true)
	if told, err := p.node.Replace(t.Context()); err != nil || told {
		t.Fatalf("replacing an offline home: told %v, error %v", told, err)
	}
	if retry, err := p.node.ConfirmReplacement(t.Context()); !retry || err != nil {
		t.Fatalf("confirming the offline replacement: %v %v", retry, err)
	}
	p.node.Stop()
	n := p.newNode(t)
	if n.Busy() {
		t.Fatal("the replacement still links to the old home")
	}
	b, err := os.ReadFile(n.replacementFile().path)
	if err != nil || strings.Contains(string(b), token) {
		t.Fatal("missing notice or it still holds the device's link token")
	}
	offline.Store(false)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	n.RetryReplacement(ctx, p.home)
	if why := p.home.RenewalPause("work"); !strings.Contains(why, "work laptop took over") {
		t.Fatalf("the returning home missed the replacement: %q", why)
	}
	if _, err := os.Stat(n.replacementFile().path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the acknowledged notice is still queued")
	}
}

func TestAReplacedHomeCannotResumeOnRestartOrByRemovingDevices(t *testing.T) {
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	if told, err := p.node.Replace(t.Context()); !told || err != nil {
		t.Fatalf("telling the home: %v %v", told, err)
	}
	if _, err := p.home.Remove(nodeID); err != nil {
		t.Fatal(err)
	}
	p.home.Stop()
	h := NewHome(filepath.Join(p.homeDir, "devices.json"), Self{CoreID: homeID})
	defer h.Stop()
	if h.RenewalPause("a") == "" {
		t.Fatal("removing the last device or restarting let the old home renew")
	}
	if err := h.MovingTo(management.LinkHome{CoreID: nodeID, Name: "laptop"}, []string{"a"}); err != nil {
		t.Fatal(err)
	}
	if h.RenewalPause("a") == "" || h.RenewalPause("new") != "" {
		t.Fatal("the pending handover must stop only the original sign-in from renewing")
	}
	h.HandedOver("a")
	if h.RenewalPause("a") != "" {
		t.Fatal("a completed handover surprised the next restore")
	}
}

func TestLongSilenceOrAnEarlierClockCannotAuthorizeRenewal(t *testing.T) {
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	p.node.Stop()
	eventually(t, "device offline", func() bool { return !p.home.AnyOnline() })
	h := p.home
	h.mu.Lock()
	seen := *h.devices.list[0].LastSeen
	h.mu.Unlock()
	for _, gap := range []time.Duration{24 * time.Hour, -24 * time.Hour} {
		h.mu.Lock()
		h.now = func() time.Time { return seen.Add(gap) }
		h.mu.Unlock()
		if h.RenewalPause("a") == "" {
			t.Fatalf("renewal allowed after clock gap %s", gap)
		}
	}
}

func TestReplacementWaitsForAnInFlightRenewal(t *testing.T) {
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	finish, why := p.home.BeginRenewal("a")
	if why != "" {
		t.Fatal(why)
	}
	finish = sync.OnceFunc(finish)
	defer finish()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() { _, err := p.node.Replace(ctx); result <- err }()
	eventually(t, "the notice waits for renewal", func() bool {
		if !p.home.owner.renewals.TryRLock() {
			return true
		}
		p.home.owner.renewals.RUnlock()
		return false
	})
	finish()
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if done, _ := p.home.BeginRenewal("b"); done != nil {
		done()
		t.Fatal("another renewal started after the replacement")
	}
}

func TestTwoCopiesOfALinkedDiskCannotBothTakeOver(t *testing.T) {
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	copyDir := t.TempDir()
	linkFile, err := os.ReadFile(p.node.file.Path())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(copyDir, "home-link.json"), linkFile, 0600); err != nil {
		t.Fatal(err)
	}
	copy := newNodeIn(copyDir, p.node.self)
	defer copy.Stop()
	if told, err := p.node.Replace(t.Context()); !told || err != nil {
		t.Fatalf("first takeover: %v %v", told, err)
	}
	_, err = copy.Replace(t.Context())
	var he *HomeError
	if !errors.As(err, &he) || he.Status != http.StatusConflict {
		t.Fatalf("a second copy of the same computer took over: %v", err)
	}
}

func TestADeviceThatLeavesWithoutSayingWhetherItTookOver(t *testing.T) {
	for _, old := range []bool{true, false} {
		p := newPairBehind(t, func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if old && r.Method == http.MethodDelete {
					r.URL.RawQuery = ""
				}
				next.ServeHTTP(w, r)
			})
		})
		p.approve(t, p.link(t).Match)
		if u, err := p.node.Unlink(t.Context()); err != nil || !u.HomeTold {
			t.Fatalf("unlink: %+v %v", u, err)
		}
		restartHome(p)
		if why := p.home.RenewalPause("work"); (why != "") != old {
			t.Fatalf("older device %v, renewal warning %q", old, why)
		}
	}
}

func TestAReconnectedDeviceHasToCheckInAgainAfterTheNextAbsence(t *testing.T) {
	p := newPair(t)
	p.approve(t, p.link(t).Match)
	p.node.Stop()
	restartHome(p)
	if err := p.home.Keep(); err != nil {
		t.Fatal(err)
	}
	if why := p.home.RenewalPause("work"); why != "" {
		t.Fatal(why)
	}
	p.home.RecheckDevices()
	if p.home.RenewalPause("work") == "" {
		t.Fatal("a clock jump could reuse the previous choice")
	}
	if err := p.home.Keep(); err != nil {
		t.Fatal(err)
	}
	p.node = p.newNode(t)
	eventually(t, "device reconnects", p.home.AnyOnline)
	p.node.Stop()
	eventually(t, "device disconnects again", func() bool { return !p.home.AnyOnline() })
	p.home.mu.Lock()
	p.home.now = func() time.Time { return time.Now().Add(time.Hour) }
	p.home.mu.Unlock()
	if p.home.RenewalPause("work") == "" {
		t.Fatal("a past choice authorized another absence")
	}
}

func TestRetryAfterTheOldHomePausedButItsAnswerWasLost(t *testing.T) {
	var swallowed atomic.Bool
	p := newPairBehind(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == replacedPath && !swallowed.Swap(true) {
				next.ServeHTTP(httptest.NewRecorder(), r)
				http.Error(w, "lost", http.StatusBadGateway)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	p.approve(t, p.link(t).Match)
	if _, err := p.node.Replace(t.Context()); err == nil || p.home.RenewalPause("work") == "" {
		t.Fatal("the home should have paused without the device hearing the answer")
	}
	if told, err := p.node.Replace(t.Context()); !told || err != nil {
		t.Fatalf("the same computer could not finish: %v %v", told, err)
	}
}

func TestAnUnchosenOfflineRestoreCannotClaimTheReturningHome(t *testing.T) {
	var offline atomic.Bool
	p := newPairBehind(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if offline.Load() {
				http.Error(w, "away", http.StatusServiceUnavailable)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	p.approve(t, p.link(t).Match)
	offline.Store(true)
	if told, err := p.node.Replace(t.Context()); told || err != nil {
		t.Fatalf("offline: %v %v", told, err)
	}
	offline.Store(false)
	if err := p.node.retryReplacement(t.Context(), p.home); err != nil || p.home.RenewalPause("work") != "" {
		t.Fatal("an unchosen backup claimed the returning home")
	}
	if retry, err := p.node.ConfirmReplacement(t.Context()); retry || err != nil || p.home.RenewalPause("work") == "" {
		t.Fatalf("the chosen backup did not claim the returning home: %v %v", retry, err)
	}
}
