package e2e

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/examples/oauth/oauthtest"
	mgmt "github.com/stdotwork/pluxy/management"
)

func (c linkCore) account(t *testing.T, id string) mgmt.Account {
	t.Helper()
	var one mgmt.AccountReply
	if code := manage(t, c.base, http.MethodGet, "/accounts/"+id, nil, &one); code != http.StatusOK {
		t.Fatalf("GET /accounts/%s: status %d", id, code)
	}
	return one.Account
}

func online(t *testing.T, dev linkCore) {
	t.Helper()
	within(t, 30*time.Second, "the device is online with its home", func() bool {
		return dev.linkStatus(t).Connection == mgmt.ConnectionOnline
	})
}

func onlyTheHomeRenews(t *testing.T, srv *oauthtest.Server, dev linkCore) {
	t.Helper()
	if status := plainChat(t, dev); status != http.StatusOK {
		t.Fatalf("a chat through the device: status %d", status)
	}
	refreshed := srv.RefreshCalls()
	srv.RevokeAccess(lastChatToken(t, srv))
	if status := plainChat(t, dev); status != http.StatusOK {
		t.Fatalf("a chat after the provider revoked the token: status %d", status)
	}
	if n := srv.RefreshCalls() - refreshed; n != 1 {
		t.Fatalf("refresh calls after the revoke = %d, want exactly 1, made by the home", n)
	}
}

func TestANewSignInOnADeviceGoesToItsHomeByItself(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home, dev := oauthLinkCore(t), oauthLinkCore(t)
	linkDevice(t, home, dev)
	online(t, dev)

	deviceLogin(t, dev.base, srv, "mine")
	if status := plainChat(t, dev); status != http.StatusOK {
		t.Fatalf("a chat right after the sign-in: status %d", status)
	}
	lendsBack(t, home, dev, "mine")
	if got := home.sources(t)["mine"]; got != "login" {
		t.Fatalf("the home holds the account as %q, want its own login", got)
	}
	onlyTheHomeRenews(t, srv, dev)

	if code, reply, _ := moveToHome(t, dev, "mine"); code != http.StatusOK || reply.Account != "mine" {
		t.Fatalf("a script that also moves the account: status %d, %+v; want 200 as it is there", code, reply)
	}
}

func TestASignInWhileTheHomeIsAwayWorksHereAndGoesHomeOnceItIsBack(t *testing.T) {
	t.Parallel()
	srv := oauthtest.New(t)
	home, dev := startStoppableHome(t), startStoppableHome(t)
	linkDevice(t, home.linkCore, dev.linkCore)
	online(t, dev.linkCore)
	home.stop()
	within(t, 30*time.Second, "the device sees that your home is away", func() bool {
		return dev.linkStatus(t).Connection != mgmt.ConnectionOnline
	})

	deviceLogin(t, dev.base, srv, "mine")
	if status := plainChat(t, dev.linkCore); status != http.StatusOK {
		t.Fatalf("a chat with the home away: status %d", status)
	}
	if a := dev.account(t, "mine"); a.OnlyHere == nil || *a.OnlyHere || !strings.Contains(a.NotMoved, "cannot be reached now") || !a.Refreshable {
		t.Fatalf("with the home away the account is only_here %v, not_moved %q, refreshable %v; want false, why, and true", a.OnlyHere, a.NotMoved, a.Refreshable)
	}
	dev.stop()
	dev.start(t)
	if status := plainChat(t, dev.linkCore); status != http.StatusOK {
		t.Fatalf("a chat after the device restarted: status %d", status)
	}

	home.start(t)
	lendsBack(t, home.linkCore, dev.linkCore, "mine")
	onlyTheHomeRenews(t, srv, dev.linkCore)
}

func TestAnAccountKeptOnThisComputerStaysUntilThePersonSaysOtherwise(t *testing.T) {
	t.Parallel()
	home, dev := oauthLinkCore(t), oauthLinkCore(t)
	linkDevice(t, home, dev)
	online(t, dev)

	deviceLoginWith(t, dev.base, user(t, 1), map[string]any{"id": "kept", "only_here": true})
	deviceLogin(t, dev.base, user(t, 2), "mine")
	lendsBack(t, home, dev, "mine")
	if a := dev.account(t, "kept"); a.Source != "login" || a.OnlyHere == nil || !*a.OnlyHere || a.NotMoved != "" {
		t.Fatalf("the account kept here is %q, only_here %v, not_moved %q; want login, true and none", a.Source, a.OnlyHere, a.NotMoved)
	}
	if got := home.sources(t)["kept"]; got != "" {
		t.Fatalf("the home has the account kept on the device, as %q", got)
	}
	if r := dev.cli(t, "account", "set", "mine", "only_here=true"); r.code == 0 {
		t.Fatalf("keeping an account here that the home has: %+v, want it refused", r)
	}

	if r := dev.cli(t, "account", "set", "kept", "only_here=false"); r.code != 0 {
		t.Fatalf("pluxy account set only_here=false: %+v", r)
	}
	lendsBack(t, home, dev, "kept")
}

func TestANewSignInTheHomeRefusesStaysAndSaysWhatWouldFixIt(t *testing.T) {
	t.Parallel()
	home, dev := startStoppableHome(t), oauthLinkCore(t)
	deviceLogin(t, home.base, user(t, 1), "mine")
	linkDevice(t, home.linkCore, dev)
	online(t, dev)
	if r := home.cli(t, "account", "disable", "mine"); r.code != 0 {
		t.Fatalf("pluxy account disable: %+v", r)
	}
	within(t, 30*time.Second, "the device no longer has your home's account", func() bool { return dev.sources(t)["mine"] == "" })

	srv := user(t, 2)
	deviceLogin(t, dev.base, srv, "mine")
	within(t, 30*time.Second, "the device says why its account is not at your home", func() bool {
		return strings.Contains(dev.account(t, "mine").NotMoved, "with an ID of its own")
	})
	if a := dev.account(t, "mine"); a.Source != "login" || !a.Refreshable || a.Moving != nil {
		t.Fatalf("the refused account is %q, refreshable %v, moving %+v; want this device's own, renewed here", a.Source, a.Refreshable, a.Moving)
	}
	if status := plainChat(t, dev); status != http.StatusOK {
		t.Fatalf("a chat with the refused account: status %d", status)
	}

	if r := home.cli(t, "account", "remove", "mine"); r.code != 0 {
		t.Fatalf("pluxy account remove: %+v", r)
	}
	home.stop()
	home.start(t)
	lendsBack(t, home.linkCore, dev, "mine")
}

func TestLinkingLeavesTheAccountsAlreadyHereAndSaysSo(t *testing.T) {
	t.Parallel()
	srv := user(t, 1)
	home, dev := oauthLinkCore(t), oauthLinkCore(t)
	deviceLogin(t, home.base, srv, "work")
	deviceLogin(t, dev.base, srv, "mine")
	deviceLogin(t, dev.base, user(t, 2), "other")
	linkDevice(t, home, dev)
	within(t, 30*time.Second, "the device says your home lends the same account", func() bool {
		return dev.sources(t)["work"] == "home" && strings.Contains(dev.account(t, "mine").NotMoved, "lends this same account too, as work")
	})
	here := dev.linkStatus(t).AccountsHere
	if len(here) != 2 || !here[0].OnlyHere || !here[1].OnlyHere {
		t.Fatalf("accounts this computer holds itself: %+v, want mine and other, both only here", here)
	}
	if r := dev.cli(t, "link", "status"); !strings.Contains(r.stdout, "only on this computer: ") || !strings.Contains(r.stdout, "only_here=false") {
		t.Fatalf("pluxy link status: %+v, want the accounts that are only here and how to give them to the home", r)
	}

	if r := dev.cli(t, "account", "set", "mine", "only_here=false"); r.code != 0 {
		t.Fatalf("pluxy account set only_here=false: %+v", r)
	}
	within(t, 60*time.Second, "the two are one account", func() bool {
		got := dev.sources(t)
		return len(got) == 2 && got["work"] == "home" && got["other"] == "login"
	})
}

func TestLinkingGivesTheHomeTheAccountsTheCommandNames(t *testing.T) {
	t.Parallel()
	home, dev := oauthLinkCore(t), oauthLinkCore(t)
	deviceLogin(t, dev.base, user(t, 1), "given")
	deviceLogin(t, dev.base, user(t, 2), "kept")
	if r := dev.cli(t, "link", home.base, "--move-accounts", "given,nobody"); r.code != 2 || !strings.Contains(r.stderr, "nobody") {
		t.Fatalf("naming an account that is not here: %+v, want exit 2 naming it", r)
	}
	if s := dev.linkStatus(t); s.State != mgmt.LinkNone {
		t.Fatalf("the refused command started a link: %+v", s)
	}
	if r := home.cli(t, "devices", "add"); r.code != 0 {
		t.Fatalf("pluxy devices add: %+v", r)
	}
	linkDeviceAt(t, home, dev, home.base, "--move-accounts", "given")
	lendsBack(t, home, dev, "given")
	if here := dev.linkStatus(t).AccountsHere; len(here) != 1 || here[0].ID != "kept" || !here[0].OnlyHere {
		t.Fatalf("accounts this computer holds itself: %+v, want only kept", here)
	}
}
