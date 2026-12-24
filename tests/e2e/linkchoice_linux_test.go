//go:build linux

package e2e

import (
	"net"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/tailscale/tailscaletest"
	mgmt "github.com/stdotwork/pluxy/management"
)

const (
	whichOnes = `Which ones\? \[all, none, or numbers such as 1,3\] \(none\): `
	ctrlC     = "\x03"
)

func openForDevices(t *testing.T, home linkCore) {
	t.Helper()
	if r := home.cli(t, "devices", "add"); r.code != 0 {
		t.Fatalf("pluxy devices add: %+v", r)
	}
}

func homeAndDeviceWithAccounts(t *testing.T, ids ...string) (home, dev linkCore) {
	t.Helper()
	home, dev = oauthLinkCore(t), oauthLinkCore(t)
	for i, id := range ids {
		deviceLogin(t, dev.base, user(t, i+1), id)
	}
	openForDevices(t, home)
	return home, dev
}

func (r *terminalRun) exitsWith(want int) {
	r.t.Helper()
	if code := r.exit(); code != want {
		r.t.Fatalf("pluxy exited %d, want %d:\n%s", code, want, r.text())
	}
}

func (r *terminalRun) stopsOnCtrlC() {
	r.t.Helper()
	pressed := time.Now()
	r.send(ctrlC)
	r.exitsWith(130)
	if took := time.Since(pressed); took > 10*time.Second {
		r.t.Errorf("Ctrl-C took %s to stop pluxy", took)
	}
}

func TestLinkAsksWhichAccountsTheHomeGets(t *testing.T) {
	t.Parallel()
	home, dev := homeAndDeviceWithAccounts(t, "a-kept", "b-given")
	r := onTerminal(t, append(os.Environ(), dev.env...), "link", home.base)
	approveShown(t, home, r)
	r.expect(whichOnes)
	r.send("3\n")
	r.expect(`Answer all, none, or numbers from 1 to 2`)
	r.send("2\n")
	r.expect(`your home has this account now: .*b-given`)
	r.exitsWith(0)
	lendsBack(t, home, dev, "b-given")
	if got := dev.sources(t)["a-kept"]; got != "login" {
		t.Fatalf("the account the person kept is %q, want this computer's own", got)
	}
}

func TestLinkTakesTheFirstChoiceTypedAfterTheHomeWasReadFromTheTerminal(t *testing.T) {
	t.Parallel()
	home, dev := homeAndDeviceWithAccounts(t, "a-kept", "b-given")
	r := onTerminal(t, append(os.Environ(), dev.env...), "link", "-")
	r.expect(`join code: `)
	r.send(home.base + "\n")
	approveShown(t, home, r)
	r.expect(whichOnes)
	r.send("2\n")
	r.exitsWith(0)
	if got := dev.sources(t); got["b-given"] != "home" || got["a-kept"] != "login" {
		t.Fatalf("the device's accounts once pluxy link ended: %v, want b-given lent by the home and a-kept its own", got)
	}
}

func TestCtrlCAtALinkQuestionStopsWithoutEnter(t *testing.T) {
	t.Parallel()
	t.Run("which home", func(t *testing.T) {
		ip := spareLoopback(t)
		home := openHomeAt(t, ip)
		dev := startNetworkCore(t, tailscaletest.State{Status: tailscaletest.Running("device", "tail.example", false).WithPeer("alpha", "linux", true, ip)}, "")
		r := onOwnTerminal(t, append(os.Environ(), dev.env...), "link")
		r.expect(`Link to .*\? \[Y/n\]: `)
		r.stopsOnCtrlC()
		r.expect(`nothing was linked`)
		if s := dev.linkStatus(t); s.State != mgmt.LinkNone || len(home.devices(t).Requests) != 0 {
			t.Errorf("Ctrl-C left the link %+v", s)
		}
	})
	t.Run("which accounts", func(t *testing.T) {
		home, dev := homeAndDeviceWithAccounts(t, "mine")
		r := onOwnTerminal(t, append(os.Environ(), dev.env...), "link", "-")
		r.expect(`join code: `)
		r.send(home.base + "\n")
		approveShown(t, home, r)
		r.expect(whichOnes)
		r.stopsOnCtrlC()
		r.expect(`this pluxy is linked, and its accounts stay on this computer`)
		s := dev.linkStatus(t)
		if s.State != mgmt.LinkLinked || len(s.AccountsHere) != 1 || !s.AccountsHere[0].OnlyHere {
			t.Errorf("after Ctrl-C the link is %+v, want it linked and mine only here", s)
		}
	})
	t.Run("the join code", func(t *testing.T) {
		dev := startLinkCore(t)
		r := onOwnTerminal(t, append(os.Environ(), dev.env...), "link", "-")
		r.expect(`join code: `)
		r.stopsOnCtrlC()
	})
}

func lanHomeAndDevice(t *testing.T) (home, dev linkCore, fake *tailscaletest.Fake, ip string) {
	t.Helper()
	if ip = networkAddress(t); ip == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no IPv4 address on this machine that is not loopback")
		}
		t.Skip("no IPv4 address on this machine that is not loopback")
	}
	base, _, _ := runCoreArgs(t, oauthCoreConfig(t, net.JoinHostPort(ip, "0")))
	home = linkCore{base: base, env: []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}}
	openForDevices(t, home)
	dev, fake = oauthDeviceWithTailscale(t, tailscaletest.State{Status: tailscaletest.Running("desk", "tail.example", false).WithPeer("homebox", "linux", true, "100.64.0.9")})
	deviceLogin(t, dev.base, user(t, 1), "mine")
	return home, dev, fake, ip
}

func TestAnAccountTheTransportKeepsHereSaysTheWholeFixAndGoesWhenAskedAgain(t *testing.T) {
	t.Parallel()
	home, dev, fake, ip := lanHomeAndDevice(t)
	linkDeviceAt(t, home, dev, home.base)
	if r := dev.cli(t, "account", "set", "mine", "only_here=false"); r.code != 0 {
		t.Fatalf("pluxy account set only_here=false: %+v", r)
	}
	within(t, 30*time.Second, "pluxy link status says all of what would fix it", func() bool {
		return strings.Contains(dev.cli(t, "link", "status").stdout, "elsewhere, link to the home's https:// address")
	})
	if here := dev.linkStatus(t).AccountsHere; len(here) != 1 || here[0].Going == nil || *here[0].Going || here[0].OnlyHere {
		t.Fatalf("accounts this computer holds itself: %+v, want mine, neither on its way nor kept here on purpose", here)
	}
	fake.Set(tailscaletest.State{Status: tailscaletest.Running("desk", "tail.example", false).WithPeer("homebox", "linux", true, ip)})
	within(t, 60*time.Second, "asking again sends the account at once", func() bool {
		if r := dev.cli(t, "account", "set", "mine", "only_here=false"); r.code != 0 {
			return dev.sources(t)["mine"] == "home"
		}
		time.Sleep(time.Second)
		return dev.sources(t)["mine"] == "home"
	})
	lendsBack(t, home, dev, "mine")
}

func TestLinkOverPlainHTTPSaysWhyAChosenAccountStaysAndTakesItOnARetry(t *testing.T) {
	t.Parallel()
	home, dev, fake, ip := lanHomeAndDevice(t)
	r := onTerminal(t, append(os.Environ(), dev.env...), "link", home.base)
	approveShown(t, home, r)
	r.expect(whichOnes)
	r.send("all\n")
	r.expect(`(?s)account [^\n]*mine[^\n]* stays on this computer: .*link to the home's https:// address`)
	r.exitsWith(6)
	if strings.Contains(r.text(), "your home has") || strings.Contains(r.text(), "goes to your home now") {
		t.Errorf("pluxy link claims a move its transport refused:\n%s", r.text())
	}
	if got := home.sources(t); len(got) != 0 {
		t.Fatalf("the home holds %v after a move plain http must refuse", got)
	}
	if a := dev.account(t, "mine"); a.Source != "login" || !a.Refreshable || a.Moving != nil {
		t.Fatalf("the refused account is %+v, want this device's own, renewed here", a)
	}
	if s := dev.cli(t, "link", "status"); !strings.Contains(s.stdout, "elsewhere, link to the home's https:// address") {
		t.Errorf("pluxy link status cuts off what would fix it:\n%s", s.stdout)
	}

	again := dev.cli(t, "link", home.base, "--move-accounts", "all")
	if again.code != 6 || !strings.Contains(again.stdout, "still linked to your home") || !strings.Contains(again.stderr, "https:// address") {
		t.Fatalf("a retry over the same address: %+v, want exit 6, the link kept and why", again)
	}
	asJSON := dev.cli(t, "link", home.base, "--move-accounts", "all", "--json")
	if asJSON.code != 6 || !strings.Contains(asJSON.stdout, `"accounts_here"`) || !strings.Contains(asJSON.stderr, `"code":"conflict"`) {
		t.Fatalf("the same with --json: %+v, want exit 6, the link's status and an error object", asJSON)
	}

	fake.Set(tailscaletest.State{Status: tailscaletest.Running("desk", "tail.example", false).WithPeer("homebox", "linux", true, ip)})
	within(t, 60*time.Second, "a retry gives the account once Tailscale encrypts the home's address", func() bool {
		return dev.cli(t, "link", home.base, "--move-accounts", "mine").code == 0
	})
	lendsBack(t, home, dev, "mine")
	if done := dev.cli(t, "link", home.base, "--move-accounts", "mine"); done.code != 0 || !strings.Contains(done.stdout, "your home already lends this computer") {
		t.Fatalf("a retry after the account went: %+v, want exit 0 saying the home has it", done)
	}
}

func TestLinkingAgainGivesTheAccountsTheCommandNames(t *testing.T) {
	t.Parallel()
	home, dev := homeAndDeviceWithAccounts(t, "given", "kept")
	linkDeviceAt(t, home, dev, home.base)
	plain := dev.cli(t, "link", home.base)
	if plain.code != 0 || !strings.Contains(plain.stdout, "still linked to your home") || dev.sources(t)["given"] != "login" {
		t.Fatalf("linking again with no choice: %+v, want the link and the accounts as they were", plain)
	}
	r := dev.cli(t, "link", home.base, "--move-accounts", "given")
	if r.code != 0 || !regexp.MustCompile(`your home has this account now: .*given`).MatchString(r.stdout) {
		t.Fatalf("linking again with --move-accounts given: %+v, want exit 0 and the account given", r)
	}
	lendsBack(t, home, dev, "given")
	if here := dev.linkStatus(t).AccountsHere; len(here) != 1 || !slices.ContainsFunc(here, func(a mgmt.AccountHere) bool { return a.ID == "kept" && a.OnlyHere }) {
		t.Fatalf("accounts this computer holds itself: %+v, want only kept", here)
	}
}

func TestLinkSaysTheHomeHasAnAccountOnlyOnceTheHomeSaidSo(t *testing.T) {
	t.Parallel()
	t.Run("the home keeps it under another ID", func(t *testing.T) {
		home, dev := oauthLinkCore(t), oauthLinkCore(t)
		srv := user(t, 1)
		deviceLogin(t, home.base, srv, "work")
		deviceLogin(t, dev.base, srv, "mine")
		openForDevices(t, home)
		r := onTerminal(t, append(os.Environ(), dev.env...), "link", home.base, "--move-accounts", "mine")
		approveShown(t, home, r)
		r.expect(`your home has this account now: .*mine`)
		r.exitsWith(0)
		within(t, 30*time.Second, "the two are one account", func() bool {
			got := dev.sources(t)
			return len(got) == 1 && got["work"] == "home"
		})
		if s := dev.linkStatus(t); len(s.AccountsMoved) != 1 || s.AccountsMoved[0].ID != "mine" || len(s.AccountsHere) != 0 {
			t.Errorf("the link says %+v, want mine moved and no account held here", s)
		}
	})
	t.Run("it is deleted while pluxy link asks", func(t *testing.T) {
		home, dev := homeAndDeviceWithAccounts(t, "mine")
		r := onTerminal(t, append(os.Environ(), dev.env...), "link", home.base)
		approveShown(t, home, r)
		r.expect(whichOnes)
		if c := dev.cli(t, "account", "remove", "mine"); c.code != 0 {
			t.Fatalf("pluxy account remove: %+v", c)
		}
		r.send("all\n")
		r.exitsWith(7)
		if strings.Contains(r.text(), "your home has this") || !strings.Contains(r.text(), "your home has not confirmed that it has it") {
			t.Errorf("pluxy link claims a deleted account went to the home:\n%s", r.text())
		}
	})
}

func TestLinkTellsAnAccountOfTheHomesFromTheChosenOneOfTheSameIDAndName(t *testing.T) {
	t.Parallel()
	home, dev := homeAndDeviceWithAccounts(t, "mine")
	deviceLogin(t, home.base, user(t, 2), "mine")
	if c := home.cli(t, "account", "set", "mine", "label="+dev.account(t, "mine").Name); c.code != 0 {
		t.Fatalf("pluxy account set label: %+v", c)
	}
	r := onTerminal(t, append(os.Environ(), dev.env...), "link", home.base)
	approveShown(t, home, r)
	r.expect(whichOnes)
	if c := dev.cli(t, "account", "remove", "mine"); c.code != 0 {
		t.Fatalf("pluxy account remove: %+v", c)
	}
	deviceLogin(t, home.base, user(t, 3), "other")
	within(t, 30*time.Second, "the home lends its own mine", func() bool { return dev.sources(t)["mine"] == "home" })
	r.send("all\n")
	r.exitsWith(7)
	if strings.Contains(r.text(), "your home has this") || !strings.Contains(r.text(), "nothing shows that it is the account chosen here") {
		t.Errorf("pluxy link takes the home's account for the one chosen:\n%s", r.text())
	}
	again := dev.cli(t, "link", home.base, "--move-accounts", "mine")
	if again.code != 0 || !strings.Contains(again.stdout, "your home already lends this computer "+dev.account(t, "mine").Name+" (mine)") || strings.Contains(again.stdout, "your home has this") {
		t.Errorf("naming the home's own account: %+v, want it named as the home's and nothing given", again)
	}
}

func TestLinkingAgainConfirmsAMoveWhoseReplyWasLost(t *testing.T) {
	t.Parallel()
	home, dev := homeAndDeviceWithAccounts(t, "mine")
	front := frontHome(t, home.base)
	front.fail.Store("cut")
	r := onTerminal(t, append(os.Environ(), dev.env...), "link", front.URL, "--move-accounts", "mine")
	approveShown(t, home, r)
	r.expect(`account [^\n]*mine[^\n]* is still on its way`)
	r.exitsWith(7)
	if home.sources(t)["mine"] != "login" || dev.sources(t)["mine"] != "login" || strings.Contains(r.text(), "your home has this") {
		t.Fatalf("a move whose reply was lost: home %v, device %v:\n%s", home.sources(t), dev.sources(t), r.text())
	}
	front.fail.Store("")
	again := dev.cli(t, "link", front.URL, "--move-accounts", "mine")
	if again.code != 0 || !strings.Contains(again.stdout, "your home has this account now") || front.moves.Load() != 1 {
		t.Fatalf("linking again: %+v, want exit 0 and the move confirmed", again)
	}
	lendsBack(t, home, dev, "mine")
}
