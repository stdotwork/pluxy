package core

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/management"
)

const claudeCodeSignedIn = `{"numStartups":3,"projects":{"/work/a":{"allowedTools":[],"history":[{"display":"oauthAccount"}]}},` +
	`"oauthAccount":{"accountUuid":"fake-uuid","emailAddress":"person@example.invalid"},"hasCompletedOnboarding":true}`

func TestScanSignInsOnMacSeesClaudeCodeSignedInWithoutItsFile(t *testing.T) {
	keychain := []management.SetupSignIn{{Provider: "pluxy/claude", From: "claude-code", Label: claudeCodeKeychain}}
	file := []management.SetupSignIn{{Provider: "pluxy/claude", From: "claude-code", Label: "Claude Code is signed in on this computer"}}
	for _, tc := range []struct {
		name  string
		goos  string
		files map[string]string
		want  []management.SetupSignIn
	}{
		{"signed in", "darwin", map[string]string{".claude.json": claudeCodeSignedIn}, keychain},
		{"signed in on linux", "linux", map[string]string{".claude.json": claudeCodeSignedIn}, nil},
		{"signed in on windows", "windows", map[string]string{".claude.json": claudeCodeSignedIn}, nil},
		{"signed out", "darwin", map[string]string{".claude.json": `{"numStartups":3,"hasCompletedOnboarding":true}`}, nil},
		{"account null", "darwin", map[string]string{".claude.json": `{"oauthAccount":null}`}, nil},
		{"account empty", "darwin", map[string]string{".claude.json": `{"oauthAccount":{}}`}, nil},
		{"account not an object", "darwin", map[string]string{".claude.json": `{"oauthAccount":"x"}`}, nil},
		{"not json", "darwin", map[string]string{".claude.json": `oauthAccount`}, nil},
		{"cut short", "darwin", map[string]string{".claude.json": claudeCodeSignedIn[:40]}, nil},
		{"no config", "darwin", nil, nil},
		{"the legacy config wins", "darwin", map[string]string{
			".claude/.config.json": claudeCodeSignedIn,
			".claude.json":         `{"numStartups":1}`,
		}, keychain},
		{"the legacy config signed out", "darwin", map[string]string{
			".claude/.config.json": `{"numStartups":1}`,
			".claude.json":         claudeCodeSignedIn,
		}, nil},
		{"the file Claude Code falls back to", "darwin", map[string]string{
			".claude/.credentials.json": "{}",
			".claude.json":              claudeCodeSignedIn,
		}, file},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			for name, content := range tc.files {
				writeTestFile(t, filepath.Join(home, filepath.FromSlash(name)), content)
			}
			got := scanSignInsOn(tc.goos, home)
			if len(got) != len(tc.want) || len(got) == 1 && got[0] != tc.want[0] {
				t.Errorf("scanSignInsOn(%s) = %+v, want %+v", tc.goos, got, tc.want)
			}
		})
	}
}

func TestScanSignInsOnMacFollowsALinkedClaudeConfig(t *testing.T) {
	home := t.TempDir()
	target := filepath.Join(t.TempDir(), "claude.json")
	writeTestFile(t, target, claudeCodeSignedIn)
	testenv.Symlink(t, target, filepath.Join(home, ".claude.json"))
	if got := scanSignInsOn("darwin", home); len(got) != 1 || got[0].Label != claudeCodeKeychain {
		t.Errorf("a linked ~/.claude.json = %+v, want Claude Code's sign-in", got)
	}
}

func TestClaudeCodeSignInNotMovableSaysWhatToDo(t *testing.T) {
	for _, tc := range []struct {
		goos, from string
		want       []string
	}{
		{"darwin", "claude-code", []string{"macOS Keychain", "does not read", "pluxy account add pluxy/claude", "Accounts"}},
		{"linux", "claude-code", []string{"pluxy cannot take claude-code's sign-in yet"}},
		{"windows", "claude-code", []string{"pluxy cannot take claude-code's sign-in yet"}},
	} {
		var ee *editError
		if err := signInNotMovable(tc.goos, tc.from); !errors.As(err, &ee) || ee.status != http.StatusConflict || ee.code != "unsupported" {
			t.Errorf("signInNotMovable(%s, %s) = %v, want 409 unsupported", tc.goos, tc.from, err)
			continue
		}
		for _, w := range tc.want {
			if !strings.Contains(ee.msg, w) {
				t.Errorf("signInNotMovable(%s, %s) = %q, want it to say %q", tc.goos, tc.from, ee.msg, w)
			}
		}
		if tc.goos != "darwin" && strings.Contains(ee.msg, "Keychain") {
			t.Errorf("signInNotMovable(%s, %s) = %q names the Keychain off macOS", tc.goos, tc.from, ee.msg)
		}
	}
}

const (
	codexSignInAccount = "codex-person_example.invalid-acct-123"
	otherSignInAccount = "codex-other_example.invalid-acct-oth"
	sameIDAccount      = "acct-1239999999"
)

func codexSignIn() string {
	return codexSignInOf("person@example.invalid", "acct-1234567890", "made-up")
}

func codexSignInOf(email, account, token string) string {
	part := base64.RawURLEncoding.EncodeToString
	expires := time.Now().Add(10 * 24 * time.Hour).Unix()
	id := part(fmt.Appendf(nil, `{"email":%q,"https://api.openai.com/auth":{"chatgpt_account_id":%q}}`, email, account))
	access := part(fmt.Appendf(nil, `{"exp":%d,"jti":%q}`, expires, token))
	return fmt.Sprintf(`{"auth_mode":"chatgpt","OPENAI_API_KEY":null,"tokens":{"id_token":"e30.%s.sig","access_token":"e30.%s.sig","refresh_token":"rt-%s","account_id":%q}}`, id, access, token, account)
}

func startCodexSignInCore(t *testing.T) (*Core, http.Handler) {
	t.Helper()
	extension := t.TempDir()
	build := exec.Command("go", "build", "-o", filepath.Join(extension, testenv.Exe("pluxy-codex")), "../../extensions/codex")
	build.Env = clientToolsEnv
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the Codex extension: %v\n%s", err, out)
	}
	manifest, err := os.ReadFile(filepath.Join("..", "..", "extensions", "codex", host.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(extension, host.ManifestFile), string(manifest))
	home := connectHome(t)
	dir := t.TempDir()
	config, _ := json.Marshal(map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{connectKey}, "management_key": "mgmt-key", "credentials_dir": filepath.Join(dir, "credentials"),
		"proxy_url": "http://127.0.0.1:9", "models": map[string]any{"catalogue_refresh": false},
		"extension": map[string]any{"manifest": filepath.Join(extension, host.ManifestFile), "accounts": []any{}},
	})
	writeTestFile(t, filepath.Join(dir, "config.json"), string(config))
	linkToAttic(t, filepath.Join(dir, "config.json"))
	c, err := Start(Options{ConfigPath: filepath.Join(dir, "config.json")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	h := c.Management()
	body, _ := json.Marshal(map[string]any{"source": map[string]string{"kind": "folder", "path": clientToolPackage(t, "codex")}, "allow_unverified": true, "enable": true})
	if rec := manageCall(t, h, http.MethodPost, "/packages", string(body)); rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
		t.Fatalf("installing the Codex add-on = %d %s", rec.Code, rec.Body)
	}
	writeTestFile(t, filepath.Join(home, ".codex", "auth.json"), codexSignIn())
	return c, h
}

func TestKeepingAnAccountHereWhileItsSignInIsBeingTakenWins(t *testing.T) {
	c, h := startCodexSignInCore(t)

	c.setup.toolsMu.Lock()
	used := make(chan *httptest.ResponseRecorder, 1)
	go func() { used <- manageCall(t, h, http.MethodPost, "/setup/sign-ins/codex/use", "") }()
	waitUntil(t, "the sign-in's account to be added", func() bool { _, ok := c.creds.Record(codexSignInAccount); return ok })
	if r, _ := c.creds.Record(codexSignInAccount); r.ToHome != "" {
		t.Errorf("before Codex is connected the stored account goes to home %q, so it would go there after a crash now", r.ToHome)
	}
	left, leave := context.WithCancel(context.Background())
	leave()
	if _, err := c.homeBound.moveNow(left, codexSignInAccount); !errors.Is(err, context.Canceled) {
		t.Errorf("a move whose caller has left = %v, want it to stop waiting for the setup", err)
	}
	moved := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		moved <- manageCall(t, h, http.MethodPost, "/accounts/"+codexSignInAccount+"/move-to-home", "")
	}()
	again := make(chan *httptest.ResponseRecorder, 1)
	go func() { again <- manageCall(t, h, http.MethodPost, "/setup/sign-ins/codex/use", "") }()
	select {
	case rec := <-moved:
		t.Errorf("a move was tried before Codex was connected: %d %s", rec.Code, rec.Body)
	case <-time.After(200 * time.Millisecond):
	}
	kept := manageCall(t, h, http.MethodPatch, "/accounts/"+codexSignInAccount, `{"only_here": true}`)
	c.setup.toolsMu.Unlock()

	if kept.Code != http.StatusOK {
		t.Fatalf("only_here=true = %d %s", kept.Code, kept.Body)
	}
	if rec := <-used; rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"problem"`) {
		t.Fatalf("use-sign-in = %d %s, want the sign-in taken and Codex connected", rec.Code, rec.Body)
	}
	if rec := <-again; rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "already goes through pluxy") {
		t.Errorf("a second use-sign-in made meanwhile = %d %s, want 404 as Codex goes through pluxy by then", rec.Code, rec.Body)
	}
	if r, ok := c.creds.Record(codexSignInAccount); !ok || r.ToHome != "" {
		t.Fatalf("the account goes to home %q, want it kept here as the person asked meanwhile", r.ToHome)
	}
}

const (
	atToolLock    = "before the tool is looked at"
	atConfigWrite = "once the add-on has read the tool's files"
	atRefresh     = "once the tool is connected"
)

func useSignInChangingTheFile(t *testing.T, c *Core, h http.Handler, at, body, changed string) management.SignInMoved {
	t.Helper()
	auth := filepath.Join(userHomeDir(), ".codex", "auth.json")
	c.setup.toolsMu.Lock()
	release := c.setup.toolsMu.Unlock
	defer func() { release() }()
	next := func(lock sync.Locker) {
		lock.Lock()
		release()
		release = lock.Unlock
	}
	used := make(chan *httptest.ResponseRecorder, 1)
	go func() { used <- manageCall(t, h, http.MethodPost, "/setup/sign-ins/codex/use", body) }()
	waitUntil(t, "the sign-in's account to be added", func() bool { _, ok := c.creds.Record(codexSignInAccount); return ok })
	switch at {
	case atConfigWrite:
		next(&c.reloading)
		waitUntil(t, "the add-on to have read Codex's files", func() bool { r, err := c.setup.record("codex"); return err == nil && r != nil })
	case atRefresh:
		next(&c.setup.mu)
		waitUntil(t, "Codex to be connected", func() bool { b, err := os.ReadFile(auth); return err == nil && signInParked(b) })
	}
	writeTestFile(t, auth, changed)
	release()
	release = func() {}
	rec := <-used
	if rec.Code != http.StatusOK {
		t.Fatalf("use-sign-in = %d %s", rec.Code, rec.Body)
	}
	var moved management.SignInMoved
	if err := json.Unmarshal(rec.Body.Bytes(), &moved); err != nil {
		t.Fatal(err)
	}
	return moved
}

func TestSwitchingAccountsWhileASignInIsBeingTakenTakesNeitherTheOtherAccountNorItsFile(t *testing.T) {
	type switchTo struct{ at, email, account, named string }
	type choice struct{ body, again, note string }
	for _, to := range []switchTo{
		{atToolLock, "other@example.invalid", "acct-other", otherSignInAccount},
		{atToolLock, "person@example.invalid", sameIDAccount, "would also call"},
		{atConfigWrite, "other@example.invalid", "acct-other", otherSignInAccount},
		{atRefresh, "other@example.invalid", "acct-other", otherSignInAccount},
	} {
		for _, choice := range []choice{
			{"", "use-sign-in codex again", "only_here=false"},
			{`{"only_here":true}`, "use-sign-in codex --only-here again", "as you asked"},
		} {
			t.Run(to.at+" to "+to.account+choice.body, func(t *testing.T) {
				c, h := startCodexSignInCore(t)
				keys := len(c.Config().ClientKeys)
				other := codexSignInOf(to.email, to.account, "second-token")

				moved := useSignInChangingTheFile(t, c, h, to.at, choice.body, other)

				if moved.Account != codexSignInAccount || moved.Connected != nil {
					t.Errorf("the reply is for account %q with connected %v, want %q and no connected tool", moved.Account, moved.Connected, codexSignInAccount)
				}
				for _, want := range []string{"signed in to another account", to.named, "keeps account " + codexSignInAccount, "did not take the other sign-in", choice.again} {
					if !strings.Contains(moved.Problem, want) {
						t.Errorf("the problem does not say %q: %s", want, moved.Problem)
					}
				}
				if strings.Contains(moved.Problem, "both renew") {
					t.Errorf("the problem says that Codex still has the account pluxy took: %s", moved.Problem)
				}
				if !strings.Contains(moved.Note, codexSignInAccount+" stays on this computer") || !strings.Contains(moved.Note, choice.note) {
					t.Errorf("the note is %q, want the account taken to stay, with %q", moved.Note, choice.note)
				}
				if b, err := os.ReadFile(filepath.Join(userHomeDir(), ".codex", "auth.json")); err != nil || string(b) != other {
					t.Errorf("auth.json = %s, %v; want the other account's file as it was written", b, err)
				}
				records := c.creds.Records()
				if len(records) != 1 || records[0].ID != codexSignInAccount || records[0].ToHome != "" {
					t.Errorf("pluxy has %d accounts, the first %q going to home %q; want only %q, staying here", len(records), records[0].ID, records[0].ToHome, codexSignInAccount)
				}
				if at := strings.Contains(moved.Problem, "pluxy tool disconnect codex"); at != (to.at == atRefresh) {
					t.Errorf("the problem says how to put Codex's settings back: %v, want that only once they were changed: %s", at, moved.Problem)
				}
				if to.at == atRefresh {
					if rec := manageCall(t, h, http.MethodPost, "/setup/clients/codex/disconnect", ""); rec.Code != http.StatusOK {
						t.Fatalf("disconnecting Codex after the switch = %d %s", rec.Code, rec.Body)
					}
					if b, err := os.ReadFile(filepath.Join(userHomeDir(), ".codex", "auth.json")); err != nil || !strings.Contains(string(b), "rt-second-token") || usesAPIKey(b) {
						t.Errorf("auth.json after the disconnect no longer signs in to the other account (%v)", err)
					}
				}
				if _, err := os.Stat(filepath.Join(userHomeDir(), ".codex", "config.toml")); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("Codex's config.toml after the switch: %v, want none", err)
				}
				if r, err := c.setup.record("codex"); err != nil || r != nil || len(c.Config().ClientKeys) != keys {
					t.Errorf("after the switch there is a record %v (%v) and %d client keys, want no record and %d keys", r, err, len(c.Config().ClientKeys), keys)
				}
			})
		}
	}
}

func TestSwitchingAccountsLeavesAnAccountPluxyHadGoingWhereItWas(t *testing.T) {
	for _, tc := range []struct{ body, home, note string }{
		{"", atticID, "account " + codexSignInAccount + " is still set to go to your home"},
		{`{"only_here":true}`, "", "account " + codexSignInAccount + " stays on this computer, as you asked"},
	} {
		t.Run(tc.note, func(t *testing.T) {
			c, h := startCodexSignInCore(t)
			for _, call := range []string{"/setup/sign-ins/codex/use", "/setup/clients/codex/disconnect"} {
				if rec := manageCall(t, h, http.MethodPost, call, ""); rec.Code != http.StatusOK {
					t.Fatalf("%s = %d %s", call, rec.Code, rec.Body)
				}
			}

			moved := useSignInChangingTheFile(t, c, h, atConfigWrite, tc.body, codexSignInOf("other@example.invalid", "acct-other", "second-token"))

			if moved.Account != codexSignInAccount || moved.Connected != nil || !strings.Contains(moved.Problem, otherSignInAccount) || !strings.Contains(moved.Note, tc.note) {
				t.Errorf("use-sign-in = %+v, want the switch reported and %q", moved, tc.note)
			}
			if records := c.creds.Records(); len(records) != 1 || records[0].ToHome != tc.home {
				t.Errorf("pluxy has %d accounts, the first going to home %q; want one, going to %q", len(records), records[0].ToHome, tc.home)
			}
		})
	}
}

func TestTheOtherAccountIsTakenWhenSetupIsRunAgainAfterASwitch(t *testing.T) {
	c, h := startCodexSignInCore(t)
	useSignInChangingTheFile(t, c, h, atConfigWrite, "", codexSignInOf("other@example.invalid", "acct-other", "second-token"))

	rec := manageCall(t, h, http.MethodPost, "/setup/sign-ins/codex/use", "")
	var moved management.SignInMoved
	if err := json.Unmarshal(rec.Body.Bytes(), &moved); err != nil || rec.Code != http.StatusOK || moved.Connected == nil || moved.Problem != "" {
		t.Fatalf("use-sign-in after a switch = %d %s, want the other account taken and Codex connected", rec.Code, rec.Body)
	}
	if r, ok := c.creds.Record(moved.Account); !ok || moved.Account != otherSignInAccount || r.ToHome != atticID {
		t.Errorf("account %q goes to home %q, want the other account going to %q", moved.Account, r.ToHome, atticID)
	}
	if r, _ := c.creds.Record(codexSignInAccount); r.ToHome != "" {
		t.Errorf("the account taken first goes to home %q, want it to stay until the person sends it", r.ToHome)
	}
}

func TestANewerSignInToTheSameAccountIsTakenWhileCodexIsConnected(t *testing.T) {
	for _, at := range []string{atToolLock, atConfigWrite, atRefresh} {
		for _, body := range []string{"", `{"only_here":true}`} {
			t.Run(at+body, func(t *testing.T) {
				c, h := startCodexSignInCore(t)

				moved := useSignInChangingTheFile(t, c, h, at, body, codexSignInOf("person@example.invalid", "acct-1234567890", "newer"))

				if moved.Account != codexSignInAccount || moved.Connected == nil || moved.Problem != "" {
					t.Fatalf("use-sign-in = %+v, want the newer sign-in taken and Codex connected", moved)
				}
				home := atticID
				if body != "" {
					home = ""
				}
				if r, ok := c.creds.Record(codexSignInAccount); !ok || r.Credential.RefreshToken != "rt-newer" || r.ToHome != home {
					t.Errorf("the account goes to home %q, want the newer sign-in, going to %q", r.ToHome, home)
				}
				if b, err := os.ReadFile(filepath.Join(userHomeDir(), ".codex", "auth.json")); err != nil || !signInParked(b) || !strings.Contains(string(b), "rt-newer") {
					t.Errorf("auth.json after the setup is not the newer sign-in kept beside pluxy's key (%v)", err)
				}
			})
		}
	}
}
