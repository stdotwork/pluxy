package e2e

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/examples/oauth/oauthtest"
	mgmt "github.com/stdotwork/pluxy/management"
)

func pendingKeyMoveByItself(t *testing.T, mode string) keyMove {
	t.Helper()
	k := keyMove{home: startStoppableHome(t), dev: startStoppableHome(t), srv: oauthtest.New(t)}
	k.front = frontHome(t, k.home.base)
	linkDevice(t, linkCore{base: k.front.URL, state: k.home.state, env: k.home.env}, k.dev.linkCore)
	within(t, 10*time.Second, "the device is online with its home", func() bool {
		return k.dev.linkStatus(t).Connection == mgmt.ConnectionOnline
	})
	k.front.fail.Store(mode)
	addKeyAccount(t, k.dev.base, k.srv, "mine")
	k.old, k.new = k.dev.storedKey(t, "mine"), k.srv.IssueToken("text")
	within(t, 10*time.Second, "the account is sent to your home by itself", func() bool {
		m, _ := k.dev.moving(t, "mine")
		return m != nil && k.front.sends("mine") == 1
	})
	return k
}

func TestAKeyOfAnAccountGoingHomeByItselfIsReplacedOnTheHomeOnceItHasIt(t *testing.T) {
	t.Parallel()
	for name, c := range unconfirmedMoves {
		t.Run(name, func(t *testing.T) {
			k := pendingKeyMoveByItself(t, c.mode)
			var account mgmt.AccountReply
			if code := manage(t, k.dev.base, http.MethodGet, "/accounts/mine", nil, &account); code != http.StatusOK {
				t.Fatalf("GET /accounts/mine: %d", code)
			}
			r := runCLIStdin(t, k.dev.env, k.new+"\n", "account", "set", "mine", "api_key=-")
			if r.code == 0 || !strings.Contains(r.stderr, "replace the key on your home") || strings.Contains(r.stderr, "pluxy account login") {
				t.Errorf("replacing the key during the move: %+v; want it refused, saying to replace it on the home once the move is done", r)
			}

			k.front.fail.Store("")
			k.home.restart(t)
			lendsBack(t, k.home.linkCore, k.dev.linkCore, "mine")
			if k.home.holds(t, k.new) {
				t.Error("the home got the key that was refused")
			}
			s := k.dev.linkStatus(t)
			if len(s.MoveReceipts) != 1 || s.MoveReceipts[0].SignIn != account.Account.SignIn {
				t.Errorf("receipts %+v, want one, for the sign-in that was sent", s.MoveReceipts)
			}
			if r := runCLIStdin(t, k.home.env, k.new+"\n", "account", "set", "mine", "api_key=-"); r.code != 0 {
				t.Fatalf("replacing the key on the home: %+v", r)
			}
			within(t, 30*time.Second, "your home lends the account back with the new key", func() bool {
				return k.home.storedKey(t, "mine") == k.new && k.dev.storedKey(t, "mine") == k.new
			})
		})
	}
}

func TestANewSignInToAnAccountGoingHomeByItselfSendsTheNewKey(t *testing.T) {
	t.Parallel()
	k := pendingKeyMoveByItself(t, "unsent")
	k.front.fail.Store("")
	if r := runCLIStdin(t, k.dev.env, k.new+"\n", "account", "login", "mine", "--method", "api_key"); r.code != 0 {
		t.Fatalf("signing in with the new key: %+v", r)
	}
	lendsBack(t, k.home.linkCore, k.dev.linkCore, "mine")
	if k.home.storedKey(t, "mine") != k.new {
		t.Error("the home does not hold the new key, as the refusal warns it may")
	}
}

func TestAKeyOfAnAccountGoingHomeByItselfIsReplacedHereAfterUnlinking(t *testing.T) {
	t.Parallel()
	k := pendingKeyMoveByItself(t, "cut")
	k.unlinkAndRefuseTheKey(t)
	if r := runCLIStdin(t, k.dev.env, k.new+"\n", "account", "login", "mine", "--method", "api_key"); r.code != 0 {
		t.Fatalf("signing in with the new key: %+v", r)
	}
	other := startStoppableHome(t)
	linkDevice(t, other.linkCore, k.dev.linkCore)
	within(t, 10*time.Second, "the device is online with its new home", func() bool {
		return k.dev.linkStatus(t).Connection == mgmt.ConnectionOnline
	})
	if m, _ := k.dev.moving(t, "mine"); m != nil || k.dev.storedKey(t, "mine") != k.new || k.dev.sources(t)["mine"] != "login" || other.holds(t, k.new) {
		t.Errorf("after the new sign-in: moving %+v; want the new key on the device alone", m)
	}
}
