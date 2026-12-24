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

const codexSignInAccount = "codex-person_example.invalid-acct-123"

func codexSignIn() string {
	part := base64.RawURLEncoding.EncodeToString
	expires := time.Now().Add(10 * 24 * time.Hour).Unix()
	id := part([]byte(`{"email":"person@example.invalid","https://api.openai.com/auth":{"chatgpt_account_id":"acct-1234567890"}}`))
	access := part(fmt.Appendf(nil, `{"exp":%d}`, expires))
	return fmt.Sprintf(`{"auth_mode":"chatgpt","OPENAI_API_KEY":null,"tokens":{"id_token":"e30.%s.sig","access_token":"e30.%s.sig","refresh_token":"rt-made-up","account_id":"acct-1234567890"}}`, id, access)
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
	if err := c.creds.SetLeaseHome(lentHome); err != nil {
		t.Fatal(err)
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
