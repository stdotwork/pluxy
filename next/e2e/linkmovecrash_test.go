package e2e

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/examples/oauth/oauthtest"
	mgmt "github.com/stdotwork/pluxy/next/management"
)

func (h *stoppableHome) credentials() string {
	return filepath.Join(filepath.Dir(h.path), "credentials")
}

func (h *stoppableHome) crash(t *testing.T) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(h.credentials(), ".lock"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatalf("the credentials folder's lock names no process: %q", b)
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Kill(); err != nil {
		t.Fatalf("killing core %d: %v", pid, err)
	}
	h.stop()
}

type movingRecord struct {
	Home   string `json:"home"`
	Moving *struct {
		Move string `json:"move"`
	} `json:"moving"`
	MovedFrom *struct {
		Move string `json:"move"`
	} `json:"moved_from"`
}

func (h *stoppableHome) stored(t *testing.T, id string) (movingRecord, bool) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(h.credentials(), id+".json"))
	if errors.Is(err, fs.ErrNotExist) {
		return movingRecord{}, false
	}
	if err != nil {
		t.Fatal(err)
	}
	var s movingRecord
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatalf("%s.json: %v", id, err)
	}
	return s, true
}

type moveCall struct {
	code    int
	errCode string
	err     error
}

func moveInBackground(dev linkCore, id string) <-chan moveCall {
	out := make(chan moveCall, 1)
	go func() {
		req, err := http.NewRequest(http.MethodPost, dev.base+"/v0/management/accounts/"+id+"/move-to-home", nil)
		if err != nil {
			out <- moveCall{err: err}
			return
		}
		req.Header.Set("Authorization", "Bearer "+managementKey)
		resp, err := (&http.Client{Timeout: time.Minute}).Do(req)
		if err != nil {
			out <- moveCall{err: err}
			return
		}
		defer resp.Body.Close()
		var o moveOut
		_ = json.NewDecoder(resp.Body).Decode(&o)
		out <- moveCall{code: resp.StatusCode, errCode: o.Error.Code}
	}()
	return out
}

func holdFirst(t *testing.T, hook *atomic.Value) (<-chan struct{}, func()) {
	arrived, proceed := make(chan struct{}), make(chan struct{})
	var once sync.Once
	hook.Store(func(string) {
		once.Do(func() {
			close(arrived)
			<-proceed
		})
	})
	release := sync.OnceFunc(func() { close(proceed) })
	t.Cleanup(release)
	return arrived, release
}

func waitOn[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(60 * time.Second):
		t.Fatalf("not within 60s: %s", what)
		var zero T
		return zero
	}
}

type crashRig struct {
	srv     *oauthtest.Server
	home    *stoppableHome
	dev     *stoppableHome
	front   *failingFront
	revoked int
	paused  bool
}

func newCrashRig(t *testing.T) *crashRig {
	t.Helper()
	r := &crashRig{srv: oauthtest.New(t), home: startStoppableHome(t), dev: startStoppableHome(t)}
	deviceLogin(t, r.dev.base, r.srv, "mine")
	r.front = frontHome(t, r.home.base)
	linkDevice(t, linkCore{base: r.front.URL, state: r.home.state, env: r.home.env}, r.dev.linkCore)
	within(t, 10*time.Second, "the device is online with its home", func() bool {
		return r.dev.linkStatus(t).Connection == mgmt.ConnectionOnline
	})
	return r
}

func (r *crashRig) chatThenRevoke(t *testing.T, on string) {
	t.Helper()
	if status := plainChat(t, r.dev.linkCore); status != http.StatusOK {
		t.Fatalf("a chat through the device on %s: status %d", on, status)
	}
	r.srv.RevokeAccess(lastChatToken(t, r.srv))
	r.revoked = r.srv.RefreshCalls()
}

func (r *crashRig) devicePausedWithoutRefresh(t *testing.T) {
	t.Helper()
	m, refreshable := r.dev.moving(t, "mine")
	if m == nil || refreshable || r.dev.sources(t)["mine"] != "login" {
		t.Fatalf("the device's own copy: moving %+v, refreshable %v, source %q; want it paused", m, refreshable, r.dev.sources(t)["mine"])
	}
	r.chatThenRevoke(t, "its paused copy")
	plainChat(t, r.dev.linkCore)
	if res := r.dev.cli(t, "account", "refresh", "mine"); res.code == 0 {
		t.Errorf("pluxy account refresh on the paused copy: %+v, want it refused", res)
	}
	if n := r.srv.RefreshCalls() - r.revoked; n != 0 {
		t.Fatalf("refresh calls while the move may have reached the home = %d, want 0", n)
	}
	r.paused = true
}

func (r *crashRig) endsOnTheHome(t *testing.T) {
	t.Helper()
	within(t, 60*time.Second, "the move finishes and the home lends the account back", func() bool {
		return r.dev.sources(t)["mine"] == "home"
	})
	if got := r.home.sources(t); len(got) != 1 || got["mine"] != "login" {
		t.Fatalf("the home has %v, want exactly its own copy of mine", got)
	}
	if m, refreshable := r.home.moving(t, "mine"); m != nil || !refreshable {
		t.Fatalf("the home's copy: moving %+v, refreshable %v; want it refreshed there", m, refreshable)
	}
	if m, refreshable := r.dev.moving(t, "mine"); m != nil || refreshable {
		t.Fatalf("the device's lent copy: moving %+v, refreshable %v; want neither", m, refreshable)
	}
	if !r.paused {
		r.chatThenRevoke(t, "the lent copy")
	}
	if status := plainChat(t, r.dev.linkCore); status != http.StatusOK {
		t.Fatalf("a chat through the device after the provider revoked the token: status %d", status)
	}
	if n := r.srv.RefreshCalls() - r.revoked; n != 1 {
		t.Errorf("refresh calls since the token was revoked = %d, want exactly 1, made by the home", n)
	}
}

func (r *crashRig) resendOnReconnect(t *testing.T) {
	t.Helper()
	r.front.fail.Store("")
	r.home.crash(t)
	r.home.start(t)
}

func TestAMoveToTheHomeSurvivesACrashAtEachStep(t *testing.T) {
	t.Run("device killed after marking the account moving, before the home has it", func(t *testing.T) {
		r := newCrashRig(t)
		r.front.fail.Store("unsent")
		arrived, release := holdFirst(t, &r.front.onMove)
		call := moveInBackground(r.dev.linkCore, "mine")
		waitOn(t, arrived, "the device sends the move")
		r.dev.crash(t)
		release()
		waitOn(t, call, "the move call ends with the device")

		if s, ok := r.dev.stored(t, "mine"); !ok || s.Moving == nil {
			t.Fatalf("the killed device's copy of mine: %+v, kept %v; want it kept and moving", s, ok)
		}
		if _, ok := r.home.sources(t)["mine"]; ok {
			t.Fatal("the home holds mine, though the move never reached it")
		}
		r.dev.start(t)
		within(t, 60*time.Second, "the restarted device sends the move again", func() bool {
			return r.front.sends("mine") == 2
		})
		r.devicePausedWithoutRefresh(t)
		r.resendOnReconnect(t)
		r.endsOnTheHome(t)
	})

	t.Run("home killed after keeping the account, before its reply", func(t *testing.T) {
		r := newCrashRig(t)
		r.front.fail.Store("cut")
		arrived, release := holdFirst(t, &r.front.afterMove)
		call := moveInBackground(r.dev.linkCore, "mine")
		waitOn(t, arrived, "the home answers the move")
		r.home.crash(t)
		release()
		if c := waitOn(t, call, "the move call"); c.code != http.StatusBadGateway || c.errCode != "move_pending" {
			t.Fatalf("a move whose home was killed before its reply: %+v; want 502 move_pending", c)
		}

		dev, _ := r.dev.stored(t, "mine")
		home, ok := r.home.stored(t, "mine")
		if !ok || home.MovedFrom == nil || dev.Moving == nil || home.MovedFrom.Move != dev.Moving.Move {
			t.Fatalf("the killed home's copy %+v (kept %v), the device's %+v; want the home's to record the device's move", home, ok, dev)
		}
		r.devicePausedWithoutRefresh(t)
		r.front.fail.Store("")
		r.home.start(t)
		r.endsOnTheHome(t)
	})

	t.Run("device killed after the home's reply, before deleting its copy", func(t *testing.T) {
		r := newCrashRig(t)
		r.front.fail.Store("relay")
		arrived, release := holdFirst(t, &r.front.afterMove)
		call := moveInBackground(r.dev.linkCore, "mine")
		waitOn(t, arrived, "the home answers the move")
		r.dev.crash(t)
		release()
		waitOn(t, call, "the move call ends with the device")

		if s, ok := r.dev.stored(t, "mine"); !ok || s.Moving == nil {
			t.Fatalf("the killed device's copy of mine: %+v, kept %v; want it kept and moving", s, ok)
		}
		r.front.fail.Store("unsent")
		r.dev.start(t)
		within(t, 60*time.Second, "the restarted device sends the move again", func() bool {
			return r.front.sends("mine") == 2
		})
		r.devicePausedWithoutRefresh(t)
		r.resendOnReconnect(t)
		r.endsOnTheHome(t)
	})

	t.Run("device killed after deleting its copy, before asking for the accounts again", func(t *testing.T) {
		r := newCrashRig(t)
		r.front.fail.Store("relay")
		arrived, release := holdFirst(t, &r.front.afterMove)
		call := moveInBackground(r.dev.linkCore, "mine")
		waitOn(t, arrived, "the home answers the move")
		r.front.cutLinks()
		release()
		within(t, 10*time.Second, "the device deletes its own copy", func() bool {
			s, ok := r.dev.stored(t, "mine")
			return !ok || s.Home != ""
		})
		r.dev.crash(t)
		waitOn(t, call, "the move call")

		r.dev.start(t)
		r.endsOnTheHome(t)
		if n := r.front.sends("mine"); n != 1 {
			t.Fatalf("the device sent the move %d times, want once: its copy was already gone", n)
		}
	})

	t.Run("home killed while it writes the account", func(t *testing.T) {
		r := newCrashRig(t)
		r.front.fail.Store("cut")
		arrived, release := holdFirst(t, &r.front.onMove)
		call := moveInBackground(r.dev.linkCore, "mine")
		waitOn(t, arrived, "the device sends the move")
		r.home.crash(t)
		half := filepath.Join(r.home.credentials(), ".tmp-crashed")
		if err := os.WriteFile(half, []byte(`{"format":1,"id":"mine","exten`), 0o600); err != nil {
			t.Fatal(err)
		}
		release()
		if c := waitOn(t, call, "the move call"); c.code != http.StatusBadGateway || c.errCode != "move_pending" {
			t.Fatalf("a move whose home was killed while writing it: %+v; want 502 move_pending", c)
		}

		if _, ok := r.home.stored(t, "mine"); ok {
			t.Fatal("the killed home kept mine, though it was killed before its write finished")
		}
		r.devicePausedWithoutRefresh(t)
		r.front.fail.Store("")
		r.home.start(t)
		r.endsOnTheHome(t)
		if _, err := os.Stat(half); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the half-written file is still there after the home restarted: %v", err)
		}
	})
}
