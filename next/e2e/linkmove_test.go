package e2e

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/examples/oauth/oauthtest"
	mgmt "github.com/stdotwork/pluxy/next/management"
)

type moveOut struct {
	Account string        `json:"account"`
	Home    mgmt.LinkHome `json:"home"`
	Error   struct {
		Code string `json:"code"`
	} `json:"error"`
}

func moveToHome(t *testing.T, c linkCore, id string) (int, mgmt.MoveToHomeReply, string) {
	t.Helper()
	var out moveOut
	code := manage(t, c.base, http.MethodPost, "/accounts/"+id+"/move-to-home", nil, &out)
	return code, mgmt.MoveToHomeReply{Account: out.Account, Home: out.Home}, out.Error.Code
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
	within(t, 10*time.Second, "the device lists the account as lent by its home", func() bool {
		return dev.sources(t)["mine"] == "home"
	})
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

func TestAMoveWhileTheHomeIsAwayChangesNothing(t *testing.T) {
	srv := oauthtest.New(t)
	home, dev := startStoppableHome(t), oauthLinkCore(t)
	deviceLogin(t, dev.base, srv, "mine")
	linkDevice(t, home.linkCore, dev)
	within(t, 10*time.Second, "the device lists the home's view of its link", func() bool {
		return dev.linkStatus(t).Connection == mgmt.ConnectionOnline
	})
	home.stop()
	within(t, 10*time.Second, "the device notices the home is away", func() bool {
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

func TestAMoveTheHomeRefusesKeepsTheDevicesCopyAndItsRefresh(t *testing.T) {
	srv := oauthtest.New(t)
	home, dev := startStoppableHome(t), oauthLinkCore(t)
	deviceLogin(t, dev.base, srv, "mine")
	deviceLogin(t, home.base, srv, "mine")
	linkDevice(t, home.linkCore, dev)

	code, _, errCode := moveToHome(t, dev, "mine")
	if code != http.StatusConflict || errCode != "conflict" {
		t.Fatalf("move the home already has: status %d, code %q; want 409 conflict", code, errCode)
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

func TestADeviceMadeTheHomeFromABackupAndAnotherDeviceLinksToIt(t *testing.T) {
	srv := oauthtest.New(t)
	home := startStoppableHome(t)
	deviceLogin(t, home.base, srv, "work")
	backup := filepath.Join(t.TempDir(), "backup")
	copyCredentials(t, filepath.Join(filepath.Dir(home.path), "credentials"), backup)

	a, b := oauthLinkCore(t), oauthLinkCore(t)
	linkDevice(t, home.linkCore, a)
	within(t, 10*time.Second, "device a lists the home's account", func() bool {
		return a.sources(t)["work"] == "home"
	})

	home.stop()
	r := a.cli(t, "home", "take-over", backup)
	if r.code != 0 || !strings.Contains(r.stdout, "this pluxy is now a home, with 1 sign-ins") {
		t.Fatalf("pluxy home take-over: %+v", r)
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
	within(t, 10*time.Second, "device b lists the account from the new home", func() bool {
		return b.sources(t)["work"] == "home"
	})
	if status := plainChat(t, b); status != http.StatusOK {
		t.Fatalf("a chat through device b after the take-over: status %d", status)
	}
}

func otherUser(t *testing.T) *oauthtest.Server {
	t.Helper()
	srv := oauthtest.New(t)
	srv.Email, srv.UserID = "other@example.test", "user-2"
	return srv
}

func TestARefusedTakeOverLeavesTheLinkAsItWas(t *testing.T) {
	srv := oauthtest.New(t)
	home, dev := startStoppableHome(t), oauthLinkCore(t)
	deviceLogin(t, home.base, srv, "work")
	deviceLogin(t, dev.base, otherUser(t), "mine")
	linkDevice(t, home.linkCore, dev)
	within(t, 10*time.Second, "the device lists the home's account", func() bool {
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
	URL    string
	fail   atomic.Value
	moves  atomic.Int64
	onMove atomic.Value
}

func frontHome(t *testing.T, base string) *failingFront {
	t.Helper()
	target, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	proxy := &httputil.ReverseProxy{Rewrite: func(pr *httputil.ProxyRequest) { pr.SetURL(target) }}
	f := &failingFront{}
	f.fail.Store("")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mode, _ := f.fail.Load().(string)
		if r.Method == http.MethodPost && r.URL.Path == "/v0/link/moves" {
			if hook, ok := f.onMove.Load().(func()); ok {
				hook()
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
		}
		rec := httptest.NewRecorder()
		proxy.ServeHTTP(rec, r)
		if rec.Code == http.StatusOK {
			f.moves.Add(1)
		}
		switch mode {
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
			within(t, 60*time.Second, "the device finishes the move once the home confirms it", func() bool {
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

func TestATakeOverEndsAPendingMoveWithTheHomesCopy(t *testing.T) {
	srv := oauthtest.New(t)
	home, dev, _ := movePendingBehindAFront(t, srv, "502")
	backup := t.TempDir()
	copyCredentials(t, filepath.Join(filepath.Dir(home.path), "credentials"), backup)
	home.stop()

	r := dev.cli(t, "home", "take-over", backup)
	if r.code != 0 || !strings.Contains(r.stdout, "with 1 sign-ins: mine") {
		t.Fatalf("a take-over from the home that took the pending move: %+v", r)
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
	t.Cleanup(func() { _ = os.Chmod(creds, 0o700) })
	front.onMove.Store(func() {
		if err := os.Chmod(creds, 0o500); err != nil {
			t.Error(err)
		}
	})

	r := dev.cli(t, "account", "move-to-home", "mine")
	if r.code == 0 || !strings.Contains(r.stderr, "has the account") || !strings.Contains(r.stderr, "removed the next time this pluxy connects to the home") {
		t.Fatalf("a move the home took whose copy the device could not delete: %+v", r)
	}
	if m, refreshable := dev.moving(t, "mine"); m == nil || refreshable {
		t.Fatalf("the device's copy: moving %+v, refreshable %v; want it paused", m, refreshable)
	}

	front.onMove.Store(func() {})
	if err := os.Chmod(creds, 0o700); err != nil {
		t.Fatal(err)
	}
	home.stop()
	home.start(t)
	within(t, 60*time.Second, "the next connect removes the device's copy and the home lends the account back", func() bool {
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
	for _, mode := range []string{"404", "401"} {
		t.Run(mode, func(t *testing.T) {
			srv := oauthtest.New(t)
			home, dev, front := behindAFront(t, srv)
			front.fail.Store(mode)

			r := dev.cli(t, "account", "move-to-home", "mine")
			if r.code == 0 || !strings.Contains(r.stderr, "the home did not take the account") || !strings.Contains(r.stderr, "stays on this pluxy") {
				t.Fatalf("a move the home's pluxy answered %s: %+v", mode, r)
			}
			if mode == "404" && !strings.Contains(r.stderr, "update pluxy on the home") {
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
	if r.code != 0 || !strings.Contains(r.stdout, "with 1 sign-ins: work") || !strings.Contains(r.stdout, "moves to the old home cancelled, as the backup does not hold them: mine") {
		t.Fatalf("a take-over from a backup that lacks the pending move: %+v", r)
	}
	if r := dev.cli(t, "account", "set", "work", "disabled=true"); r.code != 0 {
		t.Fatalf("turning work off, so chats go to mine: %+v", r)
	}
	refreshesItsOwn(t, dev, srv, "mine")
}

func TestLinkingToAnotherHomeEndsAMoveToTheOldOne(t *testing.T) {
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

func TestSigningInAgainCancelsAPendingMove(t *testing.T) {
	srv := oauthtest.New(t)
	home, dev, front := movePendingBehindAFront(t, srv, "502")

	var l loginReply
	if code := manage(t, dev.base, http.MethodPost, "/accounts/mine/login", map[string]any{"method": "device"}, &l); code != http.StatusAccepted || l.Login.Prompt == nil {
		t.Fatalf("signing in again: status %d, %+v", code, l.Login)
	}
	srv.ApproveDevice(l.Login.Prompt.UserCode)
	var done struct {
		Login struct {
			State         string `json:"state"`
			MoveCancelled bool   `json:"move_cancelled"`
		} `json:"login"`
	}
	within(t, 15*time.Second, "the sign-in ends", func() bool {
		manage(t, dev.base, http.MethodGet, "/logins/"+l.Login.ID, nil, &done)
		return done.Login.State != "pending"
	})
	if done.Login.State != "done" || !done.Login.MoveCancelled {
		t.Fatalf("the sign-in again: %+v, want done with the move cancelled", done.Login)
	}

	front.fail.Store("")
	home.stop()
	home.start(t)
	within(t, 30*time.Second, "the device is online with its home again", func() bool {
		return dev.linkStatus(t).Connection == mgmt.ConnectionOnline
	})
	time.Sleep(2 * time.Second)
	refreshesItsOwn(t, dev, srv, "mine")
}

func TestAMoveToAHomeWithoutTheProviderIsRefusedAndKept(t *testing.T) {
	srv := oauthtest.New(t)
	home, dev := startLinkCore(t), oauthLinkCore(t)
	deviceLogin(t, dev.base, srv, "mine")
	linkDevice(t, home, dev)
	within(t, 10*time.Second, "the device is online with its home", func() bool {
		return dev.linkStatus(t).Connection == mgmt.ConnectionOnline
	})

	r := dev.cli(t, "account", "move-to-home", "mine")
	if r.code == 0 || !strings.Contains(r.stderr, "does not run extension") || !strings.Contains(r.stderr, "install it on the home") {
		t.Fatalf("a move to a home without the account's provider: %+v", r)
	}
	if n := len(home.sources(t)); n != 0 {
		t.Fatalf("the home holds %d accounts, want none", n)
	}
	refreshesItsOwn(t, dev, srv, "mine")
}
