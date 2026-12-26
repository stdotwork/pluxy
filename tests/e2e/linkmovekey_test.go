package e2e

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/examples/oauth/oauthtest"
	mgmt "github.com/stdotwork/pluxy/management"
)

func (h *stoppableHome) storedKey(t *testing.T, id string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(h.credentials(), id+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Credential struct {
			APIKey string `json:"api_key"`
		} `json:"credential"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	return r.Credential.APIKey
}

func (h *stoppableHome) holds(t *testing.T, secret string) bool {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(h.credentials(), "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), secret) {
			return true
		}
	}
	return false
}

type keyMove struct {
	home, dev *stoppableHome
	front     *failingFront
	srv       *oauthtest.Server
	old, new  string
}

func pendingKeyMove(t *testing.T, mode string) keyMove {
	t.Helper()
	k := keyMove{home: startStoppableHome(t), dev: startStoppableHome(t), srv: oauthtest.New(t)}
	addKeyAccount(t, k.dev.base, k.srv, "mine")
	k.old, k.new = k.dev.storedKey(t, "mine"), k.srv.IssueToken("text")
	k.front = frontHome(t, k.home.base)
	linkDevice(t, linkCore{base: k.front.URL, state: k.home.state, env: k.home.env}, k.dev.linkCore)
	within(t, 10*time.Second, "the device is online with its home", func() bool {
		return k.dev.linkStatus(t).Connection == mgmt.ConnectionOnline
	})
	k.front.fail.Store(mode)
	if code, _, errCode := moveToHome(t, k.dev.linkCore, "mine"); code != http.StatusBadGateway || errCode != "move_pending" {
		t.Fatalf("the move through the failing front: status %d, code %q; want 502 move_pending", code, errCode)
	}
	return k
}

var unconfirmedMoves = map[string]struct {
	mode  string
	taken bool
}{
	"the home took it and its reply was lost": {"cut", true},
	"the home never got it":                   {"unsent", false},
}

func TestAKeyReplacedDuringAPendingMoveIsRefusedAndTheMoveFinishes(t *testing.T) {
	t.Parallel()
	for name, c := range unconfirmedMoves {
		t.Run(name, func(t *testing.T) {
			k := pendingKeyMove(t, c.mode)
			if got := k.home.holds(t, k.old); got != c.taken {
				t.Fatalf("the home holds the key: %v, want %v", got, c.taken)
			}

			r := runCLIStdin(t, k.dev.env, k.new+"\n", "account", "set", "mine", "api_key=-", "priority=7")
			if r.code == 0 || !strings.Contains(r.stderr, "replace the key on your home") || strings.Contains(r.stderr, "pluxy account login") {
				t.Errorf("replacing the key during the move: %+v; want it refused, saying to replace it on the home once the move is confirmed", r)
			}
			if strings.Contains(r.stdout+r.stderr, k.new) || strings.Contains(r.stdout+r.stderr, k.old) {
				t.Error("the refusal shows a key")
			}
			if got := k.dev.storedKey(t, "mine"); got != k.old {
				t.Error("the device put the new key on the account that is moving")
			}
			if r := k.dev.cli(t, "account", "set", "mine", "disabled=true"); r.code != 0 {
				t.Errorf("turning the account off here during the move: %+v", r)
			}

			k.front.fail.Store("")
			k.home.restart(t)
			lendsBack(t, k.home.linkCore, k.dev.linkCore, "mine")
			if k.home.storedKey(t, "mine") != k.old || k.home.holds(t, k.new) {
				t.Error("the home does not hold just the key the device was told to move")
			}
			var got mgmt.AccountReply
			if code := manage(t, k.dev.base, http.MethodGet, "/accounts/mine", nil, &got); code != http.StatusOK || !got.Account.Disabled {
				t.Errorf("the account the home lends: status %d, disabled %v; want it still turned off here", code, got.Account.Disabled)
			}

			if r := runCLIStdin(t, k.home.env, k.new+"\n", "account", "set", "mine", "api_key=-"); r.code != 0 {
				t.Fatalf("replacing the key on the home after the move: %+v", r)
			}
			within(t, 30*time.Second, "your home lends the account back with the new key", func() bool {
				return k.home.storedKey(t, "mine") == k.new && k.dev.storedKey(t, "mine") == k.new
			})
		})
	}
}

func TestSigningInWithANewKeyCancelsThePendingMoveAndSendsNothing(t *testing.T) {
	t.Parallel()
	for name, c := range unconfirmedMoves {
		t.Run(name, func(t *testing.T) {
			k := pendingKeyMove(t, c.mode)
			pendingMove(t, k.dev.linkCore, k.front, otherUser(t), "zz")
			r := runCLIStdin(t, k.dev.env, k.new+"\n", "account", "login", "mine", "--method", "api_key")
			if r.code != 0 {
				t.Fatalf("signing in with the new key: %+v", r)
			}

			k.front.fail.Store("")
			k.home.restart(t)
			lendsBack(t, k.home.linkCore, k.dev.linkCore, "zz")
			if n := k.front.sends("mine"); n != 1 {
				t.Errorf("the device sent the account %d times, want only the move the new key cancelled", n)
			}
			if k.dev.sources(t)["mine"] != "login" || k.dev.storedKey(t, "mine") != k.new {
				t.Error("the device does not hold the account as its own with the new key")
			}
			if k.home.holds(t, k.new) || k.home.holds(t, k.old) != c.taken {
				t.Errorf("the home holds the new key: %v, the old one: %v; want only what it took", k.home.holds(t, k.new), k.home.holds(t, k.old))
			}
		})
	}
}

func TestAKeyOfAMoveLeftPendingByUnlinkIsReplacedBySigningInAgain(t *testing.T) {
	t.Parallel()
	for name, c := range unconfirmedMoves {
		t.Run(name, func(t *testing.T) {
			k := pendingKeyMove(t, c.mode)
			k.unlinkAndRefuseTheKey(t)
			if r := runCLIStdin(t, k.dev.env, k.new+"\n", "account", "login", "mine", "--method", "api_key"); r.code != 0 {
				t.Fatalf("signing in with the new key: %+v", r)
			}
			if m, _ := k.dev.moving(t, "mine"); m != nil || k.dev.storedKey(t, "mine") != k.new {
				t.Errorf("after the new sign-in: moving %+v, holding the new key %v; want no move and the new key", m, k.dev.storedKey(t, "mine") == k.new)
			}
		})
	}
}

func TestAKeyOfAMoveToAnOldHomeIsReplacedOnceLinkedToAnother(t *testing.T) {
	t.Parallel()
	k := pendingKeyMove(t, "cut")
	k.unlinkAndRefuseTheKey(t)
	other := startStoppableHome(t)
	linkDevice(t, other.linkCore, k.dev.linkCore)
	within(t, 10*time.Second, "the device is online with its new home", func() bool {
		return k.dev.linkStatus(t).Connection == mgmt.ConnectionOnline
	})
	if r := runCLIStdin(t, k.dev.env, k.new+"\n", "account", "set", "mine", "api_key=-"); r.code != 0 {
		t.Errorf("replacing the key once the old move is cancelled: %+v", r)
	}
	if k.dev.storedKey(t, "mine") != k.new || k.dev.sources(t)["mine"] != "login" || other.holds(t, k.old) || other.holds(t, k.new) {
		t.Error("the new key is not on the device alone")
	}
}

func (k keyMove) unlinkAndRefuseTheKey(t *testing.T) {
	t.Helper()
	if r := k.dev.cli(t, "unlink"); r.code != 0 {
		t.Fatalf("pluxy unlink: %+v", r)
	}
	r := runCLIStdin(t, k.dev.env, k.new+"\n", "account", "set", "mine", "api_key=-")
	if r.code == 0 || !strings.Contains(r.stderr, "no longer linked to that home") || !strings.Contains(r.stderr, "Sign in to the account again") || strings.Contains(r.stderr, "on your home") {
		t.Errorf("replacing the key after unlinking: %+v; want it refused, saying to sign in again", r)
	}
	if k.dev.storedKey(t, "mine") != k.old {
		t.Error("the refusal replaced the key")
	}
}
