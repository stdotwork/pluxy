package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/examples/oauth/oauthtest"
	"github.com/stdotwork/pluxy/internal/tailscale/tailscaletest"
	"github.com/stdotwork/pluxy/internal/testenv"
	mgmt "github.com/stdotwork/pluxy/management"
)

type moveOut struct {
	mgmt.MoveToHomeReply
	Error struct {
		Code string `json:"code"`
	} `json:"error"`
}

func moveToHome(t *testing.T, c linkCore, id string) (int, mgmt.MoveToHomeReply, string) {
	t.Helper()
	var out moveOut
	code := manage(t, c.base, http.MethodPost, "/accounts/"+id+"/move-to-home", nil, &out)
	return code, out.MoveToHomeReply, out.Error.Code
}

func lendsBack(t *testing.T, home, dev linkCore, id string) {
	t.Helper()
	within(t, 60*time.Second, "your home lends "+id+" back to the device", func() bool {
		return home.sources(t)[id] == "login" && dev.sources(t)[id] == "home" && dev.publicID(t, id) == home.publicID(t, id)
	})
}

func copyCredentials(t *testing.T, from, to string) {
	t.Helper()
	entries, err := os.ReadDir(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(to, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		b, err := os.ReadFile(filepath.Join(from, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(to, e.Name()), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestADeviceMovesItsOwnSignInToTheHomeAndItIsLentBack(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home, dev := startStoppableHome(t), oauthLinkCore(t)
	deviceLogin(t, dev.base, srv, "mine")
	if dev.sources(t)["mine"] != "login" {
		t.Fatalf("before the move the device's sign-in is %q, want login", dev.sources(t)["mine"])
	}
	linkDevice(t, home.linkCore, dev)

	code, reply, _ := moveToHome(t, dev, "mine")
	if code != http.StatusOK || reply.Account != "mine" || reply.Home.CoreID == "" {
		t.Fatalf("move to home: status %d, %+v", code, reply)
	}
	lendsBack(t, home.linkCore, dev, "mine")
	if got := home.sources(t)["mine"]; got != "login" {
		t.Fatalf("the home holds the account as %q, want its own login", got)
	}

	if status := plainChat(t, dev); status != http.StatusOK {
		t.Fatalf("a chat through the device after the move: status %d", status)
	}
	lent := lastChatToken(t, srv)
	refreshed := srv.RefreshCalls()
	srv.RevokeAccess(lent)
	if status := plainChat(t, dev); status != http.StatusOK {
		t.Fatalf("a chat through the device after the provider revoked the lent token: status %d", status)
	}
	if n := srv.RefreshCalls() - refreshed; n != 1 {
		t.Errorf("refresh calls after the revoke = %d, want exactly 1, made by the home", n)
	}
	if tokens := srv.ChatTokens(); tokens[len(tokens)-1] == lent {
		t.Errorf("the device kept using the revoked token")
	}
}

func TestAMovedAccountStaysUsableOnTheDeviceWhenTheHomeLeavesRightAfterTakingIt(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home, dev, front := behindAFront(t, srv)
	front.fail.Store("relay")
	arrived, release := holdFirst(t, &front.afterMove)
	call := moveInBackground(dev, "mine")
	waitOn(t, arrived, "your home answers the move")
	home.stop()
	release()
	if c := waitOn(t, call, "the move call"); c.code != http.StatusOK {
		t.Fatalf("the move the home took: %+v, want 200", c)
	}

	refreshed := srv.RefreshCalls()
	if status := plainChat(t, dev); status != http.StatusOK {
		t.Fatalf("a chat through the device while its home is away: status %d, want the moved account to go on working", status)
	}
	if got := dev.sources(t)["mine"]; got != "home" {
		t.Fatalf("the device holds the moved account as %q, want its home's", got)
	}
	srv.RevokeAccess(lastChatToken(t, srv))
	plainChat(t, dev)
	if n := srv.RefreshCalls() - refreshed; n != 0 {
		t.Fatalf("the device refreshed the account it handed over %d times, want none: only the home renews it", n)
	}

	home.start(t)
	within(t, 60*time.Second, "your home lends the account back", func() bool {
		return plainChat(t, dev) == http.StatusOK
	})
}

func TestAMoveWhileTheHomeIsAwayChangesNothing(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home, dev := startStoppableHome(t), oauthLinkCore(t)
	deviceLogin(t, dev.base, srv, "mine")
	linkDevice(t, home.linkCore, dev)
	within(t, 10*time.Second, "the device lists your home's view of its link", func() bool {
		return dev.linkStatus(t).Connection == mgmt.ConnectionOnline
	})
	home.stop()
	within(t, 10*time.Second, "the device notices your home is away", func() bool {
		return dev.linkStatus(t).Connection != mgmt.ConnectionOnline
	})

	code, _, errCode := moveToHome(t, dev, "mine")
	if code != http.StatusBadGateway || errCode != "home_unreachable" {
		t.Fatalf("move while the home is away: status %d, code %q; want 502 home_unreachable", code, errCode)
	}
	if got := dev.sources(t)["mine"]; got != "login" {
		t.Fatalf("after the refused move the device's sign-in is %q, want its own login", got)
	}
	if status := plainChat(t, dev); status != http.StatusOK {
		t.Fatalf("a chat through the device after the refused move: status %d", status)
	}
}

func TestAMoveThatCannotConnectToTheHomeSendsNothingAndKeepsTheRefresh(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home, dev := startStoppableHome(t), oauthLinkCore(t)
	deviceLogin(t, dev.base, srv, "mine")
	front := frontHome(t, home.base)
	linkDevice(t, linkCore{base: front.URL, state: home.state, env: home.env}, dev)
	within(t, 10*time.Second, "the device is online with its home", func() bool {
		return dev.linkStatus(t).Connection == mgmt.ConnectionOnline
	})
	front.listen.Close()

	code, _, errCode := moveToHome(t, dev, "mine")
	if code != http.StatusBadGateway || errCode != "home_unreachable" {
		t.Fatalf("a move whose connection to the home was refused: status %d, code %q; want 502 home_unreachable", code, errCode)
	}
	if n := front.sends("mine"); n != 0 {
		t.Fatalf("the home was sent the move %d times, want nothing sent", n)
	}
	refreshesItsOwn(t, dev, srv, "mine")
}

func TestAMoveTheHomeRefusesKeepsTheDevicesCopyAndItsRefresh(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home, dev := startStoppableHome(t), oauthLinkCore(t)
	deviceLogin(t, dev.base, srv, "mine")
	deviceLogin(t, home.base, otherUser(t), "mine")
	linkDevice(t, home.linkCore, dev)

	code, _, errCode := moveToHome(t, dev, "mine")
	if code != http.StatusConflict || errCode != "conflict" {
		t.Fatalf("move of an account ID the home gave another account: status %d, code %q; want 409 conflict", code, errCode)
	}
	if got := dev.sources(t)["mine"]; got != "login" {
		t.Fatalf("after the refusal the device's sign-in is %q, want its own login", got)
	}
	if status := plainChat(t, dev); status != http.StatusOK {
		t.Fatalf("a chat through the device after the refusal: status %d", status)
	}
	lent := lastChatToken(t, srv)
	refreshed := srv.RefreshCalls()
	srv.RevokeAccess(lent)
	if status := plainChat(t, dev); status != http.StatusOK {
		t.Fatalf("after the refusal the device's own refresh did not run: status %d", status)
	}
	if n := srv.RefreshCalls() - refreshed; n != 1 {
		t.Errorf("refresh calls after the revoke = %d, want exactly 1: the device renews its own sign-in again", n)
	}
}

func TestAMoveOfAnAccountTheHomeAlreadyHasEndsWithTheHomesOne(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		deviceLast bool
		renewals   int
	}{
		"the home signed in last":   {false, 0},
		"the device signed in last": {true, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			srv := oauthtest.New(t)
			home, dev := startStoppableHome(t), oauthLinkCore(t)
			signIns := []func(){
				func() { deviceLogin(t, dev.base, srv, "mine") },
				func() { deviceLogin(t, home.base, srv, "work") },
			}
			if c.deviceLast {
				slices.Reverse(signIns)
			}
			signIns[0]()
			time.Sleep(2 * time.Second)
			signIns[1]()
			linkDevice(t, home.linkCore, dev)

			before := srv.RefreshCalls()
			if code, reply, errCode := moveToHome(t, dev, "mine"); code != http.StatusOK || reply.Account != "work" {
				t.Fatalf("moving an account the home has as work: status %d, code %q, account %q; want 200 and work", code, errCode, reply.Account)
			}
			if n := srv.RefreshCalls() - before; n != c.renewals {
				t.Errorf("the move renewed a sign-in %d times, want %d: only a newer one from the device is checked", n, c.renewals)
			}
			within(t, 60*time.Second, "the device lists the account once, as your home's work", func() bool {
				got := dev.sources(t)
				return len(got) == 1 && got["work"] == "home"
			})
			if got := home.sources(t); len(got) != 1 || got["work"] != "login" {
				t.Fatalf("the home has %v, want only its own work", got)
			}
			if status := plainChat(t, dev); status != http.StatusOK {
				t.Fatalf("a chat through the device: status %d", status)
			}
			refreshed := srv.RefreshCalls()
			srv.RevokeAccess(lastChatToken(t, srv))
			if status := plainChat(t, dev); status != http.StatusOK {
				t.Fatalf("a chat after the provider revoked the token: status %d", status)
			}
			if n := srv.RefreshCalls() - refreshed; n != 1 {
				t.Errorf("refresh calls after the revoke = %d, want exactly 1, made by the home", n)
			}
		})
	}
}

func TestADeviceMadeTheHomeFromABackupAndAnotherDeviceLinksToIt(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home := startStoppableHome(t)
	deviceLogin(t, home.base, srv, "work")
	backup := filepath.Join(t.TempDir(), "backup")
	copyCredentials(t, filepath.Join(filepath.Dir(home.path), "credentials"), backup)

	a, b := oauthLinkCore(t), oauthLinkCore(t)
	linkDevice(t, home.linkCore, a)
	within(t, 10*time.Second, "device a lists your home's account", func() bool {
		return a.sources(t)["work"] == "home"
	})

	home.stop()
	r := a.cli(t, "home", "take-over", backup)
	if r.code != 0 || !strings.Contains(r.stdout, "this pluxy is now a home, with 1 sign-ins") {
		t.Fatalf("pluxy home take-over: %+v", r)
	}
	if r := a.cli(t, "account", "refresh", "work"); r.code == 0 || !strings.Contains(r.stderr, "home keep") {
		t.Fatalf("restoring while the old home was offline allowed renewal without a choice: %+v", r)
	}
	if r := a.cli(t, "home", "keep"); r.code != 0 {
		t.Fatalf("choosing the replacement: %+v", r)
	}
	if got := a.sources(t)["work"]; got != "login" {
		t.Fatalf("after the take-over device a holds the account as %q, want its own login", got)
	}
	if r := a.cli(t, "account", "refresh", "work"); r.code != 0 {
		t.Fatalf("pluxy account refresh work on the new home: %+v", r)
	}
	again := a.cli(t, "home", "take-over", backup)
	if again.code != 0 || !strings.Contains(again.stdout, "with 1 sign-ins: work") {
		t.Fatalf("the same take-over run again, as after a crash partway: %+v", again)
	}
	if n := len(a.sources(t)); n != 1 {
		t.Fatalf("accounts after the take-over ran twice = %d, want 1", n)
	}

	linkDevice(t, a, b)
	within(t, 10*time.Second, "device b lists the account from your new home", func() bool {
		return b.sources(t)["work"] == "home"
	})
	if status := plainChat(t, b); status != http.StatusOK {
		t.Fatalf("a chat through device b after the take-over: status %d", status)
	}
	home.start(t)
	before := srv.RefreshCalls()
	r = home.cli(t, "account", "refresh", "work")
	if n := srv.RefreshCalls() - before; n != 0 {
		t.Fatalf("the returning home tried to renew the restored sign-in %d times", n)
	}
	if r.code == 0 || !strings.Contains(r.stderr, "home") {
		t.Fatalf("the returning home did not explain why renewal stopped: %+v", r)
	}
	if r := a.cli(t, "account", "refresh", "work"); r.code != 0 {
		t.Fatalf("the new home lost its sign-in: %+v", r)
	}
}

func otherUser(t *testing.T) *oauthtest.Server {
	t.Helper()
	srv := oauthtest.New(t)
	srv.Email, srv.UserID = "other@example.test", "user-2"
	return srv
}

func TestARefusedTakeOverLeavesTheLinkAsItWas(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home, dev := startStoppableHome(t), oauthLinkCore(t)
	deviceLogin(t, home.base, srv, "work")
	deviceLogin(t, dev.base, otherUser(t), "mine")
	linkDevice(t, home.linkCore, dev)
	within(t, 10*time.Second, "the device lists your home's account", func() bool {
		return dev.sources(t)["work"] == "home"
	})

	backup := t.TempDir()
	copyCredentials(t, filepath.Join(filepath.Dir(home.path), "credentials"), backup)
	own, err := os.ReadFile(filepath.Join(backup, "work.json"))
	if err != nil {
		t.Fatal(err)
	}
	var rec map[string]any
	if err := json.Unmarshal(own, &rec); err != nil {
		t.Fatal(err)
	}
	rec["id"] = "mine"
	clash, _ := json.Marshal(rec)
	if err := os.WriteFile(filepath.Join(backup, "mine.json"), clash, 0o600); err != nil {
		t.Fatal(err)
	}

	r := dev.cli(t, "home", "take-over", backup)
	if r.code == 0 || !strings.Contains(r.stderr, `"mine"`) {
		t.Fatalf("a take-over whose backup holds this device's own account: %+v, want it refused naming mine", r)
	}
	if s := dev.linkStatus(t); s.State != mgmt.LinkLinked {
		t.Fatalf("after the refused take-over the link is %q, want linked", s.State)
	}
	sources := dev.sources(t)
	if sources["work"] != "home" || sources["mine"] != "login" || len(sources) != 2 {
		t.Fatalf("after the refused take-over the device has %v, want work from home and its own mine", sources)
	}
}

type failingFront struct {
	URL       string
	fail      atomic.Value
	moves     atomic.Int64
	onMove    atomic.Value
	afterMove atomic.Value
	mu        sync.Mutex
	sent      []string
	backs     []net.Conn
	listen    net.Listener
}

func (f *failingFront) cutLinks() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.backs {
		c.Close()
	}
	f.backs = nil
}

func (f *failingFront) sends(account string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, a := range f.sent {
		if a == account {
			n++
		}
	}
	return n
}

func (f *failingFront) record(r *http.Request) string {
	raw, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(raw))
	var m struct {
		Account struct {
			ID string `json:"id"`
		} `json:"account"`
	}
	_ = json.Unmarshal(raw, &m)
	f.mu.Lock()
	f.sent = append(f.sent, m.Account.ID)
	f.mu.Unlock()
	return m.Account.ID
}

func frontHome(t *testing.T, base string) *failingFront {
	t.Helper()
	target, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	f := &failingFront{}
	var dialer net.Dialer
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) { pr.SetURL(target) },
		Transport: &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := dialer.DialContext(ctx, network, addr)
			if err == nil {
				f.mu.Lock()
				f.backs = append(f.backs, c)
				f.mu.Unlock()
			}
			return c, err
		}},
	}
	f.fail.Store("")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mode, _ := f.fail.Load().(string)
		account := ""
		if r.Method == http.MethodPost && r.URL.Path == "/v0/link/moves" {
			account = f.record(r)
			if hook, ok := f.onMove.Load().(func(string)); ok {
				hook(account)
			}
		}
		if r.Method != http.MethodPost || r.URL.Path != "/v0/link/moves" || mode == "" {
			proxy.ServeHTTP(w, r)
			return
		}
		switch mode {
		case "404":
			http.NotFound(w, r)
			return
		case "401":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error":{"code":"unauthorized","message":"unknown link token"}}`))
			return
		case "403":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			w.Write([]byte(`{"error":{"code":"blocked","message":"too many failed attempts from this address"}}`))
			return
		case "unsent":
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		rec := httptest.NewRecorder()
		proxy.ServeHTTP(rec, r)
		if rec.Code == http.StatusOK {
			f.moves.Add(1)
		}
		if hook, ok := f.afterMove.Load().(func(string)); ok {
			hook(account)
		}
		switch mode {
		case "relay":
			maps.Copy(w.Header(), rec.Header())
			w.WriteHeader(rec.Code)
			w.Write(rec.Body.Bytes())
		case "cut":
			if c, _, err := http.NewResponseController(w).Hijack(); err == nil {
				c.Close()
			}
		case "empty":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{}`))
		case "500":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			w.Write([]byte(`{"error":{"code":"internal","message":"this home could not keep the account"}}`))
		default:
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	t.Cleanup(srv.Close)
	f.URL = srv.URL
	f.listen = srv.Listener
	return f
}

type movingList struct {
	Accounts []struct {
		ID          string              `json:"id"`
		Source      string              `json:"source"`
		Refreshable bool                `json:"refreshable"`
		Moving      *mgmt.AccountMoving `json:"moving"`
	} `json:"accounts"`
}

func (c linkCore) moving(t *testing.T, id string) (*mgmt.AccountMoving, bool) {
	t.Helper()
	var list movingList
	if code := manage(t, c.base, http.MethodGet, "/accounts", nil, &list); code != http.StatusOK {
		t.Fatalf("GET /accounts: %d", code)
	}
	for _, a := range list.Accounts {
		if a.ID == id {
			return a.Moving, a.Refreshable
		}
	}
	t.Fatalf("no account %s", id)
	return nil, false
}

func movePendingBehindAFront(t *testing.T, srv *oauthtest.Server, mode string) (*stoppableHome, linkCore, *failingFront) {
	t.Helper()
	home, dev := startStoppableHome(t), oauthLinkCore(t)
	deviceLogin(t, dev.base, srv, "mine")
	front := frontHome(t, home.base)
	linkDevice(t, linkCore{base: front.URL, state: home.state, env: home.env}, dev)
	within(t, 10*time.Second, "the device is online with its home", func() bool {
		return dev.linkStatus(t).Connection == mgmt.ConnectionOnline
	})

	front.fail.Store(mode)
	code, _, errCode := moveToHome(t, dev, "mine")
	if code != http.StatusBadGateway || errCode != "move_pending" {
		t.Fatalf("a move whose reply the home's front failed: status %d, code %q; want 502 move_pending", code, errCode)
	}
	if front.moves.Load() != 1 {
		t.Fatalf("the home took the move %d times, want once", front.moves.Load())
	}
	m, refreshable := dev.moving(t, "mine")
	if m == nil || m.Home == "" || m.Since.IsZero() || refreshable {
		t.Fatalf("after the failed reply the device's account: moving %+v, refreshable %v; want moving, not refreshable", m, refreshable)
	}
	if got := home.sources(t)["mine"]; got != "login" {
		t.Fatalf("the home holds the account as %q, want its own login", got)
	}
	return home, dev, front
}

func TestAMoveWhoseReplyFailsStaysPausedUntilTheHomeConfirms(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"500", "502", "empty"} {
		t.Run(mode, func(t *testing.T) {
			srv := oauthtest.New(t)
			home, dev, front := movePendingBehindAFront(t, srv, mode)

			lent := ""
			if status := plainChat(t, dev); status == http.StatusOK {
				lent = lastChatToken(t, srv)
			}
			refreshed := srv.RefreshCalls()
			if lent != "" {
				srv.RevokeAccess(lent)
			}
			plainChat(t, dev)
			if r := dev.cli(t, "account", "refresh", "mine"); r.code == 0 {
				t.Errorf("pluxy account refresh on a paused move: %+v, want it refused", r)
			}
			if n := srv.RefreshCalls() - refreshed; n != 0 {
				t.Fatalf("refresh calls while the move is pending = %d, want 0: the home may hold the same single-use token", n)
			}

			front.fail.Store("")
			home.stop()
			home.start(t)
			within(t, 60*time.Second, "the device finishes the move once your home confirms it", func() bool {
				return dev.sources(t)["mine"] == "home"
			})
			if n := len(home.sources(t)); n != 1 {
				t.Fatalf("the home has %d accounts, want exactly one copy of mine", n)
			}
			if m, _ := dev.moving(t, "mine"); m != nil {
				t.Fatalf("the lent copy still shows a move: %+v", m)
			}
			if front.moves.Load() != 1 {
				t.Fatalf("the home took the move %d times through the failing front, want once", front.moves.Load())
			}
		})
	}
}

func TestAMoveTheHomeTookIsNotTakenAgainAfterItsAccountIsRemovedThere(t *testing.T) {
	srv := oauthtest.New(t)
	home, dev, front := movePendingBehindAFront(t, srv, "502")
	home.restart(t)
	within(t, 60*time.Second, "the restarted home answers the move sent again", func() bool {
		return front.moves.Load() >= 2
	})
	if r := home.cli(t, "account", "remove", "mine"); r.code != 0 {
		t.Fatalf("removing mine on the home: %+v", r)
	}
	home.restart(t)
	within(t, 60*time.Second, "your home answers the move sent again after the account was removed there", func() bool {
		return front.moves.Load() >= 3
	})
	if got := home.sources(t); len(got) != 0 {
		t.Fatalf("the home has %v after a move of an account it removed was sent again, want nothing", got)
	}

	sent := front.sends("mine")
	front.fail.Store("")
	home.restart(t)
	within(t, 60*time.Second, "the device finishes the move", func() bool {
		_, ok := dev.sources(t)["mine"]
		return front.sends("mine") > sent && !ok
	})
	if got := home.sources(t); len(got) != 0 {
		t.Fatalf("the home has %v, want the removed account to stay removed", got)
	}
}

func TestATakeOverEndsAPendingMoveWithTheHomesCopy(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home, dev, _ := movePendingBehindAFront(t, srv, "502")
	backup := t.TempDir()
	copyCredentials(t, filepath.Join(filepath.Dir(home.path), "credentials"), backup)
	home.stop()

	r := dev.cli(t, "home", "take-over", backup)
	if r.code != 0 || !strings.Contains(r.stdout, "with 1 sign-ins: mine") {
		t.Fatalf("a take-over from the home that took the pending move: %+v", r)
	}
	if r := dev.cli(t, "account", "refresh", "mine"); r.code == 0 || !strings.Contains(r.stderr, "home keep") {
		t.Fatalf("restoring while the old home was offline allowed renewal without a choice: %+v", r)
	}
	if r := dev.cli(t, "home", "keep"); r.code != 0 {
		t.Fatalf("choosing the replacement: %+v", r)
	}
	if s := dev.linkStatus(t); s.State == mgmt.LinkLinked {
		t.Fatalf("after the take-over the device is still linked")
	}
	m, refreshable := dev.moving(t, "mine")
	if m != nil || !refreshable || dev.sources(t)["mine"] != "login" {
		t.Fatalf("after the take-over: moving %+v, refreshable %v, source %q; want its own login, refreshed here", m, refreshable, dev.sources(t)["mine"])
	}
	lent := ""
	if status := plainChat(t, dev); status == http.StatusOK {
		lent = lastChatToken(t, srv)
	}
	refreshed := srv.RefreshCalls()
	srv.RevokeAccess(lent)
	if status := plainChat(t, dev); status != http.StatusOK {
		t.Fatalf("a chat after the take-over and a revoked token: status %d", status)
	}
	if n := srv.RefreshCalls() - refreshed; n != 1 {
		t.Errorf("refresh calls after the revoke = %d, want exactly 1, now made by this device as the home", n)
	}
}

func TestAMoveTheHomeTookButTheDeviceCouldNotFinishEndsOnTheNextConnect(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home := startStoppableHome(t)
	creds := filepath.Join(t.TempDir(), "credentials")
	base, path, _ := runCoreArgs(t, map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": creds,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "oauth", "pluxy-extension.json"),
			"accounts": []any{},
		},
	})
	dev := linkCore{base: base, state: filepath.Join(filepath.Dir(path), "state"),
		env: []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}}
	deviceLogin(t, dev.base, srv, "mine")
	front := frontHome(t, home.base)
	linkDevice(t, linkCore{base: front.URL, state: home.state, env: home.env}, dev)
	within(t, 10*time.Second, "the device is online with its home", func() bool {
		return dev.linkStatus(t).Connection == mgmt.ConnectionOnline
	})
	record, aside := filepath.Join(creds, "mine.json"), filepath.Join(t.TempDir(), "mine.json")
	front.onMove.Store(func(string) {
		if err := errors.Join(os.Rename(record, aside), os.MkdirAll(filepath.Join(record, "in the way"), 0o700)); err != nil {
			t.Error(err)
		}
	})

	r := dev.cli(t, "account", "move-to-home", "mine")
	if r.code == 0 || !strings.Contains(r.stderr, "has the account") || !strings.Contains(r.stderr, "removed the next time this pluxy connects to your home") {
		t.Fatalf("a move the home took whose record the device could not save: %+v", r)
	}
	if m, refreshable := dev.moving(t, "mine"); m == nil || refreshable {
		t.Fatalf("the device's copy: moving %+v, refreshable %v; want it paused", m, refreshable)
	}

	front.onMove.Store(func(string) {})
	if err := errors.Join(os.RemoveAll(record), os.Rename(aside, record)); err != nil {
		t.Fatal(err)
	}
	home.stop()
	home.start(t)
	within(t, 60*time.Second, "the next connect removes the device's copy and your home lends the account back", func() bool {
		return dev.sources(t)["mine"] == "home"
	})
	if n := len(home.sources(t)); n != 1 {
		t.Fatalf("the home has %d accounts, want exactly one copy of mine", n)
	}
}

func behindAFront(t *testing.T, srv *oauthtest.Server) (*stoppableHome, linkCore, *failingFront) {
	t.Helper()
	home, dev := startStoppableHome(t), oauthLinkCore(t)
	deviceLogin(t, dev.base, srv, "mine")
	front := frontHome(t, home.base)
	linkDevice(t, linkCore{base: front.URL, state: home.state, env: home.env}, dev)
	within(t, 10*time.Second, "the device is online with its home", func() bool {
		return dev.linkStatus(t).Connection == mgmt.ConnectionOnline
	})
	return home, dev, front
}

func refreshesItsOwn(t *testing.T, dev linkCore, srv *oauthtest.Server, id string) {
	t.Helper()
	m, refreshable := dev.moving(t, id)
	if m != nil || !refreshable || dev.sources(t)[id] != "login" {
		t.Fatalf("account %s: moving %+v, refreshable %v, source %q; want this pluxy's own sign-in, refreshed here", id, m, refreshable, dev.sources(t)[id])
	}
	if status := plainChat(t, dev); status != http.StatusOK {
		t.Fatalf("a chat through the device: status %d", status)
	}
	refreshed := srv.RefreshCalls()
	srv.RevokeAccess(lastChatToken(t, srv))
	if status := plainChat(t, dev); status != http.StatusOK {
		t.Fatalf("a chat through the device after the provider revoked its token: status %d", status)
	}
	if n := srv.RefreshCalls() - refreshed; n != 1 {
		t.Errorf("refresh calls after the revoke = %d, want exactly 1, made by the device", n)
	}
}

func TestAMoveTheHomesPluxyDidNotTakeLeavesTheSignInOnTheDevice(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"404", "401"} {
		t.Run(mode, func(t *testing.T) {
			srv := oauthtest.New(t)
			home, dev, front := behindAFront(t, srv)
			front.fail.Store(mode)

			r := dev.cli(t, "account", "move-to-home", "mine")
			if r.code == 0 || !strings.Contains(r.stderr, "your home did not take the account") || !strings.Contains(r.stderr, "stays on this pluxy") {
				t.Fatalf("a move the home's pluxy answered %s: %+v", mode, r)
			}
			if mode == "404" && !strings.Contains(r.stderr, "update pluxy on your home") {
				t.Errorf("a 404 from the home does not say to update pluxy there: %q", r.stderr)
			}
			if _, held := home.sources(t)["mine"]; held {
				t.Fatalf("the home holds mine, though its front answered %s", mode)
			}
			refreshesItsOwn(t, dev, srv, "mine")
		})
	}
}

func TestATakeOverFromABackupWithoutAPendingMoveGivesTheAccountBack(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home, dev, _ := movePendingBehindAFront(t, srv, "502")
	deviceLogin(t, home.base, otherUser(t), "work")
	backup := t.TempDir()
	copyCredentials(t, filepath.Join(filepath.Dir(home.path), "credentials"), backup)
	if err := os.Remove(filepath.Join(backup, "mine.json")); err != nil {
		t.Fatal(err)
	}
	home.stop()

	r := dev.cli(t, "home", "take-over", backup)
	if r.code != 0 || !strings.Contains(r.stdout, "with 1 sign-ins: work") || !strings.Contains(r.stdout, "moves to your old home cancelled, as the backup has no working copy from them: mine") {
		t.Fatalf("a take-over from a backup that lacks the pending move: %+v", r)
	}
	if r := dev.cli(t, "account", "set", "work", "disabled=true"); r.code != 0 {
		t.Fatalf("turning work off, so chats go to mine: %+v", r)
	}
	refreshesItsOwn(t, dev, srv, "mine")
}

func TestLinkingToAnotherHomeEndsAMoveToTheOldOne(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	old, dev, _ := movePendingBehindAFront(t, srv, "502")
	old.stop()
	if r := dev.cli(t, "unlink"); r.code != 0 {
		t.Fatalf("pluxy unlink: %+v", r)
	}
	if m, _ := dev.moving(t, "mine"); m == nil {
		t.Fatalf("pluxy unlink ended the pending move")
	}

	linkDevice(t, startStoppableHome(t).linkCore, dev)
	refreshesItsOwn(t, dev, srv, "mine")
	within(t, 10*time.Second, "the device is online with its new home", func() bool {
		return dev.linkStatus(t).Connection == mgmt.ConnectionOnline
	})
	if r := dev.cli(t, "account", "move-to-home", "mine"); r.code != 0 {
		t.Fatalf("moving mine to the new home: %+v", r)
	}
}

func signInAgain(base string, srv *oauthtest.Server, id string) (bool, error) {
	call := func(method, path string, body, out any) (int, error) {
		var in io.Reader
		if body != nil {
			b, err := json.Marshal(body)
			if err != nil {
				return 0, err
			}
			in = bytes.NewReader(b)
		}
		req, err := http.NewRequest(method, base+"/v0/management"+path, in)
		if err != nil {
			return 0, err
		}
		req.Header.Set("Authorization", "Bearer "+managementKey)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, err
		}
		defer resp.Body.Close()
		return resp.StatusCode, json.NewDecoder(resp.Body).Decode(out)
	}
	var l struct {
		Login struct {
			ID            string `json:"id"`
			State         string `json:"state"`
			MoveCancelled bool   `json:"move_cancelled"`
			Prompt        *struct {
				UserCode string `json:"user_code"`
			} `json:"prompt"`
		} `json:"login"`
	}
	if code, err := call(http.MethodPost, "/accounts/"+id+"/login", map[string]any{"method": "device"}, &l); err != nil || code != http.StatusAccepted || l.Login.Prompt == nil {
		return false, fmt.Errorf("signing in again to %s: status %d, %v, %+v", id, code, err, l.Login)
	}
	srv.ApproveDevice(l.Login.Prompt.UserCode)
	for deadline := time.Now().Add(15 * time.Second); l.Login.State == "pending"; {
		if time.Now().After(deadline) {
			return false, fmt.Errorf("signing in again to %s did not finish", id)
		}
		time.Sleep(100 * time.Millisecond)
		if _, err := call(http.MethodGet, "/logins/"+l.Login.ID, nil, &l); err != nil {
			return false, err
		}
	}
	if l.Login.State != "done" {
		return false, fmt.Errorf("signing in again to %s ended %s", id, l.Login.State)
	}
	return l.Login.MoveCancelled, nil
}

func signInAgainCancels(t *testing.T, dev linkCore, srv *oauthtest.Server, id string) {
	t.Helper()
	cancelled, err := signInAgain(dev.base, srv, id)
	if err != nil || !cancelled {
		t.Fatalf("signing in again to %s: move cancelled %v, %v; want done with the move cancelled", id, cancelled, err)
	}
}

func user(t *testing.T, n int) *oauthtest.Server {
	t.Helper()
	srv := oauthtest.New(t)
	srv.Email, srv.UserID = fmt.Sprintf("user%d@example.test", n), fmt.Sprintf("user-%d", n)
	return srv
}

func pendingMove(t *testing.T, dev linkCore, front *failingFront, srv *oauthtest.Server, id string) {
	t.Helper()
	deviceLoginWith(t, dev.base, srv, map[string]any{"id": id, "only_here": true})
	mode, _ := front.fail.Load().(string)
	front.fail.Store("unsent")
	defer front.fail.Store(mode)
	if code, _, errCode := moveToHome(t, dev, id); code != http.StatusBadGateway || errCode != "move_pending" {
		t.Fatalf("moving %s through a front that loses it: status %d, code %q; want 502 move_pending", id, code, errCode)
	}
}

func (h *stoppableHome) restart(t *testing.T) {
	t.Helper()
	h.stop()
	h.start(t)
}

func TestSigningInAgainCancelsAPendingMove(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home, dev, front := movePendingBehindAFront(t, srv, "502")
	pendingMove(t, dev, front, otherUser(t), "zz")
	signInAgainCancels(t, dev, srv, "mine")

	front.fail.Store("")
	home.restart(t)
	within(t, 60*time.Second, "the device sends zz's pending move again, after looking at mine", func() bool {
		return front.sends("zz") == 2
	})
	if n := front.sends("mine"); n != 1 {
		t.Fatalf("the device sent mine's cancelled move %d times, want only the first", n)
	}
	within(t, 30*time.Second, "your home lends zz back", func() bool { return dev.sources(t)["zz"] == "home" })
	if r := home.cli(t, "account", "remove", "zz"); r.code != 0 {
		t.Fatalf("removing zz on the home: %+v", r)
	}
	within(t, 30*time.Second, "the device drops zz", func() bool { _, ok := dev.sources(t)["zz"]; return !ok })
	refreshesItsOwn(t, dev, srv, "mine")
}

func TestAMoveSentAgainStaysPendingUnlessTheHomeItselfRefusesIt(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"401", "403", "404"} {
		t.Run(mode, func(t *testing.T) {
			srv := oauthtest.New(t)
			home, dev, front := movePendingBehindAFront(t, srv, "502")
			pendingMove(t, dev, front, otherUser(t), "zz")

			front.fail.Store(mode)
			home.restart(t)
			within(t, 60*time.Second, "the device sends zz's pending move again, after mine's", func() bool {
				return front.sends("zz") == 2
			})
			if n := front.sends("mine"); n != 2 {
				t.Fatalf("the device sent mine's move %d times, want it sent again once", n)
			}
			m, refreshable := dev.moving(t, "mine")
			if m == nil || refreshable || dev.sources(t)["mine"] != "login" {
				t.Fatalf("after the home's front answered %s to the move sent again: moving %+v, refreshable %v; want it still paused, as the home may hold it", mode, m, refreshable)
			}
			if got := home.sources(t)["mine"]; got != "login" {
				t.Fatalf("the home holds mine as %q, want the copy it took", got)
			}

			front.fail.Store("")
			home.restart(t)
			within(t, 60*time.Second, "the device finishes both moves once your home confirms them", func() bool {
				got := dev.sources(t)
				return got["mine"] == "home" && got["zz"] == "home"
			})
			if got := home.sources(t); len(got) != 2 || got["mine"] != "login" || got["zz"] != "login" {
				t.Fatalf("the home has %v, want one copy each of mine and zz", got)
			}
		})
	}
}

func TestAMoveCancelledWhileTheDeviceSendsItsMovesAgainIsNotSent(t *testing.T) {
	t.Parallel()
	srv, other := oauthtest.New(t), otherUser(t)
	home, dev, front := movePendingBehindAFront(t, srv, "502")
	pendingMove(t, dev, front, other, "zz")
	pendingMove(t, dev, front, user(t, 3), "zzz")

	front.fail.Store("")
	arrived, proceed := make(chan struct{}), make(chan struct{})
	var once sync.Once
	front.onMove.Store(func(account string) {
		if account == "mine" {
			once.Do(func() {
				close(arrived)
				<-proceed
			})
		}
	})
	home.restart(t)
	select {
	case <-arrived:
	case <-time.After(60 * time.Second):
		t.Fatal("the device did not send mine's pending move again")
	}
	signInAgainCancels(t, dev, other, "zz")
	close(proceed)
	within(t, 60*time.Second, "the device sends zzz's pending move again, after looking at zz", func() bool {
		return front.sends("zzz") == 2
	})
	if n := front.sends("zz"); n != 1 {
		t.Fatalf("the device sent zz %d times, want only the first: the new sign-in cancelled its move before it was sent again", n)
	}
	if _, held := home.sources(t)["zz"]; held {
		t.Fatal("the home holds zz, though its move was cancelled before it was sent again")
	}
	m, refreshable := dev.moving(t, "zz")
	if m != nil || !refreshable || dev.sources(t)["zz"] != "login" {
		t.Fatalf("zz on the device: moving %+v, refreshable %v, source %q; want its own sign-in, refreshed here", m, refreshable, dev.sources(t)["zz"])
	}
}

func TestASignInWhileTheMoveIsOnItsWayIsKeptAndTheMoveIsNotReportedDone(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home, dev, front := behindAFront(t, srv)
	type signedIn struct {
		cancelled bool
		err       error
	}
	got := make(chan signedIn, 1)
	front.onMove.Store(func(string) {
		cancelled, err := signInAgain(dev.base, srv, "mine")
		got <- signedIn{cancelled, err}
	})

	r := dev.cli(t, "account", "move-to-home", "mine")
	front.onMove.Store(func(string) {})
	var s signedIn
	select {
	case s = <-got:
	case <-time.After(30 * time.Second):
		t.Fatal("the front never saw the move")
	}
	if s.err != nil || !s.cancelled {
		t.Fatalf("the sign-in during the move: cancelled %v, %v; want done with the move cancelled", s.cancelled, s.err)
	}
	if r.code == 0 || !strings.Contains(r.stderr, "took account") || !strings.Contains(r.stderr, "cancelled here meanwhile") {
		t.Fatalf("a move cancelled while on its way: %+v; want it refused, saying the home took a copy", r)
	}
	if got := home.sources(t)["mine"]; got != "login" {
		t.Fatalf("the home holds mine as %q, want the copy it was sent", got)
	}
	refreshesItsOwn(t, dev, srv, "mine")
}

func TestATakeOverSkipsTheSameUserOnlyWhileTheDevicesCopyIsUsable(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home, dev := startStoppableHome(t), oauthLinkCore(t)
	deviceLogin(t, home.base, srv, "mine")
	deviceLogin(t, dev.base, srv, "mine")
	backup := t.TempDir()
	copyCredentials(t, filepath.Join(filepath.Dir(home.path), "credentials"), backup)
	home.stop()
	version := func() uint64 {
		var list accountList
		manage(t, dev.base, http.MethodGet, "/accounts", nil, &list)
		for _, a := range list.Accounts {
			if a.ID == "mine" {
				return a.Version
			}
		}
		t.Fatal("no account mine on the device")
		return 0
	}

	if r := dev.cli(t, "account", "set", "mine", "disabled=true"); r.code != 0 {
		t.Fatalf("turning mine off: %+v", r)
	}
	off := version()
	r := dev.cli(t, "home", "take-over", backup)
	if r.code == 0 || !strings.Contains(r.stderr, "same user") || !strings.Contains(r.stderr, "disabled") {
		t.Fatalf("a take-over whose backup holds the same user as a turned-off account here: %+v; want it refused", r)
	}
	if v := version(); v != off {
		t.Fatalf("the refused take-over changed mine: version %d, was %d", v, off)
	}

	if r := dev.cli(t, "account", "set", "mine", "disabled=false"); r.code != 0 {
		t.Fatalf("turning mine on: %+v", r)
	}
	on := version()
	r = dev.cli(t, "home", "take-over", backup)
	if r.code != 0 || !strings.Contains(r.stdout, "with 1 sign-ins: mine") {
		t.Fatalf("a take-over whose backup holds the same user as a usable account here: %+v", r)
	}
	if v := version(); v != on {
		t.Fatalf("the take-over replaced this pluxy's own copy of mine: version %d, was %d", v, on)
	}
	refreshesItsOwn(t, dev, srv, "mine")
}

func TestAMoveToAHomeWithoutTheProviderIsRefusedAndKept(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home, dev := startLinkCore(t), oauthLinkCore(t)
	deviceLogin(t, dev.base, srv, "mine")
	linkDevice(t, home, dev)
	within(t, 10*time.Second, "the device is online with its home", func() bool {
		return dev.linkStatus(t).Connection == mgmt.ConnectionOnline
	})

	r := dev.cli(t, "account", "move-to-home", "mine")
	if r.code == 0 || !strings.Contains(r.stderr, "does not run extension") || !strings.Contains(r.stderr, "install it on your home") {
		t.Fatalf("a move to a home without the account's provider: %+v", r)
	}
	if n := len(home.sources(t)); n != 0 {
		t.Fatalf("the home holds %d accounts, want none", n)
	}
	refreshesItsOwn(t, dev, srv, "mine")
}

func oauthCoreConfig(t *testing.T, listen string) map[string]any {
	return map[string]any{
		"listen":          listen,
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "oauth", "pluxy-extension.json"),
			"accounts": []any{},
		},
	}
}

func oauthDeviceWithTailscale(t *testing.T, st tailscaletest.State) (linkCore, *tailscaletest.Fake) {
	t.Helper()
	fake := tailscaletest.NewAt(t, filepath.Join(binDir, testenv.Exe("testtailscale")), st)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	b, _ := json.Marshal(oauthCoreConfig(t, "127.0.0.1:0"))
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), testHomeEnv(t.TempDir())...)
	env = append(env, "PLUXY_TAILSCALE="+fake.Program, tailscaletest.StateEnv+"="+fake.State)
	base, _, _, err := startCoreEnv(t, env, filepath.Join(binDir, "pluxy"), "-config", path)
	if err != nil {
		t.Fatal(err)
	}
	return linkCore{base: base, state: filepath.Join(dir, "state"), env: []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}}, fake
}

func TestAMoveOverPlainHTTPGoesOnlyToAnAddressTailscaleEncrypts(t *testing.T) {
	t.Parallel()
	skipListenBeyondLoopbackOnADesktop(t)
	ip := networkAddress(t)
	if ip == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no IPv4 address on this machine that is not loopback")
		}
		t.Skip("no IPv4 address on this machine that is not loopback")
	}
	srv := oauthtest.New(t)
	base, _, _ := runCoreArgs(t, oauthCoreConfig(t, net.JoinHostPort(ip, "0")))
	home := linkCore{base: base, env: []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}}
	if r := home.cli(t, "devices", "add"); r.code != 0 {
		t.Fatalf("pluxy devices add: %+v", r)
	}
	notAPeer := tailscaletest.Running("desk", "tail.example", false).WithPeer("homebox", "linux", true, "100.64.0.9")
	dev, fake := oauthDeviceWithTailscale(t, tailscaletest.State{Status: notAPeer})
	deviceLogin(t, dev.base, srv, "mine")
	linkDeviceAt(t, home, dev, base)
	within(t, 10*time.Second, "the device is online with its home", func() bool {
		return dev.linkStatus(t).Connection == mgmt.ConnectionOnline
	})

	r := dev.cli(t, "account", "move-to-home", "mine")
	if r.code != 2 || !strings.Contains(r.stderr, "refresh token or API key") || !strings.Contains(r.stderr, "Tailscale share or tailnet address") {
		t.Fatalf("pluxy account move-to-home to %s, which Tailscale does not encrypt: %+v; want exit 2 and why", base, r)
	}
	if moving, refreshable := dev.moving(t, "mine"); moving != nil || !refreshable || dev.sources(t)["mine"] != "login" {
		t.Fatalf("after the refused move the account is moving %+v, refreshable %v, source %q; want it untouched", moving, refreshable, dev.sources(t)["mine"])
	}
	if _, held := home.sources(t)["mine"]; held {
		t.Fatal("the home holds the account after a refused move")
	}

	fake.Set(tailscaletest.State{Status: tailscaletest.Running("desk", "tail.example", false).WithPeer("homebox", "linux", true, ip)})
	var reads int
	within(t, 15*time.Second, "the move goes once Tailscale encrypts your home's address", func() bool {
		before := statusReads(fake)
		code, reply, errCode := moveToHome(t, dev, "mine")
		reads = statusReads(fake) - before
		if code != http.StatusOK && errCode != "invalid_request" {
			t.Fatalf("move to home: status %d, code %q", code, errCode)
		}
		return code == http.StatusOK && reply.Account == "mine"
	})
	if reads > 3 {
		t.Errorf("one move ran tailscale status %d times; want at most once for each of its three checks", reads)
	}
	within(t, 10*time.Second, "the device lists the account as lent by its home", func() bool {
		return dev.sources(t)["mine"] == "home"
	})
	if got := home.sources(t)["mine"]; got != "login" {
		t.Fatalf("the home holds the account as %q, want its own login", got)
	}
	if status := plainChat(t, dev); status != http.StatusOK {
		t.Fatalf("a chat through the device after the move: status %d", status)
	}
}

func TestOnlyOneLinkedComputerCanTakeTheSameBackupWhileTheHomeAnswers(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	old := startStoppableHome(t)
	deviceLogin(t, old.base, srv, "work")
	backup := filepath.Join(t.TempDir(), "backup")
	copyCredentials(t, old.credentials(), backup)
	a, b := oauthLinkCore(t), oauthLinkCore(t)
	linkDevice(t, old.linkCore, a)
	linkDevice(t, old.linkCore, b)
	if r := a.cli(t, "home", "take-over", backup); r.code != 0 {
		t.Fatalf("first take-over: %+v", r)
	}
	if r := b.cli(t, "home", "take-over", backup); r.code == 0 || !strings.Contains(r.stderr, "already replaced") {
		t.Fatalf("a second computer took the same backup: %+v", r)
	}
	if b.linkStatus(t).State != mgmt.LinkLinked {
		t.Fatal("the refused take-over lost its link")
	}
	old.restart(t)
	if r := old.cli(t, "status"); r.code != 0 || !strings.Contains(r.stdout, "took over as home") {
		t.Fatalf("the old home forgot the replacement: %+v", r)
	}
	if status := plainChat(t, old.linkCore); status != http.StatusOK {
		t.Fatalf("existing token: %d", status)
	}
	srv.RevokeAccess(lastChatToken(t, srv))
	before := srv.RefreshCalls()
	if status := plainChat(t, old.linkCore); status == http.StatusOK {
		t.Fatal("the old home renewed after the provider refused its access token")
	}
	if n := srv.RefreshCalls() - before; n != 0 {
		t.Fatalf("the old home made %d renewals after a 401", n)
	}
	if status := plainChat(t, a); status != http.StatusOK || srv.RefreshCalls() != before+1 {
		t.Fatalf("new home after a 401: status %d, %d renewals", status, srv.RefreshCalls()-before)
	}
}

func TestAnIsolatedReturningHomeAsksBeforeRenewingAndCanStayHome(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	old, dev := startStoppableHome(t), startStoppableHome(t)
	deviceLogin(t, old.base, srv, "work")
	linkDevice(t, old.linkCore, dev.linkCore)
	dev.stop()
	old.restart(t)
	before := srv.RefreshCalls()
	if r := old.cli(t, "account", "refresh", "work"); r.code == 0 || !strings.Contains(r.stderr, "home keep") || !strings.Contains(r.stderr, "home move") || srv.RefreshCalls() != before {
		t.Fatalf("the isolated home did not ask before renewal: %+v, %d renewals", r, srv.RefreshCalls()-before)
	}
	if r := old.cli(t, "home", "keep"); r.code != 0 {
		t.Fatalf("confirming the only home: %+v", r)
	}
	if r := old.cli(t, "account", "refresh", "work"); r.code != 0 || srv.RefreshCalls() != before+1 {
		t.Fatalf("after confirmation: %+v, %d renewals", r, srv.RefreshCalls()-before)
	}
	old.restart(t)
	if r := old.cli(t, "account", "refresh", "work"); r.code == 0 || srv.RefreshCalls() != before+1 {
		t.Fatalf("a subsequent restart reused stale confirmation: %+v", r)
	}
	dev.start(t)
	within(t, 30*time.Second, "the known device confirms the returning home", func() bool { return dev.linkStatus(t).Connection == mgmt.ConnectionOnline })
	if r := old.cli(t, "account", "refresh", "work"); r.code != 0 || srv.RefreshCalls() != before+2 {
		t.Fatalf("after reconnection: %+v, %d renewals", r, srv.RefreshCalls()-before)
	}
}

func TestReturningHomeWithAFastClockDoesNotSpendAnOldGrantDuringTheMove(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	old, next := startStoppableHome(t), startStoppableHome(t)
	deviceLogin(t, old.base, srv, "work")
	linkDevice(t, old.linkCore, next.linkCore)
	old.stop()
	backup := filepath.Join(t.TempDir(), "backup")
	copyCredentials(t, old.credentials(), backup)
	if r := next.cli(t, "home", "take-over", backup); r.code != 0 {
		t.Fatalf("taking over: %+v", r)
	}
	if r := next.cli(t, "account", "refresh", "work"); r.code == 0 || !strings.Contains(r.stderr, "home keep") {
		t.Fatalf("restoring while the old home was offline allowed renewal without a choice: %+v", r)
	}
	if r := next.cli(t, "home", "keep"); r.code != 0 {
		t.Fatalf("choosing the replacement: %+v", r)
	}
	if r := next.cli(t, "account", "refresh", "work"); r.code != 0 {
		t.Fatalf("renewing the new home's sign-in: %+v", r)
	}
	path := filepath.Join(old.credentials(), "work.json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]json.RawMessage
	if err := json.Unmarshal(b, &saved); err != nil {
		t.Fatal(err)
	}
	saved["issued_at"], _ = json.Marshal(time.Now().Add(time.Hour))
	b, err = json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Second)
	old.start(t)
	before := srv.RefreshCalls()
	join := joinCodeOf(t, next.linkCore, 1)
	if r := old.cli(t, "home", "move", join); r.code != 0 {
		t.Fatalf("joining the new home: %+v", r)
	}
	lendsBack(t, next.linkCore, old.linkCore, "work")
	if n := srv.RefreshCalls() - before; n != 0 {
		t.Fatalf("the move spent the old home's grant %d times because its clock was ahead", n)
	}
	if r := next.cli(t, "account", "refresh", "work"); r.code != 0 {
		t.Fatalf("after the move: %+v", r)
	}
}

func TestTwoUnlinkedRestoresWaitForAnOwnerBeforeRenewing(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	old := startStoppableHome(t)
	deviceLogin(t, old.base, srv, "work")
	old.stop()
	backup := filepath.Join(t.TempDir(), "backup")
	copyCredentials(t, old.credentials(), backup)
	a, b := startStoppableHome(t), startStoppableHome(t)
	for _, c := range []*stoppableHome{a, b} {
		if r := c.cli(t, "home", "take-over", backup); r.code != 0 {
			t.Fatalf("taking over: %+v", r)
		}
	}
	b.restart(t)
	before := srv.RefreshCalls()
	for _, c := range []*stoppableHome{a, b} {
		if r := c.cli(t, "account", "refresh", "work"); r.code == 0 || !strings.Contains(r.stderr, "home keep") || srv.RefreshCalls() != before {
			t.Fatalf("an unlinked restore spent the backup without asking: %+v", r)
		}
	}
	if r := a.cli(t, "home", "keep"); r.code != 0 {
		t.Fatalf("selecting the only home: %+v", r)
	}
	if r := a.cli(t, "account", "refresh", "work"); r.code != 0 || srv.RefreshCalls() != before+1 {
		t.Fatalf("the chosen home: %+v", r)
	}
}

func TestUnlinkDuringAMoveSaysHowToResumeIt(t *testing.T) {
	t.Parallel()
	home, dev, front := behindAFront(t, oauthtest.New(t))
	front.fail.Store("unsent")
	unlink := sync.OnceFunc(func() {
		if r := dev.cli(t, "unlink"); r.code != 0 {
			t.Errorf("pluxy unlink: %s", r)
		}
	})
	front.onMove.Store(func(string) { unlink() })
	r := dev.cli(t, "link", front.URL, "--move-accounts", "mine")
	if r.code != 7 || !strings.Contains(r.stderr, "link to the same home again") {
		t.Errorf("pluxy link: %s, want exit 7 and how to resume the move", r)
	}
	if m, refreshable := dev.moving(t, "mine"); m == nil || refreshable || len(home.sources(t)) != 0 || dev.linkStatus(t).State != mgmt.LinkNone {
		t.Fatal("want the unconfirmed move paused here, with the home still empty and the link ended")
	}
	front.fail.Store("")
	linkDeviceAt(t, home.linkCore, dev, front.URL)
	lendsBack(t, home.linkCore, dev, "mine")
}
