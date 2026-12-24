//go:build linux

package e2e

import (
	"net"
	"os"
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
	r.expect(`1 account goes to your home now`)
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
	lendsBack(t, home, dev, "b-given")
	if got := dev.sources(t)["a-kept"]; got != "login" {
		t.Fatalf("the account the person kept is %q, want this computer's own", got)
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
	linkDeviceAt(t, home, dev, home.base, "--move-accounts", "mine")
	within(t, 30*time.Second, "pluxy link status says all of what would fix it", func() bool {
		return strings.Contains(dev.cli(t, "link", "status").stdout, "elsewhere, link to the home's https:// address")
	})
	if here := dev.linkStatus(t).AccountsHere; len(here) != 1 || here[0].Going || here[0].OnlyHere {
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
