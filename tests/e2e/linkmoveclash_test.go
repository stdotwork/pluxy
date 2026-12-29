package e2e

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/examples/oauth/oauthtest"
	mgmt "github.com/stdotwork/pluxy/management"
)

func TestAMovedAccountGoesOnWhereTheHomesIDIsAnotherAccountOfTheDevice(t *testing.T) {
	t.Parallel()
	srv, other := oauthtest.New(t), otherUser(t)
	home, dev := startStoppableHome(t), startStoppableHome(t)
	deviceLogin(t, dev.base, srv, "mine")
	deviceLogin(t, dev.base, other, "work")
	deviceLogin(t, home.base, srv, "work")
	linkDevice(t, home.linkCore, dev.linkCore)
	if r := dev.cli(t, "account", "move-to-home", "mine"); r.code != 0 || !strings.Contains(r.stdout, "which has it as work; it is lent back to this pluxy as mine, since work is another account here") {
		t.Fatalf("moving mine, which the home has as work: %+v; want both IDs told apart", r)
	}
	if code, reply, _ := moveToHome(t, dev.linkCore, "mine"); code != http.StatusOK || reply.Account != "work" || reply.AccountHere != "mine" {
		t.Fatalf("asking to move it again: status %d, home ID %q, local ID %q; want 200, work and mine", code, reply.Account, reply.AccountHere)
	}
	both := map[string]string{"mine": "home", "work": "login"}
	keepsBoth := func(when string) {
		t.Helper()
		if got := dev.sources(t); !maps.Equal(got, both) {
			t.Fatalf("%s the device has %v, want %v", when, got, both)
		}
	}
	within(t, 20*time.Second, "your home's own lease reaches the moved account", func() bool {
		return dev.publicID(t, "mine") == home.publicID(t, "work")
	})
	within(t, 15*time.Second, "the device reports mine as the home's work", func() bool {
		s := home.devices(t).Devices[0].Status
		return s != nil && slices.ContainsFunc(s.Accounts, func(a mgmt.DeviceAccount) bool {
			return a.Source == "home" && a.ID == "mine" && a.HomeAccountID == "work"
		})
	})
	for wait := time.Now().Add(35 * time.Second); time.Now().Before(wait); time.Sleep(time.Second) {
		keepsBoth("while your home may still not have lent it")
	}
	if r := home.cli(t, "account", "set", "work", "priority=3"); r.code != 0 {
		t.Fatalf("changing the home's account: %+v", r)
	}
	time.Sleep(2 * time.Second)
	keepsBoth("after your home lent its accounts again")

	if r := dev.cli(t, "account", "set", "work", "disabled=true"); r.code != 0 {
		t.Fatalf("turning the device's own work off, so chats go to mine: %+v", r)
	}
	renewedByTheHome := func(when string) {
		t.Helper()
		if status := plainChat(t, dev.linkCore); status != http.StatusOK {
			t.Fatalf("%s a chat through the moved account: status %d", when, status)
		}
		refreshed := srv.RefreshCalls()
		srv.RevokeAccess(lastChatToken(t, srv))
		if status := plainChat(t, dev.linkCore); status != http.StatusOK {
			t.Fatalf("%s a chat after the provider revoked the token: status %d", when, status)
		}
		if n := srv.RefreshCalls() - refreshed; n != 1 {
			t.Errorf("%s refresh calls after the revoke = %d, want exactly 1, made by the home", when, n)
		}
	}
	renewedByTheHome("after the move")

	dev.restart(t)
	within(t, 20*time.Second, "the restarted device is online with its home", func() bool {
		return dev.linkStatus(t).Connection == mgmt.ConnectionOnline
	})
	time.Sleep(2 * time.Second)
	keepsBoth("after a restart")
	if n := other.RefreshCalls(); n != 0 {
		t.Errorf("the device's own work was renewed %d times, want never touched", n)
	}
	if status := plainChat(t, dev.linkCore); status != http.StatusOK {
		t.Fatalf("a chat after the restart: status %d", status)
	}

	for i, want := range []map[string]string{{"work": "login"}, both} {
		if r := home.cli(t, "account", "set", "work", fmt.Sprintf("disabled=%v", i == 0)); r.code != 0 {
			t.Fatalf("turning the home's account off and on: %+v", r)
		}
		within(t, 20*time.Second, "the device follows your home turning the account off, then on", func() bool {
			return maps.Equal(dev.sources(t), want)
		})
	}
	if status := plainChat(t, dev.linkCore); status != http.StatusOK {
		t.Fatalf("a chat after the home lent the account again: status %d", status)
	}

	if r := dev.cli(t, "account", "remove", "work"); r.code != 0 {
		t.Fatalf("removing the device's own work: %+v", r)
	}
	if r := home.cli(t, "account", "set", "work", "priority=4"); r.code != 0 {
		t.Fatalf("changing the home's account: %+v", r)
	}
	within(t, 20*time.Second, "the account takes your home's ID once it is free", func() bool {
		return maps.Equal(dev.sources(t), map[string]string{"work": "home"})
	})
	if status := plainChat(t, dev.linkCore); status != http.StatusOK {
		t.Fatalf("a chat under the home's ID: status %d", status)
	}
}

func TestMovingAnAccountIntoItsTurnedOffDuplicateKeepsItInUse(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home, dev := startStoppableHome(t), startStoppableHome(t)
	deviceLogin(t, dev.base, srv, "mine")
	deviceLogin(t, home.base, srv, "work")
	deviceLogin(t, home.base, otherUser(t), "other")
	linkDevice(t, home.linkCore, dev.linkCore)
	within(t, 20*time.Second, "the device has its own account and your home's", func() bool { return len(dev.sources(t)) == 3 })
	turn := func(id string, off bool) {
		t.Helper()
		if r := dev.cli(t, "account", "set", id, fmt.Sprintf("disabled=%v", off)); r.code != 0 {
			t.Fatalf("setting %s off to %v: %+v", id, off, r)
		}
	}
	turn("work", true)
	turn("other", true)
	if r := dev.cli(t, "account", "move-to-home", "mine"); r.code != 0 || !strings.Contains(r.stdout, "as work; it is lent back to this pluxy") {
		t.Fatalf("moving mine, which the home has as work: %+v", r)
	}
	if got := dev.sources(t); !maps.Equal(got, map[string]string{"work": "home", "other": "home"}) {
		t.Fatalf("after the move the device has %v, want the home's two", got)
	}
	if status := plainChat(t, dev.linkCore); status != http.StatusOK {
		t.Fatalf("a chat right after the move: status %d", status)
	}
	lendAgain := func(priority int) {
		t.Helper()
		if r := home.cli(t, "account", "set", "work", fmt.Sprintf("priority=%d", priority)); r.code != 0 {
			t.Fatalf("changing the home's account: %+v", r)
		}
		time.Sleep(2 * time.Second)
	}
	lendAgain(3)
	if status := plainChat(t, dev.linkCore); status != http.StatusOK {
		t.Fatalf("a chat after the home's next lease: status %d", status)
	}
	turn("work", true)
	lendAgain(4)
	dev.restart(t)
	within(t, 20*time.Second, "the restarted device is online with its home", func() bool {
		return dev.linkStatus(t).Connection == mgmt.ConnectionOnline
	})
	time.Sleep(2 * time.Second)
	if status := plainChat(t, dev.linkCore); status == http.StatusOK {
		t.Fatal("a chat was served although both accounts were turned off here after the move")
	}
}

type homeSignIn struct {
	State      string `json:"state"`
	Credential struct {
		RefreshToken string `json:"refresh_token"`
	} `json:"credential"`
}

func (h *stoppableHome) signIn(t *testing.T, id string) homeSignIn {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(h.credentials(), id+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var s homeSignIn
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func (h *stoppableHome) losesItsSignIn(t *testing.T, srv *oauthtest.Server, id string) {
	t.Helper()
	used := h.signIn(t, id).Credential.RefreshToken
	if r := h.cli(t, "account", "refresh", id); r.code != 0 {
		t.Fatalf("the home renews %s: %+v", id, r)
	}
	resp, err := http.PostForm(srv.URL+"/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {used}, "client_id": {"pluxy-example"}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if r := h.cli(t, "account", "refresh", id); r.code == 0 {
		t.Fatalf("the home still renews %s after its old token was used again", id)
	}
	if s := h.signIn(t, id).State; s != "reauth_required" {
		t.Fatalf("the home's %s is %q, want reauth_required", id, s)
	}
}

func TestATakeOverKeepsAMovedSignInWhenTheHomesOwnEnded(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"work", "mine"} {
		t.Run("the home has it as "+id, func(t *testing.T) {
			t.Parallel()
			srv := oauthtest.New(t)
			home, dev, front := behindAFront(t, srv)
			time.Sleep(2 * time.Second)
			deviceLogin(t, home.base, srv, id)
			front.fail.Store("502")
			if code, _, errCode := moveToHome(t, dev, "mine"); code != http.StatusBadGateway || errCode != "move_pending" {
				t.Fatalf("a move whose reply was lost: status %d, code %q; want 502 move_pending", code, errCode)
			}
			if s, _ := home.stored(t, id); s.MovedFrom == nil || srv.RefreshCalls() != 0 {
				t.Fatalf("the home's %s: %+v after %d renewals; want the move joined and its own sign-in kept", id, s, srv.RefreshCalls())
			}
			home.losesItsSignIn(t, srv, id)
			backup := filepath.Join(t.TempDir(), "backup")
			copyCredentials(t, home.credentials(), backup)
			home.stop()

			r := dev.cli(t, "home", "take-over", backup)
			if r.code != 0 {
				t.Fatalf("the take-over: %+v", r)
			}
			want := map[string]string{"mine": "login", id: "login"}
			if got := dev.sources(t); !maps.Equal(got, want) {
				t.Fatalf("after the take-over this pluxy has %v, want %v", got, want)
			}
			refreshesItsOwn(t, dev, srv, "mine")
			if !strings.Contains(r.stdout, "as the backup has no working copy from them: mine") {
				t.Errorf("the take-over does not say that it keeps mine: %q", r.stdout)
			}
		})
	}
}

func TestATakeOverEndsAPausedMoveOnlyWithABackupThatShowsItWasTaken(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		id        string
		mode      string
		oldBackup bool
		want      map[string]string
	}{
		"a backup from after the move":                               {"work", "502", false, map[string]string{"work": "login"}},
		"an old backup whose token was used since":                   {"work", "unsent", true, map[string]string{"work": "login", "mine": "login"}},
		"an old backup whose token was used since, with the same ID": {"mine", "unsent", true, map[string]string{"mine": "login"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			srv := oauthtest.New(t)
			home, dev, front := behindAFront(t, srv)
			deviceLogin(t, home.base, srv, c.id)
			backup := filepath.Join(t.TempDir(), "backup")
			save := func() { copyCredentials(t, home.credentials(), backup) }
			if c.oldBackup {
				save()
				if r := home.cli(t, "account", "refresh", c.id); r.code != 0 {
					t.Fatalf("the home renews its sign-in after the backup: %+v", r)
				}
			}
			front.fail.Store(c.mode)
			if code, _, errCode := moveToHome(t, dev, "mine"); code != http.StatusBadGateway || errCode != "move_pending" {
				t.Fatalf("a move whose reply was lost: status %d, code %q; want 502 move_pending", code, errCode)
			}
			if !c.oldBackup {
				save()
			}
			home.stop()

			r := dev.cli(t, "home", "take-over", backup)
			if r.code != 0 || !strings.Contains(r.stdout, "with 1 sign-ins: "+c.id) {
				t.Fatalf("the take-over: %+v", r)
			}
			if got := dev.sources(t); !maps.Equal(got, c.want) {
				t.Fatalf("after the take-over this pluxy has %v, want %v", got, c.want)
			}
			if strings.Contains(r.stdout, "home keep") {
				if r := dev.cli(t, "home", "keep"); r.code != 0 {
					t.Fatalf("confirming the replacement: %+v", r)
				}
			}
			keeps := "mine"
			if !c.oldBackup {
				keeps = c.id
			}
			if r := dev.cli(t, "account", "refresh", keeps); r.code != 0 {
				t.Fatalf("renewing %s after the take-over: %+v", keeps, r)
			}
			if c.id != keeps {
				if r := dev.cli(t, "account", "refresh", c.id); r.code == 0 {
					t.Fatalf("the backup's %s renewed; its token was used after the backup, so this test shows nothing", c.id)
				}
			}
			if status := plainChat(t, dev); status != http.StatusOK {
				t.Fatalf("a chat after the take-over: status %d", status)
			}
		})
	}
}

func TestANewSignInGoesHomeByItselfWhereTheHomesIDIsAnotherAccountOfTheDevice(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home, dev := oauthLinkCore(t), startStoppableHome(t)
	deviceLogin(t, dev.base, otherUser(t), "work")
	linkDevice(t, home, dev.linkCore)
	online(t, dev.linkCore)
	deviceLogin(t, home.base, srv, "work")
	deviceLogin(t, dev.base, srv, "mine")
	goesHomeAsMine := func(when string) {
		t.Helper()
		within(t, 60*time.Second, when, func() bool {
			got := dev.sources(t)
			return got["mine"] == "home" && got["work"] == "login" && dev.publicID(t, "mine") == home.publicID(t, "work")
		})
	}
	goesHomeAsMine("the new sign-in goes to your home and keeps its ID here")
	dev.stop()
	dev.start(t)
	goesHomeAsMine("and it is there again after the device restarted")
}
