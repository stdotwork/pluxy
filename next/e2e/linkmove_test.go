package e2e

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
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
	if n := srv.RefreshCalls() - refreshed; n < 1 {
		t.Errorf("refresh calls after the revoke = %d; the device should renew its own sign-in again", n)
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

	linkDevice(t, a, b)
	within(t, 10*time.Second, "device b lists the account from the new home", func() bool {
		return b.sources(t)["work"] == "home"
	})
	if status := plainChat(t, b); status != http.StatusOK {
		t.Fatalf("a chat through device b after the take-over: status %d", status)
	}
}
