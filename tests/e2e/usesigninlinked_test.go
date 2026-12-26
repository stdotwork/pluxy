package e2e

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/testenv"
	mgmt "github.com/stdotwork/pluxy/management"
)

const (
	otherSignInEmail   = "someone@example.invalid"
	otherSignInAccount = "codex-someone_example.invalid-acct-123"
)

type linkedSignInCore struct {
	linkCore
	signInCore
	path string
	stop func()
}

func startLinkedSignInCore(t *testing.T) *linkedSignInCore {
	t.Helper()
	dir := t.TempDir()
	c := &linkedSignInCore{path: filepath.Join(dir, "config.json")}
	c.home, c.credDir = t.TempDir(), filepath.Join(dir, "credentials")
	writeConfig(t, c.path, map[string]any{
		"listen":          fmt.Sprintf("127.0.0.1:%d", freePort(t)),
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": c.credDir,
		"proxy_url":       "http://127.0.0.1:9",
		"extension":       map[string]any{"manifest": filepath.Join(binDir, "codex", "pluxy-extension.json"), "accounts": []any{}},
	})
	c.start(t)
	return c
}

func (c *linkedSignInCore) start(t *testing.T) {
	t.Helper()
	fakeBin := testenv.Dir(t)
	writeFakeTool(t, fakeBin, "codex", "echo 0.1.0")
	base, _, stop, err := startCoreEnv(t, isolatedSetupEnv(c.home, fakeBin), filepath.Join(binDir, "pluxy"), "serve", "-config", c.path)
	if err != nil {
		t.Fatal(err)
	}
	c.linkCore = linkCore{base: base, state: filepath.Join(filepath.Dir(c.path), "state"),
		env: []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}}
	c.signInCore.base, c.stop = base, stop
}

func (c *linkedSignInCore) useSignIn(t *testing.T, onlyHere bool) (int, mgmt.SignInMoved, string) {
	t.Helper()
	var out struct {
		mgmt.SignInMoved
		mgmt.ErrorBody
	}
	code := manage(t, c.linkCore.base, http.MethodPost, "/setup/sign-ins/codex/use", mgmt.UseSignInRequest{OnlyHere: onlyHere}, &out)
	return code, out.SignInMoved, out.Error.Message
}

func (c *linkedSignInCore) takes(t *testing.T, onlyHere bool) mgmt.SignInMoved {
	t.Helper()
	code, out, refused := c.useSignIn(t, onlyHere)
	if code != http.StatusOK || out.Account == "" || out.Connected == nil || out.Problem != "" {
		t.Fatalf("use-sign-in with only_here %v = %d %+v %s, want it taken and Codex connected", onlyHere, code, out, refused)
	}
	return out
}

func (c *linkedSignInCore) takesWithNote(t *testing.T, want string) {
	t.Helper()
	if out := c.takes(t, false); (out.Note == "") != (want == "") || !strings.Contains(out.Note, want) {
		t.Errorf("the note after Codex was connected is %q, want %q", out.Note, want)
	}
}

func (c *linkedSignInCore) writeOlderAuth(t *testing.T, b []byte) {
	t.Helper()
	c.writeAuth(t, b)
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(c.authPath(), old, old); err != nil {
		t.Fatal(err)
	}
}

func (c *linkedSignInCore) writeNewerAuth(t *testing.T, access string) {
	t.Helper()
	time.Sleep(20 * time.Millisecond)
	c.writeAuth(t, codexAuthJSON(access))
}

func (c *linkedSignInCore) wantOnlyHere(t *testing.T, want bool, when string) {
	t.Helper()
	if a := c.account(t, usedSignInAccount); a.OnlyHere == nil || *a.OnlyHere != want {
		t.Fatalf("%s: only_here = %s, want %v", when, jsonText(a.OnlyHere), want)
	}
}

func (c *linkedSignInCore) codexAddOn(t *testing.T, verb string) {
	t.Helper()
	if r := c.cli(t, "ext", verb, "pluxy/codex-setup"); r.code != 0 {
		t.Fatalf("pluxy ext %s pluxy/codex-setup: %+v", verb, r)
	}
}

func (c *linkedSignInCore) failsToConnect(t *testing.T, onlyHere bool) mgmt.SignInMoved {
	t.Helper()
	c.codexAddOn(t, "disable")
	defer c.codexAddOn(t, "enable")
	code, out, refused := c.useSignIn(t, onlyHere)
	if code != http.StatusOK || out.Account != usedSignInAccount || out.Connected != nil || !strings.Contains(out.Problem, "could not point codex at pluxy") {
		t.Fatalf("use-sign-in with the Codex add-on off = %d %+v %s, want the sign-in taken and a problem", code, out, refused)
	}
	return out
}

func linkedSignInCores(t *testing.T) (home, dev *linkedSignInCore) {
	t.Helper()
	home, dev = startLinkedSignInCore(t), startLinkedSignInCore(t)
	installClientAddOns(t, dev.linkCore.base, "codex")
	linkDevice(t, home.linkCore, dev.linkCore)
	online(t, dev.linkCore)
	return home, dev
}

func linkedSignInCoresWithTheHomeAway(t *testing.T) (home, dev *linkedSignInCore) {
	t.Helper()
	home, dev = linkedSignInCores(t)
	home.stop()
	within(t, 30*time.Second, "the device sees that your home is away", func() bool {
		return dev.linkStatus(t).Connection != mgmt.ConnectionOnline
	})
	return home, dev
}

func TestUsingANewerSignInKeepsWhereItsAccountWasGoing(t *testing.T) {
	t.Parallel()
	home, dev := linkedSignInCoresWithTheHomeAway(t)

	dev.writeAuth(t, codexAuthJSON("first"))
	dev.takes(t, false)
	dev.wantOnlyHere(t, false, "a new sign-in")

	dev.writeNewerAuth(t, "second")
	dev.takesWithNote(t, "")
	dev.wantOnlyHere(t, false, "a newer sign-in to an account waiting for your home")

	dev.writeNewerAuth(t, "third")
	dev.failsToConnect(t, false)
	dev.wantOnlyHere(t, false, "a newer sign-in to an account waiting for your home, with Codex not connected")

	if r := dev.cli(t, "account", "set", usedSignInAccount, "only_here=true"); r.code != 0 {
		t.Fatalf("pluxy account set only_here=true: %+v", r)
	}
	dev.writeNewerAuth(t, "fourth")
	dev.takesWithNote(t, "stays on this computer")
	dev.wantOnlyHere(t, true, "a newer sign-in to an account the person kept here")

	if r := dev.cli(t, "account", "set", usedSignInAccount, "only_here=false"); r.code != 0 {
		t.Fatalf("pluxy account set only_here=false: %+v", r)
	}
	last := codexAuthJSON("fifth")
	time.Sleep(20 * time.Millisecond)
	dev.writeAuth(t, last)
	dev.takes(t, false)
	home.start(t)
	lendsBack(t, home.linkCore, dev.linkCore, usedSignInAccount)
	if got := home.storedAccess(t, usedSignInAccount); got != accessOf(t, last) {
		t.Error("the home did not get the newest sign-in")
	}
}

func TestUsingASignInOnlyHereKeepsItsAccountOnThisComputer(t *testing.T) {
	t.Parallel()
	home, dev := linkedSignInCoresWithTheHomeAway(t)

	newer := codexAuthJSON("newer")
	dev.writeAuth(t, newer)
	dev.takes(t, false)
	dev.wantOnlyHere(t, false, "before the person keeps it here")

	dev.writeOlderAuth(t, codexAuthJSON("older"))
	if out := dev.failsToConnect(t, true); out.Note != "" {
		t.Errorf("the note for an account kept here as asked is %q, want none", out.Note)
	}
	dev.wantOnlyHere(t, true, "an older sign-in used with only_here, with Codex not connected")
	if r := dev.cli(t, "account", "set", usedSignInAccount, "only_here=false"); r.code != 0 {
		t.Fatalf("pluxy account set only_here=false: %+v", r)
	}
	dev.writeOlderAuth(t, codexAuthJSON("older"))
	dev.takes(t, true)
	dev.wantOnlyHere(t, true, "an older sign-in used with only_here")
	if got := dev.storedAccess(t, usedSignInAccount); got != accessOf(t, newer) {
		t.Error("a sign-in older than pluxy's replaced pluxy's")
	}

	dev.writeAuth(t, codexAuthJSONOf(otherSignInEmail, "other"))
	dev.takes(t, false)
	home.start(t)
	lendsBack(t, home.linkCore, dev.linkCore, otherSignInAccount)
	if got := home.sources(t)[usedSignInAccount]; got != "" {
		t.Fatalf("the home has the account kept on the device, as %q", got)
	}
	dev.wantOnlyHere(t, true, "after your home came back")

	dev.writeOlderAuth(t, codexAuthJSONOf(otherSignInEmail, "older"))
	if code, out, refused := dev.useSignIn(t, true); code != http.StatusConflict || !strings.Contains(refused, "is your home's already") {
		t.Fatalf("use-sign-in with only_here for an account the home has = %d %+v %q, want 409 saying the home has it", code, out, refused)
	}
	if got := dev.sources(t)[otherSignInAccount]; got != "home" {
		t.Fatalf("the home's account is %q on the device after that refusal, want home", got)
	}
}

func TestANewSignInWhoseToolCouldNotBeConnectedStaysUntilThePersonSendsIt(t *testing.T) {
	t.Parallel()
	home, dev := linkedSignInCores(t)
	send := "pluxy account set " + usedSignInAccount + " only_here=false"

	dev.writeAuth(t, codexAuthJSON("first"))
	if out := dev.failsToConnect(t, false); !strings.Contains(out.Note, send) {
		t.Fatalf("the reply's note is %q, want it to say how to send the account home", out.Note)
	}
	dev.wantOnlyHere(t, true, "a new sign-in, with Codex not connected")

	r := dev.cli(t, "setup", "use-sign-in", "codex")
	if r.code != 0 || !strings.Contains(r.stdout, "now goes through pluxy") || !strings.Contains(r.stdout, send) {
		t.Fatalf("pluxy setup use-sign-in codex after a failed one: %+v, want Codex connected and how to send the account home", r)
	}
	dev.writeAuth(t, codexAuthJSONOf(otherSignInEmail, "other"))
	if out := dev.takes(t, false); out.Note != "" {
		t.Errorf("a new sign-in that goes to the home has the note %q, want none", out.Note)
	}
	lendsBack(t, home.linkCore, dev.linkCore, otherSignInAccount)
	dev.wantOnlyHere(t, true, "a sign-in used again after its setup failed")
	if got := home.sources(t)[usedSignInAccount]; got != "" {
		t.Fatalf("the home has the account whose setup failed, as %q", got)
	}

	if r := dev.cli(t, strings.Fields(send)[1:]...); r.code != 0 {
		t.Fatalf("%s: %+v", send, r)
	}
	lendsBack(t, home.linkCore, dev.linkCore, usedSignInAccount)
}

func TestUsingANewerSignInDoesNotCancelAPendingMove(t *testing.T) {
	t.Parallel()
	home, dev := startLinkedSignInCore(t), startLinkedSignInCore(t)
	installClientAddOns(t, dev.linkCore.base, "codex")
	front := frontHome(t, home.linkCore.base)
	linkDevice(t, linkCore{base: front.URL, state: home.state, env: home.env}, dev.linkCore)
	online(t, dev.linkCore)

	first := codexAuthJSON("first")
	dev.writeAuth(t, first)
	dev.takes(t, true)
	front.fail.Store("502")
	if code, _, errCode := moveToHome(t, dev.linkCore, usedSignInAccount); code != http.StatusBadGateway || errCode != "move_pending" {
		t.Fatalf("a move whose reply was lost: %d %s, want 502 move_pending", code, errCode)
	}

	newer := codexAuthJSON("newer")
	time.Sleep(20 * time.Millisecond)
	dev.writeAuth(t, newer)
	for _, onlyHere := range []bool{false, true} {
		code, out, refused := dev.useSignIn(t, onlyHere)
		if code != http.StatusConflict || !strings.Contains(refused, "then try again") || !strings.Contains(refused, "pluxy account login "+usedSignInAccount) {
			t.Fatalf("use-sign-in with only_here %v during a pending move = %d %+v %q, want 409 saying what to do", onlyHere, code, out, refused)
		}
	}
	if m, _ := dev.moving(t, usedSignInAccount); m == nil || dev.storedAccess(t, usedSignInAccount) != accessOf(t, first) {
		t.Fatalf("after the refusals the account is moving %+v; want its move and its sign-in as they were", m)
	}
	if b, err := os.ReadFile(dev.authPath()); err != nil || string(b) != string(newer) {
		t.Fatalf("auth.json after the refusals = %q, %v; want it untouched", b, err)
	}

	dev.writeAuth(t, codexAuthJSONOf(otherSignInEmail, "other"))
	dev.takes(t, true)
	if code, _, errCode := moveToHome(t, dev.linkCore, otherSignInAccount); errCode != "move_pending" {
		t.Fatalf("a move whose reply was lost: %d %s, want move_pending", code, errCode)
	}
	file := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(file, codexAuthJSONOf(otherSignInEmail, "imported"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := dev.cli(t, "account", "import", file); r.code != 0 || !strings.Contains(r.stdout, "its pending move to your home was cancelled") {
		t.Fatalf("pluxy account import during a pending move: %+v, want it to say that the move was cancelled", r)
	}
	dev.writeAuth(t, newer)

	dev.writeOlderAuth(t, codexAuthJSON("older"))
	if out := dev.failsToConnect(t, false); !strings.Contains(out.Note, "was sent to your home, which has not confirmed it yet") || strings.Contains(out.Note, "only_here") {
		t.Errorf("the note for an account whose move is pending is %q, want that it was sent, and no way to keep it here", out.Note)
	}
	dev.writeAuth(t, newer)

	front.fail.Store("")
	home.stop()
	home.start(t)
	lendsBack(t, home.linkCore, dev.linkCore, usedSignInAccount)
	dev.takes(t, false)
}

func TestAFailedSetupSaysThatTheAccountStillGoesHomeAndHowToGoOn(t *testing.T) {
	t.Parallel()
	home, dev := linkedSignInCoresWithTheHomeAway(t)
	dev.writeAuth(t, codexAuthJSON("first"))
	dev.takes(t, false)

	dev.writeNewerAuth(t, "second")
	dev.codexAddOn(t, "disable")
	r := dev.cli(t, "setup", "use-sign-in", "codex")
	dev.codexAddOn(t, "enable")
	if r.code != 0 || strings.Contains(r.stdout, "stays on this computer;") {
		t.Fatalf("pluxy setup use-sign-in codex with the Codex add-on off: %+v", r)
	}
	for _, want := range []string{
		"could not point codex at pluxy", "run pluxy setup use-sign-in codex again",
		"account " + usedSignInAccount + " is still set to go to your home, though codex is not connected: your home ", "cannot be reached now",
		"pluxy tool connect codex", "pluxy account set " + usedSignInAccount + " only_here=true",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("the command does not say %q:\n%s", want, r.stdout)
		}
	}

	home.start(t)
	lendsBack(t, home.linkCore, dev.linkCore, usedSignInAccount)
	dev.writeNewerAuth(t, "renewed by codex")
	if r := dev.cli(t, "tool", "connect", "codex"); r.code != 0 {
		t.Fatalf("pluxy tool connect codex once the home has the account: %+v", r)
	}
	if b, err := os.ReadFile(dev.authPath()); err != nil || !strings.Contains(string(b), `"apikey"`) {
		t.Fatalf("auth.json after pluxy tool connect codex = %q, %v; want Codex sending pluxy's key", b, err)
	}
	if got := dev.sources(t)[usedSignInAccount]; got != "home" {
		t.Fatalf("the account is %q after Codex was connected, want home", got)
	}
}
