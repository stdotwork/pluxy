package core

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/configdoc"
	"github.com/stdotwork/pluxy/internal/exttest"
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

func TestScanSignInsHidesAParkedFileOnlyWithinTheLimit(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".codex", "auth.json")
	const parked = `{"auth_mode":"apikey","tokens":{}}`
	data := parked + strings.Repeat(" ", signInFileMax-len(parked))
	writeTestFile(t, path, data)
	if got := scanSignIns(home); len(got) != 0 {
		t.Errorf("scan listed a parked file at the limit: %+v", got)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, data+" ")
	if signInFileParked(path, info.Size()) {
		t.Error("treated a file that grew past the limit as parked")
	}
	if got := scanSignIns(home); len(got) != 1 || got[0].From != "codex" || !got[0].Movable {
		t.Errorf("scan of an oversized file = %+v, want Codex listed as movable", got)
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
	return startCodexSignInCoreWith(t, func(string) {})
}

var codexSignInExtension = exttest.Builder("../../extensions/codex", clientToolsEnv)

func startCodexSignInCoreWith(t *testing.T, changeAddOn func(program string)) (*Core, http.Handler) {
	t.Helper()
	manifest := codexSignInExtension(t)
	home := connectHome(t)
	dir := t.TempDir()
	config, _ := json.Marshal(map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{connectKey}, "management_key": "mgmt-key", "credentials_dir": filepath.Join(dir, "credentials"),
		"proxy_url": "http://127.0.0.1:9", "models": map[string]any{"catalogue_refresh": false},
		"extension": map[string]any{"manifest": manifest, "accounts": []any{}},
	})
	writeTestFile(t, filepath.Join(dir, "config.json"), string(config))
	linkToAttic(t, filepath.Join(dir, "config.json"))
	c, err := Start(Options{ConfigPath: filepath.Join(dir, "config.json")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	h := c.Management()
	addOn := clientToolPackage(t, "codex")
	programs, err := filepath.Glob(filepath.Join(addOn, "*", "*"))
	if err != nil || len(programs) != 1 {
		t.Fatalf("the add-on's programs are %q (%v), want one", programs, err)
	}
	changeAddOn(programs[0])
	body, _ := json.Marshal(map[string]any{"source": map[string]string{"kind": "folder", "path": addOn}, "allow_unverified": true, "enable": true})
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

func codexAuthPath() string { return filepath.Join(userHomeDir(), ".codex", "auth.json") }

func useSignInChangingTheFile(t *testing.T, c *Core, h http.Handler, at, body, changed string) management.SignInMoved {
	t.Helper()
	return useSignInWhile(t, c, h, at, body, func(auth string) { replaceAuth(t, auth, changed) })
}

func replaceAuth(t *testing.T, auth, content string) {
	t.Helper()
	if err := writeFileAtomic(auth, []byte(content)); err != nil {
		t.Fatal(err)
	}
}

func authWithKey(t *testing.T, auth, key string) string {
	t.Helper()
	data, err := os.ReadFile(auth)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	fields["auth_mode"], fields["OPENAI_API_KEY"] = "apikey", key
	changed, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return string(changed)
}

func useSignInWhile(t *testing.T, c *Core, h http.Handler, at, body string, change func(auth string)) management.SignInMoved {
	t.Helper()
	auth := codexAuthPath()
	logged, ok := log.Writer().(*syncBuffer)
	if !ok {
		logged = captureCoreLog(t)
	}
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
		waitUntil(t, "Codex to be connected", func() bool { return strings.Contains(logged.String(), "setup: connected Codex with ") })
	}
	change(auth)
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
	type switchTo struct{ at, email, account, named, next string }
	type choice struct{ body, flag, note string }
	for _, to := range []switchTo{
		{atToolLock, "other@example.invalid", "acct-other", otherSignInAccount, "run pluxy setup use-sign-in codex%s again"},
		{atToolLock, "person@example.invalid", sameIDAccount, "would also call", "run pluxy tool connect codex, which sets the other sign-in aside"},
		{atConfigWrite, "other@example.invalid", "acct-other", otherSignInAccount, "run pluxy setup use-sign-in codex%s again"},
		{atRefresh, "other@example.invalid", "acct-other", otherSignInAccount, "run pluxy setup use-sign-in codex%s again"},
	} {
		for _, choice := range []choice{
			{"", "", "only_here=false"},
			{`{"only_here":true}`, " --only-here", "as you asked"},
		} {
			t.Run(to.at+" to "+to.account+choice.body, func(t *testing.T) {
				c, h := startCodexSignInCore(t)
				keys := len(c.Config().ClientKeys)
				other := codexSignInOf(to.email, to.account, "second-token")

				moved := useSignInChangingTheFile(t, c, h, to.at, choice.body, other)

				if moved.Account != codexSignInAccount || moved.Connected != nil {
					t.Errorf("the reply is for account %q with connected %v, want %q and no connected tool", moved.Account, moved.Connected, codexSignInAccount)
				}
				for _, want := range []string{"signed in to another account", to.named, "keeps account " + codexSignInAccount, "did not take the other sign-in", strings.Replace(to.next, "%s", choice.flag, 1)} {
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
				if b, err := os.ReadFile(codexAuthPath()); err != nil || string(b) != other {
					t.Errorf("auth.json is not the other account's file as it was written (%v)", err)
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
					if b, err := os.ReadFile(codexAuthPath()); err != nil || !strings.Contains(string(b), "rt-second-token") || usesAPIKey(b) {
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
				if b, err := os.ReadFile(codexAuthPath()); err != nil || !signInParked(b) || !strings.Contains(string(b), "rt-newer") {
					t.Errorf("auth.json after the setup is not the newer sign-in kept beside pluxy's key (%v)", err)
				}
			})
		}
	}
}

func TestCodexChangedToSomethingPluxyCannotTakeWhileItsSignInIsBeingTaken(t *testing.T) {
	const userKey = "made-up-replacement-key"
	onlyKey := `{"auth_mode":"apikey","OPENAI_API_KEY":"` + userKey + `"}`
	replaceKey := func(t *testing.T, auth string) { replaceAuth(t, auth, authWithKey(t, auth, userKey)) }
	write := func(s string) func(*testing.T, string) {
		return func(t *testing.T, auth string) { replaceAuth(t, auth, s) }
	}
	for _, change := range []struct {
		name          string
		do            func(*testing.T, string)
		says, without string
		undoFirst     func(*testing.T, string)
	}{
		{"an API key", write(onlyKey), "was given an API key", "leave codex as it is to use the key", nil},
		{"an API key beside the sign-in", replaceKey, "was given an API key", "leave codex as it is to use the key", nil},
		{"signed out", func(t *testing.T, auth string) {
			if err := os.Remove(auth); err != nil {
				t.Fatal(err)
			}
		}, "was signed out", "sign in to codex again to use it without pluxy", nil},
		{"too large to read", write(strings.Repeat(" ", signInFileMax+1)), "is larger than 1 MiB", "", func(t *testing.T, auth string) {
			if err := os.Remove(auth); err != nil {
				t.Fatal(err)
			}
		}},
		{"not a sign-in file", write("not json"), "invalid json", "", func(t *testing.T, auth string) {
			if err := os.Remove(auth); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		for _, at := range []string{atToolLock, atConfigWrite, atRefresh} {
			t.Run(change.name+" "+at, func(t *testing.T) {
				c, h := startCodexSignInCore(t)
				logged := captureCoreLog(t)
				var left []byte

				moved := useSignInWhile(t, c, h, at, "", func(auth string) {
					change.do(t, auth)
					left, _ = os.ReadFile(auth)
				})

				if moved.Account != codexSignInAccount || moved.Connected != nil {
					t.Errorf("the reply is for account %q, connected %v; want %q, not connected", moved.Account, moved.Connected != nil, codexSignInAccount)
				}
				wants := []string{change.says, "pluxy tool connect codex"}
				if at == atRefresh {
					wants = append(wants, "codex's settings point at pluxy")
				} else {
					wants = append(wants, change.without)
				}
				for _, want := range wants {
					if !strings.Contains(moved.Problem, want) {
						t.Errorf("the problem does not say %q: %s", want, moved.Problem)
					}
				}
				for _, not := range []string{"both renew", "use-sign-in", userKey} {
					if strings.Contains(moved.Problem+moved.Note, not) {
						t.Errorf("the reply says %q: %s", not, strings.ReplaceAll(moved.Problem, userKey, "<the key>"))
					}
				}
				if strings.Contains(logged.String(), userKey) {
					t.Error("the log has the person's API key")
				}
				if !strings.Contains(moved.Note, codexSignInAccount+" stays on this computer") {
					t.Errorf("the note is %q, want the account to stay here", moved.Note)
				}
				if r, _ := c.creds.Record(codexSignInAccount); r.ToHome != "" {
					t.Errorf("the account goes to home %q, want it to stay", r.ToHome)
				}
				if b, _ := os.ReadFile(codexAuthPath()); !bytes.Equal(b, left) {
					t.Error("auth.json is not as the person left it")
				}

				if change.undoFirst != nil {
					change.undoFirst(t, codexAuthPath())
				}
				for _, act := range []string{"connect", "disconnect"} {
					if rec := manageCall(t, h, http.MethodPost, "/setup/clients/codex/"+act, ""); rec.Code != http.StatusOK {
						t.Fatalf("pluxy tool %s codex afterwards = %d %s", act, rec.Code, rec.Body)
					}
					b, err := os.ReadFile(codexAuthPath())
					if act == "connect" {
						if err != nil || !usesAPIKey(b) || strings.Contains(string(b), userKey) {
							t.Errorf("after pluxy tool connect codex, auth.json does not have pluxy's key (%v)", err)
						}
					} else if strings.Contains(string(left), userKey) && !strings.Contains(string(b), userKey) {
						t.Error("pluxy tool disconnect codex did not put the person's key back")
					}
				}
				if _, err := os.Stat(filepath.Join(userHomeDir(), ".codex", "config.toml")); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("Codex's config.toml after pluxy tool disconnect codex: %v, want none", err)
				}
			})
		}
	}
}

func TestAnAccountGoingHomeStaysSoWhenCodexChangesAfterItIsConnected(t *testing.T) {
	for name, changed := range map[string]string{
		"another account": codexSignInOf("other@example.invalid", "acct-other", "second-token"),
		"an API key":      `{"auth_mode":"apikey","OPENAI_API_KEY":"made-up-replacement-key"}`,
	} {
		t.Run(name, func(t *testing.T) {
			c, h := startCodexSignInCore(t)
			for _, call := range []string{"/setup/sign-ins/codex/use", "/setup/clients/codex/disconnect"} {
				if rec := manageCall(t, h, http.MethodPost, call, ""); rec.Code != http.StatusOK {
					t.Fatalf("%s = %d %s", call, rec.Code, rec.Body)
				}
			}

			moved := useSignInChangingTheFile(t, c, h, atRefresh, "", changed)

			if moved.Connected != nil || !strings.Contains(moved.Problem, "codex's settings point at pluxy") {
				t.Errorf("the problem is %q, want that Codex's settings point at pluxy", moved.Problem)
			}
			if !strings.Contains(moved.Note, "is still set to go to your home: ") || !strings.Contains(moved.Note, "only_here=true") || strings.Contains(moved.Note, "not connected") || strings.Contains(moved.Note, "tool connect") {
				t.Errorf("the note is %q, want where the account goes and nothing about connecting Codex", moved.Note)
			}
			if r, _ := c.creds.Record(codexSignInAccount); r.ToHome != atticID {
				t.Errorf("the account goes to home %q, want %q as before", r.ToHome, atticID)
			}
		})
	}
}

func TestASignInChangedWhenTheAddOnStartsToWriteIsLeftAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the add-on is started through a shell script")
	}
	for name, tc := range map[string]struct{ changed, says string }{
		"another account": {codexSignInOf("other@example.invalid", "acct-other", "second-token"), "run pluxy setup use-sign-in codex again"},
		"an API key":      {`{"auth_mode":"apikey","OPENAI_API_KEY":"made-up-replacement-key"}`, "run pluxy tool connect codex"},
	} {
		t.Run(name, func(t *testing.T) {
			swap := filepath.Join(t.TempDir(), "swap")
			record := filepath.Join(t.TempDir(), "record")
			c, h := startCodexSignInCoreWith(t, func(program string) {
				real := program + ".real"
				if err := os.Rename(program, real); err != nil {
					t.Fatal(err)
				}
				script := fmt.Sprintf("#!/bin/sh\nif [ -e \"$(cat '%s')\" ] && [ -e '%s' ]; then mv '%s' '%s'; fi\nexec '%s' \"$@\"\n", record, swap, swap, codexAuthPath(), real)
				if err := os.WriteFile(program, []byte(script), 0o700); err != nil {
					t.Fatal(err)
				}
			})
			writeTestFile(t, record, filepath.Join(c.setup.toolsDir().Path, "codex.json"))
			writeTestFile(t, swap, tc.changed)

			rec := manageCall(t, h, http.MethodPost, "/setup/sign-ins/codex/use", "")

			var moved management.SignInMoved
			if err := json.Unmarshal(rec.Body.Bytes(), &moved); err != nil || rec.Code != http.StatusOK {
				t.Fatalf("use-sign-in = %d %s", rec.Code, rec.Body)
			}
			if _, err := os.Stat(swap); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("the file was not swapped while the add-on ran: %v", err)
			}
			for _, want := range []string{tc.says, "settings may already point at pluxy"} {
				if moved.Connected != nil || !strings.Contains(moved.Problem, want) {
					t.Errorf("connected %v, problem %q; want it not connected and %q", moved.Connected != nil, moved.Problem, want)
				}
			}
			if b, err := os.ReadFile(codexAuthPath()); err != nil || string(b) != tc.changed {
				t.Errorf("auth.json is not as the person left it (%v)", err)
			}
			if records := c.creds.Records(); len(records) != 1 || records[0].ToHome != "" {
				t.Errorf("pluxy has %d accounts, the first going to home %q; want one, staying", len(records), records[0].ToHome)
			}
			next := "/setup/clients/codex/connect"
			if strings.Contains(tc.says, "use-sign-in") {
				next = "/setup/sign-ins/codex/use"
			}
			if rec := manageCall(t, h, http.MethodPost, next, ""); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"problem"`) {
				t.Errorf("%s afterwards = %d %s", next, rec.Code, rec.Body)
			}
			if b, err := os.ReadFile(codexAuthPath()); err != nil || !usesAPIKey(b) || string(b) == tc.changed {
				t.Errorf("auth.json does not have pluxy's key afterwards (%v)", err)
			}
		})
	}
}

func TestParkedWithKeyTakesOnlyTheFilePluxyWrites(t *testing.T) {
	ours := func(key string) bool { return key == "ours" }
	was := `{"auth_mode":"chatgpt","OPENAI_API_KEY":null,"tokens":{"refresh_token":"rt-1"},"n":12345678901234567890}`
	for now, want := range map[string]bool{
		`{"n":12345678901234567890,"tokens":{"refresh_token":"rt-1"},"OPENAI_API_KEY":"ours","auth_mode":"apikey"}`:          true,
		`{"n":12345678901234567890,"tokens":{"refresh_token":"rt-1"},"OPENAI_API_KEY":"theirs","auth_mode":"apikey"}`:        false,
		`{"n":12345678901234567890,"tokens":{"refresh_token":"rt-2"},"OPENAI_API_KEY":"ours","auth_mode":"apikey"}`:          false,
		`{"n":12345678901234567891,"tokens":{"refresh_token":"rt-1"},"OPENAI_API_KEY":"ours","auth_mode":"apikey"}`:          false,
		`{"n":12345678901234567890,"tokens":{"refresh_token":"rt-1"},"OPENAI_API_KEY":"ours","auth_mode":"chatgpt"}`:         false,
		`{"n":12345678901234567890,"tokens":{"refresh_token":"rt-1"},"OPENAI_API_KEY":"ours","auth_mode":"apikey","more":1}`: false,
		`{"OPENAI_API_KEY":"ours","auth_mode":"apikey"}`:                                                                     false,
		`{"n":12345678901234567890,"tokens":{"refresh_token":"rt-1"},"OPENAI_API_KEY":"ours","auth_mode":"apikey"} {}`:       false,
		``:  false,
		was: false,
	} {
		if got := parkedWithKey([]byte(now), []byte(was), ours); got != want {
			t.Errorf("parkedWithKey(%s) = %v, want %v", now, got, want)
		}
	}
}

func TestCodexConnectedByAnotherCallWhileItsSignInIsBeingTakenIsFine(t *testing.T) {
	c, h := startCodexSignInCore(t)
	moved := useSignInWhile(t, c, h, atToolLock, "", func(auth string) {
		if err := c.WriteConfig("a client key", c.edit(func(d *configdoc.Doc) error { return d.AddClientKey("sk-made-up-for-codex") })); err != nil {
			t.Fatal(err)
		}
		replaceAuth(t, auth, authWithKey(t, auth, "sk-made-up-for-codex"))
	})
	if r, _ := c.creds.Record(codexSignInAccount); moved.Connected == nil || moved.Problem != "" || r.ToHome != atticID {
		t.Errorf("connected %v, problem %q, going to home %q; want Codex connected and the account going to %q", moved.Connected != nil, moved.Problem, r.ToHome, atticID)
	}
}

func TestUsingTheSignInOfTheDefaultFolderWhileCodexKeepsItsSettingsElsewhere(t *testing.T) {
	c, h := startCodexSignInCore(t)
	elsewhere := t.TempDir()
	t.Setenv("CODEX_HOME", elsewhere)
	before, err := os.ReadFile(codexAuthPath())
	if err != nil {
		t.Fatal(err)
	}

	rec := manageCall(t, h, http.MethodPost, "/setup/sign-ins/codex/use", "")

	if r, _ := c.creds.Record(codexSignInAccount); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"problem"`) || r.ToHome != atticID {
		t.Errorf("use-sign-in = %d %s, going to home %q; want Codex connected and the account going to %q", rec.Code, rec.Body, r.ToHome, atticID)
	}
	if b, err := os.ReadFile(codexAuthPath()); err != nil || !bytes.Equal(b, before) {
		t.Errorf("the default folder's auth.json was changed (%v)", err)
	}
	if b, err := os.ReadFile(filepath.Join(elsewhere, "auth.json")); err != nil || !usesAPIKey(b) {
		t.Errorf("Codex's own auth.json does not have pluxy's key (%v)", err)
	}
}

func finishBetweenReads(t *testing.T, after int, finish func()) {
	t.Helper()
	was := betweenSignInReads
	t.Cleanup(func() { betweenSignInReads = was })
	betweenSignInReads = func(context.Context) {
		if after--; after == 0 {
			finish()
		}
	}
}

func TestASignInIsReadOnceCodexHasWrittenAllOfIt(t *testing.T) {
	newer := codexSignInOf("person@example.invalid", "acct-1234567890", "newer")
	for _, at := range []string{atToolLock, atConfigWrite, atRefresh} {
		for name, part := range map[string]string{"empty": "", "half": newer[:len(newer)/2]} {
			t.Run(name+" "+at, func(t *testing.T) {
				c, h := startCodexSignInCore(t)
				finishBetweenReads(t, 3, func() { replaceAuth(t, codexAuthPath(), newer) })

				moved := useSignInChangingTheFile(t, c, h, at, "", part)

				if moved.Connected == nil || moved.Problem != "" {
					t.Fatalf("connected %v, problem %q; want the finished sign-in taken and Codex connected", moved.Connected != nil, moved.Problem)
				}
				if r, _ := c.creds.Record(codexSignInAccount); r.Credential.RefreshToken != "rt-newer" || r.ToHome != atticID {
					t.Errorf("the account goes to home %q, want the newer sign-in, going to %q", r.ToHome, atticID)
				}
			})
		}
	}
	t.Run("from the start", func(t *testing.T) {
		c, h := startCodexSignInCore(t)
		writeTestFile(t, codexAuthPath(), newer[:len(newer)/2])
		finishBetweenReads(t, 3, func() { replaceAuth(t, codexAuthPath(), newer) })
		rec := manageCall(t, h, http.MethodPost, "/setup/sign-ins/codex/use", "")
		if r, ok := c.creds.Record(codexSignInAccount); rec.Code != http.StatusOK || !ok || r.ToHome != atticID {
			t.Errorf("use-sign-in = %d, account stored %v, going to home %q; want it taken", rec.Code, ok, r.ToHome)
		}
	})
}

func TestTheAccountFoundOnceCodexHasWrittenItsSignInIsStillChecked(t *testing.T) {
	c, h := startCodexSignInCore(t)
	other := codexSignInOf("other@example.invalid", "acct-other", "second-token")
	finishBetweenReads(t, 3, func() { replaceAuth(t, codexAuthPath(), other) })

	moved := useSignInChangingTheFile(t, c, h, atToolLock, "", other[:len(other)/2])

	if moved.Connected != nil || !strings.Contains(moved.Problem, "signed in to another account") {
		t.Errorf("connected %v, problem %q; want the switch reported", moved.Connected != nil, moved.Problem)
	}
	if records := c.creds.Records(); len(records) != 1 || records[0].ID != codexSignInAccount || records[0].ToHome != "" {
		t.Errorf("pluxy has %d accounts, the first %q going to home %q; want only %q, staying", len(records), records[0].ID, records[0].ToHome, codexSignInAccount)
	}
}

func TestWaitingForAWholeSignInFileEnds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.json")
	reads := 1
	was := betweenSignInReads
	t.Cleanup(func() { betweenSignInReads = was })
	betweenSignInReads = func(context.Context) { reads++ }

	if _, err := readWholeSignInFile(context.Background(), path); !isNotFound(err) || reads != 1 {
		t.Errorf("a missing file: %v after %d reads, want not found at once", err, reads)
	}
	writeTestFile(t, path, `{"auth_mode":`)
	if f, err := readWholeSignInFile(context.Background(), path); err != nil || string(f.data) != `{"auth_mode":` || reads != signInReads {
		t.Errorf("a file never finished: %q, %v after %d reads, want it as it is after %d", f.data, err, reads, signInReads)
	}
	reads = 1
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := readWholeSignInFile(ctx, path); err != nil || reads != 1 {
		t.Errorf("a cancelled call: %v after %d reads, want one read", err, reads)
	}
}
