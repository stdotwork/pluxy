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

func (c *linkedSignInCore) takes(t *testing.T, onlyHere bool) {
	t.Helper()
	code, out, refused := c.useSignIn(t, onlyHere)
	if code != http.StatusOK || out.Account == "" || out.Connected == nil || out.Problem != "" {
		t.Fatalf("use-sign-in with only_here %v = %d %+v %s, want it taken and Codex connected", onlyHere, code, out, refused)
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

func (c *linkedSignInCore) failsToConnect(t *testing.T, onlyHere bool) {
	t.Helper()
	c.codexAddOn(t, "disable")
	defer c.codexAddOn(t, "enable")
	code, out, refused := c.useSignIn(t, onlyHere)
	if code != http.StatusOK || out.Account != usedSignInAccount || out.Connected != nil || !strings.Contains(out.Problem, "could not point codex at pluxy") {
		t.Fatalf("use-sign-in with the Codex add-on off = %d %+v %s, want the sign-in taken and a problem", code, out, refused)
	}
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
	within(t, 30*time.Second, "the device sees that the home is away", func() bool {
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
	dev.takes(t, false)
	dev.wantOnlyHere(t, false, "a newer sign-in to an account waiting for the home")

	dev.writeNewerAuth(t, "third")
	dev.failsToConnect(t, false)
	dev.wantOnlyHere(t, false, "a newer sign-in to an account waiting for the home, with Codex not connected")

	if r := dev.cli(t, "account", "set", usedSignInAccount, "only_here=true"); r.code != 0 {
		t.Fatalf("pluxy account set only_here=true: %+v", r)
	}
	dev.writeNewerAuth(t, "fourth")
	dev.takes(t, false)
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
	dev.failsToConnect(t, true)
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
	dev.wantOnlyHere(t, true, "after the home came back")

	dev.writeOlderAuth(t, codexAuthJSONOf(otherSignInEmail, "older"))
	if code, out, refused := dev.useSignIn(t, true); code != http.StatusConflict || !strings.Contains(refused, "is your home's already") {
		t.Fatalf("use-sign-in with only_here for an account the home has = %d %+v %q, want 409 saying the home has it", code, out, refused)
	}
	if got := dev.sources(t)[otherSignInAccount]; got != "home" {
		t.Fatalf("the home's account is %q on the device after that refusal, want home", got)
	}
}

func TestANewSignInWhoseToolCouldNotBeConnectedStaysOnTheDevice(t *testing.T) {
	t.Parallel()
	home, dev := linkedSignInCores(t)

	dev.writeAuth(t, codexAuthJSON("first"))
	dev.failsToConnect(t, false)
	dev.wantOnlyHere(t, true, "a new sign-in, with Codex not connected")

	dev.writeAuth(t, codexAuthJSONOf(otherSignInEmail, "other"))
	dev.takes(t, false)
	lendsBack(t, home.linkCore, dev.linkCore, otherSignInAccount)
	if got := home.sources(t)[usedSignInAccount]; got != "" {
		t.Fatalf("the home has the account whose setup failed, as %q", got)
	}
}
