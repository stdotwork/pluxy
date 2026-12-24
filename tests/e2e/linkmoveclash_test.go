package e2e

import (
	"fmt"
	"maps"
	"net/http"
	"path/filepath"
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
	if code, reply, errCode := moveToHome(t, dev.linkCore, "mine"); code != http.StatusOK || reply.Account != "work" {
		t.Fatalf("moving mine, which the home has as work: status %d, code %q, account %q; want 200 and work", code, errCode, reply.Account)
	}
	if code, reply, _ := moveToHome(t, dev.linkCore, "mine"); code != http.StatusOK || reply.Account != "work" {
		t.Fatalf("asking to move it again: status %d, account %q; want 200 and work, its ID on the home", code, reply.Account)
	}
	both := map[string]string{"mine": "home", "work": "login"}
	keepsBoth := func(when string) {
		t.Helper()
		if got := dev.sources(t); !maps.Equal(got, both) {
			t.Fatalf("%s the device has %v, want %v", when, got, both)
		}
	}
	within(t, 20*time.Second, "the home's own lease reaches the moved account", func() bool {
		return dev.publicID(t, "mine") == home.publicID(t, "work")
	})
	for wait := time.Now().Add(35 * time.Second); time.Now().Before(wait); time.Sleep(time.Second) {
		keepsBoth("while the home may still not have lent it")
	}
	if r := home.cli(t, "account", "set", "work", "priority=3"); r.code != 0 {
		t.Fatalf("changing the home's account: %+v", r)
	}
	time.Sleep(2 * time.Second)
	keepsBoth("after the home lent its accounts again")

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
		within(t, 20*time.Second, "the device follows the home turning the account off, then on", func() bool {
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
	within(t, 20*time.Second, "the account takes the home's ID once it is free", func() bool {
		return maps.Equal(dev.sources(t), map[string]string{"work": "home"})
	})
	if status := plainChat(t, dev.linkCore); status != http.StatusOK {
		t.Fatalf("a chat under the home's ID: status %d", status)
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
	goesHomeAsMine("the new sign-in goes to the home and keeps its ID here")
	dev.stop()
	dev.start(t)
	goesHomeAsMine("and it is there again after the device restarted")
}
